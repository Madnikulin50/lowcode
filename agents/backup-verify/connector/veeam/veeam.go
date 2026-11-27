// Package veeam — коннектор Veeam B&R v12 (фаза 2). api-режим: REST v12
// (read-only: jobs/VM/restore points). storage-режим: репозитории через
// штатные утилиты на executor-хосте (extractor/PowerShell).
package veeam

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/executor"
)

// Config подключения.
type Config struct {
	BaseURL  string
	APIKey   string // x-api-key (service account)
	Insecure bool
	Executor executor.Runner // для storage-режима (nil → режим недоступен)
	RepoPath string          // путь к репозиторию на executor-хосте
	ExecHost string          // executor-хост
	Timeout  time.Duration
}

// Veeam — read-only REST v12 + executor для репозиториев.
type Veeam struct {
	cfg    Config
	client *http.Client
}

func New(cfg Config) (*Veeam, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" && cfg.Executor == nil {
		return nil, fmt.Errorf("veeam: BaseURL (api) or Executor (storage) is required")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &Veeam{
		cfg: cfg,
		client: &http.Client{Timeout: timeout, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.Insecure}, //nolint:gosec // per-system настройка
		}},
	}, nil
}

func (v *Veeam) Modes() []connector.AccessMode {
	out := []connector.AccessMode{connector.ModeAPI}
	if v.cfg.Executor != nil && v.cfg.ExecHost != "" {
		out = append(out, connector.ModeStorage)
	}
	return out
}

func (v *Veeam) do(ctx context.Context, method, uri string, out any) error {
	if v.cfg.BaseURL == "" {
		return fmt.Errorf("veeam: BaseURL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(v.cfg.BaseURL, "/")+uri, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if v.cfg.APIKey != "" {
		req.Header.Set("x-api-key", v.cfg.APIKey)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("veeam: %s %s: HTTP %d: %s", method, uri, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Test — api: валидность ключа (session/current); storage: доступность
// репозитория на executor-хосте (read-only ls).
func (v *Veeam) Test(ctx context.Context, mode connector.AccessMode) error {
	switch mode {
	case connector.ModeAPI:
		var out struct {
			UserName string `json:"userName"`
		}
		return v.do(ctx, http.MethodGet, "/api/v2/session/current", &out)
	case connector.ModeStorage:
		if v.cfg.Executor == nil || v.cfg.ExecHost == "" {
			return fmt.Errorf("veeam: storage mode requires executor host")
		}
		out, err := v.cfg.Executor.Run(ctx, v.cfg.ExecHost, "ls", v.cfg.RepoPath)
		if err != nil {
			return fmt.Errorf("veeam: repo %s@%s: %w: %s", v.cfg.RepoPath, v.cfg.ExecHost, err, firstLines(out, 2))
		}
		return nil
	}
	return fmt.Errorf("veeam: mode %q not supported", mode)
}

// Discover — backup jobs (api) с последними restore points.
func (v *Veeam) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	if mode != connector.ModeAPI {
		return nil, fmt.Errorf("veeam: Discover in storage mode requires repository index (phase 2+) — use backupObjects from api mode")
	}
	var jobs struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"data"`
	}
	if err := v.do(ctx, http.MethodGet, "/api/v2/backupJobs?limit=1000", &jobs); err != nil {
		return nil, err
	}
	var out []connector.Object
	for _, j := range jobs.Data {
		out = append(out, connector.Object{
			ExternalID: j.ID, Name: j.Name, Kind: "vm",
			PolicyName: firstLine(j.Description),
			LastSnapshot: v.lastRestorePoint(ctx, j.ID),
		})
	}
	return out, nil
}

func (v *Veeam) lastRestorePoint(ctx context.Context, jobID string) connector.Snapshot {
	var rps struct {
		Data []struct {
			ID           string `json:"id"`
			CreationTime string `json:"creationTime"`
			VMName       string `json:"vmName"`
		} `json:"data"`
	}
	uri := fmt.Sprintf("/api/v2/backupJobs/%s/restorePoints?limit=1&orderColumn=CreationTime&orderAsc=false", url.PathEscape(jobID))
	if err := v.do(ctx, http.MethodGet, uri, &rps); err != nil || len(rps.Data) == 0 {
		return connector.Snapshot{ExternalID: jobID}
	}
	s := connector.Snapshot{ExternalID: rps.Data[0].ID}
	if t, err := time.Parse(time.RFC3339, rps.Data[0].CreationTime); err == nil {
		s.CreatedAt = t
	}
	return s
}

func (v *Veeam) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	uri := fmt.Sprintf("/api/v2/backupJobs/%s/restorePoints?limit=1000&orderColumn=CreationTime&orderAsc=false", url.PathEscape(extID))
	var rps struct {
		Data []struct {
			ID           string `json:"id"`
			CreationTime string `json:"creationTime"`
		} `json:"data"`
	}
	if err := v.do(ctx, http.MethodGet, uri, &rps); err != nil {
		return nil, err
	}
	out := make([]connector.Snapshot, 0, len(rps.Data))
	for _, rp := range rps.Data {
		s := connector.Snapshot{ExternalID: rp.ID}
		if t, err := time.Parse(time.RFC3339, rp.CreationTime); err == nil {
			s.CreatedAt = t
		}
		out = append(out, s)
	}
	return out, nil
}

// Open/Stage — file-level доступ через Veeam extractor на executor-хосте:
// экспорт restore point в каталог, далее чтение файлов (read-only).
func (v *Veeam) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, path string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("veeam: Open via extractor on executor host (phase 2, see ExportImage/stage flow)")
}

func (v *Veeam) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	return fmt.Errorf("veeam: Stage via extractor on executor host (phase 2)")
}

// ExportImage — экспорт образа VM из restore point через executor
// (Veeam extract / InstantRecovery export → vmdk/vhdx в dest на executor).
func (v *Veeam) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	if v.cfg.Executor == nil || v.cfg.ExecHost == "" {
		return "", "", fmt.Errorf("veeam: ExportImage requires executor host")
	}
	out, err := v.cfg.Executor.Run(ctx, v.cfg.ExecHost,
		"veeam-exporter", "--restore-point", snap.ExternalID, "--dest", dest)
	if err != nil {
		return "", "", fmt.Errorf("veeam: export %s: %w: %s", snap.ExternalID, err, firstLines(out, 3))
	}
	// Ожидаем, что exporter положил единственный vmdk/vhdx в dest; имя
	// возвращаем первой строкой вывода либо ищем ниже по dest.
	name := strings.TrimSpace(firstLine(out))
	if name == "" || !strings.HasSuffix(strings.ToLower(name), ".vmdk") && !strings.HasSuffix(strings.ToLower(name), ".vhdx") {
		return "", "", fmt.Errorf("veeam: exporter did not report image file (output: %.200s)", out)
	}
	format := "vmdk"
	if strings.HasSuffix(strings.ToLower(name), ".vhdx") {
		format = "vhd"
	}
	return name, format, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "; ")
}

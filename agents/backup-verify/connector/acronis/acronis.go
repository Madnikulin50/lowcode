// Package acronis — Acronis Cyber Protect (фаза 3). api-режим: REST
// management (read-only: user/groups/devices/activities). storage-режим:
// монтирование архивов .tibx через `acrocmd` на executor-хосте.
package acronis

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/executor"
)

type Config struct {
	BaseURL  string
	Token    string // Bearer (client credentials)
	Executor executor.Runner
	ExecHost string
	Timeout  time.Duration
}

type Acronis struct {
	cfg    Config
	client *http.Client
}

func New(cfg Config) (*Acronis, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" && cfg.Executor == nil {
		return nil, fmt.Errorf("acronis: BaseURL (api) or Executor (storage) is required")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &Acronis{cfg: cfg, client: &http.Client{Timeout: timeout}}, nil
}

func (a *Acronis) Modes() []connector.AccessMode {
	out := []connector.AccessMode{connector.ModeAPI}
	if a.cfg.Executor != nil && a.cfg.ExecHost != "" {
		out = append(out, connector.ModeStorage)
	}
	return out
}

func (a *Acronis) do(ctx context.Context, method, uri string, out any) error {
	if a.cfg.BaseURL == "" {
		return fmt.Errorf("acronis: BaseURL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.cfg.BaseURL, "/")+uri, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if a.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("acronis: %s %s: HTTP %d: %s", method, uri, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Test — api: профиль сервисной учётки (read-only); storage: acrocmd
// доступен на executor-хосте.
func (a *Acronis) Test(ctx context.Context, mode connector.AccessMode) error {
	switch mode {
	case connector.ModeAPI:
		var out struct {
			ID string `json:"id"`
		}
		return a.do(ctx, http.MethodGet, "/api/1/user", &out)
	case connector.ModeStorage:
		if a.cfg.Executor == nil || a.cfg.ExecHost == "" {
			return fmt.Errorf("acronis: storage mode requires executor host")
		}
		_, err := a.cfg.Executor.Run(ctx, a.cfg.ExecHost, "acrocmd", "list", "vaults")
		return err
	}
	return fmt.Errorf("acronis: mode %q not supported", mode)
}

// Discover — устройства с планами (api).
func (a *Acronis) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	if mode != connector.ModeAPI {
		return nil, fmt.Errorf("acronis: storage-mode discovery via acrocmd list archives (phase 3+)")
	}
	var devices struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"items"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/1/devices?limit=1000", &devices); err != nil {
		return nil, err
	}
	var out []connector.Object
	for _, d := range devices.Items {
		kind := "host"
		if strings.Contains(strings.ToLower(d.Type), "vm") {
			kind = "vm"
		}
		out = append(out, connector.Object{ExternalID: d.ID, Name: d.Name, Kind: kind})
	}
	return out, nil
}

func (a *Acronis) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	uri := fmt.Sprintf("/api/1/activities?filters={%%22condition%%22:%%22AND%%22}&limit=1000")
	var acts struct {
		Items []struct {
			ID        string `json:"id"`
			Timestamp string `json:"timestamp"`
			Context   struct {
				ExecutionID string `json:"executionId"`
			} `json:"context"`
		} `json:"items"`
	}
	if err := a.do(ctx, http.MethodGet, uri, &acts); err != nil {
		return nil, err
	}
	var out []connector.Snapshot
	for _, act := range acts.Items {
		s := connector.Snapshot{ExternalID: act.ID}
		if t, err := time.Parse(time.RFC3339, act.Timestamp); err == nil {
			s.CreatedAt = t
		}
		out = append(out, s)
	}
	return out, nil
}

// Open/Stage — через acrocmd mount на executor-хосте (файлы .tibx).
func (a *Acronis) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, path string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("acronis: Open via acrocmd mount on executor host (phase 3)")
}

func (a *Acronis) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	return fmt.Errorf("acronis: Stage via acrocmd mount on executor host (phase 3)")
}

func (a *Acronis) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	return "", "", fmt.Errorf("acronis: ExportImage via acrocmd (phase 3)")
}

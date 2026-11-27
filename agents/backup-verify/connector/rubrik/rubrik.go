// Package rubrik — api-режим BV для Rubrik CDM/Polaris (read-only).
// Фаза 1: Test (cluster/me), Discover (vmware/vm + fileset),
// ListSnapshots (vmware/vm/{id}/snapshot), Open/Stage файлов fileset-снапшотов
// через browse + ссылки на скачивание. VM-образы (ExportImage) — фаза 2.
package rubrik

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
)

// Config подключения.
type Config struct {
	BaseURL  string
	Token    string // service account token (vault платформы → BV-12)
	Insecure bool   // self-signed TLS на стендах (FR-1.6)
	Timeout  time.Duration
}

// Rubrik — read-only REST-клиент.
type Rubrik struct {
	cfg    Config
	client *http.Client
}

func New(cfg Config) (*Rubrik, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, fmt.Errorf("rubrik: BaseURL is required")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.Insecure}, //nolint:gosec // явная per-system настройка
	}
	return &Rubrik{cfg: cfg, client: &http.Client{Timeout: timeout, Transport: transport}}, nil
}

func (r *Rubrik) Modes() []connector.AccessMode { return []connector.AccessMode{connector.ModeAPI} }

func (r *Rubrik) do(ctx context.Context, method, uri string, body any, out any) error {
	u, err := url.Parse(strings.TrimRight(r.cfg.BaseURL, "/") + uri)
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.cfg.Token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("rubrik: %s %s: HTTP %d: %s", method, uri, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Test — доступность кластера и прав учётки (read-only запрос).
func (r *Rubrik) Test(ctx context.Context, mode connector.AccessMode) error {
	if mode != connector.ModeAPI {
		return fmt.Errorf("rubrik: mode %q not supported", mode)
	}
	var out struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	return r.do(ctx, http.MethodGet, "/api/v1/cluster/me", nil, &out)
}

// Discover — VM (vmware) и файловые наборы (fileset) с последними снапшотами.
func (r *Rubrik) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	var out []connector.Object

	var vms struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := r.do(ctx, http.MethodGet, "/api/v1/vmware/vm?limit=9999", nil, &vms); err != nil {
		return nil, err
	}
	for _, vm := range vms.Data {
		out = append(out, connector.Object{
			ExternalID: vm.ID, Name: vm.Name, Kind: "vm",
			LastSnapshot: r.lastVMSnapshot(ctx, vm.ID),
		})
	}

	var filesets struct {
		Data []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			ShareID  string `json:"shareId"`
			HostID   string `json:"hostId"`
			Template struct {
				Name string `json:"name"`
			} `json:"template"`
		} `json:"data"`
	}
	if err := r.do(ctx, http.MethodGet, "/api/v1/fileset?limit=9999", nil, &filesets); err == nil {
		for _, fs := range filesets.Data {
			name := fs.Name
			if name == "" {
				name = fs.Template.Name
			}
			out = append(out, connector.Object{
				ExternalID: fs.ID, Name: name, Kind: "fileset", PolicyName: fs.Template.Name,
				LastSnapshot: r.lastFilesetSnapshot(ctx, fs.ID),
			})
		}
	}
	return out, nil
}

func (r *Rubrik) lastVMSnapshot(ctx context.Context, vmID string) connector.Snapshot {
	snaps, err := r.ListSnapshots(ctx, connector.ModeAPI, vmID)
	if err != nil || len(snaps) == 0 {
		return connector.Snapshot{ExternalID: vmID}
	}
	return snaps[len(snaps)-1]
}

func (r *Rubrik) lastFilesetSnapshot(ctx context.Context, fsID string) connector.Snapshot {
	var out struct {
		Data []struct {
			ID        string `json:"id"`
			Date      string `json:"date"`
			SnapshotCount int `json:"snapshotCount"`
		} `json:"data"`
	}
	uri := fmt.Sprintf("/api/v1/fileset/%s/snapshot?limit=1", url.PathEscape(fsID))
	if err := r.do(ctx, http.MethodGet, uri, nil, &out); err != nil || len(out.Data) == 0 {
		return connector.Snapshot{ExternalID: fsID}
	}
	s := connector.Snapshot{ExternalID: out.Data[0].ID}
	if t, err := time.Parse(time.RFC3339, out.Data[0].Date); err == nil {
		s.CreatedAt = t
	}
	return s
}

func (r *Rubrik) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	uri := fmt.Sprintf("/api/v1/vmware/vm/%s/snapshot?limit=9999", url.PathEscape(extID))
	var out struct {
		Data []struct {
			ID   string `json:"id"`
			Date string `json:"date"`
		} `json:"data"`
	}
	if err := r.do(ctx, http.MethodGet, uri, nil, &out); err != nil {
		return nil, err
	}
	snaps := make([]connector.Snapshot, 0, len(out.Data))
	for _, s := range out.Data {
		snap := connector.Snapshot{ExternalID: s.ID}
		if t, err := time.Parse(time.RFC3339, s.Date); err == nil {
			snap.CreatedAt = t
		}
		snaps = append(snaps, snap)
	}
	return snaps, nil
}

type browseEntry struct {
	Filename string `json:"filename"`
	FileMode string `json:"fileMode"`
	Size     int64  `json:"size"`
	Links    []struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	} `json:"links"`
}

// browse возвращает записи каталога fileset-снапшота.
func (r *Rubrik) browse(ctx context.Context, snapID, dir string) ([]browseEntry, error) {
	uri := fmt.Sprintf("/api/v1/fileset/snapshot/%s/browse", url.PathEscape(snapID))
	var out struct {
		Data []browseEntry `json:"data"`
	}
	if err := r.do(ctx, http.MethodPost, uri, map[string]string{"path": dir}, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// Open скачивает один файл fileset-снапшота во временный файл.
func (r *Rubrik) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, filePath string) (io.ReadCloser, int64, error) {
	dir, base := path.Split(filePath)
	entries, err := r.browse(ctx, snap.ExternalID, "/"+strings.TrimPrefix(dir, "/"))
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entries {
		if path.Base(e.Filename) != base {
			continue
		}
		for _, l := range e.Links {
			if l.Rel != "self" {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.Href, nil)
			if err != nil {
				return nil, 0, err
			}
			if r.cfg.Token != "" {
				req.Header.Set("Authorization", "Bearer "+r.cfg.Token)
			}
			resp, err := r.client.Do(req)
			if err != nil {
				return nil, 0, err
			}
			if resp.StatusCode >= 400 {
				msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				return nil, 0, fmt.Errorf("rubrik: download %s: HTTP %d: %s", filePath, resp.StatusCode, strings.TrimSpace(string(msg)))
			}
			if e.Size == 0 {
				if n, err := parseLen(resp.Header.Get("Content-Length")); err == nil {
					e.Size = n
				}
			}
			return resp.Body, e.Size, nil
		}
		return nil, 0, fmt.Errorf("rubrik: no download link for %s", filePath)
	}
	return nil, 0, fmt.Errorf("rubrik: %s not found in snapshot %s", filePath, snap.ExternalID)
}

func parseLen(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

// Stage выгружает выбранные файлы fileset-снапшота в dest (плоско, по base
// имени, с лимитами). Полное дерево — дозапись следующих итераций.
func (r *Rubrik) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	entries, err := r.browse(ctx, snap.ExternalID, "/")
	if err != nil {
		return err
	}
	var files, total int64
	for _, e := range entries {
		if e.FileMode == "directory" {
			continue
		}
		name := path.Base(e.Filename)
		if !selectedName(name, sel) {
			continue
		}
		if sel.MaxFiles > 0 && files >= int64(sel.MaxFiles) {
			return connector.ErrSelectorLimit
		}
		if sel.MaxBytes > 0 && total+e.Size > sel.MaxBytes {
			return connector.ErrSelectorLimit
		}
		rc, _, err := r.Open(ctx, mode, snap, e.Filename)
		if err != nil {
			return err
		}
		out, err := os.Create(path.Join(dest, name))
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
		files++
		total += n
	}
	return nil
}

func selectedName(name string, sel connector.Selector) bool {
	if len(sel.Paths) == 0 {
		return true
	}
	for _, p := range sel.Paths {
		if name == p || strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ExportImage — instant export VM-образов, фаза 2 (DRL-3..5).
func (r *Rubrik) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	return "", "", fmt.Errorf("rubrik: ExportImage not implemented (phase 2)")
}

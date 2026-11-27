// Package tivoli — IBM Spectrum Protect / Tivoli (фаза 3). CLI-first:
// read-only запросы `dsmadmc` и restore `dsmc` на executor-хосте с
// установленным BA-клиентом.
package tivoli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/executor"
)

type Config struct {
	Executor executor.Runner
	ExecHost string
	Node     string // ISP node (context для dsmc/dsmadmc)
}

type Tivoli struct {
	cfg Config
}

func New(cfg Config) (*Tivoli, error) {
	if cfg.Executor == nil || strings.TrimSpace(cfg.ExecHost) == "" {
		return nil, fmt.Errorf("tivoli: Executor and ExecHost are required (BA client host)")
	}
	return &Tivoli{cfg: cfg}, nil
}

func (t *Tivoli) Modes() []connector.AccessMode { return []connector.AccessMode{connector.ModeAPI} }

// Test — read-only запрос через dsmadmc: версия сервера.
func (t *Tivoli) Test(ctx context.Context, mode connector.AccessMode) error {
	out, err := t.cfg.Executor.Run(ctx, t.cfg.ExecHost,
		"dsmadmc", "-id="+t.cfg.Node, "-pa=$ISP_PASSWORD", "-comma", "q status")
	if err != nil {
		return fmt.Errorf("tivoli: dsmadmc: %w: %s", err, firstLines(out, 2))
	}
	return nil
}

// Discover — узлы (nodes) как объекты защиты.
func (t *Tivoli) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	out, err := t.cfg.Executor.Run(ctx, t.cfg.ExecHost,
		"dsmadmc", "-id="+t.cfg.Node, "-pa=$ISP_PASSWORD", "-comma", "q node f=d")
	if err != nil {
		return nil, fmt.Errorf("tivoli: q node: %w: %s", err, firstLines(out, 2))
	}
	var objs []connector.Object
	for _, line := range strings.Split(out, "\n") {
		cols := strings.Split(line, ",")
		if len(cols) == 0 || strings.TrimSpace(cols[0]) == "" {
			continue
		}
		objs = append(objs, connector.Object{
			ExternalID: strings.TrimSpace(cols[0]),
			Name:       strings.TrimSpace(cols[0]),
			Kind:       "host",
		})
	}
	return objs, nil
}

func (t *Tivoli) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	out, err := t.cfg.Executor.Run(ctx, t.cfg.ExecHost,
		"dsmadmc", "-id="+t.cfg.Node, "-pa=$ISP_PASSWORD", "-comma",
		fmt.Sprintf("q backup %s f=d", extID))
	if err != nil {
		return nil, fmt.Errorf("tivoli: q backup: %w: %s", err, firstLines(out, 2))
	}
	var snaps []connector.Snapshot
	for _, line := range strings.Split(out, "\n") {
		cols := strings.Split(line, ",")
		if len(cols) < 2 {
			continue
		}
		s := connector.Snapshot{ExternalID: strings.TrimSpace(cols[0])}
		if ts, err := time.Parse("2006-01-02 15:04:05", strings.TrimSpace(cols[1])); err == nil {
			s.CreatedAt = ts
		}
		snaps = append(snaps, s)
	}
	return snaps, nil
}

// Open/Stage — restore через dsmc на executor-хосте.
func (t *Tivoli) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, path string) (io.ReadCloser, int64, error) {
	return nil, 0, fmt.Errorf("tivoli: Open via dsmc restore on executor host (phase 3)")
}

func (t *Tivoli) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	out, err := t.cfg.Executor.Run(ctx, t.cfg.ExecHost,
		"dsmc", "restore", snap.ExternalID, dest, "-subdir=yes")
	if err != nil {
		return fmt.Errorf("tivoli: dsmc restore: %w: %s", err, firstLines(out, 3))
	}
	return nil
}

func (t *Tivoli) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	return "", "", fmt.Errorf("tivoli: ExportImage not applicable (file-level ISP)")
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "; ")
}

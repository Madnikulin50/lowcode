// Package rubackup — RuBackup (РусБИТех). Механизм интеграции требует
// обследования доступной редакции (REST управляющего сервера / CLI /
// форматы хранилища) — открытый вопрос ТЗ §8. Коннектор честно сообщает
// об этом из любой операции.
package rubackup

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
)

// ErrNotSurveyed — обследование механизмов интеграции не проведено.
var ErrNotSurveyed = errors.New("rubackup: integration mechanism requires survey (REST/CLI/storage formats) — see ТЗ §8")

type RuBackup struct{}

func New() *RuBackup { return &RuBackup{} }

func (r *RuBackup) Modes() []connector.AccessMode { return []connector.AccessMode{connector.ModeAPI} }
func (r *RuBackup) Test(ctx context.Context, mode connector.AccessMode) error {
	return ErrNotSurveyed
}
func (r *RuBackup) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	return nil, ErrNotSurveyed
}
func (r *RuBackup) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	return nil, ErrNotSurveyed
}
func (r *RuBackup) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, path string) (io.ReadCloser, int64, error) {
	return nil, 0, ErrNotSurveyed
}
func (r *RuBackup) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	return ErrNotSurveyed
}
func (r *RuBackup) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	return "", "", fmt.Errorf("%w (ExportImage)", ErrNotSurveyed)
}

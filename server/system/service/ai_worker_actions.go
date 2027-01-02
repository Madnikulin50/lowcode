package service

import (
	"context"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// Запись изменений работников в журнал действий (spec ai-worker-access-audit:
// создание, правка, включение/отключение и удаление оставляют записи).
func (svc AiWorker) recordAction(ctx context.Context, w *types.AiWorker, action string, err error) error {
	if svc.actionlog == nil {
		return err
	}
	meta := actionlog.Meta{}
	meta.Set("worker.ID", w.ID, true)
	meta.Set("worker.handle", w.Handle, true)
	meta.Set("worker.name", w.Name, true)
	meta.Set("worker.enabled", w.Enabled, true)
	a := &actionlog.Action{
		Resource:    "system:ai-worker",
		Action:      action,
		Severity:    actionlog.Info,
		Description: "ai-worker " + action + ": " + w.Handle,
		Meta:        meta,
	}
	if err == nil {
		svc.actionlog.Record(ctx, a)
		return nil
	}
	a.Timestamp = time.Now()
	a.Error = err.Error()
	if ce, ok := err.(*errors.Error); ok {
		a.Severity = actionlog.Severity(ce.Meta().AsInt("severity"))
	}
	svc.actionlog.Record(ctx, a)
	return err
}

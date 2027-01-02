package service

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// defaultJournalRetentionDays — срок хранения журнала запусков по умолчанию
// (spec ai-worker-access-audit).
const defaultJournalRetentionDays = 90

// StartAiWorkerJournalMaintenance — фоновая очистка журнала запусков по сроку
// хранения. Записи неизменяемы через API: удаляет их только эта очистка.
// Первый прогон — через минуту после старта, дальше раз в сутки.
func StartAiWorkerJournalMaintenance(ctx context.Context, log *zap.Logger) {
	if DefaultAiWorkerRuns == nil {
		return
	}
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for {
			retention := CurrentSettings.AI.JournalRetentionDays
			if retention <= 0 {
				retention = defaultJournalRetentionDays
			}
			if n, err := DefaultAiWorkerRuns.Cleanup(ctx, retention); err != nil {
				if log != nil {
					log.Warn("ai-worker journal cleanup failed", zap.Error(err))
				}
			} else if n > 0 && log != nil {
				log.Info("ai-worker journal cleanup removed old runs", zap.Int("removed", n))
			}

			timer := time.NewTimer(24 * time.Hour)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

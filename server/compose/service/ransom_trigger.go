package service

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/eventbus"
	"github.com/madnikulin50/lowcode/server/pkg/wfevent"
)

var startRansomRecordTriggersOnce sync.Once

// StartRansomRecordTriggers подписывается на compose:record afterCreate/
// afterUpdate модуля ransom_incidents (specs/009):
//   - afterCreate → публикация wfevent ransom:incident/onCreate;
//   - afterUpdate → wfevent ransom:incident/onEscalated только при росте
//     ранга severity или переходе signal_source в "correlated" (обычные
//     апдейты last_signal_at/evidence workflow не спамят);
//   - терминальный статус (resolved/false_positive) → синхронизация
//     блокировки источника (инвариант держится на любом пути изменения
//     статуса: наш REST, чат/MCP, прямой record/update, crud-узлы цепочек).
//
// Подписка регистрируется в mcp.initBridge (bridge.go) — вызывается при
// каждом старте сервера (api/server).
func StartRansomRecordTriggers() {
	startRansomRecordTriggersOnce.Do(func() {
		eventbus.Service().Register(func(ctx context.Context, ev eventbus.Event) error {
			handleRansomRecordEvent(ctx, ev)
			return nil
		},
			eventbus.For("compose:record"),
			eventbus.On("afterCreate", "afterUpdate"),
			eventbus.Weight(100),
		)
	})
}

func handleRansomRecordEvent(ctx context.Context, ev eventbus.Event) {
	re, ok := ev.(composeRecordEvent)
	if !ok {
		return
	}
	rec := re.Record()
	mod := re.Module()
	if rec == nil || mod == nil || mod.Handle != "ransom_incidents" {
		return
	}

	if ev.EventType() == "afterCreate" {
		wfevent.Emit(ctx, wfevent.New(wfevent.ResourceRansomIncident, wfevent.OnCreate,
			map[string]map[string]interface{}{wfevent.PropIncident: ransomIncidentEventFields(rec)}))
		return
	}

	old := re.OldRecord()
	if old != nil {
		from, to := ransomValue(old, "status"), ransomValue(rec, "status")
		if to == RansomStatusResolved || to == RansomStatusFalsePositive {
			// закрытие инцидента: эскалации нет, но инвариант блокировки
			// источника обязан восстановиться на любом пути закрытия
			syncRansomLockFromRecord(ctx, rec)
			return
		}
		_ = from
	}

	escalated := false
	if old == nil {
		escalated = true
	} else {
		if ransomSeverityRank(ransomValue(rec, "severity")) > ransomSeverityRank(ransomValue(old, "severity")) {
			escalated = true
		}
		if ransomValue(old, "signal_source") != RansomSignalCorrelated &&
			ransomValue(rec, "signal_source") == RansomSignalCorrelated {
			escalated = true
		}
	}
	if escalated {
		wfevent.Emit(ctx, wfevent.New(wfevent.ResourceRansomIncident, wfevent.OnEscalated,
			map[string]map[string]interface{}{wfevent.PropIncident: ransomIncidentEventFields(rec)}))
	}
}

// syncRansomLockFromRecord — best-effort синхронизация блокировки источника
// под сервисной идентичностью (ошибки не роняют поток событий).
func syncRansomLockFromRecord(ctx context.Context, rec *types.Record) {
	src := strings.TrimSpace(ransomValue(rec, "source"))
	if src == "" {
		return
	}
	srcID, err := strconv.ParseUint(src, 10, 64)
	if err != nil || srcID == 0 {
		return
	}
	svcCtx := auth.SetIdentityToContext(ctx, auth.ServiceUser())
	_ = SyncSourceRansomLock(svcCtx, rec.NamespaceID, srcID)
}

// ransomIncidentEventFields — плоские поля инцидента для wfevent
// (ID строками: Match сравнивает через fmt.Sprintf).
func ransomIncidentEventFields(rec *types.Record) map[string]interface{} {
	return map[string]interface{}{
		"incidentID":      strconv.FormatUint(rec.ID, 10),
		"namespaceID":     strconv.FormatUint(rec.NamespaceID, 10),
		"moduleID":        strconv.FormatUint(rec.ModuleID, 10),
		"severity":        ransomValue(rec, "severity"),
		"status":          ransomValue(rec, "status"),
		"signalSource":    ransomValue(rec, "signal_source"),
		"confidence":      ransomValue(rec, "confidence"),
		"sourceID":        ransomValue(rec, "source"),
		"hostname":        ransomValue(rec, "hostname"),
		"cleanSnapshotID": ransomValue(rec, "clean_snapshot"),
		"detectors":       ransomValue(rec, "detectors"),
	}
}

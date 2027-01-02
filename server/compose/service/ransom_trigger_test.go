package service

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/service/event"
	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/eventbus"
	"github.com/madnikulin50/lowcode/server/pkg/wfevent"
	"github.com/stretchr/testify/require"
)

// composeRecordEvent реализуется RecordAfterCreateImmutable/UpdateImmutable
// (compose/service/event). Тест собирает события вручную и проверяет
// эмиссию OnCreate/OnEscalated и её отсутствие на «тихих» апдейтах.

func ransomTestIncidentRec(id uint64, severity, status, signal string) *types.Record {
	return &types.Record{
		ID: id, NamespaceID: 4242, ModuleID: 9101,
		Values: types.RecordValueSet{
			{Name: "severity", Value: severity},
			{Name: "status", Value: status},
			{Name: "signal_source", Value: signal},
			{Name: "last_signal_at", Value: time.Now().UTC().Format(time.RFC3339)},
		},
	}
}

func TestRansomTrigger_EmitsCreateAndEscalated(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	StartRansomRecordTriggers()

	got := make(chan eventbus.Event, 8)
	h := func(_ context.Context, ev eventbus.Event) error { got <- ev; return nil }
	reg := eventbus.Service().Register(h,
		eventbus.For(wfevent.ResourceRansomIncident),
		eventbus.On(wfevent.OnCreate, wfevent.OnEscalated),
	)
	defer eventbus.Service().Unregister(reg)

	mod := &types.Module{ID: 9101, Handle: "ransom_incidents"}

	// afterCreate → OnCreate
	rec := ransomTestIncidentRec(5001, RansomSeverityHigh, RansomStatusNew, RansomSignalCanary)
	eventbus.Service().Dispatch(ctx, event.RecordAfterCreateImmutable(rec, nil, mod, nil, nil, nil))
	select {
	case ev := <-got:
		req.Equal(wfevent.ResourceRansomIncident, ev.ResourceType())
		req.Equal(wfevent.OnCreate, ev.EventType())
	case <-time.After(2 * time.Second):
		t.Fatal("no onCreate event")
	}

	// afterUpdate с ростом severity → OnEscalated
	oldRec := ransomTestIncidentRec(5001, RansomSeverityHigh, RansomStatusNew, RansomSignalCanary)
	newRec := ransomTestIncidentRec(5001, RansomSeverityCritical, RansomStatusNew, RansomSignalCorrelated)
	eventbus.Service().Dispatch(ctx, event.RecordAfterUpdateImmutable(newRec, oldRec, mod, nil, nil, nil))
	select {
	case ev := <-got:
		req.Equal(wfevent.OnEscalated, ev.EventType())
	case <-time.After(2 * time.Second):
		t.Fatal("no onEscalated event")
	}

	// «тихий» апдейт (только last_signal_at) → событий нет
	quietOld := ransomTestIncidentRec(5001, RansomSeverityCritical, RansomStatusNew, RansomSignalCorrelated)
	quietNew := ransomTestIncidentRec(5001, RansomSeverityCritical, RansomStatusAcknowledged, RansomSignalCorrelated)
	eventbus.Service().Dispatch(ctx, event.RecordAfterUpdateImmutable(quietNew, quietOld, mod, nil, nil, nil))
	select {
	case ev := <-got:
		t.Fatalf("unexpected event %s/%s", ev.ResourceType(), ev.EventType())
	case <-time.After(200 * time.Millisecond):
	}

	// запись другого модуля → событий нет
	otherMod := &types.Module{ID: 1, Handle: "sources"}
	eventbus.Service().Dispatch(ctx, event.RecordAfterCreateImmutable(ransomTestIncidentRec(5002, RansomSeverityHigh, RansomStatusNew, RansomSignalCanary), nil, otherMod, nil, nil, nil))
	select {
	case ev := <-got:
		t.Fatalf("unexpected event for other module %s/%s", ev.ResourceType(), ev.EventType())
	case <-time.After(200 * time.Millisecond):
	}
}

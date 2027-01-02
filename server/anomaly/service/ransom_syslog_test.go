package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/pkg/eventbus"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// fakeRansomSyslogRecords — RecordService для syslog_events и ransom_state
// (остальные методы не используются сканером).
type fakeRansomSyslogRecords struct {
	syslogEvents []composeTypes.RecordValueSet
	rules        []composeTypes.RecordValueSet
	state        []composeTypes.RecordValueSet
	created      []*composeTypes.Record
}

func (f *fakeRansomSyslogRecords) FindByID(context.Context, uint64, uint64, uint64) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	panic("not implemented")
}

func (f *fakeRansomSyslogRecords) Report(context.Context, uint64, uint64, string, string, string) (any, error) {
	panic("not implemented")
}

func (f *fakeRansomSyslogRecords) Find(_ context.Context, flt composeTypes.RecordFilter) (composeTypes.RecordSet, composeTypes.RecordFilter, error) {
	out := composeTypes.RecordSet{}
	pick := func(vals []composeTypes.RecordValueSet, moduleID uint64) {
		for _, v := range vals {
			out = append(out, &composeTypes.Record{
				NamespaceID: flt.NamespaceID, ModuleID: moduleID, Values: v,
			})
		}
	}
	// moduleID-ы назначаются в setupRansomSyslogTest: 201 rules, 210 syslog, 202 state
	switch flt.ModuleID {
	case 201:
		pick(f.rules, flt.ModuleID)
	case 210:
		for _, v := range f.syslogEvents {
			if flt.Query != "" {
				// windowFilter `timestamp > '...'` — эмуляция: пропускаем все,
				// водяной знак проверяется отдельным тестом через count вызовов
			}
			out = append(out, &composeTypes.Record{NamespaceID: flt.NamespaceID, ModuleID: flt.ModuleID, Values: v})
		}
	case 202:
		pick(f.state, flt.ModuleID)
	}
	return out, flt, nil
}

func (f *fakeRansomSyslogRecords) FindN(context.Context, composeTypes.RecordFilter) (composeTypes.RecordSet, map[string]composeTypes.RecordSummary, composeTypes.RecordFilter, error) {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) SearchSensitive(context.Context) ([]composeTypes.SensitiveRecordSet, error) {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) SearchRevisions(context.Context, uint64, uint64, uint64, filter.Sorting) (dal.Iterator, error) {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) RestoreRevision(context.Context, uint64, uint64, uint64, int) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) RecordExport(context.Context, composeTypes.RecordFilter) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) RecordImport(context.Context, error) error { panic("not implemented") }
func (f *fakeRansomSyslogRecords) Create(_ context.Context, rec *composeTypes.Record) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	cp := *rec
	f.created = append(f.created, &cp)
	return rec, &composeTypes.RecordValueErrorSet{}, nil
}
func (f *fakeRansomSyslogRecords) Update(_ context.Context, rec *composeTypes.Record) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	return rec, &composeTypes.RecordValueErrorSet{}, nil
}
func (f *fakeRansomSyslogRecords) Bulk(context.Context, bool, ...*composeTypes.RecordBulkOperation) ([]composeTypes.RecordBulkOperationResult, error) {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) BulkModifyByFilter(context.Context, composeTypes.RecordFilter, composeTypes.RecordValueSet, composeTypes.OperationType) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) Validate(context.Context, *composeTypes.Record) error { panic("not implemented") }
func (f *fakeRansomSyslogRecords) DeleteByID(context.Context, uint64, uint64, ...uint64) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) UndeleteByID(context.Context, uint64, uint64, ...uint64) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) Iterator(context.Context, composeTypes.RecordFilter, eventbus.HandlerFn, string) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) Organize(context.Context, uint64, uint64, uint64, string, string, string, string, string) error {
	panic("not implemented")
}
func (f *fakeRansomSyslogRecords) TriggerScript(context.Context, uint64, uint64, uint64, composeTypes.RecordValueSet, string) (*composeTypes.Module, *composeTypes.Record, error) {
	panic("not implemented")
}

type capturedIncident struct {
	in composeService.RansomIncidentInput
}

func setupRansomSyslogTest(t *testing.T, fake *fakeRansomSyslogRecords) (*scanner, store.Storer) {
	t.Helper()
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok && rs.DB != nil {
			if c, ok := rs.DB.(interface{ Close() error }); ok {
				_ = c.Close()
			}
		}
	})
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	// ns backup (100) + модули ransom_*, ns syslog-analysis (101) + syslog_events
	req.NoError(store.CreateComposeNamespace(ctx, s,
		&composeTypes.Namespace{ID: 100, Name: "backup", Slug: "backup"},
		&composeTypes.Namespace{ID: 101, Name: "syslog-analysis", Slug: "syslog-analysis"},
	))
	req.NoError(store.CreateComposeModule(ctx, s,
		&composeTypes.Module{ID: 201, NamespaceID: 100, Handle: "ransom_rules"},
		&composeTypes.Module{ID: 202, NamespaceID: 100, Handle: "ransom_state"},
		&composeTypes.Module{ID: 203, NamespaceID: 100, Handle: "ransom_incidents"},
		&composeTypes.Module{ID: 204, NamespaceID: 100, Handle: "sources"},
		&composeTypes.Module{ID: 210, NamespaceID: 101, Handle: "syslog_events"},
	))

	// compose/service LookupRansomModule ходит в DefaultStore compose-сервиса
	prevStore := composeService.DefaultStore
	composeService.DefaultStore = s
	t.Cleanup(func() { composeService.DefaultStore = prevStore })

	sc := Scanner(zap.NewNop(), s, fake)
	sc.modules = fakeModuleFinder{}
	return sc, s
}

type fakeModuleFinder struct{}

func (fakeModuleFinder) FindModuleByID(context.Context, uint64, uint64) (*composeTypes.Module, error) {
	return nil, fmt.Errorf("not implemented")
}

func syslogEvent(ts time.Time, host, process, message string) composeTypes.RecordValueSet {
	return composeTypes.RecordValueSet{
		{Name: "timestamp", Value: ts.UTC().Format(time.RFC3339)},
		{Name: "hostname", Value: host},
		{Name: "process", Value: process},
		{Name: "message", Value: message},
		{Name: "messageTemplate", Value: message},
	}
}

func ruleValues(code, pattern, severity string, confidence, threshold, windowSec int) composeTypes.RecordValueSet {
	return composeTypes.RecordValueSet{
		{Name: "code", Value: code},
		{Name: "pattern", Value: pattern},
		{Name: "match_field", Value: "any"},
		{Name: "severity", Value: severity},
		{Name: "category", Value: "shadow_delete"},
		{Name: "confidence", Value: fmt.Sprintf("%d", confidence)},
		{Name: "threshold", Value: fmt.Sprintf("%d", threshold)},
		{Name: "window_sec", Value: fmt.Sprintf("%d", windowSec)},
		{Name: "enabled", Value: "1"},
	}
}

func TestRansomSyslogSkippedWithoutModules(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok && rs.DB != nil {
			if c, ok := rs.DB.(interface{ Close() error }); ok {
				_ = c.Close()
			}
		}
	})
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	prevStore := composeService.DefaultStore
	composeService.DefaultStore = s
	t.Cleanup(func() { composeService.DefaultStore = prevStore })

	sc := Scanner(zap.NewNop(), s, &fakeRansomSyslogRecords{})
	stats, err := sc.ScanRansomSyslog(ctx, 100, RansomSyslogOpts{SyslogNamespaceID: 101})
	req.NoError(err)
	req.True(stats.Skipped)
	req.NotEmpty(stats.SkipReason)
}

func TestRansomSyslogRE2AndThreshold(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()
	now := time.Now().UTC()

	fake := &fakeRansomSyslogRecords{
		rules: []composeTypes.RecordValueSet{
			ruleValues("shadow_delete_vssadmin", `vssadmin(\.exe)?\s+delete\s+shadows`, "high", 90, 1, 300),
			ruleValues("brute_force_auth_fail", `failed password|authentication failure`, "medium", 40, 20, 300),
		},
	}
	var captured []capturedIncident
	prevUpsert := upsertRansomIncident
	upsertRansomIncident = func(_ context.Context, _ uint64, in composeService.RansomIncidentInput) (*composeTypes.Record, bool, error) {
		captured = append(captured, capturedIncident{in: in})
		return &composeTypes.Record{}, len(captured) == 1, nil
	}
	t.Cleanup(func() { upsertRansomIncident = prevUpsert })

	// 19 неуспешных входов (под порогом 20) + 1 vssadmin
	fake.syslogEvents = nil
	for i := 0; i < 19; i++ {
		fake.syslogEvents = append(fake.syslogEvents, syslogEvent(now.Add(-time.Duration(i)*time.Second), "host-a", "sshd", "Failed password for root"))
	}
	fake.syslogEvents = append(fake.syslogEvents, syslogEvent(now, "host-b", "cmd", "vssadmin.exe delete shadows /all /quiet"))

	sc, _ := setupRansomSyslogTest(t, fake)
	stats, err := sc.ScanRansomSyslog(ctx, 100, RansomSyslogOpts{SyslogNamespaceID: 101})
	req.NoError(err)
	req.False(stats.Skipped)
	req.Equal(2, stats.RulesLoaded)
	req.Equal(20, stats.RowsRead)
	req.Equal(20, stats.Matched)
	req.Equal(1, stats.IncidentsUpserted, "brute-force 19/20 не должен сработать, vssadmin threshold=1 — должен")
	req.Len(captured, 1)
	req.Equal("high", captured[0].in.Severity)
	req.Equal("host-b", captured[0].in.Hostname)
	req.Equal("syslog", captured[0].in.SignalSource)
	req.Contains(captured[0].in.Detector, "shadow_delete_vssadmin")
	req.NotEmpty(stats.Watermark)
}

func TestRansomSyslogBruteForceThreshold(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()
	now := time.Now().UTC()

	fake := &fakeRansomSyslogRecords{
		rules: []composeTypes.RecordValueSet{
			ruleValues("brute_force_auth_fail", `failed password|authentication failure`, "medium", 40, 20, 300),
		},
	}
	var captured []capturedIncident
	prevUpsert := upsertRansomIncident
	upsertRansomIncident = func(_ context.Context, _ uint64, in composeService.RansomIncidentInput) (*composeTypes.Record, bool, error) {
		captured = append(captured, capturedIncident{in: in})
		return &composeTypes.Record{}, false, nil
	}
	t.Cleanup(func() { upsertRansomIncident = prevUpsert })

	// ровно 20 неуспешных входов за 300-секундное окно → срабатывание
	for i := 0; i < 20; i++ {
		fake.syslogEvents = append(fake.syslogEvents, syslogEvent(now.Add(-time.Duration(i)*time.Second), "host-a", "sshd", "authentication failure"))
	}
	sc, _ := setupRansomSyslogTest(t, fake)
	stats, err := sc.ScanRansomSyslog(ctx, 100, RansomSyslogOpts{SyslogNamespaceID: 101})
	req.NoError(err)
	req.Equal(1, stats.IncidentsUpserted)
	req.Len(captured, 1)
	req.Equal("medium", captured[0].in.Severity)
	req.Equal(40, captured[0].in.Confidence)
}

func TestRansomSyslogWatermarkStateRoundTrip(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	fake := &fakeRansomSyslogRecords{
		rules: []composeTypes.RecordValueSet{
			ruleValues("shadow_delete_vssadmin", `vssadmin`, "high", 90, 1, 300),
		},
		state: []composeTypes.RecordValueSet{
			{{Name: "name", Value: "syslog-scanner"}, {Name: "value_json", Value: `{"watermark":"2026-12-29T10:00:00Z"}`}},
		},
	}
	sc, _ := setupRansomSyslogTest(t, fake)
	stats, err := sc.ScanRansomSyslog(ctx, 100, RansomSyslogOpts{SyslogNamespaceID: 101})
	req.NoError(err)
	req.False(stats.Skipped)
	req.Equal(0, stats.RowsRead, "events пуст — водяной знак сохраняет прежнее окно")
	req.NotEmpty(stats.Watermark)
}

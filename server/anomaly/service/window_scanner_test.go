package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/anomaly/types"
	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/ql"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type fakeWindowEvent struct {
	ts       time.Time
	severity int
	process  string
	template string
}

type fakeWindowRecords struct {
	composeService.RecordService
	mod    *composeTypes.Module
	events []fakeWindowEvent
}

func (f *fakeWindowRecords) FindModuleByID(_ context.Context, _, _ uint64) (*composeTypes.Module, error) {
	return f.mod, nil
}

func (f *fakeWindowRecords) match(cond string) []fakeWindowEvent {
	var out []fakeWindowEvent
	for _, ev := range f.events {
		if cond == "" {
			out = append(out, ev)
			continue
		}
		// Поддерживаем шаблоны фильтров window_scanner.go
		parts := strings.Split(cond, " AND ")
		ok := true
		for _, p := range parts {
			p = strings.TrimSpace(p)
			switch {
			case strings.HasPrefix(p, "timestamp >= "):
				t, _ := time.Parse(`2006-01-02 15:04:05`, strings.Trim(strings.TrimPrefix(p, "timestamp >= "), "'"))
				if ev.ts.Before(t) {
					ok = false
				}
			case strings.HasPrefix(p, "timestamp < "):
				t, _ := time.Parse(`2006-01-02 15:04:05`, strings.Trim(strings.TrimPrefix(p, "timestamp < "), "'"))
				if !ev.ts.Before(t) {
					ok = false
				}
			case p == "severity <= 3":
				if ev.severity > 3 {
					ok = false
				}
			case strings.HasPrefix(p, "process = "):
				want := strings.Trim(strings.TrimPrefix(p, "process = "), "'")
				if ev.process != want {
					ok = false
				}
			case strings.HasPrefix(p, "messageTemplate = "):
				want := strings.Trim(strings.TrimPrefix(p, "messageTemplate = "), "'")
				if ev.template != want {
					ok = false
				}
			}
		}
		if ok {
			out = append(out, ev)
		}
	}
	return out
}

func (f *fakeWindowRecords) Report(_ context.Context, _, _ uint64, _, dims, cond string) (any, error) {
	return f.ReportWithOptions(context.Background(), 0, 0, "", dims, cond, 0, "")
}

func (f *fakeWindowRecords) ReportWithOptions(_ context.Context, _, _ uint64, _, dims, cond string, limit uint, sortBy string) (any, error) {
	evs := f.match(cond)
	if dims == "" {
		return []map[string]any{{"count": float64(len(evs))}}, nil
	}
	groups := map[string]int{}
	for _, ev := range evs {
		key := ev.process
		if dims == "messageTemplate" {
			key = ev.template
		}
		groups[key]++
	}
	type kv struct {
		k string
		n int
	}
	var list []kv
	for k, n := range groups {
		list = append(list, kv{k, n})
	}
	if strings.HasPrefix(sortBy, "count DESC") {
		sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
	} else {
		sort.Slice(list, func(i, j int) bool { return list[i].k < list[j].k })
	}
	if limit > 0 && len(list) > int(limit) {
		list = list[:limit]
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		out = append(out, map[string]any{"dimension_0": item.k, "count": float64(item.n)})
	}
	return out, nil
}

func (f *fakeWindowRecords) Find(_ context.Context, rf composeTypes.RecordFilter) (composeTypes.RecordSet, composeTypes.RecordFilter, error) {
	evs := f.match(rf.Query)
	var set composeTypes.RecordSet
	for i, ev := range evs {
		if rf.Limit > 0 && i >= int(rf.Limit) {
			break
		}
		set = append(set, &composeTypes.Record{
			ID: uint64(1000 + i),
			Values: composeTypes.RecordValueSet{
				{Name: "timestamp", Value: ev.ts.Format(time.RFC3339)},
			},
		})
	}
	return set, rf, nil
}

var _ = filter.SortExprSet{}
var _ = errors.IsNotFound
var _ = strings.TrimSpace

func setupWindowScannerTest(t *testing.T) (*scanner, *fakeWindowRecords, *types.Rule) {
	t.Helper()
	ctx := context.Background()
	req := require.New(t)

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok {
			if c, ok := rs.DB.(interface{ Close() error }); ok {
				_ = c.Close()
			}
		}
	})
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	mod := &composeTypes.Module{
		ID: 200, NamespaceID: 100, Handle: "syslog_events",
		Fields: composeTypes.ModuleFieldSet{
			{Name: "timestamp", Kind: "DateTime"},
			{Name: "severity", Kind: "Number"},
			{Name: "process", Kind: "String"},
			{Name: "messageTemplate", Kind: "Text"},
		},
	}
	fake := &fakeWindowRecords{mod: mod}
	rule := &types.Rule{
		ID: 1, NamespaceID: 100, ModuleID: 200,
		Field: "count", Detector: DetectorErrorSpike, Threshold: 3, Enabled: true,
		Params: types.FindingExplanation{"windowSec": float64(60), "minSamples": float64(2), "minCount": float64(5), "minAbsDelta": float64(5)},
		CreatedAt: time.Now(),
	}
	req.NoError(store.CreateAnomalyRule(ctx, s, rule))

	sc := Scanner(zap.NewNop(), s, fake)
	sc.modules = fake
	return sc, fake, rule
}

func TestQLQuoteEscaping(t *testing.T) {
	req := require.New(t)
	p := ql.NewParser()
	for _, raw := range []string{
		"plain",
		"user 'root' login",
		`path C:\Windows\System32`,
		`mix 'a' and \ and ''`,
	} {
		expr := fmt.Sprintf("messageTemplate = %s AND timestamp < '2026-12-16 16:00:00'", qlQuote(raw))
		ast, err := p.Parse(expr)
		req.NoError(err, expr)
		req.NotNil(ast)
	}
}

func TestWindowScannerWatermarkAndUpsert(t *testing.T) {
	req := require.New(t)
	sc, fake, rule := setupWindowScannerTest(t)
	ctx := context.Background()

	to := time.Now().UTC().Truncate(time.Minute)
	wm := to.Add(-time.Minute)
	_, err := sc.loadBaseline(ctx, rule)
	req.NoError(err)
	req.NoError(sc.saveBaseline(ctx, &types.Baseline{
		NamespaceID: 100, ModuleID: 200, RuleID: rule.ID, Field: "count",
		State: types.BaselineState{
			"watermark": wm.Format(time.RFC3339),
			"count":     float64(5),
			"mean":      float64(1),
			"m2":        float64(0),
		},
	}))

	for i := 0; i < 20; i++ {
		fake.events = append(fake.events, fakeWindowEvent{
			ts: to.Add(-30 * time.Second), severity: 3, process: "sshd", template: "burst test <NUM>",
		})
	}

	stats, err := sc.ScanWindows(ctx, 200)
	req.NoError(err)
	req.Equal(1, stats.WindowsProcessed)
	req.Equal(1, stats.FindingsUpserted)

	findings, _, err := store.SearchAnomalyFindings(ctx, sc.store, types.FindingFilter{ModuleID: 200})
	req.NoError(err)
	req.Len(findings, 1)
	req.Equal("severity:error", findings[0].SubjectKey)
	req.Equal(types.StatusNew, findings[0].Status)
	req.Equal(20.0, findings[0].Explanation["currentValue"])
	req.NotEmpty(findings[0].Explanation["sourceFilter"])
	req.NotEmpty(findings[0].Explanation["sampleRecordIDs"])

	b, err := store.LookupAnomalyBaselineByRuleID(ctx, sc.store, rule.ID)
	req.NoError(err)
	req.Equal(float64(5), b.State["count"], "anomalous burst must not shift baseline")

	// Повторный прогон того же окна — watermark не даёт пересканировать
	stats2, err := sc.ScanWindows(ctx, 200)
	req.NoError(err)
	req.Equal(0, stats2.WindowsProcessed)
	findings2, _, err := store.SearchAnomalyFindings(ctx, sc.store, types.FindingFilter{ModuleID: 200})
	req.NoError(err)
	req.Len(findings2, 1)

	// Следующее окно с новым всплеском обновляет/переоткрывает ту же находку
	for i := 0; i < 30; i++ {
		fake.events = append(fake.events, fakeWindowEvent{
			ts: to.Add(30 * time.Second), severity: 3, process: "sshd", template: "burst test <NUM>",
		})
	}
	_, err = sc.scanWindowRule(ctx, rule, to.Add(90*time.Second))
	req.NoError(err)
	findings3, _, err := store.SearchAnomalyFindings(ctx, sc.store, types.FindingFilter{ModuleID: 200})
	req.NoError(err)
	req.Len(findings3, 1)
	req.Equal(findings[0].ID, findings3[0].ID)
	req.Equal(30.0, findings3[0].Explanation["currentValue"])
}

func TestWindowScannerNewPatternAndNoisyProcess(t *testing.T) {
	req := require.New(t)
	sc, fake, rule := setupWindowScannerTest(t)
	ctx := context.Background()

	to := time.Now().UTC().Truncate(time.Minute)
	wm := to.Add(-time.Minute)
	req.NoError(sc.saveBaseline(ctx, &types.Baseline{
		NamespaceID: 100, ModuleID: 200, RuleID: rule.ID, Field: "messageTemplate",
		State: types.BaselineState{"watermark": wm.Format(time.RFC3339)},
	}))
	npRule := &types.Rule{
		ID: 2, NamespaceID: 100, ModuleID: 200,
		Field: "messageTemplate", Detector: DetectorNewPattern, Threshold: 3, Enabled: true,
		Params: types.FindingExplanation{"windowSec": float64(60)},
		CreatedAt: time.Now(),
	}
	req.NoError(store.CreateAnomalyRule(ctx, sc.store, npRule))

	fake.events = append(fake.events,
		fakeWindowEvent{ts: to.Add(-30 * time.Second), severity: 6, process: "sshd", template: "burst test <NUM>"},
		fakeWindowEvent{ts: to.Add(-30 * time.Second), severity: 6, process: "sshd", template: "burst test <NUM>"},
	)
	_, err := sc.ScanWindows(ctx, 200)
	req.NoError(err)
	findings, _, err := store.SearchAnomalyFindings(ctx, sc.store, types.FindingFilter{ModuleID: 200})
	req.NoError(err)
	req.Len(findings, 1)
	req.True(strings.HasPrefix(findings[0].SubjectKey, "template:"))
}

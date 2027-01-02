package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// Уникальные ID namespace на прогон теста: sqlite in-memory собран с
// cache=shared, при живом чужом коннекте БД общая — фиксированный 4242
// давал "not unique" между тестами пакета.
var ransomTestNsSeq uint64 = 424200

func nextRansomTestNsID() uint64 {
	return atomic.AddUint64(&ransomTestNsSeq, 1)
}

// fakeRansomRecords — in-memory RecordService для unit-тестов логики
// инцидентов (без compose-стека: RBAC покрывает REST-слой отдельно).
type fakeRansomRecords struct {
	byID   map[uint64]*types.Record
	nextID uint64
}

func newFakeRansomRecords() *fakeRansomRecords {
	return &fakeRansomRecords{byID: map[uint64]*types.Record{}, nextID: 1000}
}

func (f *fakeRansomRecords) FindByID(_ context.Context, nsID, moduleID, id uint64) (*types.Record, *types.RecordValueErrorSet, error) {
	r, ok := f.byID[id]
	if !ok || r.NamespaceID != nsID || r.ModuleID != moduleID {
		return nil, nil, fmt.Errorf("not found")
	}
	return cloneRansomRecord(r), &types.RecordValueErrorSet{}, nil
}

func (f *fakeRansomRecords) Find(_ context.Context, flt types.RecordFilter) (types.RecordSet, types.RecordFilter, error) {
	out := types.RecordSet{}
	for _, r := range f.byID {
		if r.NamespaceID != flt.NamespaceID || r.ModuleID != flt.ModuleID {
			continue
		}
		if flt.Query != "" && !ransomQueryMatches(r, flt.Query) {
			continue
		}
		out = append(out, cloneRansomRecord(r))
	}
	// сортировка по первому SortExpr (last_signal_at/resolved_at/createdAt)
	if len(flt.Sort) > 0 {
		col := flt.Sort[0].Column
		desc := flt.Sort[0].Descending
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				a, b := ransomValue(out[i], col), ransomValue(out[j], col)
				if (!desc && a > b) || (desc && a < b) {
					out[i], out[j] = out[j], out[i]
				}
			}
		}
	}
	if flt.Limit > 0 && len(out) > int(flt.Limit) {
		out = out[:flt.Limit]
	}
	return out, flt, nil
}

func (f *fakeRansomRecords) Create(_ context.Context, rec *types.Record) (*types.Record, *types.RecordValueErrorSet, error) {
	f.nextID++
	rec.ID = f.nextID
	f.byID[rec.ID] = cloneRansomRecord(rec)
	return cloneRansomRecord(rec), &types.RecordValueErrorSet{}, nil
}

func (f *fakeRansomRecords) Update(_ context.Context, rec *types.Record) (*types.Record, *types.RecordValueErrorSet, error) {
	if _, ok := f.byID[rec.ID]; !ok {
		return nil, nil, fmt.Errorf("not found")
	}
	f.byID[rec.ID] = cloneRansomRecord(rec)
	return cloneRansomRecord(rec), &types.RecordValueErrorSet{}, nil
}

func cloneRansomRecord(r *types.Record) *types.Record {
	out := *r
	out.Values = types.RecordValueSet{}
	for _, v := range r.Values {
		cp := *v
		out.Values = append(out.Values, &cp)
	}
	return &out
}

// ransomQueryMatches — достаточный парсер DAL-подобных фильтров тестов:
// `a = 'x'`, `!=`, AND на верхнем уровне, OR (в том числе в одной паре
// внешних скобок после AND).
func ransomQueryMatches(r *types.Record, q string) bool {
	q = strings.TrimSpace(q)
	if q == "" {
		return true
	}
	for _, andPart := range splitRansomTop(q, "AND") {
		cond := strings.TrimSpace(andPart)
		inner := strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(cond, ")"), "("))
		if strings.Contains(inner, " OR ") {
			ok := false
			for _, orPart := range strings.Split(inner, " OR ") {
				if ransomCondMatches(r, strings.TrimSpace(orPart)) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
			continue
		}
		if !ransomCondMatches(r, cond) {
			return false
		}
	}
	return true
}

func splitRansomTop(q, kw string) []string {
	depth := 0
	var parts []string
	start := 0
	needle := " " + kw + " "
	for i := 0; i+len(needle) <= len(q); i++ {
		switch q[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ' ':
			if depth == 0 && strings.EqualFold(q[i:i+len(needle)], needle) {
				parts = append(parts, q[start:i])
				start = i + len(needle)
			}
		}
	}
	return append(parts, q[start:])
}

func ransomCondMatches(r *types.Record, cond string) bool {
	cond = strings.TrimSpace(cond)
	neg := false
	if strings.HasPrefix(cond, "hostname != ''") {
		return ransomValue(r, "hostname") != ""
	}
	if strings.Contains(cond, " != ") {
		neg = true
	}
	field := strings.TrimSpace(cond)
	val := ""
	if i := strings.Index(cond, " != "); i >= 0 {
		field = strings.TrimSpace(cond[:i])
		val = strings.Trim(strings.TrimSpace(cond[i+4:]), "'")
	} else if i := strings.Index(cond, " = "); i >= 0 {
		field = strings.TrimSpace(cond[:i])
		val = strings.Trim(strings.TrimSpace(cond[i+3:]), "'")
	}
	got := ransomValue(r, field)
	if neg {
		return got != val
	}
	return got == val
}

// newRansomTestStore — sqlite in-memory со схемой compose + namespace backup
// и модулями ransom_incidents/sources/snapshots.
func newRansomTestStore(t *testing.T) (store.Storer, uint64) {
	req := require.New(t)
	ctx := context.Background()
	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok && rs.DB != nil {
			if closer, ok := rs.DB.(interface{ Close() error }); ok {
				_ = closer.Close()
			}
		}
	})
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	nsID := nextRansomTestNsID()
	ns := &types.Namespace{ID: nsID, Name: "Backup", Slug: fmt.Sprintf("backup-%d", nsID), Enabled: true}
	req.NoError(store.CreateComposeNamespace(ctx, s, ns))

	mkModule := func(id uint64, handle string, fields ...string) {
		m := &types.Module{ID: id, NamespaceID: ns.ID, Handle: handle, Name: handle}
		req.NoError(store.CreateComposeModule(ctx, s, m))
		place := 0
		for _, fn := range fields {
			place++
			req.NoError(store.CreateComposeModuleField(ctx, s, &types.ModuleField{
				ID:          id*100 + uint64(place),
				NamespaceID: ns.ID,
				ModuleID:    id,
				Name:        fn,
				Kind:        "String",
				Place:       place,
			}))
		}
	}
	mkModule(nsID*10+1, "ransom_incidents",
		"name", "severity", "status", "confidence", "signal_source", "source", "hostname",
		"host_key", "first_signal_at", "last_signal_at", "detectors", "evidence",
		"clean_snapshot", "dirty_snapshot_ids", "protection", "protection_warnings",
		"cooldown_until", "resolved_at", "resolved_by", "history")
	mkModule(nsID*10+2, "sources", "name", "ransom_status", "ransom_incident", "ransom_lock_at")
	mkModule(nsID*10+3, "snapshots", "source", "restorable", "ransom_status", "scan_status", "createdAt")
	return s, nsID
}

func seedRansomSource(t *testing.T, f *fakeRansomRecords, nsID, id uint64, status string) *types.Record {
	rec := &types.Record{ID: id, NamespaceID: nsID, ModuleID: nsID*10 + 2, Values: types.RecordValueSet{
		{Name: "name", Value: "demo-fs"},
		{Name: "ransom_status", Value: status},
	}}
	f.byID[id] = rec
	return rec
}

func TestUpsertRansomIncident_DedupAndEscalate(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	prevStore := DefaultStore
	prevGateway := []interface{}{ransomFindByID, ransomFind, ransomCreate, ransomUpdate}
	t.Cleanup(func() {
		DefaultStore = prevStore
		ransomFindByID = prevGateway[0].(func(context.Context, uint64, uint64, uint64) (*types.Record, *types.RecordValueErrorSet, error))
		ransomFind = prevGateway[1].(func(context.Context, types.RecordFilter) (types.RecordSet, types.RecordFilter, error))
		ransomCreate = prevGateway[2].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
		ransomUpdate = prevGateway[3].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
	})

	var nsID uint64
	DefaultStore, nsID = newRansomTestStore(t)
	fake := newFakeRansomRecords()
	ransomFindByID = fake.FindByID
	ransomFind = fake.Find
	ransomCreate = fake.Create
	ransomUpdate = fake.Update
	seedRansomSource(t, fake, nsID, 7001, RansomSourceProtected)

	in := RansomIncidentInput{
		Severity: RansomSeverityHigh, Confidence: 80, SignalSource: RansomSignalSyslog,
		SourceID: 7001, Hostname: "host-a", Detector: "shadow_delete_vssadmin",
		Evidence: map[string]interface{}{"syslog": []interface{}{
			map[string]interface{}{"ruleCode": "shadow_delete_vssadmin"},
		}},
	}
	rec, created, err := UpsertRansomIncident(ctx, nsID, in)
	req.NoError(err)
	req.True(created)
	req.Equal(RansomSeverityHigh, ransomValue(rec, "severity"))
	req.Equal(RansomStatusNew, ransomValue(rec, "status"))

	// повторный сигнал — дубль не создаётся, severity растёт
	in2 := in
	in2.Severity = RansomSeverityCritical
	in2.Confidence = 95
	in2.SignalSource = RansomSignalCanary
	in2.Detector = "canary"
	rec2, created2, err := UpsertRansomIncident(ctx, nsID, in2)
	req.NoError(err)
	req.False(created2)
	req.Equal(rec.ID, rec2.ID)
	req.Equal(RansomSeverityCritical, ransomValue(rec2, "severity"))
	req.Equal("95", ransomValue(rec2, "confidence"))
	req.Equal(RansomSignalCorrelated, ransomValue(rec2, "signal_source"))
	req.Contains(ransomValue(rec2, "detectors"), "shadow_delete_vssadmin")
	req.Contains(ransomValue(rec2, "detectors"), "canary")

	// источник заблокирован
	src, _, err := fake.FindByID(ctx, nsID, nsID*10+2, 7001)
	req.NoError(err)
	req.Equal(RansomSourceBlocked, ransomValue(src, "ransom_status"))
	req.Equal(strconv.FormatUint(rec.ID, 10), ransomValue(src, "ransom_incident"))
}

func TestUpsertRansomIncident_CooldownSuppressesWeakSignal(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	prevStore := DefaultStore
	prevGateway := []interface{}{ransomFindByID, ransomFind, ransomCreate, ransomUpdate}
	t.Cleanup(func() {
		DefaultStore = prevStore
		ransomFindByID = prevGateway[0].(func(context.Context, uint64, uint64, uint64) (*types.Record, *types.RecordValueErrorSet, error))
		ransomFind = prevGateway[1].(func(context.Context, types.RecordFilter) (types.RecordSet, types.RecordFilter, error))
		ransomCreate = prevGateway[2].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
		ransomUpdate = prevGateway[3].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
	})

	var nsID uint64
	DefaultStore, nsID = newRansomTestStore(t)
	fake := newFakeRansomRecords()
	ransomFindByID = fake.FindByID
	ransomFind = fake.Find
	ransomCreate = fake.Create
	ransomUpdate = fake.Update
	seedRansomSource(t, fake, nsID, 7002, RansomSourceProtected)

	strong := RansomIncidentInput{
		Severity: RansomSeverityHigh, Confidence: 88, SignalSource: RansomSignalCanary,
		SourceID: 7002, Detector: "canary",
	}
	rec, created, err := UpsertRansomIncident(ctx, nsID, strong)
	req.NoError(err)
	req.True(created)

	// закрываем как ложную тревогу → cooldown 10 минут
	_, err = SetRansomIncidentStatus(ctx, nsID, rec.ID, RansomStatusFalsePositive, "test", "tester")
	req.NoError(err)
	src, _, _ := fake.FindByID(ctx, nsID, nsID*10+2, 7002)
	req.Equal(RansomSourceProtected, ransomValue(src, "ransom_status"))

	weak := RansomIncidentInput{
		Severity: RansomSeverityMedium, Confidence: 55, SignalSource: RansomSignalDelta,
		SourceID: 7002, Detector: "delta",
	}
	_, created, err = UpsertRansomIncident(ctx, nsID, weak)
	req.NoError(err)
	req.False(created, "weak signal within cooldown must be suppressed")

	// канарейка пробивает cooldown
	_, created, err = UpsertRansomIncident(ctx, nsID, strong)
	req.NoError(err)
	req.True(created, "canary must bypass cooldown")
}

func TestSetRansomIncidentStatus_Transitions(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	prevStore := DefaultStore
	prevGateway := []interface{}{ransomFindByID, ransomFind, ransomCreate, ransomUpdate}
	t.Cleanup(func() {
		DefaultStore = prevStore
		ransomFindByID = prevGateway[0].(func(context.Context, uint64, uint64, uint64) (*types.Record, *types.RecordValueErrorSet, error))
		ransomFind = prevGateway[1].(func(context.Context, types.RecordFilter) (types.RecordSet, types.RecordFilter, error))
		ransomCreate = prevGateway[2].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
		ransomUpdate = prevGateway[3].(func(context.Context, *types.Record) (*types.Record, *types.RecordValueErrorSet, error))
	})

	var nsID uint64
	DefaultStore, nsID = newRansomTestStore(t)
	fake := newFakeRansomRecords()
	ransomFindByID = fake.FindByID
	ransomFind = fake.Find
	ransomCreate = fake.Create
	ransomUpdate = fake.Update
	seedRansomSource(t, fake, nsID, 7003, RansomSourceProtected)

	rec, _, err := UpsertRansomIncident(ctx, nsID, RansomIncidentInput{
		Severity: RansomSeverityHigh, Confidence: 90, SignalSource: RansomSignalCanary,
		SourceID: 7003, Detector: "canary",
	})
	req.NoError(err)

	// недопустимый переход new -> new
	_, err = SetRansomIncidentStatus(ctx, nsID, rec.ID, RansomStatusNew, "", "x")
	req.Error(err)

	_, err = SetRansomIncidentStatus(ctx, nsID, rec.ID, RansomStatusAcknowledged, "принял", "operator")
	req.NoError(err)
	cur, _, _ := fake.FindByID(ctx, nsID, nsID*10+1, rec.ID)
	req.Equal(RansomStatusAcknowledged, ransomValue(cur, "status"))
	req.Contains(ransomValue(cur, "history"), "operator")

	_, err = SetRansomIncidentStatus(ctx, nsID, rec.ID, RansomStatusResolved, "done", "operator")
	req.NoError(err)
	cur, _, _ = fake.FindByID(ctx, nsID, nsID*10+1, rec.ID)
	req.NotEmpty(ransomValue(cur, "resolved_at"))
	req.Equal("operator", ransomValue(cur, "resolved_by"))
	cool, _ := time.Parse(time.RFC3339, ransomValue(cur, "cooldown_until"))
	req.True(cool.After(time.Now()))

	// терминальный статус финален
	_, err = SetRansomIncidentStatus(ctx, nsID, rec.ID, RansomStatusAcknowledged, "", "x")
	req.Error(err)

	// источник разблокирован
	src, _, _ := fake.FindByID(ctx, nsID, nsID*10+2, 7003)
	req.Equal(RansomSourceProtected, ransomValue(src, "ransom_status"))
}

func TestSanitizeRansomEvidence(t *testing.T) {
	req := require.New(t)
	out := SanitizeRansomEvidence(map[string]interface{}{
		"msg": "dsn clickhouse://default:enc1.ABCdef1234567890XYZ@clickhouse:9000/syslog",
		"auth": []interface{}{
			map[string]interface{}{"h": "Authorization: Bearer abcdefghijklmnop"},
		},
		"plain": "no secrets here",
	})
	s := out["msg"].(string)
	req.Contains(s, "enc1.ABCdef12")
	req.NotContains(s, "ABCdef1234567890XYZ")
	h := out["auth"].([]interface{})[0].(map[string]interface{})["h"].(string)
	req.Contains(h, "Bearer abcd…")
	req.Equal("no secrets here", out["plain"])
}

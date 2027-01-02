package license

// Тесты Runtime/Snapshot (data-model.md §6–7): состояния, режимы,
// глубокая копия Replace, горячие проверки без БД/HTTP/ФС (SC-009).

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestParseLicenseMode(t *testing.T) {
	cases := []struct {
		raw        string
		mode       string
		configured string
		invalid    bool
	}{
		{"", "off", "off", false},
		{" off ", "off", "off", false},
		{"WARN", "warn", "warn", false},
		{"enforce", "enforce", "enforce", false},
		{"bogus", "enforce", "bogus", true},
	}
	for _, tc := range cases {
		m, c, i := ParseLicenseMode(tc.raw)
		if m != tc.mode || c != tc.configured || i != tc.invalid {
			t.Fatalf("%q: got %q/%q/%v want %q/%q/%v", tc.raw, m, c, i, tc.mode, tc.configured, tc.invalid)
		}
	}
}

func TestRuntimeInitialSnapshotNonNil(t *testing.T) {
	rt := NewRuntime("off", nil)
	if rt.Snapshot() == nil {
		t.Fatal("initial snapshot nil")
	}
	if rt.Snapshot().Mode != "off" || rt.Snapshot().HasToken {
		t.Fatalf("initial snapshot: %+v", *rt.Snapshot())
	}
	if rt.Snapshot().Slots == nil || rt.Snapshot().Agents == nil {
		t.Fatal("initial maps must be non-nil")
	}
	if rt.Clock() == nil {
		t.Fatal("clock nil")
	}
}

func TestDefaultNeverNil(t *testing.T) {
	orig := Default()
	t.Cleanup(func() { SetDefault(orig) })

	if Default() == nil {
		t.Fatal("Default nil")
	}
	// Дефолт — off: любое пространство разрешено.
	if err := Default().CheckNamespaceBusiness(context.Background(), 12345); err != nil {
		t.Fatalf("default off must allow: %v", err)
	}
	SetDefault(NewRuntime("enforce", nil))
	if Default().Mode() != "enforce" {
		t.Fatal("SetDefault did not replace")
	}
}

func TestReplaceDeepCopy(t *testing.T) {
	rt := NewRuntime("enforce", nil)
	s := &Snapshot{
		Mode:              "enforce",
		HasToken:          true,
		Slots:             map[uint64]SlotInfo{1: {NamespaceID: 1, Slug: "a", SlotKey: "s:0"}},
		Agents:            map[string][]string{"backup": {"*"}},
		NamespaceSlugList: []string{"a"},
		Claims: &Claims{
			GraceHours: 1, NamespaceSlugs: []string{"x"}, Agents: map[string][]string{"b": {"c"}},
		},
		ExpiresAt: &time.Time{},
	}
	rt.Replace(s)

	// Мутация исходника не влияет на опубликованный снимок.
	s.Slots[2] = SlotInfo{NamespaceID: 2}
	s.Agents["backup"] = []string{"changed"}
	s.Agents["new"] = []string{"x"}
	s.NamespaceSlugList[0] = "changed"
	s.Claims.NamespaceSlugs[0] = "changed"
	s.Claims.Agents["b"] = []string{"changed"}
	s.ExpiresAt = nil

	pub := rt.Snapshot()
	if len(pub.Slots) != 1 {
		t.Fatal("Slots not deep-copied")
	}
	if pub.Agents["backup"][0] != "*" || len(pub.Agents) != 1 {
		t.Fatal("Agents not deep-copied")
	}
	if pub.NamespaceSlugList[0] != "a" {
		t.Fatal("NamespaceSlugList not deep-copied")
	}
	if pub.Claims.NamespaceSlugs[0] != "x" || pub.Claims.Agents["b"][0] != "c" {
		t.Fatal("Claims not deep-copied")
	}
	if pub.ExpiresAt == nil {
		t.Fatal("ExpiresAt not deep-copied")
	}

	// Replace(nil) игнорируется.
	before := rt.Snapshot()
	rt.Replace(nil)
	if rt.Snapshot() != before {
		t.Fatal("Replace(nil) must be ignored")
	}
}

func runtimeWithToken(mode string, slots map[uint64]SlotInfo, staticDeny string, expiresAt *time.Time) *Runtime {
	rt := NewRuntime(mode, nil)
	s := &Snapshot{
		Mode:     mode,
		HasToken: true,
		Slots:    slots,
		Agents:   map[string][]string{},
	}
	for id := range slots {
		si := s.Slots[id]
		si.NamespaceID = id
		s.Slots[id] = si
	}
	if staticDeny != "" {
		s.StaticDenyCode = staticDeny
	}
	s.ExpiresAt = expiresAt
	if expiresAt != nil {
		s.NotBefore = expiresAt.Add(-365 * 24 * time.Hour)
		s.IssuedAt = s.NotBefore
	}
	rt.Replace(s)
	return rt
}

func TestEvaluateStatesTable(t *testing.T) {
	now := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	exp := now.Add(-time.Hour)
	graceEnd := exp.Add(72 * time.Hour)

	states := []struct {
		name         string
		snap         *Snapshot
		wantState    string
		wantDeny     string
		wantObserved string
	}{
		{"disabled", &Snapshot{Mode: "off"}, StateDisabled, "", ""},
		{"unlicensed", &Snapshot{Mode: "enforce"}, StateUnlicensed, CodeMissing, CodeMissing},
		{"verifier_unconfigured", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeVerifierUnconfigured}, StateVerifierUnconfigured, CodeVerifierUnconfigured, CodeVerifierUnconfigured},
		{"signature_invalid", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeSignatureInvalid}, StateInvalid, CodeSignatureInvalid, CodeSignatureInvalid},
		{"schema_invalid", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeSchemaInvalid}, StateInvalid, CodeSchemaInvalid, CodeSchemaInvalid},
		{"key_unknown", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeKeyUnknown}, StateInvalid, CodeKeyUnknown, CodeKeyUnknown},
		{"binding_mismatch", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeBindingMismatch}, StateBindingMismatch, CodeBindingMismatch, CodeBindingMismatch},
		{"binding_unavailable", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeBindingUnavailable}, StateBindingUnavailable, CodeBindingUnavailable, CodeBindingUnavailable},
		{"revision_rollback", &Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: CodeRevisionRollback}, StateRevisionRollback, CodeRevisionRollback, CodeRevisionRollback},
		{
			"valid", &Snapshot{
				Mode: "enforce", HasToken: true,
				IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &[]time.Time{now.Add(time.Hour)}[0], GraceHours: 72,
			}, StateValid, "", "",
		},
		{
			"grace", &Snapshot{
				Mode: "enforce", HasToken: true,
				IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 72,
			}, StateGrace, "", CodeGraceActive,
		},
		{
			"expired", &Snapshot{
				Mode: "enforce", HasToken: true,
				IssuedAt: graceEnd.Add(-time.Hour), NotBefore: graceEnd.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 72,
			}, StateExpired, CodeExpired, CodeExpired,
		},
	}

	for _, tc := range states {
		t.Run(tc.name, func(t *testing.T) {
			at := now
			if tc.name == "expired" {
				at = graceEnd.Add(time.Minute)
			}
			ev := tc.snap.Evaluate(at)
			if ev.State != tc.wantState || ev.DenyCode != tc.wantDeny || ev.ObservedCode != tc.wantObserved {
				t.Fatalf("got %+v, want state=%s deny=%s observed=%s", ev, tc.wantState, tc.wantDeny, tc.wantObserved)
			}
		})
	}
}

func TestCheckNamespaceModes(t *testing.T) {
	ctx := context.Background()
	slots := map[uint64]SlotInfo{1: {NamespaceID: 1, Slug: "a", SlotKey: "s:0"}}
	exp := time.Now().Add(-time.Hour).UTC()

	// off: всегда nil.
	rt := runtimeWithToken("off", nil, "", &exp)
	if err := rt.CheckNamespaceBusiness(ctx, 999); err != nil {
		t.Fatalf("off: %v", err)
	}

	// warn: всегда nil + счётчики.
	rt = runtimeWithToken("warn", nil, "", &exp)
	var observed []string
	rt.SetWarnObserver(func(kind string, nsID uint64, code string) {
		observed = append(observed, fmt.Sprintf("%s:%d:%s", kind, nsID, code))
	})
	if err := rt.CheckNamespaceBusiness(ctx, 999); err != nil {
		t.Fatalf("warn: %v", err)
	}
	if rt.WarnNamespaceCount() == 0 {
		t.Fatal("warn counter not incremented")
	}
	if len(observed) == 0 {
		t.Fatal("warn observer not called")
	}
	if err := rt.CheckNamespaceBackground(999); err != nil {
		t.Fatalf("warn background: %v", err)
	}

	// enforce: valid/grace + слот → nil.
	rt = runtimeWithToken("enforce", slots, "", nil)
	if err := rt.CheckNamespaceBusiness(ctx, 1); err != nil {
		t.Fatalf("enforce with slot: %v", err)
	}
	if err := rt.CheckNamespaceBackground(1); err != nil {
		t.Fatalf("enforce background with slot: %v", err)
	}

	// enforce: без слота → namespace_not_licensed.
	err := rt.CheckNamespaceBusiness(ctx, 2)
	if CodeOf(err) != CodeNamespaceNotLicensed {
		t.Fatalf("no slot: %v", err)
	}
	err = rt.CheckNamespaceBusiness(ctx, 0)
	if CodeOf(err) != CodeNamespaceNotLicensed {
		t.Fatalf("ns 0: %v", err)
	}

	// enforce: истёкший после льготы токен → license_expired (глобальный код
	// важнее отсутствия слота).
	rt = runtimeWithToken("enforce", slots, "", &exp)
	err = rt.CheckNamespaceBusiness(ctx, 1)
	if CodeOf(err) != CodeExpired {
		t.Fatalf("expired: %v", err)
	}

	// enforce: binding_mismatch.
	rt = runtimeWithToken("enforce", slots, CodeBindingMismatch, nil)
	err = rt.CheckNamespaceBusiness(ctx, 1)
	if CodeOf(err) != CodeBindingMismatch {
		t.Fatalf("binding: %v", err)
	}

	// AllowsNamespaceInList.
	rt = runtimeWithToken("off", nil, "", nil)
	if !rt.AllowsNamespaceInList(42) {
		t.Fatal("off must allow all")
	}
	rt = runtimeWithToken("warn", nil, "", nil)
	if !rt.AllowsNamespaceInList(42) {
		t.Fatal("warn must allow all")
	}
	rt = runtimeWithToken("enforce", slots, "", nil)
	if !rt.AllowsNamespaceInList(1) || rt.AllowsNamespaceInList(2) {
		t.Fatal("enforce list allows only slots")
	}
	rt = runtimeWithToken("enforce", slots, "", &exp)
	if rt.AllowsNamespaceInList(1) {
		t.Fatal("expired license must not allow")
	}
}

// TestCheckNamespaceUsesFreshTime: блокировка наступает без пересборки снимка
// — сдвиг времени за graceUntil сразу даёт license_expired.
func TestCheckNamespaceUsesFreshTime(t *testing.T) {
	ft := &fakeTime{wall: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	rt := NewRuntime("enforce", NewClock(ft.wallFn, ft.monoFn, time.Time{}))

	exp := ft.wall.Add(time.Hour)
	s := &Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: ft.wall, NotBefore: ft.wall, ExpiresAt: &exp, GraceHours: 1,
		Slots: map[uint64]SlotInfo{1: {NamespaceID: 1}}, Agents: map[string][]string{},
	}
	rt.Replace(s)

	if err := rt.CheckNamespaceBusiness(context.Background(), 1); err != nil {
		t.Fatalf("before expiry: %v", err)
	}

	// Переводим время за границу льготы без Replace и без тикера.
	ft.wall = exp.Add(2 * time.Hour)
	err := rt.CheckNamespaceBusiness(context.Background(), 1)
	if CodeOf(err) != CodeExpired {
		t.Fatalf("after grace end without snapshot rebuild: %v", err)
	}
}

func TestIncWarnAgent(t *testing.T) {
	rt := NewRuntime("warn", nil)
	rt.IncWarnAgent(CodeAgentNotLicensed)
	if rt.WarnAgentCount() != 1 {
		t.Fatalf("warn agent count: %d", rt.WarnAgentCount())
	}
}

// panicTransport паникует на любой вызов — доказывает 0 HTTP при проверках.
type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("no network calls allowed in license checks")
}

func TestBenchmarkCheckNamespaceBusiness(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}

	rt := NewRuntime("enforce", nil)
	slots := make(map[uint64]SlotInfo, 1000)
	for i := uint64(1); i <= 1000; i++ {
		slots[i] = SlotInfo{NamespaceID: i, Slug: "ns", SlotKey: "s:0"}
	}
	exp := time.Now().Add(24 * time.Hour).UTC()
	rt.Replace(&Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: slots, Agents: map[string][]string{},
	})

	orig := http.DefaultTransport
	http.DefaultTransport = panicTransport{}
	t.Cleanup(func() { http.DefaultTransport = orig })

	result := testing.Benchmark(func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if err := rt.CheckNamespaceBusiness(context.Background(), 500); err != nil {
					b.Fatal(err)
				}
			}
		})
	})

	t.Logf("CheckNamespaceBusiness: %v ns/op (p95 < 1ms budget)", result.NsPerOp())
	if result.NsPerOp() >= 1_000_000 {
		t.Fatalf("check slower than 1ms: %v", result.NsPerOp())
	}
}

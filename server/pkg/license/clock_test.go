package license

// Тесты Clock и границ Evaluate/TokenStateName (research.md D-9,
// data-model.md §6.2). Время управляется переменными — без реальных sleep.

import (
	"testing"
	"time"
)

type fakeTime struct {
	wall time.Time
	mono time.Duration
}

func (f *fakeTime) wallFn() time.Time     { return f.wall }
func (f *fakeTime) monoFn() time.Duration { return f.mono }
func (f *fakeTime) advance(d time.Duration) {
	f.wall = f.wall.Add(d)
	f.mono += d
}

func TestClockFloorAndMonotonic(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ft := &fakeTime{wall: t0.Add(-time.Hour), mono: 0}
	clk := NewClock(ft.wallFn, ft.monoFn, t0)

	// Старт не ниже floor0, даже если wall отстал.
	if got := clk.EffectiveNow(); got.Before(t0) {
		t.Fatalf("EffectiveNow %v before floor %v", got, t0)
	}

	// Монотонный ход двигает время вперёд точно на mono при замороженном wall.
	ft.mono += 30 * time.Minute
	got := clk.EffectiveNow()
	if want := t0.Add(30 * time.Minute); !got.Equal(want) {
		t.Fatalf("monotonic advance: got %v want %v", got, want)
	}

	// Откат wall назад не уменьшает EffectiveNow.
	prev := clk.EffectiveNow()
	ft.wall = ft.wall.Add(-10 * time.Hour)
	if got := clk.EffectiveNow(); got.Before(prev) {
		t.Fatalf("clock went backwards: %v < %v", got, prev)
	}
}

func TestClockExpiredLicenseDoesNotRevive(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ft := &fakeTime{wall: t0, mono: 0}
	clk := NewClock(ft.wallFn, ft.monoFn, t0)

	ft.advance(100 * 24 * time.Hour)
	eff := clk.EffectiveNow()
	clk.SetAtomicFloor(eff)

	ft.wall = ft.wall.Add(-365 * 24 * time.Hour) // перевод на год назад
	if got := clk.EffectiveNow(); got.Before(eff) {
		t.Fatalf("expired license revived: %v < %v", got, eff)
	}
}

func TestPersistHighWaterJumpForward(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// Обычный ход.
	ft := &fakeTime{wall: t0, mono: 0}
	clk := NewClock(ft.wallFn, ft.monoFn, t0)
	ft.advance(5 * time.Minute)
	floor := clk.PersistHighWater()
	if !floor.Equal(t0.Add(5 * time.Minute)) {
		t.Fatalf("normal persist: got %v", floor)
	}
	if !clk.Floor().Equal(floor) {
		t.Fatalf("Floor: got %v want %v", clk.Floor(), floor)
	}

	// Краткий скачок wall на +24ч: floor не ускакивает.
	clk2 := NewClock(ft.wallFn, ft.monoFn, t0)
	ft.wall = ft.wall.Add(24 * time.Hour) // mono не двигаем
	floorBefore := clk2.Floor()
	floorAfter := clk2.PersistHighWater()
	if floorAfter.After(floorBefore.Add(time.Millisecond)) {
		t.Fatalf("jump leaked into floor: %v > %v", floorAfter, floorBefore)
	}

	// Отмена подмены: wall возвращается к согласованному значению.
	ft.mono += 5 * time.Minute
	ft.wall = t0.Add(5*time.Minute + 10*time.Minute)
	clk2.PersistHighWater()
	if clk2.Floor().After(t0.Add(30 * time.Minute)) {
		t.Fatalf("floor contains jump: %v", clk2.Floor())
	}
	if got := clk2.EffectiveNow(); got.After(t0.Add(31*time.Minute)) || got.Before(t0.Add(9*time.Minute)) {
		t.Fatalf("EffectiveNow far from real time: %v", got)
	}
}

func TestPersistHighWaterSustainedJump(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ft := &fakeTime{wall: t0, mono: 0}
	clk := NewClock(ft.wallFn, ft.monoFn, t0)

	// Устойчивый скачок +1 час.
	ft.wall = ft.wall.Add(time.Hour)
	first := clk.PersistHighWater()
	if !first.Equal(t0) {
		t.Fatalf("sustained jump must not enter floor immediately: %v", first)
	}

	// 6 и 12 минут согласованного хода — floor идёт по steadyFloor.
	for i := 0; i < 2; i++ {
		ft.advance(6 * time.Minute)
		clk.PersistHighWater()
		if got := clk.Floor(); got.After(t0.Add(20 * time.Minute)) {
			t.Fatalf("floor jumped early at step %d: %v", i, got)
		}
	}

	// 18 минут — скачок подтверждён, floor = текущему wall.
	ft.advance(6 * time.Minute)
	confirmed := clk.PersistHighWater()
	want := ft.wall
	if confirmed.Before(want.Add(-time.Second)) || confirmed.After(want.Add(time.Second)) {
		t.Fatalf("confirmed floor: got %v want ~%v", confirmed, want)
	}
}

func TestSetAtomicFloorMonotonic(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ft := &fakeTime{wall: t0, mono: 0}
	clk := NewClock(ft.wallFn, ft.monoFn, t0)

	t2 := t0.Add(2 * time.Hour)
	t1 := t0.Add(time.Hour)
	clk.SetAtomicFloor(t2)
	clk.SetAtomicFloor(t1) // не понижает

	ft.wall = t0.Add(-365 * 24 * time.Hour)
	if got := clk.EffectiveNow(); got.Before(t2) {
		t.Fatalf("atomic floor lowered: %v < %v", got, t2)
	}
}

func testSnapshot(exp time.Time) *Snapshot {
	return &Snapshot{
		Mode:              "enforce",
		HasToken:          true,
		Claims:            &Claims{GraceHours: 72},
		IssuedAt:          exp.Add(-365 * 24 * time.Hour),
		NotBefore:         exp.Add(-365 * 24 * time.Hour),
		ExpiresAt:         &exp,
		GraceHours:        72,
		Slots:             map[uint64]SlotInfo{},
		Agents:            map[string][]string{},
		NamespaceSlugList: []string{},
	}
}

func TestEvaluateBoundaries(t *testing.T) {
	exp := time.Date(2027, 12, 19, 12, 0, 0, 0, time.UTC)
	graceEnd := exp.Add(72 * time.Hour)

	s := testSnapshot(exp)

	// Строгие After: ровно в момент истечения — ещё valid.
	if ev := s.Evaluate(exp); ev.State != StateValid || ev.DenyCode != "" {
		t.Fatalf("at expiry boundary: %+v", ev)
	}

	// +1ns → grace.
	if ev := s.Evaluate(exp.Add(time.Nanosecond)); ev.State != StateGrace || ev.DenyCode != "" ||
		ev.ObservedCode != CodeGraceActive || ev.GraceUntil == nil || !ev.GraceUntil.Equal(graceEnd) || ev.ExpiringSoon {
		t.Fatalf("grace boundary: %+v", ev)
	}

	// Ровно graceEnd — ещё grace.
	if ev := s.Evaluate(graceEnd); ev.State != StateGrace {
		t.Fatalf("at grace end: %+v", ev)
	}

	// graceEnd + 1ns → expired.
	if ev := s.Evaluate(graceEnd.Add(time.Nanosecond)); ev.State != StateExpired || ev.DenyCode != CodeExpired ||
		ev.GraceUntil != nil || ev.ObservedCode != CodeExpired {
		t.Fatalf("expired boundary: %+v", ev)
	}

	// graceHours=0 → expired сразу после expiresAt.
	s0 := testSnapshot(exp)
	s0.GraceHours = 0
	if ev := s0.Evaluate(exp.Add(time.Nanosecond)); ev.State != StateExpired {
		t.Fatalf("graceHours=0: %+v", ev)
	}

	// ExpiringSoon: за 30 суток и за час — true; за 30 суток + минуту — false.
	if ev := s.Evaluate(exp.Add(-30 * 24 * time.Hour)); !ev.ExpiringSoon {
		t.Fatal("expiringSoon at -30d must be true")
	}
	if ev := s.Evaluate(exp.Add(-time.Hour)); !ev.ExpiringSoon {
		t.Fatal("expiringSoon at -1h must be true")
	}
	if ev := s.Evaluate(exp.Add(-30*24*time.Hour - time.Minute)); ev.ExpiringSoon {
		t.Fatal("expiringSoon at -30d-1m must be false")
	}

	// notBefore с допуском 5 минут.
	snb := testSnapshot(exp)
	nb := exp.Add(-48 * time.Hour)
	snb.NotBefore = nb
	if ev := snb.Evaluate(nb.Add(-5 * time.Minute)); ev.DenyCode == CodeNotYetValid {
		t.Fatalf("5m notBefore tolerance: %+v", ev)
	}
	if ev := snb.Evaluate(nb.Add(-5*time.Minute - time.Second)); ev.State != StateNotYetValid || ev.DenyCode != CodeNotYetValid {
		t.Fatalf("not_yet_valid: %+v", ev)
	}

	// issuedAt с допуском 15 минут.
	si := testSnapshot(exp)
	late := exp.Add(-time.Hour)
	si.IssuedAt = late
	if ev := si.Evaluate(late.Add(-15 * time.Minute)); ev.DenyCode == CodeClockInvalid {
		t.Fatalf("15m issuedAt tolerance: %+v", ev)
	}
	if ev := si.Evaluate(late.Add(-15*time.Minute - time.Second)); ev.DenyCode != CodeClockInvalid {
		t.Fatalf("clock invalid: %+v", ev)
	}

	// TokenStateName не зависит от Mode и HasToken.
	soff := testSnapshot(exp)
	soff.Mode = "off"
	if got := soff.TokenStateName(exp.Add(time.Hour)); got != StateGrace {
		t.Fatalf("TokenStateName in off mode: %q", got)
	}
	empty := &Snapshot{Mode: "enforce"}
	if got := empty.TokenStateName(exp); got != "" {
		t.Fatalf("TokenStateName without token: %q", got)
	}
}

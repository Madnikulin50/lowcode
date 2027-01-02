package license

// Внутренние монотонные часы и защищённый высокий водораздел последнего
// наблюдаемого времени (data-model.md §5, research.md D-9). Перевод системных
// часов назад не «оживляет» истёкшую лицензию; скачок вперёд подтверждается
// только после устойчивого окна (15 минут согласованного хода), чтобы NTP-
// коррекция не зафиксировала завышенную отметку навсегда.

import (
	"sync"
	"sync/atomic"
	"time"
)

type (
	// Clock — источник внутреннего времени проверки лицензии.
	Clock struct {
		wall func() time.Time
		mono func() time.Duration

		startMono   time.Duration
		logicalBase time.Time

		// atomicFloor — lock-free нижняя граница EffectiveNow (UTC).
		atomicFloor atomic.Pointer[time.Time]

		mu              sync.Mutex
		persistedFloor  time.Time
		lastPersistMono time.Duration
		hasSuspect      bool
		suspectWall     time.Time
		suspectMono     time.Duration
	}
)

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// maxTime возвращает более позднее время (a, если b не после a).
func maxTime(a, b time.Time) time.Time {
	if !b.After(a) {
		return a
	}
	return b
}

// NewClock конструирует Clock с инъектируемыми источниками времени (тесты).
// floor — стартовый персистентный high-water (zero = нет сохранённого).
func NewClock(wall func() time.Time, mono func() time.Duration, floor time.Time) *Clock {
	if wall == nil {
		wall = func() time.Time { return time.Now().UTC() }
	}
	if mono == nil {
		start := time.Now()
		mono = func() time.Duration { return time.Since(start) }
	}

	startMono := mono()
	floor = floor.UTC()

	c := &Clock{
		wall:            wall,
		mono:            mono,
		startMono:       startMono,
		logicalBase:     floor,
		persistedFloor:  floor,
		lastPersistMono: startMono,
	}
	if !floor.IsZero() {
		cp := floor
		c.atomicFloor.Store(&cp)
	}
	return c
}

// NewSystemClock — production-часы: wall = time.Now UTC, mono = time.Since.
func NewSystemClock(floor time.Time) *Clock {
	return NewClock(nil, nil, floor)
}

// EffectiveNow — lock-free эффективное «сейчас»: max(wall, logicalBase +
// монотонный ход, atomicFloor). Никогда не опускается ниже сохранённого
// high-water и ниже логической базы.
func (c *Clock) EffectiveNow() time.Time {
	monoElapsed := c.mono() - c.startMono
	if monoElapsed < 0 {
		monoElapsed = 0
	}

	t := maxTime(c.wall().UTC(), c.logicalBase.Add(monoElapsed))
	if p := c.atomicFloor.Load(); p != nil && p.After(t) {
		t = *p
	}
	return t.UTC()
}

// SetAtomicFloor поднимает lock-free нижнюю границу строго в сторону
// увеличения. Никогда не понижает значение.
func (c *Clock) SetAtomicFloor(t time.Time) {
	t = t.UTC()

	for {
		old := c.atomicFloor.Load()
		if old != nil && !t.After(*old) {
			return
		}
		cp := t
		if c.atomicFloor.CompareAndSwap(old, &cp) {
			return
		}
	}
}

// Floor возвращает копию персистентного high-water (UTC).
func (c *Clock) Floor() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.persistedFloor.UTC()
}

// PersistHighWater выполняет один шаг подтверждения персистентного
// high-water. Возвращает новый floor. Монотонен в обе стороны: никогда не
// возвращает значение меньшее прежнего.
func (c *Clock) PersistHighWater() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	monoNow := c.mono()
	realElapsed := monoNow - c.lastPersistMono
	if realElapsed < 0 {
		realElapsed = 0
	}

	steadyFloor := maxTime(c.persistedFloor, c.persistedFloor.Add(realElapsed))
	wallNow := c.wall().UTC()
	candidate := c.EffectiveNow()
	expected := c.persistedFloor.Add(realElapsed)

	var newFloor time.Time

	if c.hasSuspect {
		suspectExpected := c.suspectWall.Add(monoNow - c.suspectMono)
		if absDuration(wallNow.Sub(suspectExpected)) <= 5*time.Minute {
			// wall идёт согласованно с момента подозрения.
			if monoNow-c.suspectMono >= 15*time.Minute {
				// Устойчивый скачок подтверждён.
				c.hasSuspect = false
				newFloor = maxTime(maxTime(c.persistedFloor, steadyFloor), wallNow)
			} else {
				// Окно подозрения ещё идёт: floor только по steadyFloor.
				newFloor = maxTime(c.persistedFloor, steadyFloor)
			}
		} else {
			// wall не согласован с подозрением (вернулся к норме или ускакал
			// в новое место) — сбрасываем прежнее подозрение и проверяем
			// обычное правило (без пропуска обновления lastPersistMono).
			c.hasSuspect = false
			newFloor = c.persistHighWaterNormal(monoNow, wallNow, steadyFloor, candidate, expected)
		}
	} else {
		newFloor = c.persistHighWaterNormal(monoNow, wallNow, steadyFloor, candidate, expected)
	}

	c.lastPersistMono = monoNow
	if newFloor.Before(c.persistedFloor) {
		newFloor = c.persistedFloor
	}
	newFloor = newFloor.UTC()
	c.persistedFloor = newFloor
	c.SetAtomicFloor(newFloor)

	return newFloor
}

// persistHighWaterNormal — обычная ветка (без активного подозрения):
// скачок wall вперёд более чем на 2 минуты от ожидаемого монотонного
// прогресса фиксирует подозрение и НЕ попадает в floor сразу.
func (c *Clock) persistHighWaterNormal(monoNow time.Duration, wallNow, steadyFloor, candidate, expected time.Time) time.Time {
	if wallNow.After(expected.Add(2 * time.Minute)) {
		c.hasSuspect = true
		c.suspectWall = wallNow
		c.suspectMono = monoNow
		return maxTime(c.persistedFloor, steadyFloor)
	}

	return maxTime(maxTime(c.persistedFloor, steadyFloor), candidate)
}

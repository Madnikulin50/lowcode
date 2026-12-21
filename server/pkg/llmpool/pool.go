package llmpool

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultCooldown       = 30 * time.Second
	defaultMaxAttempts    = 3
	defaultAcquireTimeout = 10 * time.Minute
)

// ProbedModel describes a model discovered on a live backend.
type ProbedModel struct {
	Name         string
	Capabilities Capabilities
}

// HealthHook persists health transitions and discovered models back to the
// registry (wired by system/service).
type HealthHook func(ctx context.Context, serverID uint64, health HealthState, lastErr string, models []ProbedModel) error

type serverRuntime struct {
	health           HealthState
	inFlight         int
	totalCalls       uint64
	totalErrors      uint64
	consecutiveFails int
	cooldownUntil    time.Time
}

type Option func(*Pool)

func WithCooldown(d time.Duration) Option {
	return func(p *Pool) {
		if d > 0 {
			p.cooldown = d
		}
	}
}

func WithHealthHook(h HealthHook) Option {
	return func(p *Pool) { p.onHealth = h }
}

// SetHealthHook wires the persistence callback used by HealthMonitor.
func (p *Pool) SetHealthHook(h HealthHook) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onHealth = h
}

func WithClock(now func() time.Time) Option {
	return func(p *Pool) {
		if now != nil {
			p.now = now
		}
	}
}

// Pool holds an immutable registry snapshot plus live per-server counters.
// The zero value is not ready; use New or Default.
type Pool struct {
	snap atomic.Pointer[Snapshot]

	mu        sync.Mutex
	runtime   map[uint64]*serverRuntime
	rr        uint64
	events    []RouteEvent
	failovers uint64
	cooldown  time.Duration
	now       func() time.Time
	onHealth  HealthHook
	notifyCh  chan struct{}
}

var Default = New()

func New(opts ...Option) *Pool {
	p := &Pool{
		runtime:  make(map[uint64]*serverRuntime),
		cooldown: envDuration("LLM_POOL_COOLDOWN", defaultCooldown),
		now:      time.Now,
		notifyCh: make(chan struct{}),
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

// MaxAttempts returns the per-call attempt budget (LLM_POOL_MAX_ATTEMPTS).
func MaxAttempts() int {
	if v := os.Getenv("LLM_POOL_MAX_ATTEMPTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultMaxAttempts
}

// ApplySnapshot atomically replaces the registry view, preserving live
// counters for servers that remain registered.
func (p *Pool) ApplySnapshot(snap *Snapshot) {
	if snap == nil {
		snap = &Snapshot{}
	}
	p.snap.Store(snap)

	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.broadcastLocked()
	seen := make(map[uint64]bool, len(snap.Servers))
	for _, s := range snap.Servers {
		seen[s.ID] = true
		rt, ok := p.runtime[s.ID]
		if !ok {
			rt = &serverRuntime{health: HealthUnknown}
			p.runtime[s.ID] = rt
		}
		if !s.Enabled {
			rt.health = HealthDisabled
		} else if rt.health == HealthDisabled {
			rt.health = HealthUnknown
		}
	}
	for id := range p.runtime {
		if !seen[id] {
			delete(p.runtime, id)
		}
	}
}

// Snapshot returns the currently active registry snapshot (may be empty).
func (p *Pool) Snapshot() *Snapshot {
	if s := p.snap.Load(); s != nil {
		return s
	}
	return &Snapshot{}
}

// HasEnabledServers reports whether at least one enabled server is registered.
func (p *Pool) HasEnabledServers() bool {
	for _, s := range p.Snapshot().Servers {
		if s.Enabled {
			return true
		}
	}
	return false
}

// SetHealth records a health-check transition without changing the snapshot.
func (p *Pool) SetHealth(serverID uint64, h HealthState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rt, ok := p.runtime[serverID]; ok {
		rt.health = h
		if h == HealthHealthy {
			rt.consecutiveFails = 0
		}
		p.broadcastLocked()
	}
}

// ReportFailure marks a call-level failure on a server (cooldown + counters).
func (p *Pool) ReportFailure(serverID uint64, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rt, ok := p.runtime[serverID]; ok {
		rt.consecutiveFails++
		rt.cooldownUntil = p.now().Add(p.cooldown)
	}
}

func (p *Pool) recordEvent(ev RouteEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.events) >= MaxRouteEvents {
		copy(p.events, p.events[1:])
		p.events = p.events[:MaxRouteEvents-1]
	}
	p.events = append(p.events, ev)
}

// Status returns a point-in-time observability snapshot.
func (p *Pool) Status() PoolStatus {
	snap := p.Snapshot()
	p.mu.Lock()
	defer p.mu.Unlock()

	out := PoolStatus{
		Servers: make([]ServerStatus, 0, len(snap.Servers)),
		Events:  append([]RouteEvent(nil), p.events...),
	}
	out.Totals.Failovers = p.failovers

	for _, s := range snap.Servers {
		rt := p.runtime[s.ID]
		if rt == nil {
			rt = &serverRuntime{health: HealthUnknown}
		}
		st := ServerStatus{
			ID:          s.ID,
			Handle:      s.Handle,
			Backend:     s.Backend,
			URL:         s.URL,
			Priority:    s.Priority,
			Enabled:     s.Enabled,
			Health:      rt.health,
			InFlight:    rt.inFlight,
			MaxInFlight: s.MaxInFlight,
			TotalCalls:  rt.totalCalls,
			TotalErrors: rt.totalErrors,
			Models:      make([]ModelStatus, 0, len(s.Models)),
		}
		if s.Enabled {
			out.EnabledServers++
			if rt.health != HealthUnhealthy {
				out.HealthyServers++
			}
			if s.MaxInFlight > 0 {
				out.SumMaxInFlight += s.MaxInFlight
			}
		}
		out.TotalInFlight += rt.inFlight
		out.Totals.Calls += rt.totalCalls
		out.Totals.Errors += rt.totalErrors

		for _, m := range s.Models {
			st.Models = append(st.Models, ModelStatus{
				Name:          m.Name,
				Enabled:       m.Enabled,
				Structured:    m.Capabilities.Structured,
				Tools:         m.Capabilities.Tools,
				Vision:        m.Capabilities.Vision,
				ContextWindow: m.Capabilities.ContextWindow,
			})
		}
		out.Servers = append(out.Servers, st)
	}
	return out
}

// CheckRoute validates that at least one candidate can serve req right now
// without incrementing counters or recording a routing event.
func (p *Pool) CheckRoute(req RouteRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _, err := p.selectCandidate(p.Snapshot(), req, nil, false)
	return err
}

// CheckCapabilities verifies that req can be served in principle (model or
// fallback exists and meets capability/window constraints), ignoring current
// saturation, cooldown and transient health state.
func (p *Pool) CheckCapabilities(req RouteRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _, err := p.selectCandidate(p.Snapshot(), req, nil, true)
	return err
}

// HealthInfo returns the current health state and in-flight count of a server.
func (p *Pool) HealthInfo(serverID uint64) (HealthState, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rt, ok := p.runtime[serverID]; ok {
		return rt.health, rt.inFlight
	}
	return HealthUnknown, 0
}

// broadcastLocked wakes up all goroutines waiting in AcquireWait. Caller holds p.mu.
func (p *Pool) broadcastLocked() {
	close(p.notifyCh)
	p.notifyCh = make(chan struct{})
}

// Acquire selects the best candidate, increments its in-flight counter and
// returns a Lease whose Release must be called when the attempt finishes.
func (p *Pool) Acquire(ctx context.Context, req RouteRequest, exclude map[uint64]bool) (*Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap := p.Snapshot()

	p.mu.Lock()
	defer p.mu.Unlock()

	p.rr++
	cand, fallback, err := p.selectCandidate(snap, req, exclude, false)
	if err != nil {
		return nil, err
	}

	rt := p.runtime[cand.ServerID]
	if rt == nil {
		rt = &serverRuntime{health: HealthUnknown}
		p.runtime[cand.ServerID] = rt
	}
	rt.inFlight++
	rt.totalCalls++
	cand.InFlight = rt.inFlight

	attempt := 1
	if len(exclude) > 0 {
		attempt = len(exclude) + 1
		p.failovers++
	}

	lease := &Lease{
		Candidate:      cand,
		RequestedModel: req.Model,
		Attempt:        attempt,
		Fallback:       fallback,
		StartedAt:      p.now(),
	}
	var released atomic.Bool
	lease.release = func(callErr error) {
		if !released.CompareAndSwap(false, true) {
			return
		}
		p.finishAttempt(lease, callErr)
	}
	return lease, nil
}

// AcquireWait behaves like Acquire but waits (with backoff and slot-release
// notifications) when all suitable servers are temporarily at MaxInFlight
// capacity, cooling down after a transient failure or marked unhealthy.
// Permanent errors (ErrModelNotInPool, CapabilityError) are returned at once.
// The wait is bounded by ctx and LLM_POOL_ACQUIRE_TIMEOUT (default 10m).
func (p *Pool) AcquireWait(ctx context.Context, req RouteRequest, exclude map[uint64]bool) (*Lease, error) {
	started := p.now()
	timeout := envDuration("LLM_POOL_ACQUIRE_TIMEOUT", defaultAcquireTimeout)

	for {
		lease, err := p.Acquire(ctx, req, exclude)
		if err == nil {
			return lease, nil
		}
		if !errors.Is(err, ErrPoolBusy) && !errors.Is(err, ErrNoHealthyServer) {
			return nil, err
		}
		if timeout > 0 && p.now().Sub(started) >= timeout {
			return nil, err
		}

		p.mu.Lock()
		ch := p.notifyCh
		p.mu.Unlock()

		wait := 250 * time.Millisecond
		if timeout > 0 {
			if rem := timeout - p.now().Sub(started); rem < wait {
				wait = rem
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		case <-ch:
			timer.Stop()
		}
	}
}

func (p *Pool) finishAttempt(lease *Lease, callErr error) {
	c := lease.Candidate
	p.mu.Lock()
	rt := p.runtime[c.ServerID]
	if rt != nil {
		if rt.inFlight > 0 {
			rt.inFlight--
		}
		if callErr != nil {
			rt.totalErrors++
			// Cooldown is a penalty for backend/infrastructure faults only:
			// client cancellation, context overflow and request validation
			// errors do not make a healthy server less available.
			if ce := ClassifyError(callErr); ce != nil && ce.Kind == ErrKindTransient {
				rt.consecutiveFails++
				rt.cooldownUntil = p.now().Add(p.cooldown)
			}
		} else {
			rt.consecutiveFails = 0
			rt.cooldownUntil = time.Time{}
		}
	}
	p.broadcastLocked()
	ev := RouteEvent{
		Timestamp:      p.now().UTC(),
		ModelRequested: lease.RequestedModel,
		ModelUsed:      c.ModelName,
		ServerHandle:   c.ServerHandle,
		Attempt:        lease.Attempt,
		Fallback:       lease.Fallback,
		DurationMs:     p.now().Sub(lease.StartedAt).Milliseconds(),
		Outcome:        "ok",
	}
	if callErr != nil {
		ev.Outcome = "failed"
		ev.Error = ClassifyError(callErr).Code
	}
	p.mu.Unlock()
	p.recordEvent(ev)
}

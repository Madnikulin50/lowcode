package llmpool

import (
	"context"
	"os"
	"strconv"
	"sync"
	"time"
)

const defaultHealthFailThreshold = 2

// HealthMonitor periodically probes enabled servers and refreshes their
// health state and discovered model list via the configured HealthHook.
type HealthMonitor struct {
	pool      *Pool
	interval  time.Duration
	threshold int

	mu    sync.Mutex
	fails map[uint64]int
}

func NewHealthMonitor(p *Pool) *HealthMonitor {
	interval := 30 * time.Second
	if v := os.Getenv("LLM_POOL_HEALTH_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= time.Second {
			interval = d
		}
	}
	threshold := defaultHealthFailThreshold
	if v := os.Getenv("LLM_POOL_HEALTH_FAIL_THRESHOLD"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			threshold = n
		}
	}
	return &HealthMonitor{pool: p, interval: interval, threshold: threshold, fails: map[uint64]int{}}
}

// CheckNow probes all enabled servers once (also used right after seeding).
func (m *HealthMonitor) CheckNow(ctx context.Context) {
	snap := m.pool.Snapshot()
	var wg sync.WaitGroup
	for _, s := range snap.Servers {
		if !s.Enabled {
			m.pool.SetHealth(s.ID, HealthDisabled)
			continue
		}
		wg.Add(1)
		go func(s ServerSnapshot) {
			defer wg.Done()
			m.checkServer(ctx, s)
		}(s)
	}
	wg.Wait()
}

func (m *HealthMonitor) checkServer(ctx context.Context, s ServerSnapshot) {
	known := make(map[string]Capabilities, len(s.Models))
	for _, mod := range s.Models {
		known[mod.Name] = mod.Capabilities
	}
	models, err := ProbeServer(ctx, s, known)
	if err != nil {
		m.mu.Lock()
		m.fails[s.ID]++
		fails := m.fails[s.ID]
		m.mu.Unlock()

		currentHealth, inFlight := m.pool.HealthInfo(s.ID)
		// Under heavy GPU/CPU load a single slow probe is not proof of death:
		// require several consecutive failures, and never mark a server
		// unhealthy while it is actively serving generations (call-level
		// cooldown already protects the pool from failing servers).
		health := currentHealth
		if currentHealth != HealthUnhealthy && fails >= m.threshold && inFlight == 0 {
			health = HealthUnhealthy
		}
		m.pool.SetHealth(s.ID, health)
		if m.pool.onHealth != nil {
			// models == nil tells the registry to keep the known model list.
			_ = m.pool.onHealth(ctx, s.ID, health, err.Error(), nil)
		}
		return
	}

	m.mu.Lock()
	m.fails[s.ID] = 0
	m.mu.Unlock()
	models = mergeManualCaps(s.Models, models)
	m.pool.SetHealth(s.ID, HealthHealthy)
	if m.pool.onHealth != nil {
		_ = m.pool.onHealth(ctx, s.ID, HealthHealthy, "", models)
	}
}

func mergeManualCaps(existing []ModelSnapshot, probed []ProbedModel) []ProbedModel {
	byName := make(map[string]ModelSnapshot, len(existing))
	for _, m := range existing {
		byName[m.Name] = m
	}
	out := make([]ProbedModel, len(probed))
	for i, pm := range probed {
		out[i] = pm
		if ex, ok := byName[pm.Name]; ok && ex.Capabilities.ContextWindow > 0 && pm.Capabilities.ContextWindow == 0 {
			out[i].Capabilities.ContextWindow = ex.Capabilities.ContextWindow
		}
	}
	return out
}

// Run starts the background loop until ctx is cancelled.
func (m *HealthMonitor) Run(ctx context.Context) {
	m.CheckNow(ctx)
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CheckNow(ctx)
		}
	}
}

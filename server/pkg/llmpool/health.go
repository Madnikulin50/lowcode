package llmpool

import (
	"context"
	"os"
	"sync"
	"time"
)

// HealthMonitor periodically probes enabled servers and refreshes their
// health state and discovered model list via the configured HealthHook.
type HealthMonitor struct {
	pool     *Pool
	interval time.Duration
}

func NewHealthMonitor(p *Pool) *HealthMonitor {
	interval := 30 * time.Second
	if v := os.Getenv("LLM_POOL_HEALTH_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= time.Second {
			interval = d
		}
	}
	return &HealthMonitor{pool: p, interval: interval}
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
	health := HealthHealthy
	lastErr := ""
	if err != nil {
		health = HealthUnhealthy
		lastErr = err.Error()
	} else {
		models = mergeManualCaps(s.Models, models)
	}
	m.pool.SetHealth(s.ID, health)
	if m.pool.onHealth != nil {
		_ = m.pool.onHealth(ctx, s.ID, health, lastErr, models)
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

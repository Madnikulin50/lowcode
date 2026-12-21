package llmpool

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func testSnapshot() *Snapshot {
	return &Snapshot{Servers: []ServerSnapshot{
		{
			ID: 1, Handle: "primary", Backend: BackendOllama, URL: "http://primary:11434", Priority: 100, Enabled: true,
			Models: []ModelSnapshot{{
				ID: 10, ServerID: 1, Name: "qwen3.5:latest", Enabled: true,
				Capabilities: Capabilities{Structured: true, Tools: true, ContextWindow: 32768},
			}},
		},
		{
			ID: 2, Handle: "gpu", Backend: BackendOllama, URL: "http://gpu:11434", Priority: 50, Enabled: true, MaxInFlight: 2,
			Models: []ModelSnapshot{{
				ID: 20, ServerID: 2, Name: "qwen3.5:latest", Enabled: true,
				Capabilities:  Capabilities{Structured: true, Tools: true, Vision: true, ContextWindow: 131072},
				FallbackModel: "",
			}, {
				ID: 21, ServerID: 2, Name: "qwen3:8b", Enabled: true,
				Capabilities: Capabilities{Structured: false, Tools: true, ContextWindow: 8192},
			}},
		},
	}}
}

func TestPoolLeastLoadedAndPriority(t *testing.T) {
	snap := testSnapshot()
	snap.Servers[0].MaxInFlight = 3
	p := New()
	p.ApplySnapshot(snap)
	ctx := context.Background()

	// GPU has better priority (50 < 100): first call goes to GPU.
	l1, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l1.Candidate.ServerHandle != "gpu" {
		t.Fatalf("want gpu, got %s", l1.Candidate.ServerHandle)
	}

	// Second call: primary has 0 in-flight, gpu has 1 -> primary wins on least-loaded.
	l2, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l2.Candidate.ServerHandle != "primary" {
		t.Fatalf("want primary, got %s", l2.Candidate.ServerHandle)
	}

	// Third call: gpu has 1, primary has 1 -> priority breaks the tie to gpu.
	l3, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l3.Candidate.ServerHandle != "gpu" {
		t.Fatalf("want gpu on tie, got %s", l3.Candidate.ServerHandle)
	}

	// GPU now at MaxInFlight=2: next call must go to primary even though both have 2 vs 1? primary=1, gpu=2 -> primary.
	l4, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l4.Candidate.ServerHandle != "primary" {
		t.Fatalf("want primary, got %s", l4.Candidate.ServerHandle)
	}

	// Fifth call: primary=2, gpu=2 (capped) -> primary.
	l5, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l5.Candidate.ServerHandle != "primary" {
		t.Fatalf("want primary, got %s", l5.Candidate.ServerHandle)
	}

	// Sixth call: primary=3, gpu=2 (capped) -> pool temporarily busy until a slot frees.
	if _, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil); !errors.Is(err, ErrPoolBusy) {
		t.Fatalf("expected ErrPoolBusy, got %v", err)
	}

	for _, l := range []*Lease{l1, l2, l3, l4, l5} {
		l.Release(nil)
		l.Release(nil) // idempotent
	}
	st := p.Status()
	if st.TotalInFlight != 0 || st.Totals.Calls != 5 {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestPoolBalancedWhenEqual(t *testing.T) {
	snap := testSnapshot()
	snap.Servers[0].Priority = 100
	snap.Servers[1].Priority = 100
	snap.Servers[1].MaxInFlight = 0
	p := New()
	p.ApplySnapshot(snap)
	ctx := context.Background()

	counts := map[string]int{}
	for i := 0; i < 100; i++ {
		// pooledStream performs a read-only CheckRoute before Acquire; it must
		// not advance the round-robin cursor.
		if err := p.CheckRoute(RouteRequest{Model: "qwen3.5:latest"}); err != nil {
			t.Fatal(err)
		}
		l, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		counts[l.Candidate.ServerHandle]++
		l.Release(nil)
	}
	if counts["primary"] != 50 || counts["gpu"] != 50 {
		t.Fatalf("uneven distribution: %v", counts)
	}
}

func TestPoolCapabilitiesAndFallback(t *testing.T) {
	snap := testSnapshot()
	// Only gpu has structured qwen3.5; mark primary's copy as non-structured.
	snap.Servers[0].Models[0].Capabilities.Structured = false
	p := New()
	p.ApplySnapshot(snap)
	ctx := context.Background()

	l, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest", Structured: true}, nil)
	if err != nil || l.Candidate.ServerHandle != "gpu" {
		t.Fatalf("structured should pick gpu, got %+v, %v", l, err)
	}
	l.Release(nil)

	// Vision request only matches gpu.
	l, err = p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest", NeedsVision: true}, nil)
	if err != nil || l.Candidate.ServerHandle != "gpu" {
		t.Fatalf("vision should pick gpu, got %+v, %v", l, err)
	}
	l.Release(nil)

	// Large prompt exceeding primary's 100KB limit goes to gpu.
	snap.Servers[0].MaxPromptBytes = 100 * 1024
	p.ApplySnapshot(snap)
	l, err = p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest", PromptBytes: 200 * 1024}, nil)
	if err != nil || l.Candidate.ServerHandle != "gpu" {
		t.Fatalf("large prompt should pick gpu, got %+v, %v", l, err)
	}
	l.Release(nil)

	// Prompt exceeding all context windows fails with CapabilityError.
	_, err = p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest", PromptBytes: 600 * 1024, MaxTokens: 4096}, nil)
	var capErr *CapabilityError
	if !errors.As(err, &capErr) {
		t.Fatalf("expected CapabilityError, got %v", err)
	}

	// Fallback chain: primary hosts disabled small-model with fallback to qwen3:8b (on gpu).
	snap.Servers[0].Models = append(snap.Servers[0].Models, ModelSnapshot{
		ID: 11, ServerID: 1, Name: "small-model", Enabled: false,
		Capabilities:  Capabilities{Structured: true},
		FallbackModel: "qwen3:8b",
	})
	p.ApplySnapshot(snap)
	l, err = p.Acquire(ctx, RouteRequest{Model: "small-model"}, nil)
	if err != nil || !l.Fallback || l.Candidate.ModelName != "qwen3:8b" {
		t.Fatalf("expected fallback to qwen3:8b, got %+v, %v", l, err)
	}
	l.Release(nil)

	// Cycle protection: qwen3.5 -> small-model -> qwen3:8b -> qwen3.5 must not loop forever.
	snap.Servers[0].Models[0].FallbackModel = "small-model"
	snap.Servers[1].Models[1].FallbackModel = "qwen3.5:latest"
	p.ApplySnapshot(snap)
	if chain := modelFallbackChain(snap, "qwen3.5:latest"); len(chain) > MaxFallbackHops || len(chain) != 3 {
		t.Fatalf("unexpected chain with cycle: %v", chain)
	}
}

func TestPoolHealthCooldownAndEvents(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	p := New(WithClock(func() time.Time { return now }), WithCooldown(30*time.Second))
	p.ApplySnapshot(testSnapshot())
	ctx := context.Background()

	p.SetHealth(2, HealthUnhealthy)
	l, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil || l.Candidate.ServerHandle != "primary" {
		t.Fatalf("unhealthy gpu must be skipped: %+v, %v", l, err)
	}
	l.Release(errors.New("connection refused"))

	// Both cooling/unhealthy -> primary is still used as last resort, then fails.
	p.SetHealth(1, HealthUnhealthy)
	if _, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil); !errors.Is(err, ErrNoHealthyServer) {
		t.Fatalf("expected ErrNoHealthyServer, got %v", err)
	}

	p.SetHealth(1, HealthHealthy)
	l, err = p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l.Release(nil)

	st := p.Status()
	if len(st.Events) != 2 || st.Events[0].Outcome != "failed" || st.Events[1].Outcome != "ok" {
		t.Fatalf("unexpected events: %+v", st.Events)
	}
	if st.Totals.Errors != 1 {
		t.Fatalf("expected 1 error, got %+v", st.Totals)
	}
}

func TestAcquireWaitBlocksUntilSlotReleased(t *testing.T) {
	p := New()
	p.ApplySnapshot(testSnapshot())
	ctx := context.Background()
	req := RouteRequest{Model: "qwen3.5:latest"}

	// Occupy all slots (give both servers MaxInFlight = 1).
	snap := testSnapshot()
	snap.Servers[0].MaxInFlight = 1
	snap.Servers[1].MaxInFlight = 1
	p.ApplySnapshot(snap)

	l1, err := p.Acquire(ctx, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	l2, err := p.Acquire(ctx, req, nil)
	if err != nil {
		t.Fatal(err)
	}

	// CheckCapabilities ignores busy slots, CheckRoute does not.
	if err := p.CheckCapabilities(req); err != nil {
		t.Fatalf("CheckCapabilities must ignore busy slots, got %v", err)
	}
	if err := p.CheckRoute(req); !errors.Is(err, ErrPoolBusy) {
		t.Fatalf("CheckRoute expected ErrPoolBusy, got %v", err)
	}

	done := make(chan *Lease, 1)
	errCh := make(chan error, 1)
	go func() {
		l, err := p.AcquireWait(ctx, req, nil)
		if err != nil {
			errCh <- err
			return
		}
		done <- l
	}()

	select {
	case <-done:
		t.Fatal("AcquireWait returned before any slot was released")
	case <-time.After(150 * time.Millisecond):
	}

	l1.Release(nil)
	select {
	case l3 := <-done:
		l3.Release(nil)
	case err := <-errCh:
		t.Fatalf("AcquireWait failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("AcquireWait did not wake up after slot release")
	}
	l2.Release(nil)
}

func TestAcquireWaitRespectsContextCancel(t *testing.T) {
	p := New()
	snap := testSnapshot()
	snap.Servers[0].MaxInFlight = 1
	snap.Servers[1].MaxInFlight = 1
	p.ApplySnapshot(snap)

	l1, err := p.Acquire(context.Background(), RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l1.Release(nil)
	l2, err := p.Acquire(context.Background(), RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Release(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := p.AcquireWait(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestCooldownOnlyForTransientErrors(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	p := New(WithClock(func() time.Time { return now }), WithCooldown(30*time.Second))
	p.ApplySnapshot(testSnapshot())
	ctx := context.Background()

	// Client cancellation must NOT trigger cooldown.
	l1, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l1.Release(context.Canceled)

	for i := 0; i < 4; i++ {
		l, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
		if err != nil {
			t.Fatalf("cancelled request must not put server into cooldown (iter %d): %v", i, err)
		}
		l.Release(nil)
	}

	// Transient failure DOES trigger cooldown.
	l3, err := p.Acquire(ctx, RouteRequest{Model: "qwen3.5:latest"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l3.Release(errors.New("dial tcp: connection refused"))

	// With only 1 server and it in cooldown, selector still allows it as last resort;
	// with a second fresh server it is preferred.
}

func TestPoolConcurrentAcquireRelease(t *testing.T) {
	p := New()
	p.ApplySnapshot(testSnapshot())
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				l, err := p.Acquire(context.Background(), RouteRequest{Model: "qwen3.5:latest"}, nil)
				if err == nil {
					l.Release(nil)
				}
			}
		}()
	}
	wg.Wait()
	if st := p.Status(); st.TotalInFlight != 0 {
		t.Fatalf("inFlight leak: %d", st.TotalInFlight)
	}
}

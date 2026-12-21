package rest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
)

func TestAILimiterDynamicCapacity(t *testing.T) {
	t.Setenv("AI_RESPONSES_CONCURRENCY", "")

	old := llmpool.Default
	p := llmpool.New()
	p.ApplySnapshot(&llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{
		{ID: 1, Handle: "a", Enabled: true, MaxInFlight: 1},
		{ID: 2, Handle: "b", Enabled: true, MaxInFlight: 2},
	}})
	llmpool.Default = p
	defer func() { llmpool.Default = old }()

	l := newAILimiter()
	if cap := l.Capacity(); cap != 3 {
		t.Fatalf("expected capacity 3 from pool MaxInFlight sum, got %d", cap)
	}

	// Occupy all 3 slots.
	for i := 0; i < 3; i++ {
		if err := l.Acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	// A 4th caller must wait while inUse == capacity.
	waited := make(chan error, 1)
	go func() { waited <- l.Acquire(context.Background()) }()

	select {
	case err := <-waited:
		t.Fatalf("4th Acquire must block while capacity is 3, returned %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// Increase pool MaxInFlight at runtime: capacity grows to 5 and the
	// waiting caller proceeds without restarting the process (after notify).
	p.ApplySnapshot(&llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{
		{ID: 1, Handle: "a", Enabled: true, MaxInFlight: 3},
		{ID: 2, Handle: "b", Enabled: true, MaxInFlight: 2},
	}})
	l.mu.Lock()
	close(l.notifyCh)
	l.notifyCh = make(chan struct{})
	l.mu.Unlock()

	select {
	case err := <-waited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiting Acquire did not wake up after capacity increase")
	}

	// Explicit env overrides pool capacity immediately.
	t.Setenv("AI_RESPONSES_CONCURRENCY", "2")
	if _, cap := l.Stats(); cap != 2 {
		t.Fatalf("expected env capacity 2, got %d", cap)
	}
}

func TestRunAISchemaCallRetriesMidStreamFailure(t *testing.T) {
	t.Setenv("AI_RESPONSES_RETRIES", "1")

	flakyHits := &atomic.Int32{}
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flakyHits.Add(1)
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"PARTIAL_GARBAGE"},"done":false}` + "\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// Drop the TCP connection mid-stream after emitting one chunk.
		panic(http.ErrAbortHandler)
	}))
	defer flaky.Close()

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"{\"answer\": 42}"},"done":true,"prompt_eval_count":10,"eval_count":5}` + "\n"))
	}))
	defer healthy.Close()

	old := llmpool.Default
	p := llmpool.New()
	p.ApplySnapshot(&llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{
		{
			ID: 1, Handle: "flaky", Backend: llmpool.BackendOllama, URL: flaky.URL, Priority: 10, Enabled: true,
			Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true}}},
		},
		{
			ID: 2, Handle: "healthy", Backend: llmpool.BackendOllama, URL: healthy.URL, Priority: 20, Enabled: true,
			Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true}}},
		},
	}})
	llmpool.Default = p
	defer func() { llmpool.Default = old }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	text, usedModel, usedServer, _, _, err := runAISchemaCall(ctx, "m", json.RawMessage(`{"type":"object"}`), "", "test prompt", 128)
	if err != nil {
		t.Fatalf("expected gateway retry to recover from mid-stream abort, got %v", err)
	}
	if strings.Contains(text, "PARTIAL_GARBAGE") {
		t.Fatalf("partial output from aborted attempt must not be concatenated, got %q", text)
	}
	if text != `{"answer": 42}` {
		t.Fatalf("unexpected recovered text: %q", text)
	}
	if usedServer != "healthy" || usedModel != "m" {
		t.Fatalf("expected server 'healthy' and model 'm', got server=%q model=%q", usedServer, usedModel)
	}
	if flakyHits.Load() != 1 {
		t.Fatalf("flaky server should have been hit exactly once (then cooled down), got %d", flakyHits.Load())
	}
}

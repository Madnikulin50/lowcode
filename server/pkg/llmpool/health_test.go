package llmpool

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestProbeOllamaDiscoversCapabilities(t *testing.T) {
	var showCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "qwen3.5:latest", "details": map[string]any{"family": "qwen3"}},
					{"name": "nomic-embed-text:latest", "details": map[string]any{"family": "nomic-bert"}},
				},
			})
		case "/api/show":
			showCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"capabilities": []string{"completion", "tools", "vision"},
				"model_info":   map[string]any{"qwen3.context_length": 40960},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	models, err := ProbeOllama(context.Background(), srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}
	if !models[0].Capabilities.Structured || !models[0].Capabilities.Tools || !models[0].Capabilities.Vision || models[0].Capabilities.ContextWindow != 40960 {
		t.Fatalf("unexpected caps: %+v", models[0].Capabilities)
	}
	if !models[1].Capabilities.Embedding {
		t.Fatalf("embed model must be marked embedding: %+v", models[1])
	}

	// Known models skip /api/show.
	if _, err := ProbeOllama(context.Background(), srv.URL, "", map[string]Capabilities{"qwen3.5:latest": models[0].Capabilities, "nomic-embed-text:latest": models[1].Capabilities}); err != nil {
		t.Fatal(err)
	}
	if showCalls.Load() != 1 {
		t.Fatalf("expected 1 /api/show call, got %d", showCalls.Load())
	}
}

func TestProbeOllamaLenientKeepsServerHealthyWhenTagsHangs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			http.Error(w, "tags broken", http.StatusInternalServerError)
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	models, err := ProbeOllamaLenient(context.Background(), srv.URL, "", nil)
	if err != nil || models != nil {
		t.Fatalf("expected healthy with nil model update, got models=%v err=%v", models, err)
	}

	// When both /api/tags and /api/ps fail, the server is unhealthy.
	srv.Close()
	if _, err := ProbeOllamaLenient(context.Background(), srv.URL, "", nil); err == nil {
		t.Fatal("expected error when server is completely unreachable")
	}
}

func TestProbeOpenAIAndHealthTransitions(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{{"id": "llama-3.1-8b"}, {"id": "text-embedding-3-small"}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	models, err := ProbeOpenAI(context.Background(), srv.URL, "tok")
	if err != nil || len(models) != 2 || !models[0].Capabilities.Tools || models[0].Capabilities.Structured {
		t.Fatalf("unexpected openai probe: %+v, %v", models, err)
	}

	var lastHealth HealthState
	p := New(WithHealthHook(func(ctx context.Context, id uint64, h HealthState, lastErr string, probed []ProbedModel) error {
		lastHealth = h
		return nil
	}))
	p.ApplySnapshot(&Snapshot{Servers: []ServerSnapshot{{
		ID: 1, Handle: "vllm", Backend: BackendOpenAI, URL: srv.URL, Secret: "tok", Enabled: true,
	}}})

	mon := NewHealthMonitor(p)
	mon.CheckNow(context.Background())
	if lastHealth != HealthHealthy || p.Status().HealthyServers != 1 {
		t.Fatalf("expected healthy, got %s", lastHealth)
	}

	fail.Store(true)
	// A single failed probe does not flip a healthy server to unhealthy.
	mon.CheckNow(context.Background())
	if lastHealth != HealthHealthy {
		t.Fatalf("expected still healthy after 1 failed probe, got %s", lastHealth)
	}
	// Second consecutive failure marks it unhealthy.
	mon.CheckNow(context.Background())
	if lastHealth != HealthUnhealthy || p.Status().HealthyServers != 0 {
		t.Fatalf("expected unhealthy after 2 consecutive failures, got %s", lastHealth)
	}
}

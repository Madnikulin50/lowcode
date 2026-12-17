package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
)

func withTestPool(t *testing.T, servers []llmpool.ServerSnapshot) *llmpool.Pool {
	t.Helper()
	old := llmpool.Default
	p := llmpool.New()
	p.ApplySnapshot(&llmpool.Snapshot{Servers: servers})
	llmpool.Default = p
	t.Cleanup(func() { llmpool.Default = old })
	return p
}

func ollamaStub(t *testing.T, status int, streamBody string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if status != http.StatusOK {
			http.Error(w, "injected failure", status)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, streamBody)
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

func TestPooledClientFailoverGenerate(t *testing.T) {
	bad, badCalls := ollamaStub(t, http.StatusServiceUnavailable, "")
	goodBody := `{"message":{"role":"assistant","content":"ok"},"done":true}` + "\n"
	good, goodCalls := ollamaStub(t, http.StatusOK, goodBody)

	withTestPool(t, []llmpool.ServerSnapshot{
		{ID: 1, Handle: "bad", Backend: llmpool.BackendOllama, URL: bad.URL, Priority: 10, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true}}}},
		{ID: 2, Handle: "good", Backend: llmpool.BackendOllama, URL: good.URL, Priority: 20, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true}}}},
	})

	cli, err := NewClientNoThink("m")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := cli.Generate(context.Background(), []*schema.Message{schema.UserMessage("hello")})
	if err != nil {
		t.Fatalf("expected failover to succeed, got %v", err)
	}
	if msg.Content != "ok" {
		t.Fatalf("unexpected content: %q", msg.Content)
	}
	if badCalls.Load() != 1 || goodCalls.Load() != 1 {
		t.Fatalf("calls: bad=%d good=%d", badCalls.Load(), goodCalls.Load())
	}
	if cli.LastServerHandle() != "good" {
		t.Fatalf("expected last handle 'good', got %q", cli.LastServerHandle())
	}
}

func TestPooledClientNoRetryAfterFirstChunk(t *testing.T) {
	partial := `{"message":{"role":"assistant","content":"hello"},"done":false}` + "\n"
	flaky, _ := ollamaStub(t, http.StatusOK, partial)
	other, otherCalls := ollamaStub(t, http.StatusOK, `{"message":{"role":"assistant","content":"other"},"done":true}`+"\n")

	withTestPool(t, []llmpool.ServerSnapshot{
		{ID: 1, Handle: "flaky", Backend: llmpool.BackendOllama, URL: flaky.URL, Priority: 10, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true}}},
		{ID: 2, Handle: "other", Backend: llmpool.BackendOllama, URL: other.URL, Priority: 20, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true}}},
	})

	cli, err := NewClientNoThink("m")
	if err != nil {
		t.Fatal(err)
	}
	sr, err := cli.Stream(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()

	first, err := sr.Recv()
	if err != nil || first.Content != "hello" {
		t.Fatalf("first chunk = %+v, %v", first, err)
	}
	_, err = sr.Recv()
	if err == nil {
		t.Fatal("expected stream error after partial output, must not silently switch server")
	}
	if otherCalls.Load() != 0 {
		t.Fatalf("must not retry on another server after first chunk, got %d calls", otherCalls.Load())
	}
}

func TestPooledClientNoRetryOnBadRequestOrCancel(t *testing.T) {
	bad, _ := ollamaStub(t, http.StatusBadRequest, "")
	other, otherCalls := ollamaStub(t, http.StatusOK, `{"message":{"role":"assistant","content":"other"},"done":true}`+"\n")

	withTestPool(t, []llmpool.ServerSnapshot{
		{ID: 1, Handle: "bad", Backend: llmpool.BackendOllama, URL: bad.URL, Priority: 10, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true}}},
		{ID: 2, Handle: "other", Backend: llmpool.BackendOllama, URL: other.URL, Priority: 20, Enabled: true, Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true}}},
	})

	cli, err := NewClientNoThink("m")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Generate(context.Background(), []*schema.Message{schema.UserMessage("hi")}); err == nil {
		t.Fatal("expected 400 error")
	}
	if otherCalls.Load() != 0 {
		t.Fatalf("400 must not trigger failover, got %d calls", otherCalls.Load())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cli.Generate(ctx, []*schema.Message{schema.UserMessage("hi")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestPooledClientPromptBytesNotDoubleCounted(t *testing.T) {
	srv, _ := ollamaStub(t, http.StatusOK, `{"message":{"role":"assistant","content":"{}"},"done":true}`+"\n")
	withTestPool(t, []llmpool.ServerSnapshot{{
		ID: 1, Handle: "gpu", Backend: llmpool.BackendOllama, URL: srv.URL, Enabled: true, NumCtx: 45056,
		Models: []llmpool.ModelSnapshot{{Name: "qwen3.5:latest", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true, ContextWindow: 45056}}},
	}})

	// 88 KB prompt + 4096 output must fit into 45056 tokens and must not be
	// counted twice when NewClientStructuredForPrompt and msgs carry the same text.
	bigText := strings.Repeat("a", 88*1024)
	cli, err := NewClientStructuredForPrompt("qwen3.5:latest", json.RawMessage(`{"type":"object"}`), len(bigText), 4096)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []*schema.Message{schema.UserMessage(bigText)}
	if got := cli.routeRequest(msgs).PromptBytes; got != len(bigText) {
		t.Fatalf("PromptBytes = %d, want %d (no double counting)", got, len(bigText))
	}
	if _, err := cli.Generate(context.Background(), msgs); err != nil {
		t.Fatalf("88KB prompt must fit into 45056-token window, got %v", err)
	}
}

func TestPooledClientStreamCountsSingleCall(t *testing.T) {
	srv, _ := ollamaStub(t, http.StatusOK, `{"message":{"role":"assistant","content":"hi"},"done":true}`+"\n")
	p := withTestPool(t, []llmpool.ServerSnapshot{{
		ID: 1, Handle: "only", Backend: llmpool.BackendOllama, URL: srv.URL, Enabled: true,
		Models: []llmpool.ModelSnapshot{{Name: "m", Enabled: true}},
	}})

	cli, err := NewClientNoThink("m")
	if err != nil {
		t.Fatal(err)
	}
	sr, err := cli.Stream(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := sr.Recv(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	sr.Close()

	st := p.Status()
	if st.Totals.Calls != 1 || len(st.Events) != 1 {
		t.Fatalf("stream must count as exactly 1 call and 1 event, got calls=%d events=%d", st.Totals.Calls, len(st.Events))
	}
}

func TestPooledClientOpenAIBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": "from-openai"}}},
		})
	}))
	defer srv.Close()

	withTestPool(t, []llmpool.ServerSnapshot{{
		ID: 1, Handle: "vllm", Backend: llmpool.BackendOpenAI, URL: srv.URL, Secret: "tok", Enabled: true,
		Models: []llmpool.ModelSnapshot{{Name: "llama", Enabled: true, Capabilities: llmpool.Capabilities{Structured: true}}},
	}})

	cli, err := NewClientNoThink("llama")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cli.Ask(context.Background(), "", "ping")
	if err != nil || out != "from-openai" {
		t.Fatalf("Ask via OpenAI backend = %q, %v", out, err)
	}
}

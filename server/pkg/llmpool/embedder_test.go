package llmpool

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func embeddingSnapshot(urls ...string) *Snapshot {
	snap := &Snapshot{}
	for i, u := range urls {
		snap.Servers = append(snap.Servers, ServerSnapshot{
			ID: uint64(i + 1), Handle: fmt.Sprintf("emb-%d", i+1),
			Backend: BackendOllama, URL: u, Priority: 100 * (i + 1), Enabled: true,
			Models: []ModelSnapshot{{
				ID: uint64(10 + i), ServerID: uint64(i + 1), Name: "nomic-embed-text", Enabled: true,
				Capabilities: Capabilities{Embedding: true},
			}},
		})
	}
	return snap
}

func TestSelectorSeparatesEmbeddingFromChat(t *testing.T) {
	p := New()
	p.ApplySnapshot(embeddingSnapshot("http://a:11434"))

	// эмбеддинг-маршрут выбирает embedding-модель
	l, err := p.Acquire(t.Context(), RouteRequest{Model: "nomic-embed-text", NeedsEmbedding: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l.Release(nil)

	// чатовый маршрут отклоняет embedding-модель
	if err := p.CheckRoute(RouteRequest{Model: "nomic-embed-text"}); err == nil {
		t.Fatal("chat route must reject embedding-only model")
	}

	// эмбеддинг-маршрут отклоняет чатовую модель
	snap := testSnapshot()
	p.ApplySnapshot(snap)
	if err := p.CheckRoute(RouteRequest{Model: "qwen3.5:latest", NeedsEmbedding: true}); err == nil {
		t.Fatal("embedding route must reject chat-only model")
	} else if !strings.Contains(err.Error(), "embeddings") {
		t.Fatalf("reason must name embeddings: %v", err)
	}
}

func TestEmbedderFailoverBetweenServers(t *testing.T) {
	var firstCalls, secondCalls atomic.Int32

	// первый сервер падает, второй отвечает
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstCalls.Add(1)
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer down.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondCalls.Add(1)
		fmt.Fprint(w, `{"embedding":[0.1,0.2,0.3]}`)
	}))
	defer up.Close()

	p := New()
	p.ApplySnapshot(embeddingSnapshot(down.URL, up.URL))

	e := &Embedder{Pool: p, ModelName: "nomic-embed-text"}
	vec, err := e.Embed("текст запроса")
	if err != nil {
		t.Fatalf("failover must reach the second server: %v", err)
	}
	if len(vec) != 3 || vec[0] != 0.1 {
		t.Fatalf("vec = %v", vec)
	}
	if firstCalls.Load() == 0 || secondCalls.Load() == 0 {
		t.Fatalf("both servers must be tried: first=%d second=%d", firstCalls.Load(), secondCalls.Load())
	}
}

func TestEmbedderOpenAIBackend(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		fmt.Fprint(w, `{"data":[{"embedding":[1,2]}],"usage":{"prompt_tokens":3}}`)
	}))
	defer srv.Close()

	p := New()
	p.ApplySnapshot(&Snapshot{Servers: []ServerSnapshot{{
		ID: 1, Handle: "oai", Backend: BackendOpenAI, URL: srv.URL, Enabled: true,
		Secret: "sk-test",
		Models: []ModelSnapshot{{
			ID: 10, ServerID: 1, Name: "nomic-embed-text", Enabled: true,
			Capabilities: Capabilities{Embedding: true},
		}},
	}}})

	e := &Embedder{Pool: p, ModelName: "nomic-embed-text"}
	vec, err := e.Embed("текст")
	if err != nil {
		t.Fatal(err)
	}
	if len(vec) != 2 || vec[1] != 2 {
		t.Fatalf("vec = %v", vec)
	}
	if gotPath != "/v1/embeddings" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("auth = %q", gotAuth)
	}
}

func TestEmbedderNoEmbeddingModelInPool(t *testing.T) {
	snap := testSnapshot()
	// модель с таким именем есть, но без capability Embedding — отказ по
	// несовпадению возможностей
	snap.Servers[0].Models = append(snap.Servers[0].Models, ModelSnapshot{
		ID: 11, ServerID: 1, Name: "nomic-embed-text", Enabled: true,
	})
	p := New()
	p.ApplySnapshot(snap)

	e := &Embedder{Pool: p, ModelName: "nomic-embed-text"}
	if _, err := e.Embed("x"); err == nil {
		t.Fatal("want error when the pool has no embedding model")
	} else if !strings.Contains(err.Error(), "embeddings") {
		t.Fatalf("reason must name capability mismatch: %v", err)
	}
}

func TestEmbedderModelStamp(t *testing.T) {
	e := &Embedder{ModelName: "nomic-embed-text"}
	if e.Model() != "nomic-embed-text" {
		t.Fatalf("Model() = %q", e.Model())
	}
}

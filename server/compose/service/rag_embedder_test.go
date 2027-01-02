package service

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/rag"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
)

func chatOnlySnapshot() *llmpool.Snapshot {
	return &llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{{
		ID: 1, Handle: "chat", Backend: llmpool.BackendOllama, URL: "http://ollama:11434", Enabled: true,
		Models: []llmpool.ModelSnapshot{{
			ID: 10, ServerID: 1, Name: "qwen3:8b", Enabled: true,
			Capabilities: llmpool.Capabilities{Tools: true},
		}},
	}}}
}

func embeddingSnapshotOne() *llmpool.Snapshot {
	return &llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{{
		ID: 1, Handle: "emb", Backend: llmpool.BackendOllama, URL: "http://ollama:11434", Enabled: true,
		Models: []llmpool.ModelSnapshot{{
			ID: 10, ServerID: 1, Name: "nomic-embed-text", Enabled: true,
			Capabilities: llmpool.Capabilities{Embedding: true},
		}},
	}}}
}

func TestEffectiveRAGEmbedderEmptyPoolFallsBack(t *testing.T) {
	pool := llmpool.New()
	pool.ApplySnapshot(&llmpool.Snapshot{})

	got := EffectiveRAGEmbedder(pool)
	if _, ok := got.(*rag.Embedder); !ok {
		t.Fatalf("empty pool must keep the direct Ollama embedder, got %T", got)
	}
}

func TestEffectiveRAGEmbedderChatOnlyPoolFallsBack(t *testing.T) {
	pool := llmpool.New()
	pool.ApplySnapshot(chatOnlySnapshot())

	if got := EffectiveRAGEmbedder(pool); func() bool { _, ok := got.(*rag.Embedder); return !ok }() {
		t.Fatalf("pool without embedding model must fall back to direct Ollama, got %T", EffectiveRAGEmbedder(pool))
	}
}

func TestEffectiveRAGEmbedderUsesPool(t *testing.T) {
	pool := llmpool.New()
	pool.ApplySnapshot(embeddingSnapshotOne())

	got, ok := EffectiveRAGEmbedder(pool).(*llmpool.Embedder)
	if !ok {
		t.Fatalf("pool with embedding model must route through the pool, got %T", got)
	}
	if got.ModelName != "nomic-embed-text" {
		t.Fatalf("ModelName = %q", got.ModelName)
	}
}

func TestEffectiveEmbedModelFromSettings(t *testing.T) {
	orig := systemService.CurrentSettings.AI.EmbedModel
	t.Cleanup(func() { systemService.CurrentSettings.AI.EmbedModel = orig })

	systemService.CurrentSettings.AI.EmbedModel = ""
	if m := EffectiveEmbedModel(); m != DefaultEmbedModel {
		t.Fatalf("default = %q", m)
	}
	systemService.CurrentSettings.AI.EmbedModel = "custom-embed"
	if m := EffectiveEmbedModel(); m != "custom-embed" {
		t.Fatalf("settings = %q", m)
	}

	pool := llmpool.New()
	pool.ApplySnapshot(&llmpool.Snapshot{Servers: []llmpool.ServerSnapshot{{
		ID: 1, Handle: "emb", Backend: llmpool.BackendOllama, URL: "http://ollama:11434", Enabled: true,
		Models: []llmpool.ModelSnapshot{{
			ID: 10, ServerID: 1, Name: "custom-embed", Enabled: true,
			Capabilities: llmpool.Capabilities{Embedding: true},
		}},
	}}})
	got, ok := EffectiveRAGEmbedder(pool).(*llmpool.Embedder)
	if !ok || got.ModelName != "custom-embed" {
		t.Fatalf("pool embedder must follow the setting, got %v (%v)", got, ok)
	}
}

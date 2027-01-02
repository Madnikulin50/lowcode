package aiworker

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/rag"
)

// Сквозной сценарий работника с документом (add-ai-workers, задача 9.1,
// автоматизированный вариант стендового сценария): администратор создаёт
// работника из шаблона, загружает документ, документ индексируется,
// пользователь вызывает работника и получает ответ с цитатой, в журнале
// появляется запись со всеми атрибутами.

func TestEndToEndWorkerWithDocument(t *testing.T) {
	ctx := context.Background()

	// администратор создаёт работника из шаблона «сметчик»
	def, err := NewFromTemplate("estimator", "estimator-1")
	if err != nil {
		t.Fatal(err)
	}
	if def.LicenseKey() != "estimator" {
		t.Fatalf("license key = %q", def.LicenseKey())
	}
	// администратор разрешает вызов в namespace «Стройка» (id 42)
	def.Namespaces = []string{"42"}

	// библиотека документов: загрузка и индексация
	store, err := rag.NewStore(filepath.Join(t.TempDir(), "rag.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	embed := &fakeEmbedder{model: "nomic-embed-text"}
	ix := &Indexer{
		Meta:    newMemMetaStore(),
		Content: newMemContentStore(),
		NewIndex: func(workerID uint64) KnowledgeIndex {
			return NewRAGKnowledgeIndex(store, workerID)
		},
		Embedder: func(context.Context) (KnowledgeEmbedder, error) { return embed, nil },
	}
	meta, err := ix.Enqueue(ctx, def.ID, "прайс.txt", "text/plain",
		[]byte("бетон b25 — 4800 руб/м3, арматура a500 — 62000 руб/т"))
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := ix.ProcessOne(ctx); !processed || err != nil {
		t.Fatalf("process: %v %v", processed, err)
	}
	if got := mustStatus(t, ix, meta.ID); got.Status != DocStatusReady || got.EmbedModel != "nomic-embed-text" {
		t.Fatalf("doc status = %+v", got)
	}

	// пользователь вызывает работника: модель «находит» ответ с цитатой
	const cited = "По прайс.txt (фрагмент 1): бетон B25 — 4800 ₽/м³."
	journal := &memJournal{}
	src := &memSource{defs: map[string]*Definition{def.Handle: defP(def)}}
	runner := &Runner{
		Source:  src,
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: journal,
		Agent: func(_ context.Context, cfg aiagent.AgentConfig, input string, _ map[string]interface{}) *aiagent.AgentResult {
			// промпт работника несёт standing-правило о недоверенных блоках
			if !strings.Contains(cfg.SystemPrompt, "<data>") {
				t.Errorf("system prompt misses the data rule: %q", cfg.SystemPrompt)
			}
			return &aiagent.AgentResult{
				Success: true, Output: cited, Model: "main", LLMCalls: 1,
				PromptTokens: 120, CompletionTokens: 30,
			}
		},
	}
	res, err := runner.Run(ctx, Request{
		Handle: def.Handle,
		Input:  "Сколько стоит бетон B25?",
		Caller: Caller{UserID: 7, NamespaceID: 42, NamespaceSlug: "stroyka"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent.Output != cited || !strings.Contains(res.Agent.Output, "прайс.txt") {
		t.Fatalf("answer without citation: %q", res.Agent.Output)
	}

	// запись журнала: пользователь, работник, запрос, модель, токены
	rec := journal.last()
	if rec.Status != StatusDone || rec.UserID != 7 || rec.NamespaceID != 42 {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Handle != "estimator-1" || rec.Name == "" || rec.Request == "" {
		t.Fatalf("subject/request not stamped: %+v", rec)
	}
	if rec.Model != "main" || rec.TokensIn != 120 || rec.TokensOut != 30 || rec.LLMCalls != 1 {
		t.Fatalf("cost not recorded: %+v", rec)
	}
}

func defP(d Definition) *Definition { return &d }

func mustStatus(t *testing.T, ix *Indexer, id uint64) *DocMeta {
	t.Helper()
	m, err := ix.Meta.Get(context.Background(), id)
	if err != nil || m == nil {
		t.Fatalf("meta %d: %v", id, err)
	}
	return m
}

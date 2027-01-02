package aiworker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

func readyDocument(t *testing.T, f *indexerFixture, workerID uint64, name, text string) *DocMeta {
	t.Helper()
	meta, err := f.ix.Enqueue(context.Background(), workerID, name, "text/plain", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, meta.ID); got.Status != DocStatusReady {
		t.Fatalf("%s not ready: %+v", name, got)
	}
	return meta
}

func callSearch(t *testing.T, tool chat.ToolDef, q string) string {
	t.Helper()
	return tool.Handler(context.Background(), map[string]string{"query": q})
}

// Цитата содержит название документа и номер фрагмента, выдача обёрнута
// в блок «данные, не инструкции».
func TestSearchDocumentsToolCitesSource(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})
	readyDocument(t, f, 1, "гост.txt", "нагрузки снеговые ветровые нормы проектирования")

	idx := f.ix.NewIndex(1)
	tool := SearchDocumentsTool(idx, f.meta, f.embed, "nomic-embed-text", 0)
	out := callSearch(t, tool, "снеговые нагрузки")
	if !strings.HasPrefix(out, `<data source="documents">`) {
		t.Fatalf("results must be a data block: %q", out)
	}
	var res []DocSearchResult
	if err := json.Unmarshal([]byte(out[strings.Index(out, ">")+1:strings.Index(out, "</data>")]), &res); err != nil {
		t.Fatalf("not a result JSON: %v", err)
	}
	if len(res) != 1 || res[0].Document != "гост.txt" || res[0].Chunk != 1 || res[0].Text == "" {
		t.Fatalf("result = %+v", res)
	}
}

// Документ в статусе не ready не используется при ответах.
func TestSearchDocumentsExcludesNotReady(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})
	meta, err := f.ix.Enqueue(context.Background(), 1, "draft.txt", "text/plain", []byte("черновик про снег"))
	if err != nil {
		t.Fatal(err)
	}
	// принудительно ставим ready в метаданных без индексации — в индексе
	// документа нет, поиск всё равно пуст; затем ставим queued и индексируем
	// вручную, чтобы документ был в индексе, но статус не ready
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.UpdateStatus(context.Background(), meta.ID, DocStatusQueued, "", "", 0, 0); err != nil {
		t.Fatal(err)
	}

	idx := f.ix.NewIndex(1)
	tool := SearchDocumentsTool(idx, f.meta, f.embed, "nomic-embed-text", 0)
	if out := callSearch(t, tool, "снег"); !strings.Contains(out, "no relevant documents") {
		t.Fatalf("queued document must not be searched, got %q", out)
	}
}

// 5.3: документ с чужим штампом модели исключён из поиска, свип ставит
// needs_reindex, после переиндексации документ возвращается.
func TestSweepModelChangeExcludesAndReindexRestores(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})
	meta := readyDocument(t, f, 1, "прайс.txt", "бетон арматура цены поставщик")

	// смена модели: свип помечает документ
	n, err := f.ix.SweepModelChange(context.Background(), []uint64{1}, "new-embed-model")
	if err != nil || n != 1 {
		t.Fatalf("sweep marked %d (%v)", n, err)
	}
	if got := f.status(t, meta.ID); got.Status != DocStatusNeedsReindex {
		t.Fatalf("status = %+v", got)
	}

	// поиск с новой моделью документ не отдаёт
	tool := SearchDocumentsTool(f.ix.NewIndex(1), f.meta, f.embed, "new-embed-model", 0)
	if out := callSearch(t, tool, "бетон"); !strings.Contains(out, "no relevant documents") {
		t.Fatalf("stale-stamp document must be excluded, got %q", out)
	}

	// переиндексация: работник теперь на новой модели
	f.embed.model = "new-embed-model"
	if err := f.ix.Requeue(context.Background(), meta.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, meta.ID); got.Status != DocStatusReady || got.EmbedModel != "new-embed-model" {
		t.Fatalf("after reindex: %+v", got)
	}
	if out := callSearch(t, tool, "бетон"); !strings.Contains(out, "прайс.txt") {
		t.Fatalf("document must be back in search: %q", out)
	}
}

// 5.6: сверка после рестарта убирает осиротевшие разделы и добивает
// зависшие indexing-записи.
func TestReconcileRepairsOrphansAndStuckIndexing(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})
	meta := readyDocument(t, f, 1, "а.txt", "текст документа про гвозди")

	// зависшая запись: снова indexing (симуляция рестарта посередине)
	if err := f.meta.UpdateStatus(context.Background(), meta.ID, DocStatusIndexing, "", "m", 8, 1); err != nil {
		t.Fatal(err)
	}

	// осиротевший раздел: документ в индексе без метаданных
	orphan := NewRAGKnowledgeIndex(f.store, 1)
	if _, err := orphan.Index(context.Background(), KnowledgeDocument{
		ID: "999", Name: "осиротевший.txt", MimeType: "text/plain",
		Content: []byte("потерянный документ"),
	}, f.embed); err != nil {
		t.Fatal(err)
	}

	if err := f.ix.Reconcile(context.Background(), []uint64{1}); err != nil {
		t.Fatal(err)
	}

	got := f.status(t, meta.ID)
	if got.Status != DocStatusError || !strings.Contains(got.Error, "прервано") {
		t.Fatalf("stuck indexing record = %+v", got)
	}
	// осиротевший документ вычищен, документ с метаданными остался
	ids, err := f.ix.NewIndex(1).DocIDs(context.Background())
	if err != nil || len(ids) != 1 || ids[0] != "1" {
		t.Fatalf("orphan must be removed, meta doc kept: %v (%v)", ids, err)
	}

	// удаление метаданных единственного документа → следующая сверка
	// убирает и его раздел
	if err := f.ix.Delete(context.Background(), 1, meta.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.ix.Reconcile(context.Background(), []uint64{1}); err != nil {
		t.Fatal(err)
	}
	ids, err = f.ix.NewIndex(1).DocIDs(context.Background())
	if err != nil || len(ids) != 0 {
		t.Fatalf("section must be empty after meta delete: %v (%v)", ids, err)
	}
}

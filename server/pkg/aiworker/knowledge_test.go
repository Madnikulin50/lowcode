package aiworker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/rag"
)

// fakeEmbedder — детерминированный эмбеддер: вектор зависит от текста,
// поэтому похожие запросы находят свои фрагменты, а чужие — нет.
type fakeEmbedder struct {
	model string
	err   error
}

func (e *fakeEmbedder) Model() string { return e.model }

func (e *fakeEmbedder) Embed(text string) ([]float32, error) {
	if e.err != nil {
		return nil, e.err
	}
	vec := make([]float32, 8)
	for _, r := range []rune(text) {
		vec[int(r)%8]++
	}
	return vec, nil
}

func newTestIndex(t *testing.T, workerID uint64) *RAGKnowledgeIndex {
	t.Helper()
	store, err := rag.NewStore(filepath.Join(t.TempDir(), "rag.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return NewRAGKnowledgeIndex(store, workerID)
}

func indexTXT(t *testing.T, idx KnowledgeIndex, embed KnowledgeEmbedder, id, name, text string) *IndexOutcome {
	t.Helper()
	out, err := idx.Index(context.Background(), KnowledgeDocument{
		ID: id, Name: name, MimeType: "text/plain", Content: []byte(text),
	}, embed)
	if err != nil {
		t.Fatalf("index %s: %v", id, err)
	}
	return out
}

// Изоляция документов разных работников: «сметчик» не получает фрагменты
// «юриста», хотя оба раздела лежат в одном rag.Store.
func TestKnowledgeIndexIsolatesWorkers(t *testing.T) {
	store, err := rag.NewStore(filepath.Join(t.TempDir(), "rag.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	embed := &fakeEmbedder{model: "test-model"}
	jurist := NewRAGKnowledgeIndex(store, 1)
	estimator := NewRAGKnowledgeIndex(store, 2)

	indexTXT(t, jurist, embed, "101", "договор.txt", "стороны договора неустойка арбитраж")
	indexTXT(t, estimator, embed, "202", "прайс.txt", "бетон арматура кубометр прайс-лист")

	if jurist.Section() == estimator.Section() {
		t.Fatalf("sections must differ: %q", jurist.Section())
	}

	// запрос из мира договоров находит договорный документ
	q, _ := embed.Embed("неустойка по договору")
	hits, err := jurist.Search(context.Background(), q, 5)
	if err != nil || len(hits) == 0 {
		t.Fatalf("jurist search: %v %v", hits, err)
	}
	if hits[0].DocID != "101" || hits[0].DocName != "договор.txt" {
		t.Fatalf("jurist hit = %+v", hits[0])
	}

	// у сметчика — только его прайс
	hits, err = estimator.Search(context.Background(), q, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.DocID == "101" {
			t.Fatalf("fragment of worker 1 leaked to worker 2: %+v", h)
		}
	}
}

// Удаление документа убирает его из индекса полностью: ни документа, ни чанков.
func TestKnowledgeIndexRemoveDeletesEverything(t *testing.T) {
	idx := newTestIndex(t, 7)
	embed := &fakeEmbedder{model: "m"}
	indexTXT(t, idx, embed, "1", "а.txt", "первый документ про гвозди")
	indexTXT(t, idx, embed, "2", "б.txt", "второй документ про молотки")

	if err := idx.Remove(context.Background(), "1"); err != nil {
		t.Fatal(err)
	}

	q, _ := embed.Embed("гвозди")
	hits, err := idx.Search(context.Background(), q, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.DocID == "1" {
			t.Fatalf("removed document still searchable: %+v", h)
		}
	}
	if chunks, _ := idx.ChunkCount(context.Background()); chunks == 0 {
		t.Fatal("chunks of document 2 must remain")
	}
	ids, err := idx.DocIDs(context.Background())
	if err != nil || len(ids) != 1 || ids[0] != "2" {
		t.Fatalf("DocIDs = %v (%v)", ids, err)
	}
}

func TestKnowledgeIndexOutcomeCarriesModelStamp(t *testing.T) {
	idx := newTestIndex(t, 3)
	out := indexTXT(t, idx, &fakeEmbedder{model: "nomic-embed-text"}, "9", "гост.md", "нормы проекта")
	if out.Model != "nomic-embed-text" || out.Dim != 8 || out.Chunks == 0 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestAllowedDocumentFormat(t *testing.T) {
	for _, name := range []string{"a.pdf", "b.docx", "c.xlsx", "d.txt", "e.md", "E.MD"} {
		if !AllowedDocumentFormat(name, "") {
			t.Fatalf("%s must be allowed", name)
		}
	}
	if AllowedDocumentFormat("f.exe", "application/x-msdownload") {
		t.Fatal("exe must be rejected")
	}
	if AllowedDocumentFormat("g.html", "text/html") {
		t.Fatal("html is not in the worker library format list")
	}
	if AllowedDocumentFormat("noext", "application/octet-stream") {
		t.Fatal("unknown binary must be rejected")
	}
}

// blankPDF — минимальный валидный одностраничный PDF без текстового слоя:
// парсер отдаёт ParsedDocument.NeedsOCR. Xref-смещения считаются в коде.
func blankPDF() []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << >> >> >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xrefPos := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n", len(objs)+1)
	b.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return []byte(b.String())
}

func TestKnowledgeIndexRejectsOCRScans(t *testing.T) {
	idx := newTestIndex(t, 5)
	_, err := idx.Index(context.Background(), KnowledgeDocument{
		ID: "s", Name: "scan.pdf", MimeType: "application/pdf",
		Content: blankPDF(),
	}, &fakeEmbedder{model: "m"})
	if !errors.Is(err, ErrNeedsOCR) {
		t.Fatalf("err = %v, want ErrNeedsOCR", err)
	}
	if !strings.Contains(ErrNeedsOCR.Error(), "распознавание") {
		t.Fatalf("OCR reason must name the recognition: %q", ErrNeedsOCR.Error())
	}
}

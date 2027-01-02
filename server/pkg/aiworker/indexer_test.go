package aiworker

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/rag"
)

type memMetaStore struct {
	mu     sync.Mutex
	nextID uint64
	byID   map[uint64]*DocMeta
}

func newMemMetaStore() *memMetaStore {
	return &memMetaStore{byID: map[uint64]*DocMeta{}}
}

func (s *memMetaStore) Create(_ context.Context, m *DocMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	cp := *m
	cp.ID = s.nextID
	s.byID[cp.ID] = &cp
	*m = cp
	return nil
}

func (s *memMetaStore) UpdateStatus(_ context.Context, id uint64, status, errMsg, embedModel string, embedDim, chunks int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.byID[id]
	if !ok {
		return errors.New("not found")
	}
	m.Status, m.Error, m.EmbedModel, m.EmbedDim, m.Chunks = status, errMsg, embedModel, embedDim, chunks
	return nil
}

func (s *memMetaStore) Get(_ context.Context, id uint64) (*DocMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.byID[id]; ok {
		cp := *m
		return &cp, nil
	}
	return nil, nil
}

func (s *memMetaStore) List(_ context.Context, workerID uint64) ([]*DocMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*DocMeta
	for _, m := range s.byID {
		if m.WorkerID == workerID {
			cp := *m
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *memMetaStore) Delete(_ context.Context, id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
	return nil
}

type memContentStore struct {
	mu sync.Mutex
	by map[string][]byte
}

func newMemContentStore() *memContentStore { return &memContentStore{by: map[string][]byte{}} }

func (s *memContentStore) Save(_ context.Context, key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.by[key] = append([]byte(nil), data...)
	return nil
}

func (s *memContentStore) Load(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.by[key]; ok {
		return d, nil
	}
	return nil, errors.New("content not found")
}

func (s *memContentStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.by, key)
	return nil
}

// indexerFixture — индексер над временным rag.Store с поддельным эмбеддером.
type indexerFixture struct {
	ix      *Indexer
	meta    *memMetaStore
	content *memContentStore
	store   *rag.Store
	embed   *fakeEmbedder
}

func newIndexerFixture(t *testing.T, limits IndexLimits) *indexerFixture {
	t.Helper()
	store, err := rag.NewStore(filepath.Join(t.TempDir(), "rag.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f := &indexerFixture{
		meta:    newMemMetaStore(),
		content: newMemContentStore(),
		store:   store,
		embed:   &fakeEmbedder{model: "nomic-embed-text"},
	}
	f.ix = &Indexer{
		Meta:    f.meta,
		Content: f.content,
		NewIndex: func(workerID uint64) KnowledgeIndex {
			return NewRAGKnowledgeIndex(store, workerID)
		},
		Embedder: func(context.Context) (KnowledgeEmbedder, error) {
			if f.embed.err != nil {
				return nil, f.embed.err
			}
			return f.embed, nil
		},
		Limits: limits,
	}
	return f
}

func (f *indexerFixture) status(t *testing.T, id uint64) *DocMeta {
	t.Helper()
	m, err := f.meta.Get(context.Background(), id)
	if err != nil || m == nil {
		t.Fatalf("meta %d: %v", id, err)
	}
	return m
}

func TestIndexerEnqueueAndProcessReady(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})

	meta, err := f.ix.Enqueue(context.Background(), 1, "гост.md", "text/markdown", []byte("нормы проектирования зданий"))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Status != DocStatusQueued || meta.ID == 0 {
		t.Fatalf("meta = %+v", meta)
	}
	if processed, err := f.ix.ProcessOne(context.Background()); !processed || err != nil {
		t.Fatalf("processed=%v err=%v", processed, err)
	}

	got := f.status(t, meta.ID)
	if got.Status != DocStatusReady || got.Error != "" {
		t.Fatalf("status = %+v", got)
	}
	if got.EmbedModel != "nomic-embed-text" || got.EmbedDim != 8 || got.Chunks == 0 {
		t.Fatalf("stamp not recorded: %+v", got)
	}
	if f.ix.Len() != 0 {
		t.Fatal("queue must drain")
	}
}

func TestIndexerRejectsBadUploads(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{MaxDocBytes: 16})

	if _, err := f.ix.Enqueue(context.Background(), 1, "virus.exe", "application/x-msdownload", []byte("MZ")); err == nil {
		t.Fatal("unsupported format must be rejected")
	} else if !strings.Contains(err.Error(), "поддерживаются") {
		t.Fatalf("reason must list supported formats: %v", err)
	}

	if _, err := f.ix.Enqueue(context.Background(), 1, "big.txt", "text/plain", []byte(strings.Repeat("x", 100))); err == nil {
		t.Fatal("oversize file must be rejected")
	}

	f.embed.err = errors.New("ollama down")
	if _, err := f.ix.Enqueue(context.Background(), 1, "a.txt", "text/plain", []byte("ok")); err == nil {
		t.Fatal("unavailable embedding model must reject the upload")
	} else if !strings.Contains(err.Error(), "эмбеддинг") {
		t.Fatalf("reason must name the embedding model: %v", err)
	}
}

func TestIndexerMarksErrorsWithReason(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})

	// скан без текстового слоя
	meta, err := f.ix.Enqueue(context.Background(), 1, "scan.pdf", "application/pdf", blankPDF())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := f.status(t, meta.ID)
	if got.Status != DocStatusError || !strings.Contains(got.Error, "текстового слоя") {
		t.Fatalf("OCR status = %+v", got)
	}

	// сбой эмбеддера в середине индексации: загрузка проходит, модель
	// отваливается до обработки очереди
	meta2, err := f.ix.Enqueue(context.Background(), 1, "b.txt", "text/plain", []byte("нормальный текст"))
	if err != nil {
		t.Fatal(err)
	}
	f.embed.err = errors.New("gpu overheated")
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.embed.err = nil
	got = f.status(t, meta2.ID)
	if got.Status != DocStatusError || !strings.Contains(got.Error, "gpu overheated") {
		t.Fatalf("embed failure status = %+v", got)
	}
}

func TestIndexerRequeueAfterError(t *testing.T) {
	// сначала ломаем эмбеддер, чтобы документ ушёл в error
	f := newIndexerFixture(t, IndexLimits{})
	meta, err := f.ix.Enqueue(context.Background(), 1, "ok.txt", "text/plain", []byte("текст"))
	if err != nil {
		t.Fatal(err)
	}
	f.embed.err = errors.New("down")
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.status(t, meta.ID).Status != DocStatusError {
		t.Fatal("want error status")
	}

	// модель восстановилась — переиндексация приводит документ в ready
	f.embed.err = nil
	if err := f.ix.Requeue(context.Background(), meta.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, meta.ID); got.Status != DocStatusReady || got.Chunks == 0 {
		t.Fatalf("requeue status = %+v", got)
	}
}

func TestIndexerChunkLimit(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{MaxChunksPerWorker: 1})
	meta, err := f.ix.Enqueue(context.Background(), 1, "big.txt", "text/plain",
		[]byte(strings.Repeat("слово ", 200)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := f.status(t, meta.ID)
	if got.Status != DocStatusError || !strings.Contains(got.Error, "лимит чанков") {
		t.Fatalf("limit status = %+v", got)
	}
}

func TestIndexerDeleteRemovesAll(t *testing.T) {
	f := newIndexerFixture(t, IndexLimits{})
	meta, err := f.ix.Enqueue(context.Background(), 9, "doc.txt", "text/plain", []byte("содержимое"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := f.ix.Delete(context.Background(), 9, meta.ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.meta.Get(context.Background(), meta.ID); m != nil {
		t.Fatal("meta must be gone")
	}
	if _, err := f.content.Load(context.Background(), ContentKey(9, meta.ID)); err == nil {
		t.Fatal("content must be gone")
	}
	ids, err := NewRAGKnowledgeIndex(f.store, 9).DocIDs(context.Background())
	if err != nil || len(ids) != 0 {
		t.Fatalf("index leftovers: %v (%v)", ids, err)
	}
}

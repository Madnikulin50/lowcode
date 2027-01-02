package aiworker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/rag"
)

// Статусы документа в библиотеке работника.
const (
	DocStatusQueued       = "queued"
	DocStatusIndexing     = "indexing"
	DocStatusReady        = "ready"
	DocStatusError        = "error"
	DocStatusNeedsReindex = "needs_reindex"
)

// ErrDocFormat — неподдерживаемый формат документа.
var ErrDocFormat = errors.New("unsupported document format")

// ErrNeedsOCR — документ без текстового слоя: требуется распознавание.
var ErrNeedsOCR = errors.New("нет текстового слоя, требуется распознавание")

// TextEmbedder — эмбеддинг текста. *rag.Embedder и пул-эмбеддер (5.2a)
// удовлетворяют этому интерфейсу.
type TextEmbedder interface {
	Embed(text string) ([]float32, error)
}

// KnowledgeEmbedder — эмбеддер с штампом модели: документ хранит модель и
// размерность вектора, при смене модели требуется переиндексация (5.3).
type KnowledgeEmbedder interface {
	TextEmbedder
	Model() string
}

// KnowledgeDocument — исходный файл на индексацию.
type KnowledgeDocument struct {
	ID       string
	Name     string
	MimeType string
	Content  []byte
}

// KnowledgeHit — найденный фрагмент с оценкой близости.
type KnowledgeHit struct {
	DocID      string
	DocName    string
	ChunkID    string
	ChunkIndex int
	Text       string
	Score      float64
}

// IndexOutcome — итог индексации для SQL-метаданных документа.
type IndexOutcome struct {
	Chunks int
	Dim    int
	Model  string
}

// KnowledgeIndex — индекс знаний одного работника. Реализация хранит
// документы в разделе "aiworker:<workerID>" общего rag.Store (data/rag.db),
// поэтому база знаний v1 рассчитана на один узел — как и существующий RAG.
// Интерфейс прячет хранилище, чтобы позже заменить перебор векторов на ANN
// или внешний индекс без изменения остальных частей.
type KnowledgeIndex interface {
	// Section — имя раздела хранилища ("aiworker:<workerID>").
	Section() string

	// Index разбирает документ, чанкует и складывает в индекс одной
	// транзакцией: падение между шагами не оставляет полуиндексированного
	// документа. NeedsOCR — ошибка с ErrNeedsOCR.
	Index(ctx context.Context, doc KnowledgeDocument, embed KnowledgeEmbedder) (*IndexOutcome, error)

	// Remove полностью убирает документ: документ, чанки и векторы.
	Remove(ctx context.Context, docID string) error

	// Search ищет ближайшие фрагменты по вектору запроса.
	Search(ctx context.Context, embedding []float32, topK int) ([]KnowledgeHit, error)

	// ChunkCount — число чанков в разделе (для лимита на работника).
	ChunkCount(ctx context.Context) (int, error)

	// DocIDs — список ID документов раздела (для фоновой сверки, 5.6).
	DocIDs(ctx context.Context) ([]string, error)
}

// KnowledgeSection — имя раздела rag.Store работника.
func KnowledgeSection(workerID uint64) string {
	return fmt.Sprintf("aiworker:%d", workerID)
}

const (
	knowledgeChunkSize    = 512
	knowledgeChunkOverlap = 64
)

// Поддерживаемые форматы библиотеки работника (spec ai-worker-knowledge):
// PDF, DOCX, XLSX, TXT и Markdown. Иначе ветка по умолчанию rag.ParseDocument
// приняла бы почти любой файл.
var knowledgeDocKinds = map[string]bool{
	"txt":  true,
	"docx": true,
	"pdf":  true,
	"xlsx": true,
}

// AllowedDocumentFormat сообщает, принимает ли библиотека файл с таким
// именем и MIME-типом. Markdown определяется по расширению .md.
func AllowedDocumentFormat(name, mimeType string) bool {
	kind := rag.DetectKind(name, mimeType)
	if kind == "" {
		return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), ".md")
	}
	return knowledgeDocKinds[kind]
}

// RAGKnowledgeIndex — KnowledgeIndex поверх rag.Store.
type RAGKnowledgeIndex struct {
	store   *rag.Store
	worker  uint64
	section string
}

func NewRAGKnowledgeIndex(store *rag.Store, workerID uint64) *RAGKnowledgeIndex {
	return &RAGKnowledgeIndex{store: store, worker: workerID, section: KnowledgeSection(workerID)}
}

func (i *RAGKnowledgeIndex) Section() string { return i.section }

func (i *RAGKnowledgeIndex) Index(_ context.Context, doc KnowledgeDocument, embed KnowledgeEmbedder) (*IndexOutcome, error) {
	parsed, err := rag.ParseDocument(doc.Content, doc.Name, doc.MimeType)
	if err != nil {
		return nil, fmt.Errorf("разбор документа: %w", err)
	}
	if parsed.NeedsOCR {
		return nil, ErrNeedsOCR
	}

	texts := rag.ChunkText(parsed.Text, knowledgeChunkSize, knowledgeChunkOverlap)
	chunks := make([]rag.Chunk, 0, len(texts))
	dim := 0
	for n, text := range texts {
		vec, err := embed.Embed(text)
		if err != nil {
			return nil, fmt.Errorf("эмбеддинг фрагмента %d: %w", n, err)
		}
		if dim == 0 {
			dim = len(vec)
		}
		chunks = append(chunks, rag.Chunk{
			ID:         fmt.Sprintf("%s:%d", doc.ID, n),
			DocID:      doc.ID,
			Text:       text,
			Embedding:  vec,
			ChunkIndex: n,
		})
	}

	rd := rag.Document{
		ID:        doc.ID,
		Namespace: i.section,
		Name:      doc.Name,
		Size:      int64(len(doc.Content)),
	}
	if err := i.store.PutDocumentWithChunks(rd, chunks); err != nil {
		return nil, fmt.Errorf("запись в индекс: %w", err)
	}
	return &IndexOutcome{Chunks: len(chunks), Dim: dim, Model: embed.Model()}, nil
}

func (i *RAGKnowledgeIndex) Remove(_ context.Context, docID string) error {
	return i.store.DeleteDocument(i.section, docID)
}

func (i *RAGKnowledgeIndex) Search(_ context.Context, embedding []float32, topK int) ([]KnowledgeHit, error) {
	if topK <= 0 {
		topK = 5
	}
	results, err := i.store.Search(i.section, embedding, topK)
	if err != nil {
		return nil, err
	}
	docs := map[string]string{}
	hits := make([]KnowledgeHit, 0, len(results))
	for _, r := range results {
		name, ok := docs[r.Chunk.DocID]
		if !ok {
			if d, err := i.store.GetDocument(i.section, r.Chunk.DocID); err == nil && d != nil {
				name = d.Name
			}
			docs[r.Chunk.DocID] = name
		}
		hits = append(hits, KnowledgeHit{
			DocID:      r.Chunk.DocID,
			DocName:    name,
			ChunkID:    r.Chunk.ID,
			ChunkIndex: r.Chunk.ChunkIndex,
			Text:       r.Chunk.Text,
			Score:      r.Score,
		})
	}
	return hits, nil
}

func (i *RAGKnowledgeIndex) ChunkCount(_ context.Context) (int, error) {
	docs, err := i.store.ListDocuments(i.section)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, d := range docs {
		chunks, err := i.store.GetChunks(i.section, d.ID)
		if err != nil {
			return 0, err
		}
		total += len(chunks)
	}
	return total, nil
}

func (i *RAGKnowledgeIndex) DocIDs(_ context.Context) ([]string, error) {
	docs, err := i.store.ListDocuments(i.section)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.ID)
	}
	return out, nil
}

var _ KnowledgeIndex = (*RAGKnowledgeIndex)(nil)

package aiworker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// DocMeta — метаданные документа библиотеки работника, как их видит
// aiworker. Реализация хранилища — SQL-адаптер в system (aiworker про SQL
// не знает).
type DocMeta struct {
	ID       uint64
	WorkerID uint64
	Name     string
	MimeType string
	Size     int64
	Status   string
	Error    string

	EmbedModel string
	EmbedDim   int
	Chunks     int
}

// DocMetaStore — хранилище метаданных документов.
type DocMetaStore interface {
	Create(ctx context.Context, meta *DocMeta) error
	UpdateStatus(ctx context.Context, id uint64, status, errMsg, embedModel string, embedDim, chunks int) error
	Get(ctx context.Context, id uint64) (*DocMeta, error)
	List(ctx context.Context, workerID uint64) ([]*DocMeta, error)
	Delete(ctx context.Context, id uint64) error
}

// DocContentStore — исходные файлы документов. Исходник нужен только для
// (пере)индексации; вызывающему пользователю он не выдаётся.
type DocContentStore interface {
	Save(ctx context.Context, key string, data []byte) error
	Load(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// ContentKey — ключ исходника документа в хранилище содержимого.
func ContentKey(workerID, docID uint64) string {
	return fmt.Sprintf("%d/%d", workerID, docID)
}

// IndexLimits — ограничения библиотеки документов (настройки платформы).
type IndexLimits struct {
	// MaxDocBytes — максимальный размер загружаемого файла; <= 0 — дефолт.
	MaxDocBytes int64

	// MaxChunksPerWorker — потолок чанков на работника; <= 0 — дефолт.
	MaxChunksPerWorker int
}

const (
	defaultMaxDocBytes        = 20 << 20 // 20 МБ
	defaultMaxChunksPerWorker = 5000
)

func (l IndexLimits) maxDocBytes() int64 {
	if l.MaxDocBytes <= 0 {
		return defaultMaxDocBytes
	}
	return l.MaxDocBytes
}

func (l IndexLimits) maxChunksPerWorker() int {
	if l.MaxChunksPerWorker <= 0 {
		return defaultMaxChunksPerWorker
	}
	return l.MaxChunksPerWorker
}

// EmbedderSource разрешает эмбеддер на момент операции: модель могли сменить
// между загрузкой и индексацией. Ошибка разрешения означает, что модель
// эмбеддингов недоступна — загрузку отклоняем (spec ai-worker-knowledge).
type EmbedderSource func(ctx context.Context) (KnowledgeEmbedder, error)

// Indexer — очередь асинхронной индексации документов работников.
// Порядок гарантий (см. design.md, риски): сначала запись в индекс, затем
// статус ready; удаление в обратном порядке.
type Indexer struct {
	Meta    DocMetaStore
	Content DocContentStore

	// NewIndex — фабрика индексов разделов по ID работника.
	NewIndex func(workerID uint64) KnowledgeIndex

	// Embedder — разрешение эмбеддера на момент операции.
	Embedder EmbedderSource

	Limits IndexLimits

	// Now — для тестов; nil — time.Now.
	Now func() time.Time

	mu    sync.Mutex
	queue []uint64
}

func (ix *Indexer) now() time.Time {
	if ix.Now != nil {
		return ix.Now()
	}
	return time.Now()
}

// Enqueue принимает файл в библиотеку работника: проверяет формат, размер и
// доступность модели эмбеддингов, кладёт исходник в хранилище содержимого,
// создаёт метаданные со статусом queued и ставит документ в очередь.
// Нарушения — ошибка, загрузка отклоняется с указанием причины.
func (ix *Indexer) Enqueue(ctx context.Context, workerID uint64, name, mimeType string, data []byte) (*DocMeta, error) {
	if !AllowedDocumentFormat(name, mimeType) {
		return nil, fmt.Errorf("%w: %s (поддерживаются PDF, DOCX, XLSX, TXT и Markdown)", ErrDocFormat, name)
	}
	if int64(len(data)) > ix.Limits.maxDocBytes() {
		return nil, fmt.Errorf("файл слишком большой: %d байт, лимит %d", len(data), ix.Limits.maxDocBytes())
	}
	embed, err := ix.Embedder(ctx)
	if err != nil {
		return nil, fmt.Errorf("модель эмбеддингов недоступна: %w", err)
	}
	if embed == nil {
		return nil, errors.New("модель эмбеддингов не настроена")
	}

	meta := &DocMeta{
		WorkerID: workerID,
		Name:     name,
		MimeType: mimeType,
		Size:     int64(len(data)),
		Status:   DocStatusQueued,
	}
	if err := ix.Meta.Create(ctx, meta); err != nil {
		return nil, fmt.Errorf("запись метаданных: %w", err)
	}

	key := ContentKey(workerID, meta.ID)
	if err := ix.Content.Save(ctx, key, data); err != nil {
		_ = ix.Meta.Delete(ctx, meta.ID)
		return nil, fmt.Errorf("сохранение файла: %w", err)
	}

	ix.mu.Lock()
	ix.queue = append(ix.queue, meta.ID)
	ix.mu.Unlock()
	return meta, nil
}

// Requeue ставит существующий документ в очередь повторно (переиндексация).
func (ix *Indexer) Requeue(ctx context.Context, docID uint64) error {
	meta, err := ix.Meta.Get(ctx, docID)
	if err != nil {
		return err
	}
	if meta == nil {
		return fmt.Errorf("документ %d не найден", docID)
	}
	if err := ix.Meta.UpdateStatus(ctx, docID, DocStatusQueued, "", "", 0, 0); err != nil {
		return err
	}
	ix.mu.Lock()
	ix.queue = append(ix.queue, docID)
	ix.mu.Unlock()
	return nil
}

// Len — число документов в очереди.
func (ix *Indexer) Len() int {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return len(ix.queue)
}

// Dequeue снимает один документ с очереди (0, false — пусто).
func (ix *Indexer) Dequeue() (uint64, bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if len(ix.queue) == 0 {
		return 0, false
	}
	id := ix.queue[0]
	ix.queue = ix.queue[1:]
	return id, true
}

// ProcessOne индексирует один документ из очереди. Горутина-исполнитель
// (Start) вызывает её в цикле; тесты — для детерминизма напрямую.
func (ix *Indexer) ProcessOne(ctx context.Context) (bool, error) {
	id, ok := ix.Dequeue()
	if !ok {
		return false, nil
	}
	return true, ix.Process(ctx, id)
}

// Process индексирует конкретный документ, независимо от очереди: разбор,
// чанкование, эмбеддинг, запись в индекс и только затем статус ready. Любой
// сбой — статус error с причиной; скан без текстового слоя — та же причина
// «нет текстового слоя, требуется распознавание».
func (ix *Indexer) Process(ctx context.Context, id uint64) error {
	meta, err := ix.Meta.Get(ctx, id)
	if err != nil {
		return err
	}
	if meta == nil {
		return fmt.Errorf("документ %d не найден", id)
	}
	if meta.Status != DocStatusQueued && meta.Status != DocStatusNeedsReindex {
		return nil
	}
	if err := ix.Meta.UpdateStatus(ctx, id, DocStatusIndexing, "", "", 0, 0); err != nil {
		return err
	}

	fail := func(cause error) error {
		reason := cause.Error()
		if errors.Is(cause, ErrNeedsOCR) {
			reason = ErrNeedsOCR.Error()
		}
		if uerr := ix.Meta.UpdateStatus(ctx, id, DocStatusError, reason, "", 0, 0); uerr != nil {
			return uerr
		}
		return nil
	}

	key := ContentKey(meta.WorkerID, id)
	data, err := ix.Content.Load(ctx, key)
	if err != nil {
		return fail(fmt.Errorf("загрузка файла: %w", err))
	}
	embed, err := ix.Embedder(ctx)
	if err != nil {
		return fail(fmt.Errorf("модель эмбеддингов недоступна: %w", err))
	}

	index := ix.NewIndex(meta.WorkerID)
	if limit := ix.Limits.maxChunksPerWorker(); limit > 0 {
		existing, err := index.ChunkCount(ctx)
		if err != nil {
			return fail(fmt.Errorf("подсчёт чанков: %w", err))
		}
		// грубая оценка сверху: текст чуть больше исходника, чанк 512
		maxChunks := len(data)/knowledgeChunkSize + 2
		if meta.Status != DocStatusNeedsReindex && existing+maxChunks > limit {
			return fail(fmt.Errorf("превышен лимит чанков на работника: уже %d из %d", existing, limit))
		}
	}

	outcome, err := index.Index(ctx, KnowledgeDocument{
		ID:       fmt.Sprint(id),
		Name:     meta.Name,
		MimeType: meta.MimeType,
		Content:  data,
	}, embed)
	if err != nil {
		return fail(err)
	}

	// индекс записан целиком — только теперь документ готов
	if err := ix.Meta.UpdateStatus(ctx, id, DocStatusReady, "", outcome.Model, outcome.Dim, outcome.Chunks); err != nil {
		return err
	}
	return nil
}

// Delete убирает документ из библиотеки полностью: сначала метаданные и
// исходник, затем индекс — обратный порядок индексации, чтобы документ не
// остался «висячим» в выдаче при падении между шагами (фоновая сверка 5.6
// добирает осиротевшие разделы).
func (ix *Indexer) Delete(ctx context.Context, workerID, id uint64) error {
	if err := ix.Meta.Delete(ctx, id); err != nil {
		return err
	}
	if err := ix.Content.Delete(ctx, ContentKey(workerID, id)); err != nil {
		return err
	}
	return ix.NewIndex(workerID).Remove(ctx, fmt.Sprint(id))
}

// Start — горутина исполнителя: индексирует очередь, пока контекст жив.
func (ix *Indexer) Start(ctx context.Context) {
	for {
		processed, err := ix.ProcessOne(ctx)
		if err != nil {
			// причина уже в статусе документа; очередь идёт дальше
		}
		if !processed {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

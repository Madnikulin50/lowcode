package service

import (
	"context"

	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// DefaultAiWorkerIndexer — очередь индексации документов библиотеки
// работников. Конструируется на загрузке приложения (нужны rag.Store и
// эмбеддер); nil — загрузка документов отклоняется.
var DefaultAiWorkerIndexer *aiworker.Indexer

// AiWorkerDocMetaStore — aiworker.DocMetaStore поверх хранилища системы;
// конструируется на загрузке приложения вместе с DefaultAiWorkerIndexer.
func AiWorkerDocMetaStore(s store.Storer) aiworker.DocMetaStore {
	return aiWorkerDocMetaAdapter{store: s}
}

// aiWorkerDocMetaAdapter — aiworker.DocMetaStore поверх хранилища системы.
type aiWorkerDocMetaAdapter struct{ store store.Storer }

func (a aiWorkerDocMetaAdapter) Create(ctx context.Context, m *aiworker.DocMeta) error {
	rec := aiWorkerDocToType(m)
	if err := store.CreateAiWorkerDocument(ctx, a.store, rec); err != nil {
		return err
	}
	*m = *aiWorkerDocFromType(rec)
	return nil
}

func (a aiWorkerDocMetaAdapter) UpdateStatus(ctx context.Context, id uint64, status, errMsg, embedModel string, embedDim, chunks int) error {
	rec, err := store.LookupAiWorkerDocumentByID(ctx, a.store, id)
	if err != nil {
		return err
	}
	if rec == nil {
		return errors.NotFound("document not found")
	}
	rec.Status, rec.Error, rec.EmbedModel, rec.EmbedDim, rec.Chunks = status, errMsg, embedModel, embedDim, chunks
	return store.UpdateAiWorkerDocument(ctx, a.store, rec)
}

func (a aiWorkerDocMetaAdapter) Get(ctx context.Context, id uint64) (*aiworker.DocMeta, error) {
	rec, err := store.LookupAiWorkerDocumentByID(ctx, a.store, id)
	if err != nil || rec == nil {
		return nil, err
	}
	return aiWorkerDocFromType(rec), nil
}

func (a aiWorkerDocMetaAdapter) List(ctx context.Context, workerID uint64) ([]*aiworker.DocMeta, error) {
	set, _, err := store.SearchAiWorkerDocuments(ctx, a.store, types.AiWorkerDocumentFilter{WorkerID: workerID})
	if err != nil {
		return nil, err
	}
	out := make([]*aiworker.DocMeta, 0, len(set))
	for _, rec := range set {
		out = append(out, aiWorkerDocFromType(rec))
	}
	return out, nil
}

func (a aiWorkerDocMetaAdapter) Delete(ctx context.Context, id uint64) error {
	return store.DeleteAiWorkerDocumentByID(ctx, a.store, id)
}

func aiWorkerDocToType(m *aiworker.DocMeta) *types.AiWorkerDocument {
	return &types.AiWorkerDocument{
		ID:         m.ID,
		WorkerID:   m.WorkerID,
		Name:       m.Name,
		MimeType:   m.MimeType,
		Size:       m.Size,
		Status:     m.Status,
		Error:      m.Error,
		EmbedModel: m.EmbedModel,
		EmbedDim:   m.EmbedDim,
		Chunks:     m.Chunks,
	}
}

func aiWorkerDocFromType(rec *types.AiWorkerDocument) *aiworker.DocMeta {
	return &aiworker.DocMeta{
		ID:         rec.ID,
		WorkerID:   rec.WorkerID,
		Name:       rec.Name,
		MimeType:   rec.MimeType,
		Size:       rec.Size,
		Status:     rec.Status,
		Error:      rec.Error,
		EmbedModel: rec.EmbedModel,
		EmbedDim:   rec.EmbedDim,
		Chunks:     rec.Chunks,
	}
}

// AiWorkerDocument — загрузка, список, удаление и переиндексация документов
// библиотеки работника. Все операции требуют права управления работником;
// вызывающему пользователю исходный файл не выдаётся.
type AiWorkerDocument struct {
	store   store.Storer
	ac      *accessControl
	indexer func() *aiworker.Indexer
}

func AiWorkerDocuments() *AiWorkerDocument {
	return &AiWorkerDocument{
		store:   DefaultStore,
		ac:      DefaultAccessControl,
		indexer: func() *aiworker.Indexer { return DefaultAiWorkerIndexer },
	}
}

func (svc AiWorkerDocument) indexerOrErr() (*aiworker.Indexer, error) {
	ix := svc.indexer()
	if ix == nil {
		return nil, errors.Internal("база знаний работников недоступна (индексация не настроена)")
	}
	return ix, nil
}

// canManage проверяет право update на работника; без него документы не
// показываются и не меняются (spec ai-worker-knowledge).
func (svc AiWorkerDocument) canManage(ctx context.Context, workerID uint64) (*types.AiWorker, error) {
	worker, err := store.LookupAiWorkerByID(ctx, svc.store, workerID)
	if err != nil {
		return nil, err
	}
	if worker == nil || worker.ID == 0 {
		return nil, errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanUpdateAiWorker(ctx, worker) {
		return nil, errors.Unauthorized("нет права управления этим работником")
	}
	return worker, nil
}

// Upload принимает файл в библиотеку работника и ставит его в очередь
// индексации. Отклоняет неподдерживаемый формат, превышение лимита и
// недоступность модели эмбеддингов — с указанием причины.
func (svc AiWorkerDocument) Upload(ctx context.Context, workerID uint64, name, mimeType string, data []byte) (*types.AiWorkerDocument, error) {
	if _, err := svc.canManage(ctx, workerID); err != nil {
		return nil, err
	}
	ix, err := svc.indexerOrErr()
	if err != nil {
		return nil, err
	}
	meta, err := ix.Enqueue(ctx, workerID, name, mimeType, data)
	if err != nil {
		return nil, errors.InvalidData("%v", err)
	}
	return aiWorkerDocToType(meta), nil
}

// List возвращает документы библиотеки работника со статусами индексации.
func (svc AiWorkerDocument) List(ctx context.Context, workerID uint64) (types.AiWorkerDocumentSet, error) {
	if _, err := svc.canManage(ctx, workerID); err != nil {
		return nil, err
	}
	set, _, err := store.SearchAiWorkerDocuments(ctx, svc.store, types.AiWorkerDocumentFilter{WorkerID: workerID})
	if set == nil {
		set = types.AiWorkerDocumentSet{}
	}
	return set, err
}

// Delete убирает документ полностью: метаданные, исходник и индекс.
func (svc AiWorkerDocument) Delete(ctx context.Context, workerID, documentID uint64) error {
	if _, err := svc.canManage(ctx, workerID); err != nil {
		return err
	}
	ix, err := svc.indexerOrErr()
	if err != nil {
		return err
	}
	return ix.Delete(ctx, workerID, documentID)
}

// Reindex ставит документ в очередь повторной индексации.
func (svc AiWorkerDocument) Reindex(ctx context.Context, workerID, documentID uint64) error {
	if _, err := svc.canManage(ctx, workerID); err != nil {
		return err
	}
	ix, err := svc.indexerOrErr()
	if err != nil {
		return err
	}
	return ix.Requeue(ctx, documentID)
}

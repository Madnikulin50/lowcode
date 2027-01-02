package rest

import (
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
	"github.com/madnikulin50/lowcode/server/system/service"
)

// Hand-written REST for the AI worker document library (see
// system/service/ai_worker_document.go and
// openspec/changes/add-ai-workers/specs/ai-worker-knowledge).
//
//	GET    /ai-workers/{workerID}/documents
//	POST   /ai-workers/{workerID}/documents          (multipart file)
//	DELETE /ai-workers/{workerID}/documents/{documentID}
//	POST   /ai-workers/{workerID}/documents/{documentID}/reindex
//
// Исходные файлы документов не выдаются: маршрута скачивания нет намеренно
// (spec ai-worker-knowledge, «Доступ к содержимому документов»).
func MountAiWorkerDocumentRoutes(r chi.Router) {
	h := aiWorkerDocumentHandlers{svc: service.DefaultAiWorkerDocuments}
	r.Route("/ai-workers/{workerID}/documents", func(r chi.Router) {
		r.Get("/", h.list)
		r.Post("/", h.upload)
		r.Delete("/{documentID}", h.delete)
		r.Post("/{documentID}/reindex", h.reindex)
	})
}

type aiWorkerDocumentHandlers struct {
	svc *service.AiWorkerDocument
}

func (h aiWorkerDocumentHandlers) list(w http.ResponseWriter, r *http.Request) {
	set, err := h.svc.List(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]interface{}{"set": set})
}

func (h aiWorkerDocumentHandlers) upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		api.Send(w, r, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		api.Send(w, r, err)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<20))
	if err != nil {
		api.Send(w, r, err)
		return
	}

	doc, err := h.svc.Upload(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID")), header.Filename, header.Header.Get("Content-Type"), data)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, doc)
}

func (h aiWorkerDocumentHandlers) delete(w http.ResponseWriter, r *http.Request) {
	err := h.svc.Delete(r.Context(),
		payload.ParseUint64(chi.URLParam(r, "workerID")),
		payload.ParseUint64(chi.URLParam(r, "documentID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]bool{"deleted": true})
}

func (h aiWorkerDocumentHandlers) reindex(w http.ResponseWriter, r *http.Request) {
	err := h.svc.Reindex(r.Context(),
		payload.ParseUint64(chi.URLParam(r, "workerID")),
		payload.ParseUint64(chi.URLParam(r, "documentID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]bool{"reindexed": true})
}

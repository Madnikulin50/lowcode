package rest

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/service"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// Hand-written REST for AI workers, pipelines and the run journal (see
// system/service/ai_worker*.go and openspec/changes/add-ai-workers).
//
//	GET    /ai-workers
//	POST   /ai-workers
//	GET    /ai-workers/templates             встроенные шаблоны (только чтение)
//	GET    /ai-workers/{workerID}
//	PUT    /ai-workers/{workerID}
//	DELETE /ai-workers/{workerID}
//	POST   /ai-workers/{workerID}/enable
//	POST   /ai-workers/{workerID}/disable
//	POST   /ai-workers/{workerID}/call            {input}
//	GET    /ai-worker-pipelines
//	POST   /ai-worker-pipelines
//	GET    /ai-worker-pipelines/{pipelineID}
//	PUT    /ai-worker-pipelines/{pipelineID}
//	DELETE /ai-worker-pipelines/{pipelineID}
//	POST   /ai-worker-pipelines/{pipelineID}/enable
//	POST   /ai-worker-pipelines/{pipelineID}/disable
//	POST   /ai-worker-pipelines/{pipelineID}/start {topic}
//	GET    /ai-worker-runs                        (scope=mine|all, фильтры)
//	GET    /ai-worker-runs/stats                  (право чтения аудита)
//	GET    /ai-worker-runs/{runID}
//	POST   /ai-worker-runs/{runID}/cancel
//
// Записи журнала неизменяемы: операций правки нет намеренно.
func MountAiWorkerRoutes(r chi.Router) {
	h := aiWorkerHandlers{}
	r.Route("/ai-workers", func(r chi.Router) {
		r.Get("/", h.listWorkers)
		r.Post("/", h.createWorker)
		r.Get("/templates", h.listTemplates)
		r.Route("/{workerID}", func(r chi.Router) {
			r.Get("/", h.readWorker)
			r.Put("/", h.updateWorker)
			r.Delete("/", h.deleteWorker)
			r.Post("/enable", h.setWorkerEnabled(true))
			r.Post("/disable", h.setWorkerEnabled(false))
			r.Post("/call", h.callWorker)
		})
	})
	r.Route("/ai-worker-pipelines", func(r chi.Router) {
		r.Get("/", h.listPipelines)
		r.Post("/", h.createPipeline)
		r.Route("/{pipelineID}", func(r chi.Router) {
			r.Get("/", h.readPipeline)
			r.Put("/", h.updatePipeline)
			r.Delete("/", h.deletePipeline)
			r.Post("/enable", h.setPipelineEnabled(true))
			r.Post("/disable", h.setPipelineEnabled(false))
			r.Post("/start", h.startPipeline)
		})
	})
	r.Route("/ai-worker-runs", func(r chi.Router) {
		r.Get("/stats", h.runStats)
		r.Get("/{runID}", h.readRun)
		r.Post("/{runID}/cancel", h.cancelRun)
	})
	// список без параметров — после /stats и /{runID} chi всё равно
	// маршрутизирует точный путь
	r.Get("/ai-worker-runs", h.listRuns)
}

type aiWorkerHandlers struct{}

// callerFromRequest собирает вызывающего: identity из ctx, slug namespace из
// хранилища (лицензия работников работает по slug).
func callerFromRequest(r *http.Request, s store.Storer, namespaceID uint64) aiworker.Caller {
	c := aiworker.Caller{NamespaceID: namespaceID}
	if id := auth.GetIdentityFromContext(r.Context()); id != nil && id.Valid() {
		c.UserID = id.Identity()
	}
	if namespaceID != 0 && s != nil {
		if ns, err := store.LookupComposeNamespaceByID(r.Context(), s, namespaceID); err == nil && ns != nil {
			c.NamespaceSlug = ns.Slug
		}
	}
	return c
}

// --- работники ---

func (aiWorkerHandlers) listWorkers(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultAiWorkers.List(r.Context(), types.AiWorkerFilter{
		Query:       r.URL.Query().Get("query"),
		TemplateKey: r.URL.Query().Get("templateKey"),
		Deleted:     filter.StateExcluded,
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]interface{}{"set": set})
}

// listTemplates отдаёт встроенные шаблоны работников (только для чтения) для
// выбора при создании работника. Промпты шаблонов — стартовые тексты, которые
// администратор всё равно правит после создания, поэтому они не секреты.
func (aiWorkerHandlers) listTemplates(w http.ResponseWriter, r *http.Request) {
	list, err := aiworker.Templates()
	if err != nil {
		api.Send(w, r, err)
		return
	}
	set := make([]map[string]interface{}, 0, len(list))
	for _, tpl := range list {
		set = append(set, map[string]interface{}{
			"key":          tpl.Key,
			"name":         tpl.Name,
			"description":  tpl.Description,
			"role":         tpl.Role,
			"model":        tpl.Model,
			"maxSteps":     tpl.MaxSteps,
			"tools":        map[string]interface{}{"documents": tpl.Tools.Documents, "webSearch": tpl.Tools.WebSearch},
			"systemPrompt": tpl.Prompt,
		})
	}
	api.Send(w, r, map[string]interface{}{"set": set})
}

func (aiWorkerHandlers) createWorker(w http.ResponseWriter, r *http.Request) {
	var in service.AiWorkerInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	worker, err := service.DefaultAiWorkers.Create(r.Context(), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, worker)
}

func (aiWorkerHandlers) readWorker(w http.ResponseWriter, r *http.Request) {
	worker, err := service.DefaultAiWorkers.FindByID(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, worker)
}

func (aiWorkerHandlers) updateWorker(w http.ResponseWriter, r *http.Request) {
	var in service.AiWorkerInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	worker, err := service.DefaultAiWorkers.Update(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID")), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, worker)
}

func (aiWorkerHandlers) deleteWorker(w http.ResponseWriter, r *http.Request) {
	if err := service.DefaultAiWorkers.Delete(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID"))); err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]bool{"deleted": true})
}

func (aiWorkerHandlers) setWorkerEnabled(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		worker, err := service.DefaultAiWorkers.SetEnabled(r.Context(), payload.ParseUint64(chi.URLParam(r, "workerID")), enabled)
		if err != nil {
			api.Send(w, r, err)
			return
		}
		api.Send(w, r, worker)
	}
}

// callWorker запускает работника и ждёт итога: запуски работников короткие,
// конвейеры запускаются отдельным маршрутом асинхронно.
func (aiWorkerHandlers) callWorker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Input       string `json:"input"`
		NamespaceID uint64 `json:"namespaceID,string"`
	}
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	if service.DefaultAiWorkerRunner == nil {
		api.Send(w, r, errors.Internal("рантайм работников не настроен"))
		return
	}
	res, err := service.DefaultAiWorkerRunner.Run(r.Context(), aiworker.Request{
		Handle: chi.URLParam(r, "workerID"),
		Input:  in.Input,
		Caller: callerFromRequest(r, service.DefaultStore, in.NamespaceID),
	})
	if err != nil {
		api.Send(w, r, aiWorkerCallError(err))
		return
	}
	runRec, _ := service.DefaultAiWorkerRuns.Find(r.Context(), res.Record.ID)
	api.Send(w, r, map[string]interface{}{
		"run":    runRec,
		"result": res.Agent,
	})
}

// aiWorkerCallError превращает отказ запуска в понятный ответ с кодом.
func aiWorkerCallError(err error) error {
	if code := aiworker.DenyCodeOf(err); code != "" {
		return errors.Unauthorized("вызов отклонён (%s): %v", code, err)
	}
	return err
}

// --- конвейеры ---

func (aiWorkerHandlers) listPipelines(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultAiWorkerPipelines.List(r.Context(), types.AiWorkerPipelineFilter{
		Query:   r.URL.Query().Get("query"),
		Deleted: filter.StateExcluded,
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]interface{}{"set": set})
}

func (aiWorkerHandlers) createPipeline(w http.ResponseWriter, r *http.Request) {
	var in service.AiWorkerPipelineInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	p, err := service.DefaultAiWorkerPipelines.Create(r.Context(), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, p)
}

func (h aiWorkerHandlers) readPipeline(w http.ResponseWriter, r *http.Request) {
	p, err := service.DefaultAiWorkerPipelines.FindByID(r.Context(), payload.ParseUint64(chi.URLParam(r, "pipelineID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	// отдаём также доменное определение с handle шагов
	domain, _ := service.DefaultAiWorkerPipelines.ToDomain(r.Context(), p)
	api.Send(w, r, map[string]interface{}{
		"pipeline": p,
		"steps":    domain.Steps,
	})
}

func (aiWorkerHandlers) updatePipeline(w http.ResponseWriter, r *http.Request) {
	var in service.AiWorkerPipelineInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	p, err := service.DefaultAiWorkerPipelines.Update(r.Context(), payload.ParseUint64(chi.URLParam(r, "pipelineID")), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, p)
}

func (aiWorkerHandlers) deletePipeline(w http.ResponseWriter, r *http.Request) {
	if err := service.DefaultAiWorkerPipelines.Delete(r.Context(), payload.ParseUint64(chi.URLParam(r, "pipelineID"))); err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]bool{"deleted": true})
}

func (aiWorkerHandlers) setPipelineEnabled(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := service.DefaultAiWorkerPipelines.SetEnabled(r.Context(), payload.ParseUint64(chi.URLParam(r, "pipelineID")), enabled)
		if err != nil {
			api.Send(w, r, err)
			return
		}
		api.Send(w, r, p)
	}
}

// startPipeline запускает конвейер асинхронно и сразу возвращает ID записи;
// клиент опрашивает GET /ai-worker-runs/{id}.
func (aiWorkerHandlers) startPipeline(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Topic       string `json:"topic"`
		NamespaceID uint64 `json:"namespaceID,string"`
	}
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	if service.DefaultAiWorkerManager == nil {
		api.Send(w, r, errors.Internal("рантайм конвейеров не настроен"))
		return
	}
	p, err := service.DefaultAiWorkerPipelines.FindByID(r.Context(), payload.ParseUint64(chi.URLParam(r, "pipelineID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	domain, err := service.DefaultAiWorkerPipelines.ToDomain(r.Context(), p)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	id, err := service.DefaultAiWorkerManager.Start(r.Context(), domain, in.Topic, callerFromRequest(r, service.DefaultStore, in.NamespaceID))
	if err != nil {
		api.Send(w, r, aiWorkerCallError(err))
		return
	}
	api.Send(w, r, map[string]interface{}{"runID": strconv.FormatUint(id, 10)})
}

// --- журнал запусков ---

// listRuns: по умолчанию — свои записи верхнего уровня (scope=mine); чужие
// записи и шаги конвейеров строками не идут. scope=all требует права чтения
// аудита (7.2, D11).
func (aiWorkerHandlers) listRuns(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := auth.GetIdentityFromContext(ctx)
	if id == nil || !id.Valid() {
		api.Send(w, r, errors.Unauthorized("требуется аутентификация"))
		return
	}

	f := types.AiWorkerRunFilter{}
	q := r.URL.Query()
	if v := q.Get("namespaceID"); v != "" {
		f.NamespaceID = payload.ParseUint64(v)
	}
	if v := q.Get("subject"); v != "" {
		// subject — handle работника или конвейера; журнал хранит SubjectID
		if wrk, err := store.LookupAiWorkerByHandle(r.Context(), service.DefaultStore, aiworker.NormalizeHandle(v)); err == nil && wrk != nil {
			f.SubjectID = wrk.ID
		} else if pl, err := store.LookupAiWorkerPipelineByHandle(r.Context(), service.DefaultStore, aiworker.NormalizeHandle(v)); err == nil && pl != nil {
			f.SubjectID = pl.ID
		} else {
			api.Send(w, r, errors.NotFound("работник или конвейер не найден"))
			return
		}
	}
	f.Status = q.Get("status")
	f.Kind = q.Get("kind")
	f.TopLevel = true
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = &t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Until = &t
		}
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 32); err == nil && n > 0 && n <= 200 {
			f.Limit = uint(n)
		}
	}

	if q.Get("scope") == "all" {
		if service.DefaultAccessControl == nil || !service.DefaultAccessControl.CanReadAiWorkerRuns(ctx) {
			api.Send(w, r, errors.Unauthorized("нет права чтения журнала всех запусков"))
			return
		}
	} else {
		f.UserID = id.Identity()
	}

	set, _, err := service.DefaultAiWorkerRuns.List(ctx, f)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	if set == nil {
		set = types.AiWorkerRunSet{}
	}
	api.Send(w, r, map[string]interface{}{"set": set})
}

// readRun: владелец видит свою запись; чужая отвечает как несуществующая.
// Шаги конвейера прилагаются к записи запуска.
func (aiWorkerHandlers) readRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := auth.GetIdentityFromContext(ctx)
	if id == nil || !id.Valid() {
		api.Send(w, r, errors.Unauthorized("требуется аутентификация"))
		return
	}
	rec, err := service.DefaultAiWorkerRuns.Find(ctx, payload.ParseUint64(chi.URLParam(r, "runID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	isOwner := rec.UserID == id.Identity()
	isAuditor := service.DefaultAccessControl != nil && service.DefaultAccessControl.CanReadAiWorkerRuns(ctx)
	if !isOwner && !isAuditor {
		api.Send(w, r, errors.NotFound("запуск не найден"))
		return
	}

	out := map[string]interface{}{"run": rec}
	if rec.Kind == types.AiWorkerRunKindPipeline {
		steps, _, serr := service.DefaultAiWorkerRuns.List(ctx, types.AiWorkerRunFilter{
			ParentID: rec.ID,
			Kind:     types.AiWorkerRunKindPipelineStep,
		})
		if serr == nil {
			if steps == nil {
				steps = types.AiWorkerRunSet{}
			}
			out["steps"] = steps
		}
	}
	api.Send(w, r, out)
}

// cancelRun: отменить можно только свой запуск конвейера в работе (D11).
func (aiWorkerHandlers) cancelRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := auth.GetIdentityFromContext(ctx)
	if id == nil || !id.Valid() {
		api.Send(w, r, errors.Unauthorized("требуется аутентификация"))
		return
	}
	rec, err := service.DefaultAiWorkerRuns.Find(ctx, payload.ParseUint64(chi.URLParam(r, "runID")))
	if err != nil || rec.UserID != id.Identity() || rec.Kind != types.AiWorkerRunKindPipeline {
		api.Send(w, r, errors.NotFound("запуск не найден"))
		return
	}
	if rec.Status != aiworker.StatusRunning {
		api.Send(w, r, errors.InvalidData("отменить можно только выполняющийся запуск"))
		return
	}
	if service.DefaultAiWorkerManager == nil || !service.DefaultAiWorkerManager.Cancel(rec.ID) {
		// менеджер перезапустился и запись ещё «в работе» — сверка
		// при загрузке пометит её прерванной
		api.Send(w, r, errors.NotFound("запуск не выполняется"))
		return
	}
	api.Send(w, r, map[string]bool{"cancelled": true})
}

func (aiWorkerHandlers) runStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if service.DefaultAccessControl == nil || !service.DefaultAccessControl.CanReadAiWorkerRuns(ctx) {
		api.Send(w, r, errors.Unauthorized("нет права чтения сводки расхода"))
		return
	}
	q := r.URL.Query()
	f := types.AiWorkerRunFilter{}
	if v := q.Get("subjectID"); v != "" {
		f.SubjectID = payload.ParseUint64(v)
	}
	if v := q.Get("userID"); v != "" {
		f.UserID = payload.ParseUint64(v)
	}
	if v := q.Get("namespaceID"); v != "" {
		f.NamespaceID = payload.ParseUint64(v)
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = &t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Until = &t
		}
	}
	stats, err := service.DefaultAiWorkerRuns.Stats(ctx, f)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]interface{}{"stats": stats})
}

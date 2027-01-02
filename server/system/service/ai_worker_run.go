package service

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// AiWorkerRun — журнал запусков работников и конвейеров: реализация
// aiworker.Journal (записи работников и шагов) и aiworker.PipelineJournal
// (записи запусков конвейеров), запросы для REST, очистка по сроку хранения
// и сводка расхода.
type AiWorkerRun struct {
	store store.Storer
	ac    *accessControl
}

func AiWorkerRuns() *AiWorkerRun {
	return &AiWorkerRun{store: DefaultStore, ac: DefaultAccessControl}
}

func runToType(r *aiworker.Record) *types.AiWorkerRun {
	kind := r.Kind
	if kind == "" {
		kind = types.AiWorkerRunKindWorker
	}
	tools, _ := json.Marshal(r.Tools)
	out := &types.AiWorkerRun{
		ID:            r.ID,
		ParentID:      r.ParentID,
		Kind:          kind,
		StepNo:        r.StepNo,
		UserID:        r.UserID,
		NamespaceID:   r.NamespaceID,
		SubjectID:     r.SubjectID,
		SubjectHandle: r.Handle,
		SubjectName:   r.Name,
		Status:        r.Status,
		DenyCode:      r.DenyCode,
		Request:       r.Request,
		Result:        r.Output,
		Error:         r.Error,
		Model:         r.Model,
		Fallback:      r.Fallback,
		LLMCalls:      r.LLMCalls,
		TokensIn:      r.TokensIn,
		TokensOut:     r.TokensOut,
		ToolsJSON:     string(tools),
	}
	if !r.StartedAt.IsZero() {
		t := r.StartedAt
		out.StartedAt = &t
	}
	if !r.FinishedAt.IsZero() {
		t := r.FinishedAt
		out.FinishedAt = &t
		out.DurationMs = r.FinishedAt.Sub(r.StartedAt).Milliseconds()
	}
	return out
}

func runFromType(rec *types.AiWorkerRun) *aiworker.Record {
	var tools []string
	_ = json.Unmarshal([]byte(rec.ToolsJSON), &tools)
	out := &aiworker.Record{
		ID:          rec.ID,
		ParentID:    rec.ParentID,
		Kind:        rec.Kind,
		StepNo:      rec.StepNo,
		SubjectID:   rec.SubjectID,
		UserID:      rec.UserID,
		NamespaceID: rec.NamespaceID,
		Handle:      rec.SubjectHandle,
		Name:        rec.SubjectName,
		Request:     rec.Request,
		Status:      rec.Status,
		DenyCode:    rec.DenyCode,
		Error:       rec.Error,
		Model:       rec.Model,
		Fallback:    rec.Fallback,
		LLMCalls:    rec.LLMCalls,
		TokensIn:    rec.TokensIn,
		TokensOut:   rec.TokensOut,
		Tools:       tools,
		Output:      rec.Result,
	}
	if rec.StartedAt != nil {
		out.StartedAt = *rec.StartedAt
	}
	if rec.FinishedAt != nil {
		out.FinishedAt = *rec.FinishedAt
	}
	return out
}

// BeginRun создаёт запись запуска работника или шага.
func (svc AiWorkerRun) BeginRun(ctx context.Context, r *aiworker.Record) error {
	rec := runToType(r)
	if err := store.CreateAiWorkerRun(ctx, svc.store, rec); err != nil {
		return err
	}
	r.ID = rec.ID
	return nil
}

// FinishRun дописывает итог записи.
func (svc AiWorkerRun) FinishRun(ctx context.Context, r *aiworker.Record) error {
	rec, err := store.LookupAiWorkerRunByID(ctx, svc.store, r.ID)
	if err != nil || rec == nil {
		return errors.NotFound("запись запуска не найдена")
	}
	fresh := runToType(r)
	fresh.ID = rec.ID
	fresh.CreatedAt = rec.CreatedAt
	return store.UpdateAiWorkerRun(ctx, svc.store, fresh)
}

// Begin создаёт запись запуска конвейера.
func (svc AiWorkerRun) BeginPipeline(ctx context.Context, r *aiworker.PipelineRun) error {
	rec := &types.AiWorkerRun{
		Kind:          types.AiWorkerRunKindPipeline,
		UserID:        r.UserID,
		NamespaceID:   r.NamespaceID,
		SubjectID:     r.PipelineID,
		SubjectHandle: r.PipelineHandle,
		SubjectName:   r.PipelineName,
		Request:       r.Topic,
		Status:        r.Status,
	}
	if !r.StartedAt.IsZero() {
		t := r.StartedAt
		rec.StartedAt = &t
	}
	if err := store.CreateAiWorkerRun(ctx, svc.store, rec); err != nil {
		return err
	}
	r.ID = rec.ID
	return nil
}

// Finish дописывает итог запуска конвейера.
func (svc AiWorkerRun) FinishPipeline(ctx context.Context, r *aiworker.PipelineRun) error {
	rec, err := store.LookupAiWorkerRunByID(ctx, svc.store, r.ID)
	if err != nil || rec == nil {
		return errors.NotFound("запись запуска не найдена")
	}
	rec.Status = r.Status
	rec.Error = r.Error
	rec.Result = r.Synthesis
	rec.TokensIn = r.TokensTotal
	if !r.FinishedAt.IsZero() {
		t := r.FinishedAt
		rec.FinishedAt = &t
		if rec.StartedAt != nil {
			rec.DurationMs = r.FinishedAt.Sub(*rec.StartedAt).Milliseconds()
		}
	}
	return store.UpdateAiWorkerRun(ctx, svc.store, rec)
}

// MarkInterrupted переводит незавершённые запуски конвейеров в failed с
// причиной «прервано» — после рестарта сервера гортин для их продолжения нет.
func (svc AiWorkerRun) MarkInterrupted(ctx context.Context) (int, error) {
	set, _, err := store.SearchAiWorkerRuns(ctx, svc.store, types.AiWorkerRunFilter{
		Kind:   types.AiWorkerRunKindPipeline,
		Status: aiworker.StatusRunning,
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range set {
		rec.Status = aiworker.StatusFailed
		rec.Error = "прервано: сервер перезапущен во время выполнения"
		if err := store.UpdateAiWorkerRun(ctx, svc.store, rec); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// aiWorkerRunJournal адаптирует сервис под aiworker.Journal (записи
// работников и шагов конвейеров).
type aiWorkerRunJournal struct{ *AiWorkerRun }

func (j aiWorkerRunJournal) Begin(ctx context.Context, r *aiworker.Record) error {
	return j.BeginRun(ctx, r)
}

func (j aiWorkerRunJournal) Finish(ctx context.Context, r *aiworker.Record) error {
	return j.FinishRun(ctx, r)
}

// aiWorkerPipelineJournal адаптирует сервис под aiworker.PipelineJournal.
type aiWorkerPipelineJournal struct{ *AiWorkerRun }

func (j aiWorkerPipelineJournal) Begin(ctx context.Context, r *aiworker.PipelineRun) error {
	return j.BeginPipeline(ctx, r)
}

func (j aiWorkerPipelineJournal) Finish(ctx context.Context, r *aiworker.PipelineRun) error {
	return j.FinishPipeline(ctx, r)
}

// Journal возвращает адаптер под aiworker.Journal.
func (svc AiWorkerRun) Journal() aiworker.Journal { return aiWorkerRunJournal{&svc} }

// PipelineJournal возвращает адаптер под aiworker.PipelineJournal.
func (svc AiWorkerRun) PipelineJournal() aiworker.PipelineJournal {
	return aiWorkerPipelineJournal{&svc}
}

// Find возвращает запись запуска; чужие записи не раскрываются (REST отвечает
// как для несуществующих).
func (svc AiWorkerRun) Find(ctx context.Context, id uint64) (*types.AiWorkerRun, error) {
	rec, err := store.LookupAiWorkerRunByID(ctx, svc.store, id)
	if err != nil || rec == nil {
		return nil, errors.NotFound("запуск не найден")
	}
	return rec, nil
}

// List отдаёт записи по фильтру с постраничностью.
func (svc AiWorkerRun) List(ctx context.Context, f types.AiWorkerRunFilter) (types.AiWorkerRunSet, types.AiWorkerRunFilter, error) {
	return store.SearchAiWorkerRuns(ctx, svc.store, f)
}

// Cleanup удаляет записи журнала старше срока хранения (в днях; <= 0 —
// ничего не делает). Удаляют записи только здесь и нигде в API.
func (svc AiWorkerRun) Cleanup(ctx context.Context, retentionDays int) (int, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	until := time.Now().AddDate(0, 0, -retentionDays)
	set, _, err := store.SearchAiWorkerRuns(ctx, svc.store, types.AiWorkerRunFilter{Until: &until})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range set {
		if err := store.DeleteAiWorkerRunByID(ctx, svc.store, rec.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// RunStat — строка сводки расхода (spec ai-worker-access-audit).
type RunStat struct {
	SubjectHandle string `json:"subjectHandle"`
	SubjectName   string `json:"subjectName,omitempty"`
	UserID        uint64 `json:"userID,string"`
	NamespaceID   uint64 `json:"namespaceID,string"`
	Runs          int    `json:"runs"`
	LLMCalls      int    `json:"llmCalls"`
	TokensIn      int    `json:"tokensIn"`
	TokensOut     int    `json:"tokensOut"`
}

// Stats агрегирует расход по записям журнала с разбивкой, заданной filter:
// SubjectID != 0 — по работникам, UserID != 0 — по пользователям,
// NamespaceID != 0 — по namespace. Возвращает общую сводку, если разбивка не
// задана.
func (svc AiWorkerRun) Stats(ctx context.Context, f types.AiWorkerRunFilter) ([]RunStat, error) {
	const pageSize = 1000
	f.Limit = pageSize
	// шаги конвейеров расход несут на записи запуска конвейера: сводка
	// считает записи верхнего уровня
	f.TopLevel = true

	agg := map[string]*RunStat{}
	for {
		set, out, err := store.SearchAiWorkerRuns(ctx, svc.store, f)
		if err != nil {
			return nil, err
		}
		for _, rec := range set {
			key := statKey(rec, f)
			st, ok := agg[key]
			if !ok {
				st = &RunStat{}
				agg[key] = st
			}
			applyStat(st, rec, f)
		}
		if len(set) < pageSize || out.NextPage == nil {
			break
		}
		f.PageCursor = out.NextPage
	}

	out := make([]RunStat, 0, len(agg))
	for _, st := range agg {
		out = append(out, *st)
	}
	return out, nil
}

func statKey(rec *types.AiWorkerRun, f types.AiWorkerRunFilter) string {
	// разбивка только по заявленному измерению; общая сводка — одна строка
	subject, user, ns := rec.SubjectHandle, rec.UserID, rec.NamespaceID
	if f.SubjectID == 0 && f.UserID == 0 && f.NamespaceID == 0 {
		return ""
	}
	if f.SubjectID == 0 {
		subject = ""
	}
	if f.UserID == 0 {
		user = 0
	}
	if f.NamespaceID == 0 {
		ns = 0
	}
	return subject + "|" + strconv.FormatUint(user, 10) + "|" + strconv.FormatUint(ns, 10)
}

func applyStat(st *RunStat, rec *types.AiWorkerRun, f types.AiWorkerRunFilter) {
	st.Runs++
	st.LLMCalls += rec.LLMCalls
	st.TokensIn += rec.TokensIn
	st.TokensOut += rec.TokensOut
	if f.SubjectID != 0 || (f.SubjectID == 0 && f.UserID == 0 && f.NamespaceID == 0) {
		st.SubjectHandle = rec.SubjectHandle
		st.SubjectName = rec.SubjectName
	}
	if f.UserID != 0 {
		st.UserID = rec.UserID
	}
	if f.NamespaceID != 0 {
		st.NamespaceID = rec.NamespaceID
	}
}

package service

import (
	"context"
	"encoding/json"

	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// AiWorkerPipelineInput — данные создания/правки конвейера. Шаги задаются
// handle работников; сервис разрешает их в ID для хранения.
type AiWorkerPipelineInput struct {
	Handle      string `json:"handle"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Steps       []struct {
		Worker      string `json:"worker"`
		Instruction string `json:"instruction,omitempty"`
	} `json:"steps"`
	StepPrompt      string `json:"stepPrompt"`
	SynthesisPrompt string `json:"synthesisPrompt"`
	SynthesisModel  string `json:"synthesisModel"`
	TokenBudget     int    `json:"tokenBudget"`
	Enabled         bool   `json:"enabled"`
}

// AiWorkerPipeline — сервис управления конвейерами работников.
type AiWorkerPipeline struct {
	store store.Storer
	ac    *accessControl
}

func AiWorkerPipelines() *AiWorkerPipeline {
	return &AiWorkerPipeline{store: DefaultStore, ac: DefaultAccessControl}
}

// stepsToDomain разворачивает сохранённые шаги (ID работников) в доменные
// шаги с handle.
func (svc AiWorkerPipeline) stepsToDomain(ctx context.Context, p *types.AiWorkerPipeline) (aiworker.Pipeline, error) {
	out := aiworker.Pipeline{
		ID:              p.ID,
		Handle:          p.Handle,
		Name:            p.Name,
		StepPrompt:      p.StepPrompt,
		SynthesisPrompt: p.SynthesisPrompt,
		SynthesisModel:  p.SynthesisModel,
		TokenBudget:     p.TokenBudget,
		Enabled:         p.Enabled,
	}
	if p.StepsJSON == "" {
		return out, nil
	}
	var steps []types.AiWorkerPipelineStep
	if err := json.Unmarshal([]byte(p.StepsJSON), &steps); err != nil {
		return out, errors.Internal("разбор шагов конвейера %q: %v", p.Handle, err)
	}
	for _, s := range steps {
		w, err := store.LookupAiWorkerByID(ctx, svc.store, s.WorkerID)
		if err != nil || w == nil {
			return out, errors.NotFound("шаг конвейера %q: работник %d не найден", p.Handle, s.WorkerID)
		}
		out.Steps = append(out.Steps, aiworker.PipelineStep{Worker: w.Handle, Instruction: s.Instruction})
	}
	return out, nil
}

// resolveSteps проверяет handle шагов и отдаёт их для хранения.
func (svc AiWorkerPipeline) resolveSteps(ctx context.Context, in *AiWorkerPipelineInput) ([]types.AiWorkerPipelineStep, error) {
	out := make([]types.AiWorkerPipelineStep, 0, len(in.Steps))
	for i, s := range in.Steps {
		w, err := store.LookupAiWorkerByHandle(ctx, svc.store, aiworker.NormalizeHandle(s.Worker))
		if err != nil || w == nil || w.ID == 0 {
			return nil, errors.NotFound("шаг %d: работник %q не найден", i+1, s.Worker)
		}
		out = append(out, types.AiWorkerPipelineStep{WorkerID: w.ID, Instruction: s.Instruction})
	}
	return out, nil
}

func (svc AiWorkerPipeline) List(ctx context.Context, filter types.AiWorkerPipelineFilter) (types.AiWorkerPipelineSet, error) {
	if svc.ac == nil || !svc.ac.CanSearchAiWorkerPipelines(ctx) {
		return nil, errors.Unauthorized("нет права на просмотр конвейеров")
	}
	set, _, err := store.SearchAiWorkerPipelines(ctx, svc.store, filter)
	if set == nil {
		set = types.AiWorkerPipelineSet{}
	}
	return set, err
}

func (svc AiWorkerPipeline) FindByID(ctx context.Context, id uint64) (*types.AiWorkerPipeline, error) {
	p, err := store.LookupAiWorkerPipelineByID(ctx, svc.store, id)
	if err != nil || p == nil {
		return nil, errors.NotFound("конвейер не найден")
	}
	if svc.ac == nil || !svc.ac.CanReadAiWorkerPipeline(ctx, p) {
		return nil, errors.Unauthorized("нет права на чтение конвейера")
	}
	return p, nil
}

// FindByHandle ищет конвейер по handle (для запусков из MCP и чата).
func (svc AiWorkerPipeline) FindByHandle(ctx context.Context, handle string) (*types.AiWorkerPipeline, error) {
	p, err := store.LookupAiWorkerPipelineByHandle(ctx, svc.store, aiworker.NormalizeHandle(handle))
	if err != nil || p == nil {
		return nil, errors.NotFound("конвейер не найден")
	}
	if svc.ac == nil || !svc.ac.CanCallAiWorkerPipeline(ctx, p) {
		return nil, errors.Unauthorized("нет права вызова конвейера")
	}
	return p, nil
}

func (svc AiWorkerPipeline) validate(ctx context.Context, in *AiWorkerPipelineInput, excludeID uint64) error {
	p := aiworker.Pipeline{
		Handle:          in.Handle,
		Name:            in.Name,
		StepPrompt:      in.StepPrompt,
		SynthesisPrompt: in.SynthesisPrompt,
		SynthesisModel:  in.SynthesisModel,
		TokenBudget:     in.TokenBudget,
		Enabled:         in.Enabled,
	}
	for _, s := range in.Steps {
		p.Steps = append(p.Steps, aiworker.PipelineStep{Worker: s.Worker, Instruction: s.Instruction})
	}
	if errs := p.Validate(0); len(errs) > 0 {
		return errors.InvalidData("%v", errs[0])
	}
	if svc.store != nil {
		existing, err := store.LookupAiWorkerPipelineByHandle(ctx, svc.store, aiworker.NormalizeHandle(in.Handle))
		if err == nil && existing != nil && existing.ID != excludeID {
			return errors.InvalidData("handle: конвейер с таким handle уже существует")
		}
	}
	return nil
}

func (svc AiWorkerPipeline) applyInput(ctx context.Context, p *types.AiWorkerPipeline, in *AiWorkerPipelineInput) error {
	steps, err := svc.resolveSteps(ctx, in)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	p.Handle = aiworker.NormalizeHandle(in.Handle)
	p.Name = in.Name
	p.Description = in.Description
	p.StepsJSON = string(raw)
	p.StepPrompt = in.StepPrompt
	p.SynthesisPrompt = in.SynthesisPrompt
	p.SynthesisModel = in.SynthesisModel
	p.TokenBudget = in.TokenBudget
	p.Enabled = in.Enabled
	return nil
}

func (svc AiWorkerPipeline) Create(ctx context.Context, in *AiWorkerPipelineInput) (p *types.AiWorkerPipeline, err error) {
	if svc.ac == nil || !svc.ac.CanCreateAiWorkerPipeline(ctx) {
		return nil, errors.Unauthorized("нет права на создание конвейеров")
	}
	if err := svc.validate(ctx, in, 0); err != nil {
		return nil, err
	}
	p = &types.AiWorkerPipeline{}
	if err := svc.applyInput(ctx, p, in); err != nil {
		return nil, err
	}
	return p, store.CreateAiWorkerPipeline(ctx, svc.store, p)
}

func (svc AiWorkerPipeline) Update(ctx context.Context, id uint64, in *AiWorkerPipelineInput) (p *types.AiWorkerPipeline, err error) {
	p, err = store.LookupAiWorkerPipelineByID(ctx, svc.store, id)
	if err != nil || p == nil {
		return nil, errors.NotFound("конвейер не найден")
	}
	if svc.ac == nil || !svc.ac.CanUpdateAiWorkerPipeline(ctx, p) {
		return nil, errors.Unauthorized("нет права на изменение конвейера")
	}
	if err := svc.validate(ctx, in, id); err != nil {
		return nil, err
	}
	if err := svc.applyInput(ctx, p, in); err != nil {
		return nil, err
	}
	return p, store.UpdateAiWorkerPipeline(ctx, svc.store, p)
}

func (svc AiWorkerPipeline) SetEnabled(ctx context.Context, id uint64, enabled bool) (p *types.AiWorkerPipeline, err error) {
	p, err = store.LookupAiWorkerPipelineByID(ctx, svc.store, id)
	if err != nil || p == nil {
		return nil, errors.NotFound("конвейер не найден")
	}
	if svc.ac == nil || !svc.ac.CanUpdateAiWorkerPipeline(ctx, p) {
		return nil, errors.Unauthorized("нет права на изменение конвейера")
	}
	p.Enabled = enabled
	return p, store.UpdateAiWorkerPipeline(ctx, svc.store, p)
}

func (svc AiWorkerPipeline) Delete(ctx context.Context, id uint64) error {
	p, err := store.LookupAiWorkerPipelineByID(ctx, svc.store, id)
	if err != nil || p == nil {
		return errors.NotFound("конвейер не найден")
	}
	if svc.ac == nil || !svc.ac.CanDeleteAiWorkerPipeline(ctx, p) {
		return errors.Unauthorized("нет права на удаление конвейера")
	}
	return store.DeleteAiWorkerPipeline(ctx, svc.store, p)
}

// ToDomain отдаёт доменное определение конвейера (для раннера/предпроверки).
func (svc AiWorkerPipeline) ToDomain(ctx context.Context, p *types.AiWorkerPipeline) (aiworker.Pipeline, error) {
	return svc.stepsToDomain(ctx, p)
}

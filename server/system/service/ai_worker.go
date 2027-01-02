package service

import (
	"context"
	"encoding/json"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// DefaultAiWorkerRunner / DefaultAiWorkerManager — рантайм запусков
// работников и конвейеров. Конструируются на загрузке приложения: ToolBuilder
// замыкается на compose-сервисы, поэтому wiring живёт выше system.
var (
	DefaultAiWorkerRunner  *aiworker.Runner
	DefaultAiWorkerManager *aiworker.Manager
)

// AiWorker — сервис управления ИИ-работниками: CRUD, включение и отключение.
type AiWorker struct {
	store     store.Storer
	ac        *accessControl
	actionlog actionlog.Recorder
}

func AiWorkers() *AiWorker {
	return &AiWorker{store: DefaultStore, ac: DefaultAccessControl, actionlog: DefaultActionlog}
}

// toAiWorkerDefinition превращает сохранённую запись в доменное определение.
func toAiWorkerDefinition(w *types.AiWorker) (def aiworker.Definition, err error) {
	def = aiworker.Definition{
		ID:           w.ID,
		Handle:       w.Handle,
		Name:         w.Name,
		Role:         w.Role,
		SystemPrompt: w.SystemPrompt,
		Model:        w.Model,
		Enabled:      w.Enabled,
		TemplateKey:  w.TemplateKey,
		MaxSteps:     w.MaxSteps,
		MaxTokens:    w.MaxTokens,
	}
	if w.ToolsJSON != "" {
		var tools types.AiWorkerTools
		if err = json.Unmarshal([]byte(w.ToolsJSON), &tools); err != nil {
			return def, errors.Internal("разбор инструментов работника %q: %v", w.Handle, err)
		}
		def.Tools = aiworker.ToolSet{
			Agents:    tools.Agents,
			Documents: tools.Documents,
			WebSearch: tools.WebSearch,
			Mutating:  tools.Mutating,
		}
		for _, m := range tools.Modules {
			def.Tools.Modules = append(def.Tools.Modules, aiworker.ModuleRef{NamespaceID: m.NamespaceID, ModuleID: m.ModuleID})
		}
	}
	if w.NamespacesJSON != "" {
		if err = json.Unmarshal([]byte(w.NamespacesJSON), &def.Namespaces); err != nil {
			return def, errors.Internal("разбор списка namespace работника %q: %v", w.Handle, err)
		}
	}
	return def, nil
}

// fromAiWorkerDefinition сериализует определение для хранения.
func fromAiWorkerDefinition(in *AiWorkerInput, w *types.AiWorker) error {
	tools := types.AiWorkerTools{
		Agents:    in.Tools.Agents,
		Documents: in.Tools.Documents,
		WebSearch: in.Tools.WebSearch,
		Mutating:  in.Tools.Mutating,
	}
	for _, m := range in.Tools.Modules {
		tools.Modules = append(tools.Modules, types.AiWorkerModuleRef{NamespaceID: m.NamespaceID, ModuleID: m.ModuleID})
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		return err
	}
	w.ToolsJSON = string(raw)

	namespaces := in.Namespaces
	if namespaces == nil {
		namespaces = []string{}
	}
	raw, err = json.Marshal(namespaces)
	if err != nil {
		return err
	}
	w.NamespacesJSON = string(raw)
	return nil
}

// AiWorkerInput — данные создания/правки работника.
type AiWorkerInput struct {
	Handle       string              `json:"handle"`
	Name         string              `json:"name"`
	Role         string              `json:"role"`
	SystemPrompt string              `json:"systemPrompt"`
	Model        string              `json:"model"`
	Enabled      bool                `json:"enabled"`
	TemplateKey  string              `json:"templateKey"`
	Tools        types.AiWorkerTools `json:"tools"`
	Namespaces   []string            `json:"namespaces"`
	MaxSteps     int                 `json:"maxSteps"`
	MaxTokens    int                 `json:"maxTokens"`
}

func (in *AiWorkerInput) toDefinition() aiworker.Definition {
	def := aiworker.Definition{
		Handle:       in.Handle,
		Name:         in.Name,
		Role:         in.Role,
		SystemPrompt: in.SystemPrompt,
		Model:        in.Model,
		Enabled:      in.Enabled,
		TemplateKey:  in.TemplateKey,
		Namespaces:   in.Namespaces,
		MaxSteps:     in.MaxSteps,
		MaxTokens:    in.MaxTokens,
		Tools: aiworker.ToolSet{
			Agents:    in.Tools.Agents,
			Documents: in.Tools.Documents,
			WebSearch: in.Tools.WebSearch,
			Mutating:  in.Tools.Mutating,
		},
	}
	for _, m := range in.Tools.Modules {
		def.Tools.Modules = append(def.Tools.Modules, aiworker.ModuleRef{NamespaceID: m.NamespaceID, ModuleID: m.ModuleID})
	}
	return def
}

// validate проверяет вход по правилам домена; reserved проверяет коллизию
// handle с другими работниками.
func (in *AiWorkerInput) validate(ctx context.Context, svc *AiWorker, excludeID uint64) error {
	def := in.toDefinition()
	errs := def.Validate(func(handle string) bool {
		if aiworker.BuiltinAgentHandle(handle) {
			return true
		}
		if svc == nil || svc.store == nil {
			return false
		}
		existing, err := store.LookupAiWorkerByHandle(ctx, svc.store, handle)
		return err == nil && existing != nil && existing.ID != excludeID
	})
	if len(errs) > 0 {
		return errors.InvalidData("%v", errs[0])
	}
	return nil
}

func (svc AiWorker) List(ctx context.Context, filter types.AiWorkerFilter) (types.AiWorkerSet, error) {
	if svc.ac == nil || !svc.ac.CanSearchAiWorkers(ctx) {
		return nil, errors.Unauthorized("нет права на просмотр работников")
	}
	set, _, err := store.SearchAiWorkers(ctx, svc.store, filter)
	if set == nil {
		set = types.AiWorkerSet{}
	}
	return set, err
}

func (svc AiWorker) FindByID(ctx context.Context, id uint64) (*types.AiWorker, error) {
	w, err := store.LookupAiWorkerByID(ctx, svc.store, id)
	if err != nil || w == nil {
		return nil, errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanReadAiWorker(ctx, w) {
		return nil, errors.Unauthorized("нет права на чтение работника")
	}
	return w, nil
}

func (svc AiWorker) FindByHandle(ctx context.Context, handle string) (*types.AiWorker, error) {
	w, err := store.LookupAiWorkerByHandle(ctx, svc.store, aiworker.NormalizeHandle(handle))
	if err != nil || w == nil || w.ID == 0 {
		return nil, errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanReadAiWorker(ctx, w) {
		return nil, errors.Unauthorized("нет права на чтение работника")
	}
	return w, nil
}

func (svc AiWorker) Create(ctx context.Context, in *AiWorkerInput) (w *types.AiWorker, err error) {
	if svc.ac == nil || !svc.ac.CanCreateAiWorker(ctx) {
		return nil, errors.Unauthorized("нет права на создание работников")
	}
	if err := in.validate(ctx, &svc, 0); err != nil {
		return nil, err
	}

	w = &types.AiWorker{
		Handle:      aiworker.NormalizeHandle(in.Handle),
		Name:        in.Name,
		Role:        in.Role,
		Model:       in.Model,
		Enabled:     in.Enabled,
		TemplateKey: in.TemplateKey,
		MaxSteps:    in.MaxSteps,
		MaxTokens:   in.MaxTokens,
	}
	if err := fromAiWorkerDefinition(in, w); err != nil {
		return nil, errors.Internal("%v", err)
	}
	w.SystemPrompt = in.SystemPrompt

	err = store.CreateAiWorker(ctx, svc.store, w)
	return w, svc.recordAction(ctx, w, "create", err)
}

func (svc AiWorker) Update(ctx context.Context, id uint64, in *AiWorkerInput) (w *types.AiWorker, err error) {
	w, err = store.LookupAiWorkerByID(ctx, svc.store, id)
	if err != nil || w == nil {
		return nil, errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanUpdateAiWorker(ctx, w) {
		return nil, errors.Unauthorized("нет права на изменение работника")
	}
	// template_key неизменяем: лицензионный ключ фиксируется при создании
	in.TemplateKey = w.TemplateKey
	if err := in.validate(ctx, &svc, id); err != nil {
		return nil, err
	}

	w.Handle = aiworker.NormalizeHandle(in.Handle)
	w.Name = in.Name
	w.Role = in.Role
	w.SystemPrompt = in.SystemPrompt
	w.Model = in.Model
	w.Enabled = in.Enabled
	w.MaxSteps = in.MaxSteps
	w.MaxTokens = in.MaxTokens
	if err := fromAiWorkerDefinition(in, w); err != nil {
		return nil, errors.Internal("%v", err)
	}

	err = store.UpdateAiWorker(ctx, svc.store, w)
	return w, svc.recordAction(ctx, w, "update", err)
}

// SetEnabled включает или отключает работника.
func (svc AiWorker) SetEnabled(ctx context.Context, id uint64, enabled bool) (w *types.AiWorker, err error) {
	w, err = store.LookupAiWorkerByID(ctx, svc.store, id)
	if err != nil || w == nil {
		return nil, errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanUpdateAiWorker(ctx, w) {
		return nil, errors.Unauthorized("нет права на изменение работника")
	}
	w.Enabled = enabled
	err = store.UpdateAiWorker(ctx, svc.store, w)
	action := "disable"
	if enabled {
		action = "enable"
	}
	return w, svc.recordAction(ctx, w, action, err)
}

func (svc AiWorker) Delete(ctx context.Context, id uint64) (err error) {
	w, err := store.LookupAiWorkerByID(ctx, svc.store, id)
	if err != nil || w == nil {
		return errors.NotFound("работник не найден")
	}
	if svc.ac == nil || !svc.ac.CanDeleteAiWorker(ctx, w) {
		return errors.Unauthorized("нет права на удаление работника")
	}
	err = store.DeleteAiWorker(ctx, svc.store, w)
	return svc.recordAction(ctx, w, "delete", err)
}

// Get реализует aiworker.Source: определение по handle без проверки чтения —
// вызывается раннером после проверки права вызова.
func (svc AiWorker) Get(ctx context.Context, handle string) (*aiworker.Definition, error) {
	w, err := store.LookupAiWorkerByHandle(ctx, svc.store, aiworker.NormalizeHandle(handle))
	if err != nil {
		return nil, err
	}
	if w == nil || w.ID == 0 {
		return nil, aiworker.ErrNotFound
	}
	def, err := toAiWorkerDefinition(w)
	if err != nil {
		return nil, err
	}
	return &def, nil
}

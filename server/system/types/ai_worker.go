package types

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
)

const (
	// AiWorkerCustomLicenseKey — ключ лицензии работников, созданных не из шаблона.
	AiWorkerCustomLicenseKey = "custom"

	// AiWorkerAllNamespaces — признак «любой namespace» в AiWorkerScope.Namespaces.
	AiWorkerAllNamespaces = "*"

	AiWorkerRunStatusQueued      = "queued"
	AiWorkerRunStatusRunning     = "running"
	AiWorkerRunStatusDone        = "done"
	AiWorkerRunStatusFailed      = "failed"
	AiWorkerRunStatusCancelled   = "cancelled"
	AiWorkerRunStatusDenied      = "denied"
	AiWorkerRunKindWorker        = "worker"
	AiWorkerRunKindPipeline      = "pipeline"
	AiWorkerRunKindPipelineStep  = "pipeline_step"
	AiWorkerDocStatusQueued      = "queued"
	AiWorkerDocStatusIndexing    = "indexing"
	AiWorkerDocStatusReady       = "ready"
	AiWorkerDocStatusFailed      = "failed"
	AiWorkerDocStatusNeedsReindx = "needs_reindex"
)

type (
	// AiWorker — ИИ-работник: экспертная персона с промптом, моделью, набором
	// инструментов и областью применения. Определение хранится в БД; при каждом
	// запуске компилируется в aiagent.AgentConfig.
	AiWorker struct {
		ID           uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		Handle       string `json:"handle" schema:"col=handle,dal=text:64,unique,sortable"`
		Name         string `json:"name" schema:"col=name,dal=text:255,sortable"`
		Role         string `json:"role" schema:"col=role,dal=text:255"`
		SystemPrompt string `json:"systemPrompt" schema:"col=system_prompt,dal=text"`

		// Model — роль-алиас пула или конкретная модель; пусто — модель по умолчанию.
		Model string `json:"model" schema:"col=model,dal=text:255"`

		Enabled bool `json:"enabled" schema:"col=enabled,dal=bool:true"`

		// TemplateKey — ключ шаблона, из которого создан работник; пусто — custom.
		// Не меняется при редактировании и определяет ключ лицензии.
		TemplateKey string `json:"templateKey,omitempty" schema:"col=template_key,dal=text:64"`

		// ToolsJSON — JSON AiWorkerTools; NamespacesJSON — JSON []string
		// (ID namespace или "*").
		ToolsJSON      string `json:"-" schema:"col=tools,dal=text"`
		NamespacesJSON string `json:"-" schema:"col=namespaces,dal=text"`

		MaxSteps  int `json:"maxSteps" schema:"col=max_steps,dal=number:default0"`
		MaxTokens int `json:"maxTokens" schema:"col=max_tokens,dal=number:default0"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
		CreatedBy uint64     `json:"createdBy,string,omitempty" schema:"col=created_by,dal=userref"`
		UpdatedBy uint64     `json:"updatedBy,string,omitempty" schema:"col=updated_by,dal=userref"`
	}

	// AiWorkerTools — инструменты и источники знаний работника.
	AiWorkerTools struct {
		// Modules — модули namespace, доступные на чтение; пусто — модули не доступны.
		Modules []AiWorkerModuleRef `json:"modules,omitempty"`
		// Agents — handle внешних агентов платформы.
		Agents []string `json:"agents,omitempty"`
		// Documents — работнику доступна его библиотека документов.
		Documents bool `json:"documents,omitempty"`
		// WebSearch — разрешён интернет-поиск (дополнительно к глобальному флагу).
		WebSearch bool `json:"webSearch,omitempty"`
		// Mutating — разрешены изменяющие инструменты (по умолчанию нет).
		Mutating bool `json:"mutating,omitempty"`
	}

	AiWorkerModuleRef struct {
		NamespaceID uint64 `json:"namespaceID,string"`
		ModuleID    uint64 `json:"moduleID,string"`
	}

	AiWorkerFilter struct {
		WorkerID    []uint64     `json:"workerID"`
		Handle      string       `json:"handle"`
		TemplateKey string       `json:"templateKey"`
		Query       string       `json:"query"`
		Deleted     filter.State `json:"deleted"`

		Check func(*AiWorker) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}

	// AiWorkerPipeline — именованная последовательность работников.
	AiWorkerPipeline struct {
		ID          uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		Handle      string `json:"handle" schema:"col=handle,dal=text:64,unique,sortable"`
		Name        string `json:"name" schema:"col=name,dal=text:255,sortable"`
		Description string `json:"description" schema:"col=description,dal=text"`

		// StepsJSON — JSON []AiWorkerPipelineStep.
		StepsJSON string `json:"-" schema:"col=steps,dal=text"`

		// Шаблоны промптов шага и синтезатора; пусто — встроенный шаблон.
		StepPrompt      string `json:"stepPrompt" schema:"col=step_prompt,dal=text"`
		SynthesisPrompt string `json:"synthesisPrompt" schema:"col=synthesis_prompt,dal=text"`
		SynthesisModel  string `json:"synthesisModel" schema:"col=synthesis_model,dal=text:255"`

		// TokenBudget — общий лимит токенов запуска (0 — по умолчанию платформы).
		TokenBudget int `json:"tokenBudget" schema:"col=token_budget,dal=number:default0"`

		Enabled bool `json:"enabled" schema:"col=enabled,dal=bool:true"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
		CreatedBy uint64     `json:"createdBy,string,omitempty" schema:"col=created_by,dal=userref"`
		UpdatedBy uint64     `json:"updatedBy,string,omitempty" schema:"col=updated_by,dal=userref"`
	}

	AiWorkerPipelineStep struct {
		WorkerID    uint64 `json:"workerID,string"`
		Instruction string `json:"instruction,omitempty"`
	}

	AiWorkerPipelineFilter struct {
		PipelineID []uint64     `json:"pipelineID"`
		Handle     string       `json:"handle"`
		Query      string       `json:"query"`
		Deleted    filter.State `json:"deleted"`

		Check func(*AiWorkerPipeline) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}

	// AiWorkerDocument — документ из библиотеки работника.
	AiWorkerDocument struct {
		ID       uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		WorkerID uint64 `json:"workerID,string" schema:"col=worker_id,dal=number:default0"`
		Name     string `json:"name" schema:"col=name,dal=text:255,sortable"`
		MimeType string `json:"mimeType" schema:"col=mime_type,dal=text:128"`
		Size     int64  `json:"size" schema:"col=size,dal=number:default0"`
		Status   string `json:"status" schema:"col=status,dal=text:32"`
		Error    string `json:"error,omitempty" schema:"col=error,dal=text"`

		// Модель и размерность эмбеддингов, которыми проиндексирован документ.
		EmbedModel string `json:"embedModel,omitempty" schema:"col=embed_model,dal=text:255"`
		EmbedDim   int    `json:"embedDim,omitempty" schema:"col=embed_dim,dal=number:default0"`
		Chunks     int    `json:"chunks" schema:"col=chunks,dal=number:default0"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
		CreatedBy uint64     `json:"createdBy,string,omitempty" schema:"col=created_by,dal=userref"`
	}

	AiWorkerDocumentFilter struct {
		DocumentID []uint64     `json:"documentID"`
		WorkerID   uint64       `json:"workerID,string"`
		Status     string       `json:"status"`
		Deleted    filter.State `json:"deleted"`

		Check func(*AiWorkerDocument) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}

	// AiWorkerRun — запись журнала: запуск работника, конвейера или шага.
	// Журнал неизменяем через API; записи удаляются только по сроку хранения.
	AiWorkerRun struct {
		ID       uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		ParentID uint64 `json:"parentID,string,omitempty" schema:"col=parent_id,dal=number:default0"`
		Kind     string `json:"kind" schema:"col=kind,dal=text:32"`
		StepNo   int    `json:"stepNo" schema:"col=step_no,dal=number:default0"`

		UserID      uint64 `json:"userID,string" schema:"col=user_id,dal=number:default0"`
		NamespaceID uint64 `json:"namespaceID,string" schema:"col=namespace_id,dal=number:default0"`

		// Ссылка на работника или конвейер и их название на момент запуска.
		SubjectID     uint64 `json:"subjectID,string,omitempty" schema:"col=subject_id,dal=number:default0"`
		SubjectHandle string `json:"subjectHandle" schema:"col=subject_handle,dal=text:64,sortable"`
		SubjectName   string `json:"subjectName" schema:"col=subject_name,dal=text:255"`

		Status     string `json:"status" schema:"col=status,dal=text:32,sortable"`
		DenyCode   string `json:"denyCode,omitempty" schema:"col=deny_code,dal=text:64"`
		Request    string `json:"request" schema:"col=request,dal=text"`
		Result     string `json:"result,omitempty" schema:"col=result,dal=text"`
		Error      string `json:"error,omitempty" schema:"col=error,dal=text"`
		Model      string `json:"model,omitempty" schema:"col=model,dal=text:255"`
		Fallback   bool   `json:"fallback,omitempty" schema:"col=fallback,dal=bool:false"`
		LLMCalls   int    `json:"llmCalls" schema:"col=llm_calls,dal=number:default0"`
		TokensIn   int    `json:"tokensIn" schema:"col=tokens_in,dal=number:default0"`
		TokensOut  int    `json:"tokensOut" schema:"col=tokens_out,dal=number:default0"`
		ToolsJSON  string `json:"-" schema:"col=tools,dal=text"`
		SourceJSON string `json:"-" schema:"col=sources,dal=text"`

		DurationMs int64      `json:"durationMs" schema:"col=duration_ms,dal=number:default0"`
		CreatedAt  time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		StartedAt  *time.Time `json:"startedAt,omitempty" schema:"col=started_at,dal=timestamp:nil"`
		FinishedAt *time.Time `json:"finishedAt,omitempty" schema:"col=finished_at,dal=timestamp:nil"`
	}

	AiWorkerRunFilter struct {
		RunID       []uint64 `json:"runID"`
		ParentID    uint64   `json:"parentID,string"`
		UserID      uint64   `json:"userID,string"`
		NamespaceID uint64   `json:"namespaceID,string"`
		SubjectID   uint64   `json:"subjectID,string"`
		Kind        string   `json:"kind"`
		Status      string   `json:"status"`

		// TopLevel исключает шаги конвейеров (parent_id != 0).
		TopLevel bool `json:"topLevel"`

		From  *time.Time `json:"from,omitempty"`
		Until *time.Time `json:"until,omitempty"`

		Check func(*AiWorkerRun) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}
)

type (
	AiWorkerSet         = []*AiWorker
	AiWorkerPipelineSet = []*AiWorkerPipeline
	AiWorkerDocumentSet = []*AiWorkerDocument
	AiWorkerRunSet      = []*AiWorkerRun
)

// LicenseKey возвращает ключ лицензии работника: шаблон или "custom".
func (w *AiWorker) LicenseKey() string {
	if w == nil || w.TemplateKey == "" {
		return AiWorkerCustomLicenseKey
	}
	return w.TemplateKey
}

// Tools разбирает ToolsJSON; пустое значение даёт нулевую конфигурацию.
func (w *AiWorker) Tools() (t AiWorkerTools, err error) {
	if w.ToolsJSON == "" {
		return
	}
	err = json.Unmarshal([]byte(w.ToolsJSON), &t)
	return
}

func (w *AiWorker) SetTools(t AiWorkerTools) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	w.ToolsJSON = string(b)
	return nil
}

// Namespaces возвращает список ID namespace либо "*".
func (w *AiWorker) Namespaces() (out []string, err error) {
	if w.NamespacesJSON == "" {
		return
	}
	err = json.Unmarshal([]byte(w.NamespacesJSON), &out)
	return
}

func (w *AiWorker) SetNamespaces(ns []string) error {
	b, err := json.Marshal(ns)
	if err != nil {
		return err
	}
	w.NamespacesJSON = string(b)
	return nil
}

// AllowsNamespace: пустой список — недоступен нигде.
func (w *AiWorker) AllowsNamespace(namespaceID uint64) bool {
	ns, err := w.Namespaces()
	if err != nil {
		return false
	}
	id := strconv.FormatUint(namespaceID, 10)
	for _, n := range ns {
		if n == AiWorkerAllNamespaces || n == id {
			return true
		}
	}
	return false
}

func (p *AiWorkerPipeline) Steps() (out []AiWorkerPipelineStep, err error) {
	if p.StepsJSON == "" {
		return
	}
	err = json.Unmarshal([]byte(p.StepsJSON), &out)
	return
}

func (p *AiWorkerPipeline) SetSteps(s []AiWorkerPipelineStep) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	p.StepsJSON = string(b)
	return nil
}

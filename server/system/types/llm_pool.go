package types

import (
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
)

const (
	LlmBackendOllama = "ollama"
	LlmBackendOpenAI = "openai"

	DefaultLlmServerPriority = 100
)

type (
	// LlmServer — зарегистрированный в пуле LLM-бэкенд (Ollama или
	// OpenAI-совместимый endpoint). Secret хранится только в виде шифротекста
	// (pkg/secrets, AAD corteza:llm-server:<id>) и наружу не сериализуется.
	LlmServer struct {
		ID      uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		Handle  string `json:"handle" schema:"col=handle,dal=text:64,unique,sortable"`
		Name    string `json:"name" schema:"col=name,dal=text:255,sortable"`
		Backend string `json:"backend" schema:"col=backend,dal=text:32"`
		URL     string `json:"url" schema:"col=url,dal=text:512"`

		Secret string `json:"-" schema:"col=secret,dal=text"`

		// Priority: меньшее значение = выше приоритет (default 100).
		Priority int  `json:"priority" schema:"col=priority,dal=number:default0"`
		Enabled  bool `json:"enabled" schema:"col=enabled,dal=bool:true"`

		// MaxInFlight ограничивает число одновременных генераций на сервере
		// (0 — без лимита).
		MaxInFlight int `json:"maxInFlight" schema:"col=max_in_flight,dal=number:default0"`

		// MaxPromptBytes — максимальный размер промпта в байтах (0 — без лимита).
		MaxPromptBytes int `json:"maxPromptBytes" schema:"col=max_prompt_bytes,dal=number:default0"`

		// NumCtx переопределяет OLLAMA_NUM_CTX для этого сервера (0 — env).
		NumCtx int `json:"numCtx" schema:"col=num_ctx,dal=number:default0"`

		LastCheckedAt *time.Time `json:"lastCheckedAt,omitempty" schema:"col=last_checked_at,dal=timestamp:nil,sortable"`
		LastError     string     `json:"lastError,omitempty" schema:"col=last_error,dal=text"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
		CreatedBy uint64     `json:"createdBy,string,omitempty" schema:"col=created_by,dal=userref"`
		UpdatedBy uint64     `json:"updatedBy,string,omitempty" schema:"col=updated_by,dal=userref"`

		// Models заполняется сервисом при чтении (в БД не хранится).
		Models []*LlmModel `json:"models,omitempty"`
	}

	LlmServerFilter struct {
		ServerID []uint64     `json:"serverID"`
		Handle   string       `json:"handle"`
		Backend  string       `json:"backend"`
		Query    string       `json:"query"`
		Deleted  filter.State `json:"deleted"`

		Check func(*LlmServer) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}

	// LlmModel — модель, доступная на конкретном сервере пула. Возможности
	// обнаруживаются автоматически (Ollama /api/show) либо задаются вручную
	// (ManualCaps=true — discovery их не перезаписывает).
	LlmModel struct {
		ID       uint64 `json:"id,string" schema:"col=id,dal=id,unique"`
		ServerID uint64 `json:"serverID,string" schema:"col=server_id,store=rel_server,dal=ref:corteza::system:llm-server:default0"`
		Name     string `json:"name" schema:"col=name,dal=text:255,sortable"`
		Enabled  bool   `json:"enabled" schema:"col=enabled,dal=bool:true"`

		Structured    bool `json:"structured" schema:"col=structured,dal=bool:false"`
		Tools         bool `json:"tools" schema:"col=tools,dal=bool:false"`
		Vision        bool `json:"vision" schema:"col=vision,dal=bool:false"`
		Embedding     bool `json:"embedding" schema:"col=embedding,dal=bool:false"`
		ContextWindow int  `json:"contextWindow" schema:"col=context_window,dal=number:default0"`

		// FallbackModel — имя следующей модели при недоступности этой.
		FallbackModel string     `json:"fallbackModel,omitempty" schema:"col=fallback_model,dal=text:255"`
		ManualCaps    bool       `json:"manualCaps" schema:"col=manual_caps,dal=bool:false"`
		Discovered    bool       `json:"discovered" schema:"col=discovered,dal=bool:false"`
		LastSeenAt    *time.Time `json:"lastSeenAt,omitempty" schema:"col=last_seen_at,dal=timestamp:nil,sortable"`

		CreatedAt time.Time  `json:"createdAt,omitempty" schema:"col=created_at,dal=timestamp:now,sortable"`
		UpdatedAt *time.Time `json:"updatedAt,omitempty" schema:"col=updated_at,dal=timestamp:nil,sortable"`
		DeletedAt *time.Time `json:"deletedAt,omitempty" schema:"col=deleted_at,dal=timestamp:nil"`
	}

	LlmModelFilter struct {
		ModelID  []uint64     `json:"modelID"`
		ServerID uint64       `json:"serverID,string"`
		Name     string       `json:"name"`
		Deleted  filter.State `json:"deleted"`

		Check func(*LlmModel) (bool, error) `json:"-"`

		filter.Sorting
		filter.Paging
	}
)

type (
	LlmServerSet = []*LlmServer
	LlmModelSet  = []*LlmModel
)

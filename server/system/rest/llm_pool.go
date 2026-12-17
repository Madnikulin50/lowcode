package rest

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/system/service"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// Hand-written REST for the LLM server pool (see system/service/llm_pool.go
// and specs/005-ollama-pool/contracts/llm-pool-api.md).
//
//	GET    /llm/servers
//	POST   /llm/servers
//	GET    /llm/servers/{serverID}
//	PUT    /llm/servers/{serverID}
//	DELETE /llm/servers/{serverID}
//	POST   /llm/servers/{serverID}/test
//	POST   /llm/servers/test-draft
//	GET    /llm/models
//	PUT    /llm/models/{modelID}
//	GET    /llm/status
func MountLLMPoolRoutes(r chi.Router) {
	h := llmPoolHandlers{}
	r.Get("/llm/servers", h.listServers)
	r.Post("/llm/servers", h.createServer)
	r.Post("/llm/servers/test-draft", h.testDraft)
	r.Get("/llm/servers/{serverID}", h.readServer)
	r.Put("/llm/servers/{serverID}", h.updateServer)
	r.Delete("/llm/servers/{serverID}", h.deleteServer)
	r.Post("/llm/servers/{serverID}/test", h.testServer)
	r.Post("/llm/servers/{serverID}/models", h.addModel)
	r.Get("/llm/models", h.listModels)
	r.Put("/llm/models/{modelID}", h.updateModel)
	r.Get("/llm/status", h.status)
}

type llmPoolHandlers struct{}

type llmServerPayload struct {
	ID             uint64            `json:"id,string"`
	Handle         string            `json:"handle"`
	Name           string            `json:"name"`
	Backend        string            `json:"backend"`
	URL            string            `json:"url"`
	Secret         string            `json:"secret"`
	SecretSet      bool              `json:"secretSet"`
	Priority       int               `json:"priority"`
	Enabled        bool              `json:"enabled"`
	MaxInFlight    int               `json:"maxInFlight"`
	MaxPromptBytes int               `json:"maxPromptBytes"`
	NumCtx         int               `json:"numCtx"`
	LastCheckedAt  *string           `json:"lastCheckedAt"`
	LastError      string            `json:"lastError"`
	Health         string            `json:"health"`
	InFlight       int               `json:"inFlight"`
	TotalCalls     uint64            `json:"totalCalls"`
	TotalErrors    uint64            `json:"totalErrors"`
	Models         []llmModelPayload `json:"models"`
	CreatedAt      string            `json:"createdAt"`
	UpdatedAt      *string           `json:"updatedAt"`
}

type llmModelPayload struct {
	ID            uint64  `json:"id,string"`
	ServerID      uint64  `json:"serverID,string"`
	Name          string  `json:"name"`
	Enabled       bool    `json:"enabled"`
	Structured    bool    `json:"structured"`
	Tools         bool    `json:"tools"`
	Vision        bool    `json:"vision"`
	Embedding     bool    `json:"embedding"`
	ContextWindow int     `json:"contextWindow"`
	FallbackModel string  `json:"fallbackModel"`
	ManualCaps    bool    `json:"manualCaps"`
	Discovered    bool    `json:"discovered"`
	LastSeenAt    *string `json:"lastSeenAt"`
}

func makeLlmModelPayload(m *types.LlmModel) llmModelPayload {
	out := llmModelPayload{
		ID:            m.ID,
		ServerID:      m.ServerID,
		Name:          m.Name,
		Enabled:       m.Enabled,
		Structured:    m.Structured,
		Tools:         m.Tools,
		Vision:        m.Vision,
		Embedding:     m.Embedding,
		ContextWindow: m.ContextWindow,
		FallbackModel: m.FallbackModel,
		ManualCaps:    m.ManualCaps,
		Discovered:    m.Discovered,
	}
	if m.LastSeenAt != nil {
		s := m.LastSeenAt.UTC().Format("2006-01-02T15:04:05Z")
		out.LastSeenAt = &s
	}
	return out
}

func makeLlmServerPayload(s *types.LlmServer) llmServerPayload {
	out := llmServerPayload{
		ID:             s.ID,
		Handle:         s.Handle,
		Name:           s.Name,
		Backend:        s.Backend,
		URL:            s.URL,
		SecretSet:      s.Secret != "" && s.Secret != secrets.Mask || s.Secret == secrets.Mask,
		Priority:       s.Priority,
		Enabled:        s.Enabled,
		MaxInFlight:    s.MaxInFlight,
		MaxPromptBytes: s.MaxPromptBytes,
		NumCtx:         s.NumCtx,
		LastError:      s.LastError,
		Health:         string(llmpool.HealthUnknown),
		CreatedAt:      s.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Models:         make([]llmModelPayload, 0, len(s.Models)),
	}
	for _, live := range llmpool.Default.Status().Servers {
		if live.ID == s.ID {
			out.Health = string(live.Health)
			out.InFlight = live.InFlight
			out.TotalCalls = live.TotalCalls
			out.TotalErrors = live.TotalErrors
			break
		}
	}
	if out.SecretSet {
		out.Secret = secrets.Mask
	}
	if s.LastCheckedAt != nil {
		v := s.LastCheckedAt.UTC().Format("2006-01-02T15:04:05Z")
		out.LastCheckedAt = &v
	}
	if s.UpdatedAt != nil {
		v := s.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
		out.UpdatedAt = &v
	}
	for _, m := range s.Models {
		out.Models = append(out.Models, makeLlmModelPayload(m))
	}
	return out
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return errors.InvalidData("invalid JSON: %v", err)
	}
	return nil
}

func (llmPoolHandlers) listServers(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultLlmPool.List(r.Context(), types.LlmServerFilter{
		Handle:  r.URL.Query().Get("handle"),
		Backend: r.URL.Query().Get("backend"),
		Query:   r.URL.Query().Get("query"),
	})
	if err != nil {
		api.Send(w, r, err)
		return
	}
	out := make([]llmServerPayload, 0, len(set))
	for _, s := range set {
		out = append(out, makeLlmServerPayload(s))
	}
	api.Send(w, r, map[string]interface{}{"servers": out})
}

func (llmPoolHandlers) createServer(w http.ResponseWriter, r *http.Request) {
	var in service.LlmServerInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	s, err := service.DefaultLlmPool.Create(r.Context(), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, makeLlmServerPayload(s))
}

func (llmPoolHandlers) readServer(w http.ResponseWriter, r *http.Request) {
	s, err := service.DefaultLlmPool.FindByID(r.Context(), payload.ParseUint64(chi.URLParam(r, "serverID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, makeLlmServerPayload(s))
}

func (llmPoolHandlers) updateServer(w http.ResponseWriter, r *http.Request) {
	var in service.LlmServerInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	s, err := service.DefaultLlmPool.Update(r.Context(), payload.ParseUint64(chi.URLParam(r, "serverID")), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, makeLlmServerPayload(s))
}

func (llmPoolHandlers) deleteServer(w http.ResponseWriter, r *http.Request) {
	if err := service.DefaultLlmPool.Delete(r.Context(), payload.ParseUint64(chi.URLParam(r, "serverID"))); err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]bool{"deleted": true})
}

func (llmPoolHandlers) testServer(w http.ResponseWriter, r *http.Request) {
	res, err := service.DefaultLlmPool.TestServer(r.Context(), payload.ParseUint64(chi.URLParam(r, "serverID")))
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, res)
}

func (llmPoolHandlers) testDraft(w http.ResponseWriter, r *http.Request) {
	var in service.LlmServerInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	res, err := service.DefaultLlmPool.TestDraft(r.Context(), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, res)
}

func (llmPoolHandlers) addModel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	m, err := service.DefaultLlmPool.AddModel(r.Context(), payload.ParseUint64(chi.URLParam(r, "serverID")), in.Name)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, makeLlmModelPayload(m))
}

func (llmPoolHandlers) listModels(w http.ResponseWriter, r *http.Request) {
	set, err := service.DefaultLlmPool.ListModels(r.Context())
	if err != nil {
		api.Send(w, r, err)
		return
	}
	out := make([]llmModelPayload, 0, len(set))
	for _, m := range set {
		out = append(out, makeLlmModelPayload(m))
	}
	api.Send(w, r, map[string]interface{}{"models": out})
}

func (llmPoolHandlers) updateModel(w http.ResponseWriter, r *http.Request) {
	var in service.LlmModelInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		api.Send(w, r, err)
		return
	}
	m, warnings, err := service.DefaultLlmPool.UpdateModel(r.Context(), payload.ParseUint64(chi.URLParam(r, "modelID")), &in)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	api.Send(w, r, map[string]interface{}{
		"model":    makeLlmModelPayload(m),
		"warnings": warnings,
	})
}

func (llmPoolHandlers) status(w http.ResponseWriter, r *http.Request) {
	if !service.DefaultAccessControl.CanSearchLlmServers(r.Context()) {
		api.Send(w, r, errors.Unauthorized("not allowed to read LLM servers"))
		return
	}
	st := llmpool.Default.Status()
	if st.Events == nil {
		st.Events = []llmpool.RouteEvent{}
	}
	if st.Servers == nil {
		st.Servers = []llmpool.ServerStatus{}
	}
	api.Send(w, r, st)
}

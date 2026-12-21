package rest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	einoSchema "github.com/cloudwego/eino/schema"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
)

// AI Responses gateway: a minimal OpenAI Responses-API-shaped endpoint so
// external agents (ПТО worker) run their pipeline steps on the platform AI
// runtime instead of a hard-wired provider key. One request = one model call:
// no tool use, no retry loop — callers journal and validate replies themselves.

type aiResponsesMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type aiResponsesRequest struct {
	Agent           string               `json:"agent"`
	Model           string               `json:"model"`
	Input           []aiResponsesMessage `json:"input"`
	MaxOutputTokens int64                `json:"max_output_tokens"`
	Text            struct {
		Format struct {
			Type   string          `json:"type"`
			Name   string          `json:"name"`
			Schema json.RawMessage `json:"schema"`
		} `json:"format"`
	} `json:"text"`
}

// aiResponsesText flattens message content: a plain string or a list of
// {type:"input_text",text:...} parts.
func aiResponsesText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		texts := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}

func aiResponsesPrompt(req *aiResponsesRequest, includeSchema bool) (system, user string) {
	var sys, usr strings.Builder
	for _, m := range req.Input {
		text := aiResponsesText(m.Content)
		if text == "" {
			continue
		}
		dst := &usr
		if m.Role == "system" {
			dst = &sys
		}
		if dst.Len() > 0 {
			dst.WriteString("\n\n")
		}
		dst.WriteString(text)
	}
	// Схема в текст промпта добавляется только когда grammar-декодинг
	// недоступен (agent-путь). В structured-пути Ollama получает схему как
	// format и навязывает её грамматикой — текстовая копия в 50 КБ лишь
	// съедала бы окно контекста.
	if schema := aiResponsesSchema(req); includeSchema && schema != "" {
		usr.WriteString("\n\n## Required output\nRespond with ONLY a single JSON object (no prose, no markdown fences) that satisfies this JSON Schema:\n```json\n")
		usr.WriteString(schema)
		usr.WriteString("\n```\n")
	}
	return sys.String(), usr.String()
}

func aiResponsesSchema(req *aiResponsesRequest) string {
	s := strings.TrimSpace(string(req.Text.Format.Schema))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

// aiResponsesLimiter — динамический семафор конкурентности генераций.
var aiResponsesLimiter = defaultAILimiter

// aiGatewayRetries — сколько раз шлюз перезапускает оборванный mid-stream
// schema-вызов (в дополнение к повторам пула до первого чанка). Schema-вызовы
// однотонны и не вызывают инструментов, поэтому полный перезапуск безопасен.
func aiGatewayRetries() int {
	if v := strings.TrimSpace(os.Getenv("AI_RESPONSES_RETRIES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return 2
}

// MountAIResponsesRoutes — POST /ai/responses (hand-written; protected group).
func MountAIResponsesRoutes(r chi.Router) {
	r.Post("/ai/responses", aiResponsesHandler)
	r.Get("/ai/status", aiStatusHandler)
}

// aiStatusHandler — состояние ИИ-слоя для наблюдаемости (ПТО-воркер
// показывает его в прогрессе): занятость семафора генераций и загруженные
// в Ollama модели (чужие модели = конкуренция за CPU/RAM).
func aiStatusHandler(w http.ResponseWriter, r *http.Request) {
	if !auth.GetIdentityFromContext(r.Context()).Valid() {
		writeAIResponsesError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	inUse, capacity := aiResponsesLimiter.Stats()
	out := map[string]any{
		"concurrency": map[string]any{
			"capacity": capacity,
			"inUse":    inUse,
		},
		"pool": llmpool.Default.Status(),
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, chat.EffectiveOllamaURL()+"/api/ps", nil)
	if err == nil {
		if res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req); err == nil {
			var ps struct {
				Models []struct {
					Name      string `json:"name"`
					Size      int64  `json:"size"`
					ExpiresAt string `json:"expires_at"`
				} `json:"models"`
			}
			if json.NewDecoder(res.Body).Decode(&ps) == nil {
				models := make([]map[string]any, 0, len(ps.Models))
				for _, m := range ps.Models {
					models = append(models, map[string]any{"name": m.Name, "sizeBytes": m.Size, "expiresAt": m.ExpiresAt})
				}
				out["models"] = models
			}
			res.Body.Close()
		}
	}
	writeJSONResponse(w, http.StatusOK, out)
}

func aiResponsesHandler(w http.ResponseWriter, r *http.Request) {
	if !auth.GetIdentityFromContext(r.Context()).Valid() {
		writeAIResponsesError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var req aiResponsesRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		writeAIResponsesError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	system, user := aiResponsesPrompt(&req, aiResponsesSchema(&req) == "")
	if strings.TrimSpace(system+user) == "" {
		writeAIResponsesError(w, http.StatusBadRequest, "input_required", "input messages carry no text")
		return
	}
	// "platform-ai/<role>" is the worker's role placeholder, not a model name.
	model := strings.TrimSpace(req.Model)
	if strings.HasPrefix(model, "platform-ai/") {
		model = ""
	}

	started := time.Now()
	if err := aiResponsesLimiter.Acquire(r.Context()); err != nil {
		writeAIResponsesError(w, http.StatusGatewayTimeout, "ai_queue_timeout", "очередь генераций не освободилась")
		return
	}
	defer aiResponsesLimiter.Release()

	var text, usedModel, usedServer string
	var promptTokens, completionTokens int

	if schemaRaw := aiResponsesSchema(&req); schemaRaw != "" {
		outputCap := int64(4096)
		if strings.HasPrefix(req.Text.Format.Name, "inzh_three_composer") {
			outputCap = 8192
		}
		if req.MaxOutputTokens > 0 && req.MaxOutputTokens < outputCap {
			outputCap = req.MaxOutputTokens
		}
		var err error
		text, usedModel, usedServer, promptTokens, completionTokens, err = runAISchemaCall(r.Context(), model, req.Text.Format.Schema, system, user, outputCap)
		if err != nil {
			writeAIStructuredError(w, err)
			return
		}
	} else {
		registry := aiagent.DefaultRegistry()
		if registry == nil {
			writeAIResponsesError(w, http.StatusServiceUnavailable, "ai_unavailable", "agent registry not initialized")
			return
		}
		agent := strings.TrimSpace(req.Agent)
		if agent == "" {
			agent = "workflow-llm"
		}
		if registry.Get(agent) == nil {
			writeAIResponsesError(w, http.StatusBadRequest, "agent_unknown", "no such agent: "+agent)
			return
		}
		ctx := r.Context()
		if model != "" {
			ctx = aiagent.ContextWithModel(ctx, model)
		}
		res, err := registry.RunAgentConfirmed(ctx, agent, system+"\n\n"+user, nil, false)
		if err != nil {
			writeAIResponsesError(w, http.StatusBadGateway, "ai_call_failed", err.Error())
			return
		}
		if res == nil {
			writeAIResponsesError(w, http.StatusBadGateway, "ai_call_failed", "empty result")
			return
		}
		if !res.Success {
			writeAIResponsesError(w, http.StatusBadGateway, "ai_call_failed", res.Error)
			return
		}
		text = res.Output
		usedModel = res.Model
		promptTokens = res.PromptTokens
		completionTokens = res.CompletionTokens
	}

	if usedModel == "" {
		usedModel = req.Model
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"id":         fmt.Sprintf("resp_%d", time.Now().UnixNano()),
		"object":     "response",
		"status":     "completed",
		"model":      usedModel,
		"llm_server": usedServer,
		"output": []map[string]any{{
			"type": "message",
			"role": "assistant",
			"content": []map[string]any{{
				"type": "output_text",
				"text": text,
			}},
		}},
		"usage": map[string]any{
			"input_tokens":  promptTokens,
			"output_tokens": completionTokens,
			"total_tokens":  promptTokens + completionTokens,
		},
		"service_tier":       "default",
		"duration_ms":        time.Since(started).Milliseconds(),
		"incomplete_details": nil,
	})
}

// runAISchemaCall выполняет schema-вызов с повтором при mid-stream обрывах.
// Внутренний пул повторяет только до первого чанка; здесь ответ накапливается
// в локальном буфере и уходит клиенту целиком, поэтому транзиентный обрыв даже
// посреди генерации безопасно перезапускается с нуля на другой ноде пула
// (сервер сбоя уже ушёл в cooldown при Release(err)).
func runAISchemaCall(ctx context.Context, model string, schema json.RawMessage, system, user string, outputCap int64) (text, usedModel, usedServer string, promptTokens, completionTokens int, err error) {
	maxTries := 1 + aiGatewayRetries()
	if maxTries < 1 {
		maxTries = 1
	}

	for attempt := 0; attempt < maxTries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", "", "", 0, 0, err
		}
		text, usedModel, usedServer, promptTokens, completionTokens, err = runAISchemaOnce(ctx, model, schema, system, user, outputCap)
		if err == nil {
			return text, usedModel, usedServer, promptTokens, completionTokens, nil
		}
		if ctx.Err() != nil {
			return "", "", "", 0, 0, ctx.Err()
		}

		ce := llmpool.ClassifyError(err)
		if ce == nil || ce.Kind != llmpool.ErrKindTransient {
			return "", "", "", 0, 0, err
		}
		if attempt+1 < maxTries {
			backoff := time.Duration(1<<attempt) * time.Second
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", "", "", 0, 0, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return "", "", "", 0, 0, err
}

func runAISchemaOnce(ctx context.Context, model string, schema json.RawMessage, system, user string, outputCap int64) (string, string, string, int, int, error) {
	cli, err := chat.NewClientStructuredForPrompt(model, schema, len(system)+len(user), outputCap)
	if err != nil {
		return "", "", "", 0, 0, err
	}
	msgs := make([]*einoSchema.Message, 0, 2)
	if system != "" {
		msgs = append(msgs, einoSchema.SystemMessage(system))
	}
	msgs = append(msgs, einoSchema.UserMessage(user))

	sr, err := cli.Stream(ctx, msgs)
	if err != nil {
		cli.Close()
		return "", "", "", 0, 0, err
	}
	defer cli.Close()
	defer sr.Close()

	var sb strings.Builder
	var promptTokens, completionTokens int
	for {
		chunk, err := sr.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", "", 0, 0, err
		}
		if chunk == nil {
			continue
		}
		sb.WriteString(chunk.Content)
		if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
			promptTokens = chunk.ResponseMeta.Usage.PromptTokens
			completionTokens = chunk.ResponseMeta.Usage.CompletionTokens
		}
	}
	return sb.String(), cli.Model(), cli.LastServerHandle(), promptTokens, completionTokens, nil
}

// writeAIStructuredError отличает переполнение окна модели (Ollama 0.40 без
// context-shift возвращает 400) от транзиентных сбоев: повтор того же промпта
// бессмыслен, вызывающий код должен уменьшить часть, а не жечь backoff-ретраи.
func writeAIStructuredError(w http.ResponseWriter, err error) {
	var capErr *llmpool.CapabilityError
	switch {
	case errors.Is(err, llmpool.ErrPromptContextExceeded):
		writeAIResponsesError(w, http.StatusBadRequest, "prompt_context_exceeded", err.Error())
	case errors.As(err, &capErr):
		writeAIResponsesError(w, http.StatusBadRequest, "model_capability_mismatch", err.Error())
	case errors.Is(err, llmpool.ErrModelNotInPool):
		writeAIResponsesError(w, http.StatusServiceUnavailable, "model_unavailable", err.Error())
	case errors.Is(err, llmpool.ErrNoHealthyServer) || errors.Is(err, llmpool.ErrPoolBusy):
		writeAIResponsesError(w, http.StatusServiceUnavailable, "ai_pool_exhausted", err.Error())
	default:
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "prompt is longer than the context length") ||
			strings.Contains(msg, "exceed_context_size_error") ||
			strings.Contains(msg, "context length currently available") {
			writeAIResponsesError(w, http.StatusBadRequest, "prompt_context_exceeded", err.Error())
			return
		}
		writeAIResponsesError(w, http.StatusBadGateway, "ai_call_failed", err.Error())
	}
}

func writeAIResponsesError(w http.ResponseWriter, status int, code, message string) {
	writeJSONResponse(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

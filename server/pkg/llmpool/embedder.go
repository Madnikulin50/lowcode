package llmpool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Embedder — клиент эмбеддингов поверх пула LLM-серверов: маршрутизация по
// доступности, приоритету и MaxInFlight, failover-цепочка как у чатовых
// вызовов. Удовлетворяет форме Embed(text) пакета rag и aiworker.TextEmbedder.
type Embedder struct {
	// Pool — nil берёт Default.
	Pool *Pool

	// ModelName — имя модели эмбеддингов (например nomic-embed-text).
	ModelName string

	// Client — HTTP-клиент; nil — дефолтный с таймаутом.
	Client *http.Client

	// Attempts — бюджет попыток с failover; <= 0 — MaxAttempts().
	Attempts int
}

func (e *Embedder) pool() *Pool {
	if e.Pool != nil {
		return e.Pool
	}
	return Default
}

// Model — штамп модели для метаданных документа (aiworker.KnowledgeEmbedder).
func (e *Embedder) Model() string { return e.ModelName }

// Embed отправляет текст на ближайший доступный сервер с моделью эмбеддингов,
// при сбое исключая сервер и пробуя следующий (fallback-цепочка модели
// действует как для чата).
func (e *Embedder) Embed(text string) ([]float32, error) {
	if strings.TrimSpace(e.ModelName) == "" {
		return nil, fmt.Errorf("embed: model is empty")
	}
	pool := e.pool()
	attempts := e.Attempts
	if attempts <= 0 {
		attempts = MaxAttempts()
	}

	exclude := map[uint64]bool{}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		lease, err := pool.Acquire(ctx, RouteRequest{Model: e.ModelName, NeedsEmbedding: true}, exclude)
		if err != nil {
			cancel()
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, err
		}

		vec, callErr := e.embedOn(ctx, lease.Candidate, text)
		lease.Release(callErr)
		cancel()
		if callErr == nil {
			return vec, nil
		}
		lastErr = callErr
		exclude[lease.Candidate.ServerID] = true
	}
	if lastErr == nil {
		lastErr = ErrNoHealthyServer
	}
	return nil, lastErr
}

// embedOn выполняет HTTP-вызов эмбеддинга по типу бэкенда сервера:
// Ollama /api/embeddings или OpenAI-совместимый /v1/embeddings.
func (e *Embedder) embedOn(ctx context.Context, c Candidate, text string) ([]float32, error) {
	client := e.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}

	var (
		url  string
		body []byte
		err  error
	)
	switch c.Backend {
	case BackendOpenAI:
		url = strings.TrimRight(c.BaseURL, "/") + "/v1/embeddings"
		body, err = json.Marshal(map[string]any{"model": c.ModelName, "input": text})
	default: // BackendOllama
		url = strings.TrimRight(c.BaseURL, "/") + "/api/embeddings"
		body, err = json.Marshal(map[string]any{"model": c.ModelName, "prompt": text})
	}
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<22))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	return decodeEmbedding(raw, c.Backend)
}

// ollamaEmbedResponse — ответ Ollama /api/embeddings.
type ollamaEmbedResponse struct {
	Embedding []float64 `json:"embedding"`
}

// openaiEmbedResponse — ответ OpenAI-совместимого /v1/embeddings.
type openaiEmbedResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
}

func decodeEmbedding(raw []byte, kind BackendKind) ([]float32, error) {
	if kind == BackendOpenAI {
		var r openaiEmbedResponse
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("embed response: %w", err)
		}
		if len(r.Data) == 0 {
			return nil, fmt.Errorf("embed response: empty data")
		}
		return toFloat32(r.Data[0].Embedding), nil
	}
	var r ollamaEmbedResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("embed response: %w", err)
	}
	return toFloat32(r.Embedding), nil
}

func toFloat32(v []float64) []float32 {
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(x)
	}
	return out
}

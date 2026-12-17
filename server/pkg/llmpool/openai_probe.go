package llmpool

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAIV1Base returns the base URL with a single /v1 suffix for OpenAI-compatible APIs.
func OpenAIV1Base(raw string) string {
	s := NormalizeBaseURL(raw, BackendOpenAI)
	if strings.HasSuffix(s, "/v1") {
		return s
	}
	return s + "/v1"
}

// ProbeOpenAI lists models via GET {base}/v1/models. Capabilities that the
// endpoint does not expose are left at conservative defaults (Structured=false).
func ProbeOpenAI(ctx context.Context, baseURL, secret string) ([]ProbedModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, OpenAIV1Base(baseURL)+"/models", nil)
	if err != nil {
		return nil, err
	}
	withAuth(req, secret)
	resp, err := probeHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("openai /v1/models status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	out := make([]ProbedModel, 0, len(list.Data))
	for _, m := range list.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		lower := strings.ToLower(id)
		out = append(out, ProbedModel{
			Name: id,
			Capabilities: Capabilities{
				Tools:     true,
				Embedding: strings.Contains(lower, "embed"),
			},
		})
	}
	return out, nil
}

// ProbeServer checks connectivity and discovers models for a single server.
func ProbeServer(ctx context.Context, s ServerSnapshot, known map[string]Capabilities) ([]ProbedModel, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if s.Backend == BackendOpenAI {
		return ProbeOpenAI(ctx, s.URL, s.Secret)
	}
	return ProbeOllamaLenient(ctx, s.URL, s.Secret, known)
}

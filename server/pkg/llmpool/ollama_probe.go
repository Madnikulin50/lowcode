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

const probeTimeout = 5 * time.Second

type ollamaTagModel struct {
	Name    string `json:"name"`
	Details struct {
		Family   string   `json:"family"`
		Families []string `json:"families"`
	} `json:"details"`
}

func probeHTTPClient() *http.Client {
	return &http.Client{Timeout: probeTimeout}
}

func NormalizeBaseURL(raw string, backend BackendKind) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	s = strings.TrimRight(s, "/")
	if backend == BackendOpenAI {
		return s
	}
	if i := strings.Index(s, "://"); i >= 0 {
		if j := strings.Index(s[i+3:], "/"); j >= 0 {
			s = s[:i+3+j]
		}
	}
	return s
}

func withAuth(req *http.Request, secret string) {
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
}

// ProbeOllama lists installed chat/embedding models and inspects capabilities
// via /api/show for models not present in known.
func ProbeOllama(ctx context.Context, baseURL, secret string, known map[string]Capabilities) ([]ProbedModel, error) {
	baseURL = NormalizeBaseURL(baseURL, BackendOllama)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/tags", nil)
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
		return nil, fmt.Errorf("ollama /api/tags status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var tags struct {
		Models []ollamaTagModel `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return nil, err
	}

	out := make([]ProbedModel, 0, len(tags.Models))
	for _, m := range tags.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		caps, ok := known[name]
		embed := isEmbeddingFamily(name, m.Details.Family, m.Details.Families)
		if !ok && !embed {
			caps = fetchOllamaShow(ctx, baseURL, secret, name)
		}
		if embed {
			caps.Embedding = true
		}
		out = append(out, ProbedModel{Name: name, Capabilities: caps})
	}
	return out, nil
}

// ProbeOllamaLenient tolerates a hung/failing /api/tags when /api/ps still
// answers: the server stays healthy and keeps serving from its registered
// model list (returns nil models so the registry keeps existing entries).
// Real generation failures are still caught by call-level failover.
func ProbeOllamaLenient(ctx context.Context, baseURL, secret string, known map[string]Capabilities) ([]ProbedModel, error) {
	models, err := ProbeOllama(ctx, baseURL, secret, known)
	if err == nil {
		return models, nil
	}
	// /api/tags may have consumed the whole probe budget — give /api/ps a
	// fresh short deadline so a hung catalog endpoint doesn't mask a live API.
	psCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if psErr := probeOllamaPS(psCtx, baseURL, secret); psErr != nil {
		return nil, err
	}
	return nil, nil
}

func probeOllamaPS(ctx context.Context, baseURL, secret string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, NormalizeBaseURL(baseURL, BackendOllama)+"/api/ps", nil)
	if err != nil {
		return err
	}
	withAuth(req, secret)
	resp, err := probeHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama /api/ps status %d", resp.StatusCode)
	}
	return nil
}

func fetchOllamaShow(ctx context.Context, baseURL, secret, model string) Capabilities {
	caps := Capabilities{Structured: true}
	payload, _ := json.Marshal(map[string]string{"model": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/show", bytes.NewReader(payload))
	if err != nil {
		return caps
	}
	req.Header.Set("Content-Type", "application/json")
	withAuth(req, secret)
	resp, err := probeHTTPClient().Do(req)
	if err != nil {
		return caps
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return caps
	}

	var show struct {
		Capabilities []string       `json:"capabilities"`
		ModelInfo    map[string]any `json:"model_info"`
		Details      struct {
			Family   string   `json:"family"`
			Families []string `json:"families"`
		} `json:"details"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&show); err != nil {
		return caps
	}
	for _, c := range show.Capabilities {
		switch strings.ToLower(c) {
		case "tools":
			caps.Tools = true
		case "vision":
			caps.Vision = true
		case "embedding":
			caps.Embedding = true
		}
	}
	if isEmbeddingFamily(model, show.Details.Family, show.Details.Families) {
		caps.Embedding = true
	}
	for k, v := range show.ModelInfo {
		if strings.HasSuffix(k, ".context_length") {
			switch n := v.(type) {
			case float64:
				caps.ContextWindow = int(n)
			case json.Number:
				if i, err := n.Int64(); err == nil {
					caps.ContextWindow = int(i)
				}
			}
		}
	}
	return caps
}

func isEmbeddingFamily(name, family string, families []string) bool {
	n := strings.ToLower(name)
	for _, bad := range []string{"embed", "bge-", "gte-", "e5-"} {
		if strings.Contains(n, bad) {
			return true
		}
	}
	f := strings.ToLower(family)
	if f == "bert" || f == "nomic-bert" {
		return true
	}
	for _, ff := range families {
		if ff == "bert" || ff == "nomic-bert" {
			return true
		}
	}
	return false
}

package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/ollama"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	ollamaapi "github.com/eino-contrib/ollama/api"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
)

const defaultNumPredict = 24576

// normalizeOllamaErrorTransport ensures non-JSON error bodies from proxies or
// Ollama (e.g. nginx "502 Bad Gateway" or plain-text 400) reach the eino
// client as valid JSON so ollamaapi.StatusError preserves the real HTTP code.
type normalizeOllamaErrorTransport struct {
	base http.RoundTripper
}

func (t normalizeOllamaErrorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp == nil || resp.StatusCode < 400 || resp.Body == nil {
		return resp, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8192))
	resp.Body.Close()
	if rerr != nil {
		return resp, rerr
	}
	if !json.Valid(body) {
		msg := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		body, _ = json.Marshal(map[string]string{"error": msg})
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Type", "application/json")
	return resp, nil
}

func pooledOllamaHTTPClient() *http.Client {
	hc := ollamaHTTPClient()
	hc.Transport = normalizeOllamaErrorTransport{base: hc.Transport}
	return hc
}

func newPooledClient(modelName string, thinking *ollamaapi.ThinkValue, format json.RawMessage, maxOutputTokens ...int64) (*Client, error) {
	if modelName == "" {
		modelName = DefaultModelName()
	}
	numPredict := defaultNumPredict
	for _, v := range maxOutputTokens {
		if v > 0 && int(v) < numPredict {
			numPredict = int(v)
		}
	}
	numCtx := 0
	if n, err := strconv.Atoi(os.Getenv("OLLAMA_NUM_CTX")); err == nil && n > 0 {
		numCtx = n
	}
	var penalty float32
	if len(format) > 0 {
		penalty = 1.1
		if raw := strings.TrimSpace(os.Getenv("OLLAMA_REPEAT_PENALTY")); raw != "" {
			if v, err := strconv.ParseFloat(raw, 32); err == nil && v > 0 {
				penalty = float32(v)
			}
		}
	}
	return &Client{
		pooled:        true,
		model:         modelName,
		thinking:      thinking,
		format:        format,
		numPredict:    numPredict,
		repeatPenalty: penalty,
		numCtx:        numCtx,
		backends:      make(map[string]llmpool.ChatBackend),
	}, nil
}

func messagesPromptBytes(msgs []*schema.Message) int {
	n := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		n += len(m.Content)
		for _, part := range m.MultiContent {
			n += len(part.Text)
		}
	}
	return n
}

func (c *Client) backendFor(cand llmpool.Candidate) (llmpool.ChatBackend, error) {
	numCtx := c.numCtx
	if cand.NumCtx > 0 {
		numCtx = cand.NumCtx
	}
	key := fmt.Sprintf("%d|%s|%s|%s|%d|%x", cand.ServerID, cand.BaseURL, cand.Secret, cand.ModelName, numCtx, sha256.Sum256(c.format))

	c.backendsMu.Lock()
	defer c.backendsMu.Unlock()
	if b, ok := c.backends[key]; ok {
		return b, nil
	}

	var (
		b   llmpool.ChatBackend
		err error
	)
	switch cand.Backend {
	case llmpool.BackendOpenAI:
		b = llmpool.NewOpenAIChatModel(llmpool.OpenAIConfig{
			BaseURL:    cand.BaseURL,
			APIKey:     cand.Secret,
			Model:      cand.ModelName,
			MaxTokens:  c.numPredict,
			NumCtx:     numCtx,
			Format:     c.format,
			HTTPClient: ollamaHTTPClient(),
		})
	default:
		keepAlive := 6 * time.Hour
		cfg := &ollama.ChatModelConfig{
			BaseURL:    cand.BaseURL,
			Model:      cand.ModelName,
			Thinking:   c.thinking,
			KeepAlive:  &keepAlive,
			HTTPClient: pooledOllamaHTTPClient(),
		}
		if len(c.format) > 0 {
			cfg.Format = c.format
		}
		opts := &ollama.Options{
			NumPredict: c.numPredict,
		}
		if numCtx > 0 {
			opts.NumCtx = numCtx
		}
		if c.repeatPenalty > 0 {
			opts.RepeatPenalty = c.repeatPenalty
		}
		cfg.Options = opts
		b, err = ollama.NewChatModel(context.Background(), cfg)
	}
	if err != nil {
		return nil, err
	}
	if len(c.backends) > 64 {
		c.backends = make(map[string]llmpool.ChatBackend)
	}
	c.backends[key] = b
	return b, nil
}

func (c *Client) routeRequest(msgs []*schema.Message) llmpool.RouteRequest {
	needsVision := false
	for _, m := range msgs {
		if m == nil {
			continue
		}
		for _, p := range m.MultiContent {
			if p.ImageURL != nil {
				needsVision = true
			}
		}
	}
	// c.promptBytes (from NewClientStructuredForPrompt) and msgs usually
	// describe the SAME prompt (the AI gateway passes both) — never sum them.
	promptBytes := messagesPromptBytes(msgs)
	if c.promptBytes > promptBytes {
		promptBytes = c.promptBytes
	}
	return llmpool.RouteRequest{
		Model:       c.model,
		Structured:  len(c.format) > 0,
		PromptBytes: promptBytes,
		MaxTokens:   c.numPredict,
		NeedsVision: needsVision,
	}
}

func (c *Client) pooledGenerate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	req := c.routeRequest(msgs)
	exclude := make(map[uint64]bool)
	maxAttempts := llmpool.MaxAttempts()
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lease, err := llmpool.Default.AcquireWait(ctx, req, exclude)
		if err != nil {
			if lastErr != nil && errors.Is(lastErr, llmpool.ErrPromptContextExceeded) {
				return nil, lastErr
			}
			return nil, err
		}

		backend, err := c.backendFor(lease.Candidate)
		if err != nil {
			lease.Release(err)
			lastErr = err
			exclude[lease.Candidate.ServerID] = true
			continue
		}

		c.setLastServer(lease.Candidate)
		resp, callErr := backend.Generate(ctx, msgs, opts...)
		lease.Release(callErr)
		if callErr == nil {
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		ce := llmpool.ClassifyError(callErr)
		if ce.Kind == llmpool.ErrKindCanceled || ce.Kind == llmpool.ErrKindFatal {
			return nil, callErr
		}
		if ce.Kind == llmpool.ErrKindContextExceeded {
			lastErr = fmt.Errorf("%w: %v", llmpool.ErrPromptContextExceeded, callErr)
			if !hasLargerWindowCandidate(req, lease.Candidate.ContextWindow) {
				return nil, lastErr
			}
			exclude[lease.Candidate.ServerID] = true
			continue
		}

		lastErr = callErr
		exclude[lease.Candidate.ServerID] = true
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, llmpool.ErrNoHealthyServer
}

func hasLargerWindowCandidate(req llmpool.RouteRequest, currentWin int) bool {
	for _, s := range llmpool.Default.Snapshot().Servers {
		if !s.Enabled {
			continue
		}
		for _, m := range s.Models {
			if !strings.EqualFold(m.Name, req.Model) || !m.Enabled {
				continue
			}
			win := m.Capabilities.ContextWindow
			if s.NumCtx > 0 && (win == 0 || s.NumCtx < win) {
				win = s.NumCtx
			}
			if win > currentWin {
				return true
			}
		}
	}
	return false
}

func (c *Client) pooledStream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	req := c.routeRequest(msgs)

	// Reject permanent mismatches (unknown model or unsupported capabilities)
	// synchronously, without failing on temporary saturation — the goroutine
	// below uses AcquireWait to queue for a free slot.
	if err := llmpool.Default.CheckCapabilities(req); err != nil {
		return nil, err
	}

	sr, sw := schema.Pipe[*schema.Message](32)
	go func() {
		defer sw.Close()

		exclude := make(map[uint64]bool)
		maxAttempts := llmpool.MaxAttempts()
		var lastErr error

		for attempt := 0; attempt < maxAttempts; attempt++ {
			if ctx.Err() != nil {
				return
			}
			lease, acqErr := llmpool.Default.AcquireWait(ctx, req, exclude)
			if acqErr != nil {
				if lastErr != nil && errors.Is(lastErr, llmpool.ErrPromptContextExceeded) {
					sw.Send(nil, lastErr)
				} else {
					sw.Send(nil, acqErr)
				}
				return
			}

			backend, bErr := c.backendFor(lease.Candidate)
			if bErr != nil {
				lease.Release(bErr)
				lastErr = bErr
				exclude[lease.Candidate.ServerID] = true
				continue
			}

			c.setLastServer(lease.Candidate)
			backendSR, sErr := backend.Stream(ctx, msgs, opts...)
			if sErr != nil {
				lease.Release(sErr)
				if ctx.Err() != nil {
					return
				}
				ce := llmpool.ClassifyError(sErr)
				if ce.Kind == llmpool.ErrKindCanceled || ce.Kind == llmpool.ErrKindFatal {
					sw.Send(nil, sErr)
					return
				}
				if ce.Kind == llmpool.ErrKindContextExceeded {
					lastErr = fmt.Errorf("%w: %v", llmpool.ErrPromptContextExceeded, sErr)
					if !hasLargerWindowCandidate(req, lease.Candidate.ContextWindow) {
						sw.Send(nil, lastErr)
						return
					}
					exclude[lease.Candidate.ServerID] = true
					continue
				}
				lastErr = sErr
				exclude[lease.Candidate.ServerID] = true
				continue
			}

			sentAny := false
			retry := false
			for {
				chunk, rErr := backendSR.Recv()
				if errors.Is(rErr, io.EOF) {
					backendSR.Close()
					lease.Release(nil)
					return
				}
				if rErr != nil {
					backendSR.Close()
					lease.Release(rErr)
					if ctx.Err() != nil {
						return
					}
					ce := llmpool.ClassifyError(rErr)
					if !sentAny && attempt+1 < maxAttempts && ce.Kind != llmpool.ErrKindFatal && ce.Kind != llmpool.ErrKindCanceled {
						if ce.Kind == llmpool.ErrKindContextExceeded && !hasLargerWindowCandidate(req, lease.Candidate.ContextWindow) {
							sw.Send(nil, fmt.Errorf("%w: %v", llmpool.ErrPromptContextExceeded, rErr))
							return
						}
						lastErr = rErr
						exclude[lease.Candidate.ServerID] = true
						retry = true
						break
					}
					sw.Send(nil, rErr)
					return
				}
				if chunk == nil {
					continue
				}
				sentAny = true
				if sw.Send(chunk, nil) {
					backendSR.Close()
					lease.Release(ctx.Err())
					return
				}
			}
			if !retry {
				return
			}
		}
		if lastErr != nil {
			sw.Send(nil, lastErr)
		}
	}()

	return sr, nil
}

func (c *Client) setLastServer(cand llmpool.Candidate) {
	c.lastMu.Lock()
	c.lastBaseURL = cand.BaseURL
	c.lastHandle = cand.ServerHandle
	c.lastMu.Unlock()
}

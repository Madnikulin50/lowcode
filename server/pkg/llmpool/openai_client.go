package llmpool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ChatBackend is the common contract implemented by both Ollama and
// OpenAI-compatible chat models.
type ChatBackend interface {
	Generate(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error)
	Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error)
}

type OpenAIConfig struct {
	BaseURL    string
	APIKey     string
	Model      string
	MaxTokens  int
	NumCtx     int
	Format     json.RawMessage
	HTTPClient *http.Client
}

type OpenAIChatModel struct {
	cfg OpenAIConfig
	hc  *http.Client
}

var _ ChatBackend = &OpenAIChatModel{}

func NewOpenAIChatModel(cfg OpenAIConfig) *OpenAIChatModel {
	hc := cfg.HTTPClient
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = 60 * time.Minute
		hc = &http.Client{Timeout: 90 * time.Minute, Transport: tr}
	}
	return &OpenAIChatModel{cfg: cfg, hc: hc}
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    interface{}   `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type oaiRequest struct {
	Model          string         `json:"model"`
	Messages       []oaiMessage   `json:"messages"`
	Stream         bool           `json:"stream"`
	StreamOptions  *oaiStreamOpts `json:"stream_options,omitempty"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
	Tools          []oaiTool      `json:"tools,omitempty"`
	ResponseFormat interface{}    `json:"response_format,omitempty"`
}

type oaiStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string      `json:"name"`
		Description string      `json:"description,omitempty"`
		Parameters  interface{} `json:"parameters,omitempty"`
	} `json:"function"`
}

func toOAIMessages(msgs []*schema.Message) []oaiMessage {
	out := make([]oaiMessage, 0, len(msgs))
	for _, m := range msgs {
		if m == nil {
			continue
		}
		om := oaiMessage{Role: string(m.Role), ToolCallID: m.ToolCallID, Name: m.Name}
		if len(m.MultiContent) > 0 {
			parts := make([]map[string]interface{}, 0, len(m.MultiContent))
			for _, part := range m.MultiContent {
				if part.Text != "" {
					parts = append(parts, map[string]interface{}{"type": "text", "text": part.Text})
				}
				if part.ImageURL != nil && part.ImageURL.URL != "" {
					parts = append(parts, map[string]interface{}{
						"type":      "image_url",
						"image_url": map[string]string{"url": part.ImageURL.URL},
					})
				}
			}
			om.Content = parts
		} else {
			om.Content = m.Content
		}
		for _, tc := range m.ToolCalls {
			var c oaiToolCall
			c.ID = tc.ID
			c.Type = "function"
			c.Function.Name = tc.Function.Name
			c.Function.Arguments = tc.Function.Arguments
			om.ToolCalls = append(om.ToolCalls, c)
		}
		out = append(out, om)
	}
	return out
}

func buildOAIRequest(msgs []*schema.Message, cfg OpenAIConfig, stream bool, opts ...model.Option) *oaiRequest {
	common := model.GetCommonOptions(&model.Options{}, opts...)
	req := &oaiRequest{
		Model:    cfg.Model,
		Messages: toOAIMessages(msgs),
		Stream:   stream,
	}
	if stream {
		req.StreamOptions = &oaiStreamOpts{IncludeUsage: true}
	}
	if cfg.MaxTokens > 0 {
		req.MaxTokens = cfg.MaxTokens
	}
	for _, t := range common.Tools {
		if t == nil {
			continue
		}
		var ot oaiTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Desc
		var params interface{}
		if t.ParamsOneOf != nil {
			if js, err := t.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
				params = js
			}
		}
		ot.Function.Parameters = params
		req.Tools = append(req.Tools, ot)
	}
	if len(cfg.Format) > 0 && string(cfg.Format) != "null" {
		var schemaObj interface{}
		if err := json.Unmarshal(cfg.Format, &schemaObj); err == nil {
			req.ResponseFormat = map[string]interface{}{
				"type": "json_schema",
				"json_schema": map[string]interface{}{
					"name":   "structured_output",
					"strict": true,
					"schema": schemaObj,
				},
			}
		}
	}
	return req
}

func (m *OpenAIChatModel) do(ctx context.Context, req *oaiRequest) (*http.Response, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIV1Base(m.cfg.BaseURL)+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	withAuth(httpReq, m.cfg.APIKey)
	resp, err := m.hc.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("openai chat status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

func (m *OpenAIChatModel) Generate(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	resp, err := m.do(ctx, buildOAIRequest(messages, m.cfg, false, opts...))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out struct {
		Choices []struct {
			Message      oaiMessage `json:"message"`
			FinishReason string     `json:"finish_reason"`
		} `json:"choices"`
		Usage *oaiUsage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 {
		return nil, errors.New("openai chat returned no choices")
	}
	ch := out.Choices[0]
	msg := &schema.Message{
		Role:      schema.Assistant,
		ToolCalls: fromOAIToolCalls(ch.Message.ToolCalls),
		ResponseMeta: &schema.ResponseMeta{
			FinishReason: ch.FinishReason,
		},
	}
	if s, ok := ch.Message.Content.(string); ok {
		msg.Content = s
	}
	if out.Usage != nil {
		msg.ResponseMeta.Usage = &schema.TokenUsage{
			PromptTokens:     out.Usage.PromptTokens,
			CompletionTokens: out.Usage.CompletionTokens,
			TotalTokens:      out.Usage.TotalTokens,
		}
	}
	return msg, nil
}

type oaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type oaiStreamChunk struct {
	Choices []struct {
		Delta struct {
			Role             string        `json:"role"`
			Content          string        `json:"content"`
			ReasoningContent string        `json:"reasoning_content"`
			ToolCalls        []oaiToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *oaiUsage `json:"usage"`
}

func (m *OpenAIChatModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	resp, err := m.do(ctx, buildOAIRequest(messages, m.cfg, true, opts...))
	if err != nil {
		return nil, err
	}

	sr, sw := schema.Pipe[*schema.Message](32)
	go func() {
		defer sw.Close()
		defer resp.Body.Close()

		var (
			pendingTools = map[int]*oaiToolCall{}
			toolOrder    []int
			usage        *oaiUsage
			finish       string
			sentTools    bool
		)

		flushTools := func() bool {
			if sentTools || len(pendingTools) == 0 {
				return false
			}
			sentTools = true
			calls := make([]oaiToolCall, 0, len(toolOrder))
			for _, idx := range toolOrder {
				if tc := pendingTools[idx]; tc != nil {
					calls = append(calls, *tc)
				}
			}
			return sw.Send(&schema.Message{Role: schema.Assistant, ToolCalls: fromOAIToolCalls(calls)}, nil)
		}

		sentUsage := false
		flushUsage := func() bool {
			if sentUsage || (usage == nil && finish == "") {
				return false
			}
			sentUsage = true
			meta := &schema.ResponseMeta{FinishReason: finish}
			if usage != nil {
				meta.Usage = &schema.TokenUsage{
					PromptTokens:     usage.PromptTokens,
					CompletionTokens: usage.CompletionTokens,
					TotalTokens:      usage.TotalTokens,
				}
			}
			return sw.Send(&schema.Message{Role: schema.Assistant, ResponseMeta: meta}, nil)
		}

		reader := bufio.NewReaderSize(resp.Body, 64*1024)
		for {
			line, rerr := reader.ReadString('\n')
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if data == "[DONE]" {
					if flushTools() {
						return
					}
					flushUsage()
					return
				}
				if data != "" {
					var chunk oaiStreamChunk
					if err := json.Unmarshal([]byte(data), &chunk); err == nil {
						if chunk.Usage != nil {
							usage = chunk.Usage
						}
						for _, ch := range chunk.Choices {
							if ch.FinishReason != nil && *ch.FinishReason != "" {
								finish = *ch.FinishReason
							}
							d := ch.Delta
							for _, tc := range d.ToolCalls {
								idx := 0
								if tc.Index != nil {
									idx = *tc.Index
								}
								cur, ok := pendingTools[idx]
								if !ok {
									cur = &oaiToolCall{}
									pendingTools[idx] = cur
									toolOrder = append(toolOrder, idx)
								}
								if tc.ID != "" {
									cur.ID = tc.ID
								}
								if tc.Function.Name != "" {
									cur.Function.Name = tc.Function.Name
								}
								cur.Function.Arguments += tc.Function.Arguments
							}
							if d.Content != "" || d.ReasoningContent != "" {
								if sw.Send(&schema.Message{
									Role:             schema.Assistant,
									Content:          d.Content,
									ReasoningContent: d.ReasoningContent,
								}, nil) {
									return
								}
							}
							if ch.FinishReason != nil && *ch.FinishReason != "" {
								if flushTools() {
									return
								}
							}
						}
					}
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					if flushTools() {
						return
					}
					flushUsage()
					return
				}
				sw.Send(nil, rerr)
				return
			}
		}
	}()

	return sr, nil
}

func fromOAIToolCalls(calls []oaiToolCall) []schema.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]schema.ToolCall, 0, len(calls))
	for i, c := range calls {
		idx := i
		out = append(out, schema.ToolCall{
			Index: &idx,
			ID:    c.ID,
			Type:  "function",
			Function: schema.FunctionCall{
				Name:      c.Function.Name,
				Arguments: c.Function.Arguments,
			},
		})
	}
	return out
}

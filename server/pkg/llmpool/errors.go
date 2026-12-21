package llmpool

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	ollamaapi "github.com/eino-contrib/ollama/api"
)

type ErrorKind int

const (
	ErrKindFatal ErrorKind = iota
	ErrKindTransient
	ErrKindContextExceeded
	ErrKindCanceled
)

type ClassifiedError struct {
	Kind ErrorKind
	Code string
	Err  error
}

func (e *ClassifiedError) Error() string {
	if e.Err == nil {
		return e.Code
	}
	return e.Err.Error()
}

func (e *ClassifiedError) Unwrap() error { return e.Err }

// ClassifyError maps a backend failure to a routing decision.
func ClassifyError(err error) *ClassifiedError {
	if err == nil {
		return nil
	}
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		return ce
	}
	if errors.Is(err, context.Canceled) {
		return &ClassifiedError{Kind: ErrKindCanceled, Code: "canceled", Err: err}
	}
	var capErr *CapabilityError
	if errors.As(err, &capErr) {
		return &ClassifiedError{Kind: ErrKindFatal, Code: "model_capability_mismatch", Err: err}
	}
	if errors.Is(err, ErrPoolBusy) {
		return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_pool_exhausted", Err: err}
	}
	if errors.Is(err, ErrNoHealthyServer) {
		return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_pool_exhausted", Err: err}
	}
	if errors.Is(err, ErrModelNotInPool) {
		return &ClassifiedError{Kind: ErrKindFatal, Code: "model_unavailable", Err: err}
	}

	var ollamaStatus ollamaapi.StatusError
	if errors.As(err, &ollamaStatus) {
		if ollamaStatus.StatusCode == http.StatusNotFound || ollamaStatus.StatusCode == http.StatusTooManyRequests || ollamaStatus.StatusCode >= 500 {
			msg := strings.ToLower(ollamaStatus.ErrorMessage)
			if isContextExceededMessage(msg) {
				return &ClassifiedError{Kind: ErrKindContextExceeded, Code: "prompt_context_exceeded", Err: err}
			}
			return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_call_failed", Err: err}
		}
		return &ClassifiedError{Kind: ErrKindFatal, Code: "ai_call_failed", Err: err}
	}

	msg := strings.ToLower(err.Error())
	if isContextExceededMessage(msg) {
		return &ClassifiedError{Kind: ErrKindContextExceeded, Code: "prompt_context_exceeded", Err: err}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_call_failed", Err: err}
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_call_failed", Err: err}
	}

	switch {
	case strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "connection reset"),
		strings.Contains(msg, "no such host"),
		strings.Contains(msg, "eof"),
		strings.Contains(msg, "broken pipe"),
		strings.Contains(msg, "openai chat status 429"),
		strings.Contains(msg, "openai chat status 500"),
		strings.Contains(msg, "openai chat status 502"),
		strings.Contains(msg, "openai chat status 503"),
		strings.Contains(msg, "openai chat status 504"),
		strings.Contains(msg, "status 429"),
		strings.Contains(msg, "status 500"),
		strings.Contains(msg, "status 502"),
		strings.Contains(msg, "status 503"),
		strings.Contains(msg, "status 504"),
		strings.Contains(msg, "429 too many"),
		strings.Contains(msg, "model not found"),
		strings.Contains(msg, "model '"):
		return &ClassifiedError{Kind: ErrKindTransient, Code: "ai_call_failed", Err: err}
	}
	return &ClassifiedError{Kind: ErrKindFatal, Code: "ai_call_failed", Err: err}
}

func isContextExceededMessage(msg string) bool {
	return strings.Contains(msg, "prompt is longer than the context length") ||
		strings.Contains(msg, "exceed_context_size_error") ||
		strings.Contains(msg, "context length currently available") ||
		strings.Contains(msg, "context_window_exceeded") ||
		strings.Contains(msg, "maximum context length")
}

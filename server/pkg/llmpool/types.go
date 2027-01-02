// Package llmpool provides in-memory registry, health checking, capability
// matching and least-loaded balancing over multiple Ollama and
// OpenAI-compatible LLM backends. It intentionally does not import
// system/*, compose/* or store/* so pkg/chat can depend on it without cycles.
package llmpool

import (
	"errors"
	"fmt"
	"time"
)

type BackendKind string

const (
	BackendOllama BackendKind = "ollama"
	BackendOpenAI BackendKind = "openai"
)

type HealthState string

const (
	HealthUnknown   HealthState = "unknown"
	HealthHealthy   HealthState = "healthy"
	HealthUnhealthy HealthState = "unhealthy"
	HealthDisabled  HealthState = "disabled"
)

const (
	// MaxFallbackHops bounds fallback chain traversal (initial + 3 hops).
	MaxFallbackHops = 4
	// MaxRouteEvents is the capacity of the in-memory routing event ring.
	MaxRouteEvents = 200
)

var (
	ErrNoHealthyServer       = errors.New("no healthy LLM servers available in the pool")
	ErrPoolBusy              = errors.New("all LLM servers hosting the model are temporarily busy")
	ErrModelNotInPool        = errors.New("requested model is not available on any LLM server in the pool")
	ErrCapabilityMismatch    = errors.New("no LLM server in the pool satisfies the model capabilities required by this call")
	ErrPromptContextExceeded = errors.New("prompt exceeds the context window of all candidate models")
)

// CapabilityError explains which requirement filtered out all candidates.
type CapabilityError struct {
	Model  string
	Reason string
}

func (e *CapabilityError) Error() string {
	return fmt.Sprintf("%s: model %q (%s)", ErrCapabilityMismatch, e.Model, e.Reason)
}

func (e *CapabilityError) Unwrap() error { return ErrCapabilityMismatch }

type Capabilities struct {
	Structured    bool `json:"structured"`
	Tools         bool `json:"tools"`
	Vision        bool `json:"vision"`
	Embedding     bool `json:"embedding"`
	ContextWindow int  `json:"contextWindow"`
}

type ModelSnapshot struct {
	ID            uint64
	ServerID      uint64
	Name          string
	Enabled       bool
	Capabilities  Capabilities
	FallbackModel string
}

type ServerSnapshot struct {
	ID             uint64
	Handle         string
	Name           string
	Backend        BackendKind
	URL            string
	Secret         string
	Priority       int
	Enabled        bool
	MaxInFlight    int
	MaxPromptBytes int
	NumCtx         int
	Models         []ModelSnapshot
}

type Snapshot struct {
	Servers []ServerSnapshot
}

type RouteRequest struct {
	Model       string
	Structured  bool
	NeedsTools  bool
	NeedsVision bool

	// NeedsEmbedding — маршрут на эмбеддинги: селектор выбирает только
	// модели с Capabilities.Embedding (и наоборот — эмбеддинг-модели не
	// обслуживают чат).
	NeedsEmbedding bool

	PromptBytes int
	MaxTokens   int
}

type Candidate struct {
	ServerID      uint64
	ServerHandle  string
	Backend       BackendKind
	BaseURL       string
	Secret        string
	ModelName     string
	NumCtx        int
	ContextWindow int
	Priority      int
	InFlight      int
}

type Lease struct {
	Candidate      Candidate
	RequestedModel string
	Attempt        int
	Fallback       bool
	StartedAt      time.Time

	release func(error)
}

// Release finishes the attempt and frees the server's in-flight slot.
// It is safe to call Release multiple times; only the first call takes effect.
func (l *Lease) Release(err error) {
	if l != nil && l.release != nil {
		l.release(err)
	}
}

type RouteEvent struct {
	Timestamp      time.Time `json:"timestamp"`
	ModelRequested string    `json:"modelRequested"`
	ModelUsed      string    `json:"modelUsed"`
	ServerHandle   string    `json:"serverHandle"`
	Attempt        int       `json:"attempt"`
	Outcome        string    `json:"outcome"` // ok | failed
	Fallback       bool      `json:"fallback,omitempty"`
	Error          string    `json:"error,omitempty"`
	DurationMs     int64     `json:"durationMs"`
}

type ServerStatus struct {
	ID          uint64        `json:"id,string"`
	Handle      string        `json:"handle"`
	Backend     BackendKind   `json:"backend"`
	URL         string        `json:"url"`
	Priority    int           `json:"priority"`
	Enabled     bool          `json:"enabled"`
	Health      HealthState   `json:"health"`
	InFlight    int           `json:"inFlight"`
	MaxInFlight int           `json:"maxInFlight"`
	TotalCalls  uint64        `json:"totalCalls"`
	TotalErrors uint64        `json:"totalErrors"`
	Models      []ModelStatus `json:"models"`
}

type ModelStatus struct {
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	Structured    bool   `json:"structured"`
	Tools         bool   `json:"tools"`
	Vision        bool   `json:"vision"`
	ContextWindow int    `json:"contextWindow"`
}

type PoolTotals struct {
	Calls     uint64 `json:"calls"`
	Errors    uint64 `json:"errors"`
	Failovers uint64 `json:"failovers"`
}

type PoolStatus struct {
	EnabledServers int            `json:"enabledServers"`
	HealthyServers int            `json:"healthyServers"`
	TotalInFlight  int            `json:"totalInFlight"`
	SumMaxInFlight int            `json:"sumMaxInFlight"`
	Totals         PoolTotals     `json:"totals"`
	Servers        []ServerStatus `json:"servers"`
	Events         []RouteEvent   `json:"events"`
}

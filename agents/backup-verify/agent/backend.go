package agent

import (
	"context"
	"fmt"

	"github.com/madnikulin50/lowcode/agents/sdk"
)

// Backend адаптирует Agent к контракту lowcode.agent.v1: асинхронные
// операции — StartJob, синхронные (system-test, due) — Call.
type Backend struct {
	a *Agent
}

func NewBackend(a *Agent) *Backend { return &Backend{a: a} }

func (b *Backend) StartJob(ctx context.Context, req sdk.StartRequest) (*sdk.Envelope, error) {
	st, err := b.a.StartJob(req)
	if err != nil {
		return nil, err
	}
	return Envelope(st, sdk.KindProgress), nil
}

func (b *Backend) GetJob(id string) *sdk.Envelope {
	b.a.mu.RLock()
	st := b.a.jobs[id]
	b.a.mu.RUnlock()
	if st == nil {
		return nil
	}
	return Envelope(st, sdk.KindFromStatus(st.Status))
}

func (b *Backend) ListJobs() []*sdk.Envelope {
	b.a.mu.RLock()
	defer b.a.mu.RUnlock()
	out := make([]*sdk.Envelope, 0, len(b.a.jobs))
	for _, st := range b.a.jobs {
		out = append(out, Envelope(st, sdk.KindFromStatus(st.Status)))
	}
	return out
}

// Call — синхронные операции (POST /api/call/{op}).
func (b *Backend) Call(ctx context.Context, operation string, req sdk.StartRequest) (any, error) {
	switch operation {
	case "system-test":
		return b.a.SystemTest(ctx, req)
	case "due":
		return b.a.Due(ctx, req)
	default:
		return nil, fmt.Errorf("unknown sync operation %q", operation)
	}
}

// Health — расширенный healthcheck (HealthBackend).
func (b *Backend) Health(ctx context.Context) map[string]any {
	return b.a.Health(ctx)
}

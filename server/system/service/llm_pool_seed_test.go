package service

import (
	"context"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func TestLlmPoolSeedFromEnvIfEmpty(t *testing.T) {
	req := require.New(t)
	s := makeVaultTestStore(t)
	resetLlmPoolTables(t, s)
	svc := &llmPool{store: s, pool: llmpool.New()}
	ctx := vaultTestUserCtx(context.Background(), 1)

	t.Setenv("OLLAMA_URL", "http://127.0.0.1:11434")
	t.Setenv("OLLAMA_URL_2", "http://192.168.173.78:11434")
	t.Setenv("OLLAMA_MODEL_2", "qwen3.5:gpu")
	t.Setenv("OLLAMA_URL_3", "http://127.0.0.1:11434/") // duplicate of default -> skipped
	t.Setenv("OLLAMA_LARGE_PROMPT_BYTES", "204800")

	req.NoError(svc.SeedFromEnvIfEmpty(ctx))
	snap := svc.Pool().Snapshot()
	req.Len(snap.Servers, 2)
	req.Equal("default", snap.Servers[0].Handle)
	req.Equal(204800, snap.Servers[0].MaxPromptBytes)
	req.Equal("env-secondary-2", snap.Servers[1].Handle)
	req.Equal("http://192.168.173.78:11434", snap.Servers[1].URL)
	req.Len(snap.Servers[1].Models, 1)
	req.Equal("qwen3.5:gpu", snap.Servers[1].Models[0].Name)

	// Admin edits must not be overwritten by a second seed call.
	servers, _, err := svc.storeSearchAll(ctx)
	req.NoError(err)
	req.Len(servers, 2)
	servers[0].Name = "Custom name"
	req.NoError(svc.UpdatePriorityOnly(ctx, servers[0]))

	t.Setenv("OLLAMA_URL", "http://10.0.0.1:11434")
	req.NoError(svc.SeedFromEnvIfEmpty(ctx))
	snap2 := svc.Pool().Snapshot()
	req.Len(snap2.Servers, 2)
	for _, srv := range snap2.Servers {
		req.NotEqual("http://10.0.0.1:11434", srv.URL)
	}
}

// helpers to inspect persisted rows directly
func (svc *llmPool) storeSearchAll(ctx context.Context) (types.LlmServerSet, types.LlmServerFilter, error) {
	return svc.store.SearchLlmServers(ctx, types.LlmServerFilter{})
}

func (svc *llmPool) UpdatePriorityOnly(ctx context.Context, s *types.LlmServer) error {
	return svc.store.UpdateLlmServer(ctx, s)
}

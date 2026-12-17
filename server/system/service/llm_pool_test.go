package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func resetLlmPoolTables(t *testing.T, s store.Storer) {
	t.Helper()
	ctx := context.Background()
	models, _, err := store.SearchLlmModels(ctx, s, types.LlmModelFilter{Deleted: filter.StateInclusive})
	require.NoError(t, err)
	for _, m := range models {
		require.NoError(t, store.DeleteLlmModel(ctx, s, m))
	}
	servers, _, err := store.SearchLlmServers(ctx, s, types.LlmServerFilter{Deleted: filter.StateInclusive})
	require.NoError(t, err)
	for _, srv := range servers {
		require.NoError(t, store.DeleteLlmServer(ctx, s, srv))
	}
}

func TestLlmPoolService(t *testing.T) {
	req := require.New(t)
	req.NoError(secrets.SetKeysForTest([]string{secretsTestKey(t)}))
	defer secrets.SetKeysForTest(nil)

	s := makeVaultTestStore(t)
	resetLlmPoolTables(t, s)
	acRBAC := rbac.NewService(zap.NewNop(), nil)
	svc := &llmPool{
		store: s,
		ac:    &accessControl{rbac: acRBAC},
		pool:  llmpool.New(),
	}

	adminCtx := vaultTestUserCtx(context.Background(), 1001)
	roleID := uint64(777)
	adminCtx = intAuth.SetIdentityToContext(adminCtx, func() *types.User {
		u := &types.User{ID: 1001}
		u.SetRoles(roleID)
		return u
	}())
	acRBAC.UpdateRoles(rbac.CommonRole.Make(roleID, "llm-admins"))
	req.NoError(acRBAC.Grant(adminCtx,
		rbac.AllowRule(roleID, types.ComponentRbacResource(), "llm-servers.search"),
		rbac.AllowRule(roleID, types.ComponentRbacResource(), "llm-server.create"),
		rbac.AllowRule(roleID, types.ComponentRbacResource(), "llm-server.test"),
		rbac.AllowRule(roleID, types.ComponentRbacResource(), "llm-models.search"),
		rbac.AllowRule(roleID, types.LlmServerRbacResource(0), "read"),
		rbac.AllowRule(roleID, types.LlmServerRbacResource(0), "update"),
		rbac.AllowRule(roleID, types.LlmServerRbacResource(0), "delete"),
		rbac.AllowRule(roleID, types.LlmServerRbacResource(0), "test"),
		rbac.AllowRule(roleID, types.LlmModelRbacResource(0), "read"),
		rbac.AllowRule(roleID, types.LlmModelRbacResource(0), "update"),
	))

	anonCtx := vaultTestUserCtx(context.Background(), 2002)

	// RBAC: anonymous cannot create or list.
	_, err := svc.Create(anonCtx, &LlmServerInput{Handle: "a", Name: "A", URL: "http://localhost:11434"})
	req.Error(err)
	_, err = svc.List(anonCtx, types.LlmServerFilter{})
	req.Error(err)

	created, err := svc.Create(adminCtx, &LlmServerInput{
		Handle:   "gpu-78",
		Name:     "GPU 78",
		Backend:  "ollama",
		URL:      "192.168.173.78:11434/",
		Secret:   "my-token",
		Priority: nil,
	})
	req.NoError(err)
	req.Equal("http://192.168.173.78:11434", created.URL)
	req.Equal(secrets.Mask, created.Secret)
	req.Equal(types.DefaultLlmServerPriority, created.Priority)

	stored, err := store.LookupLlmServerByID(adminCtx, s, created.ID)
	req.NoError(err)
	req.NotEqual("my-token", stored.Secret)
	dec, err := secrets.DecryptLlmServer(stored.ID, stored.Secret)
	req.NoError(err)
	req.Equal("my-token", dec)

	// Duplicate URL rejected (FR-009).
	_, err = svc.Create(adminCtx, &LlmServerInput{Handle: "other", Name: "Other", URL: "http://192.168.173.78:11434"})
	req.True(errors.Is(err, store.ErrNotUnique) || err != nil)

	// Duplicate handle rejected.
	_, err = svc.Create(adminCtx, &LlmServerInput{Handle: "gpu-78", Name: "Other", URL: "http://10.0.0.9:11434"})
	req.Error(err)

	// Unreachable server can still be registered (FR-009).
	down, err := svc.Create(adminCtx, &LlmServerInput{Handle: "down", Name: "Down", URL: "http://127.0.0.1:1"})
	req.NoError(err)
	probe, err := svc.TestServer(adminCtx, down.ID)
	req.NoError(err)
	req.False(probe.OK)
	req.NotEmpty(probe.Error)

	// Keep-old secret on update with mask.
	upd, err := svc.Update(adminCtx, created.ID, &LlmServerInput{
		Handle:  "gpu-78",
		Name:    "GPU 78 updated",
		Backend: "ollama",
		URL:     "http://192.168.173.78:11434",
		Secret:  secrets.Mask,
	})
	req.NoError(err)
	req.Equal(secrets.Mask, upd.Secret)
	stored, _ = store.LookupLlmServerByID(adminCtx, s, created.ID)
	dec, _ = secrets.DecryptLlmServer(stored.ID, stored.Secret)
	req.Equal("my-token", dec)

	// Model tuning via discovery + UpdateModel.
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen3.5:latest","details":{"family":"qwen3"}}]}`))
			return
		}
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":32768}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollama.Close()

	live, err := svc.Create(adminCtx, &LlmServerInput{Handle: "live", Name: "Live", URL: ollama.URL})
	req.NoError(err)
	probe, _ = svc.TestServer(adminCtx, live.ID)
	req.True(probe.OK, probe.Error)
	req.Equal([]string{"qwen3.5:latest"}, probe.ModelsAdded)

	models, err := svc.ListModels(adminCtx)
	req.NoError(err)
	var modelID uint64
	for _, m := range models {
		if m.ServerID == live.ID {
			modelID = m.ID
			req.True(m.Structured)
			req.True(m.Tools)
			req.False(m.Vision)
			req.Equal(32768, m.ContextWindow)
		}
	}
	req.NotZero(modelID)

	fb := "qwen3:8b"
	cw := 16384
	_, warnings, err := svc.UpdateModel(adminCtx, modelID, &LlmModelInput{ContextWindow: &cw, FallbackModel: &fb})
	req.NoError(err)
	req.Empty(warnings)

	// Manual caps survive subsequent probes.
	_, err = svc.TestServer(adminCtx, live.ID)
	req.NoError(err)
	mAfter, err := store.LookupLlmModelByID(adminCtx, s, modelID)
	req.NoError(err)
	req.Equal(16384, mAfter.ContextWindow)
	req.Equal("qwen3:8b", mAfter.FallbackModel)

	// Delete hides server from snapshot.
	req.NoError(svc.Delete(adminCtx, live.ID))
	_, err = svc.FindByID(adminCtx, live.ID)
	req.NoError(err) // soft-deleted row still readable by ID, but excluded from pool
	for _, ps := range svc.Pool().Snapshot().Servers {
		req.NotEqual(live.ID, ps.ID)
	}
}

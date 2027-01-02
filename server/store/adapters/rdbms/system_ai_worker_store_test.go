package rdbms_test

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func setupAiWorkerStore(t *testing.T) (*rdbms.Store, context.Context) {
	t.Helper()

	ctx := context.Background()
	st, err := sqlite.ConnectInMemory(ctx)
	require.NoError(t, err)
	s := st.(*rdbms.Store)
	t.Cleanup(func() {
		if c, ok := s.DB.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	})
	require.NoError(t, s.Upgrade(ctx))
	return s, ctx
}

func TestAiWorkerCRUDAndUniqueHandle(t *testing.T) {
	s, ctx := setupAiWorkerStore(t)
	req := require.New(t)

	w := &systemType.AiWorker{
		ID: 1, Handle: "engineer", Name: "Инженер", SystemPrompt: "prompt",
		Enabled: true, TemplateKey: "engineer", CreatedAt: time.Now().UTC(),
	}
	req.NoError(w.SetNamespaces([]string{"10", "*"}))
	req.NoError(w.SetTools(systemType.AiWorkerTools{Documents: true, Agents: []string{"pto"}}))
	req.NoError(store.CreateAiWorker(ctx, s, w))

	got, err := store.LookupAiWorkerByHandle(ctx, s, "engineer")
	req.NoError(err)
	req.Equal(uint64(1), got.ID)
	req.Equal("engineer", got.LicenseKey())
	tools, err := got.Tools()
	req.NoError(err)
	req.True(tools.Documents)
	req.Equal([]string{"pto"}, tools.Agents)
	req.True(got.AllowsNamespace(999))

	// handle must be unique among live workers
	dup := &systemType.AiWorker{ID: 2, Handle: "engineer", Name: "dup", CreatedAt: time.Now().UTC()}
	req.ErrorIs(store.CreateAiWorker(ctx, s, dup), store.ErrNotUnique)

	// soft delete frees the handle
	now := time.Now().UTC()
	got.DeletedAt = &now
	req.NoError(store.UpdateAiWorker(ctx, s, got))
	req.NoError(store.CreateAiWorker(ctx, s, dup))

	set, _, err := store.SearchAiWorkers(ctx, s, systemType.AiWorkerFilter{Deleted: filter.StateExcluded})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal(uint64(2), set[0].ID)
}

func TestAiWorkerNamespacesDefaultDeny(t *testing.T) {
	w := &systemType.AiWorker{}
	if w.AllowsNamespace(1) {
		t.Fatal("worker without namespaces must be unavailable everywhere")
	}
	if w.LicenseKey() != systemType.AiWorkerCustomLicenseKey {
		t.Fatal("worker without template must use custom license key")
	}
	_ = w.SetNamespaces([]string{"5"})
	if !w.AllowsNamespace(5) || w.AllowsNamespace(6) {
		t.Fatal("namespace list must match exactly")
	}
}

func TestAiWorkerPipelineCRUD(t *testing.T) {
	s, ctx := setupAiWorkerStore(t)
	req := require.New(t)

	p := &systemType.AiWorkerPipeline{ID: 1, Handle: "review", Name: "Review", Enabled: true, CreatedAt: time.Now().UTC()}
	req.NoError(p.SetSteps([]systemType.AiWorkerPipelineStep{{WorkerID: 1, Instruction: "a"}, {WorkerID: 2}}))
	req.NoError(store.CreateAiWorkerPipeline(ctx, s, p))

	got, err := store.LookupAiWorkerPipelineByHandle(ctx, s, "review")
	req.NoError(err)
	steps, err := got.Steps()
	req.NoError(err)
	req.Len(steps, 2)
	req.Equal(uint64(2), steps[1].WorkerID)

	dup := &systemType.AiWorkerPipeline{ID: 2, Handle: "review", CreatedAt: time.Now().UTC()}
	req.ErrorIs(store.CreateAiWorkerPipeline(ctx, s, dup), store.ErrNotUnique)
}

func TestAiWorkerDocumentFilterByWorker(t *testing.T) {
	s, ctx := setupAiWorkerStore(t)
	req := require.New(t)

	now := time.Now().UTC()
	req.NoError(store.CreateAiWorkerDocument(ctx, s,
		&systemType.AiWorkerDocument{ID: 1, WorkerID: 10, Name: "a.pdf", Status: systemType.AiWorkerDocStatusReady, CreatedAt: now},
		&systemType.AiWorkerDocument{ID: 2, WorkerID: 11, Name: "b.pdf", Status: systemType.AiWorkerDocStatusQueued, CreatedAt: now},
	))

	set, _, err := store.SearchAiWorkerDocuments(ctx, s, systemType.AiWorkerDocumentFilter{WorkerID: 10, Deleted: filter.StateExcluded})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal("a.pdf", set[0].Name)
}

func TestAiWorkerRunFilterAndRetention(t *testing.T) {
	s, ctx := setupAiWorkerStore(t)
	req := require.New(t)

	now := time.Now().UTC()
	old := now.Add(-100 * 24 * time.Hour)
	req.NoError(store.CreateAiWorkerRun(ctx, s,
		&systemType.AiWorkerRun{ID: 1, Kind: systemType.AiWorkerRunKindPipeline, UserID: 5, NamespaceID: 1, Status: systemType.AiWorkerRunStatusDone, CreatedAt: old},
		&systemType.AiWorkerRun{ID: 2, ParentID: 1, Kind: systemType.AiWorkerRunKindPipelineStep, UserID: 5, NamespaceID: 1, Status: systemType.AiWorkerRunStatusDone, CreatedAt: old},
		&systemType.AiWorkerRun{ID: 3, Kind: systemType.AiWorkerRunKindWorker, UserID: 6, NamespaceID: 1, Status: systemType.AiWorkerRunStatusDenied, DenyCode: "worker_not_licensed", CreatedAt: now},
	))

	set, _, err := store.SearchAiWorkerRuns(ctx, s, systemType.AiWorkerRunFilter{UserID: 5})
	req.NoError(err)
	req.Len(set, 2)

	req.NoError(store.DeleteAiWorkerRunsBefore(ctx, s, now.Add(-90*24*time.Hour).Unix()))

	set, _, err = store.SearchAiWorkerRuns(ctx, s, systemType.AiWorkerRunFilter{})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal(uint64(3), set[0].ID)
	req.Equal("worker_not_licensed", set[0].DenyCode)
}

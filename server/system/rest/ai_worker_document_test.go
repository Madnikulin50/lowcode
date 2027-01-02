package rest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/rag"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/madnikulin50/lowcode/server/system/rest"
	"github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type restEmbedder struct{ model string }

func (e restEmbedder) Model() string { return e.model }
func (e restEmbedder) Embed(text string) ([]float32, error) {
	vec := make([]float32, 8)
	for _, r := range []rune(text) {
		vec[int(r)%8]++
	}
	return vec, nil
}

func multipartUpload(t *testing.T, name, content string) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = fw.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return &buf, w.FormDataContentType()
}

func TestAiWorkerDocumentsREST(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	acRBAC := rbac.NewService(zap.NewNop(), nil)
	rbac.SetGlobal(acRBAC)
	service.DefaultStore = s
	service.DefaultAccessControl = service.AccessControl(s)

	// работник и права
	worker := &systemType.AiWorker{ID: 505, Handle: "jurist", Name: "Юрист", Enabled: true}
	req.NoError(store.CreateAiWorker(ctx, s, worker))

	adminRole := uint64(910)
	callOnlyRole := uint64(911)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(adminRole, "worker-admins"), rbac.CommonRole.Make(callOnlyRole, "users"))
	req.NoError(acRBAC.Grant(ctx,
		rbac.AllowRule(adminRole, systemType.AiWorkerRbacResource(0), "update"),
		rbac.AllowRule(adminRole, systemType.AiWorkerRbacResource(0), "read"),
		rbac.AllowRule(callOnlyRole, systemType.AiWorkerRbacResource(0), "call"),
	))

	// индексер над временным rag.Store: документы реально индексируются
	ragStore, err := rag.NewStore(filepath.Join(t.TempDir(), "rag.db"))
	req.NoError(err)
	t.Cleanup(func() { ragStore.Close() })
	content := aiworker.DirContentStore{Dir: t.TempDir()}
	service.DefaultAiWorkerIndexer = &aiworker.Indexer{
		Meta:    service.AiWorkerDocMetaStore(s),
		Content: &content,
		NewIndex: func(workerID uint64) aiworker.KnowledgeIndex {
			return aiworker.NewRAGKnowledgeIndex(ragStore, workerID)
		},
		Embedder: func(context.Context) (aiworker.KnowledgeEmbedder, error) {
			return restEmbedder{model: "nomic-embed-text"}, nil
		},
	}
	t.Cleanup(func() { service.DefaultAiWorkerIndexer = nil })
	service.DefaultAiWorkerDocuments = service.AiWorkerDocuments()

	r := chi.NewRouter()
	rest.MountAiWorkerDocumentRoutes(r)

	admin := &systemType.User{ID: 7171}
	admin.SetRoles(adminRole)
	caller := &systemType.User{ID: 7272}
	caller.SetRoles(callOnlyRole)

	call := func(u *systemType.User, method, path, body, ctype string) (int, map[string]interface{}) {
		hreq := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if ctype != "" {
			hreq.Header.Set("Content-Type", ctype)
		}
		hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), u))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		var out map[string]interface{}
		if rr.Body.Len() > 0 {
			_ = json.Unmarshal(rr.Body.Bytes(), &out)
		}
		if resp, ok := out["response"].(map[string]interface{}); ok {
			return rr.Code, resp
		}
		return rr.Code, out
	}

	// пользователь с правом только call не управляет документами
	body, ctype := multipartUpload(t, "договор.txt", "неустойка арбитраж стороны")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/ai-workers/505/documents/"},
		{http.MethodPost, "/ai-workers/505/documents/"},
		{http.MethodDelete, "/ai-workers/505/documents/1"},
		{http.MethodPost, "/ai-workers/505/documents/1/reindex"},
	} {
		_, out := call(caller, tc.method, tc.path, "", "")
		req.NotNil(out["error"], "%s %s must be denied for call-only user", tc.method, tc.path)
	}

	// загрузка → queued
	code, out := call(admin, http.MethodPost, "/ai-workers/505/documents/", "", "")
	req.NotNil(out["error"], "empty multipart must fail: %v", out)
	_ = body
	_ = ctype

	hreq := httptest.NewRequest(http.MethodPost, "/ai-workers/505/documents/", body)
	hreq.Header.Set("Content-Type", ctype)
	hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), admin))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	req.Equal(http.StatusOK, rr.Code, "%s", rr.Body.String())
	var wrapped struct {
		Response systemType.AiWorkerDocument `json:"response"`
	}
	req.NoError(json.Unmarshal(rr.Body.Bytes(), &wrapped))
	doc := wrapped.Response
	req.Equal(uint64(505), doc.WorkerID)
	req.Equal("договор.txt", doc.Name)
	req.Equal(systemType.AiWorkerDocStatusQueued, doc.Status)
	docID := doc.ID

	// неподдерживаемый формат отклоняется с причиной
	badBody, badCtype := multipartUpload(t, "virus.exe", "MZ")
	code, out = call(admin, http.MethodPost, "/ai-workers/505/documents/", "", "")
	_ = code
	hreq = httptest.NewRequest(http.MethodPost, "/ai-workers/505/documents/", badBody)
	hreq.Header.Set("Content-Type", badCtype)
	hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), admin))
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	var errOut map[string]interface{}
	req.NoError(json.Unmarshal(rr.Body.Bytes(), &errOut))
	req.NotNil(errOut["error"], "exe upload must be rejected: %s", rr.Body.String())
	req.Contains(rr.Body.String(), "поддерживаются")

	// список видит документ
	code, out = call(admin, http.MethodGet, "/ai-workers/505/documents/", "", "")
	req.Equal(http.StatusOK, code)
	set := out["set"].([]interface{})
	req.Len(set, 1)

	// индексация до ready (обработка очереди напрямую)
	processed, err := service.DefaultAiWorkerIndexer.ProcessOne(ctx)
	req.NoError(err)
	req.True(processed)
	metas, err := service.AiWorkerDocMetaStore(s).List(ctx, 505)
	req.NoError(err)
	req.Len(metas, 1)
	req.Equal(aiworker.DocStatusReady, metas[0].Status)
	req.Equal("nomic-embed-text", metas[0].EmbedModel)

	// переиндексация по REST
	code, out = call(admin, http.MethodPost, "/ai-workers/505/documents/"+strconv.FormatUint(docID, 10)+"/reindex", "", "")
	req.Equal(http.StatusOK, code, "%v", out)

	// удаление
	code, _ = call(admin, http.MethodDelete, "/ai-workers/505/documents/"+strconv.FormatUint(docID, 10), "", "")
	req.Equal(http.StatusOK, code)
	code, out = call(admin, http.MethodGet, "/ai-workers/505/documents/", "", "")
	req.Equal(http.StatusOK, code)
	req.Len(out["set"].([]interface{}), 0)
}

// Маршрута выдачи исходника нет намеренно: GET по документу отвечает 404.
func TestAiWorkerDocumentsNoDownloadRoute(t *testing.T) {
	req := require.New(t)
	r := chi.NewRouter()
	rest.MountAiWorkerDocumentRoutes(r)

	hreq := httptest.NewRequest(http.MethodGet, "/ai-workers/1/documents/42", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	// 404/405: маршрут чтения не существует, DELETE там есть, исходник не выдаётся
	req.Contains([]int{http.StatusNotFound, http.StatusMethodNotAllowed}, rr.Code)
}

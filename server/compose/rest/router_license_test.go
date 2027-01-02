package rest

// Интеграционный тест middleware на реальных формах путей compose-роутера
// (rest-api.md §5, data-model.md §11): бизнес-маршруты отсекаются 403 до
// handler, lifecycle-перезапись 200→409/403, коллекционные create/import,
// метаданные пространства проходят.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func setupComposeLicRouter(t *testing.T, mode string, slots map[uint64]license.SlotInfo) (*chi.Mux, *atomic.Int32) {
	t.Helper()

	rt := license.NewRuntime(mode, nil)
	exp := time.Now().UTC().Add(time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: slots, Agents: map[string][]string{},
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	var calls atomic.Int32
	stub := func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"response":{"id":"501"}}`)
	}
	// api.Send-200 лицензионный ответ namespace lifecycle (generated handler).
	stubQuota := func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"error":{"message":"quota","meta":{"code":"namespace_quota_exceeded"}}}`)
	}

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				next.ServeHTTP(w, req.WithContext(intAuth.SetIdentityToContext(req.Context(), &types.User{ID: 7})))
			})
		})
		r.Use(license.NamespaceHTTPMiddleware())

		// Реальные формы путей compose (handlers/*.go).
		r.Get("/namespace/{namespaceID}/module/", stub)
		r.Post("/namespace/{namespaceID}/module/", stub)
		r.Get("/namespace/{namespaceID}/module/{moduleID}", stub)
		r.Post("/namespace/{namespaceID}/module/{moduleID}", stub)
		r.Get("/namespace/{namespaceID}/record/", stub)
		r.Post("/namespace/{namespaceID}/page/{pageID}/prompt", stub)
		r.Get("/namespace/{namespaceID}/chart/", stub)

		// Метаданные пространства.
		r.Get("/namespace/{namespaceID}", stub)
		r.Patch("/namespace/{namespaceID}/translation", stub)
		r.Delete("/namespace/{namespaceID}", stub)

		// Lifecycle.
		r.Post("/namespace/{namespaceID}", stubQuota)
		r.Post("/namespace/{namespaceID}/clone", stubQuota)
		r.Post("/namespace", stubQuota)
		r.Post("/namespace/import", stubQuota)

		// Скачивание вложения по attachmentID без namespace в пути.
		r.Get("/attachment/{attachmentID}/original", stub)
	})
	return r, &calls
}

func TestComposeRouterLicenseBusinessRoutes(t *testing.T) {
	r, calls := setupComposeLicRouter(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	req := require.New(t)

	blocked := []struct{ method, path string }{
		{"GET", "/namespace/202/module/"},
		{"POST", "/namespace/202/module/"},
		{"GET", "/namespace/202/module/5"},
		{"POST", "/namespace/202/module/5"},
		{"GET", "/namespace/202/record/"},
		{"POST", "/namespace/202/page/9/prompt"},
		{"GET", "/namespace/202/chart/"},
	}
	for _, tc := range blocked {
		hreq := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		req.Equal(http.StatusForbidden, rr.Code, tc.path)
		req.Contains(rr.Body.String(), `"namespace_not_licensed"`)
	}
	req.Equal(0, int(calls.Load()), "handler'и не вызывались")

	// Лицензированное пространство проходит.
	hreq := httptest.NewRequest("GET", "/namespace/101/module/", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	req.Equal(http.StatusOK, rr.Code)
	req.Equal(1, int(calls.Load()))
}

func TestComposeRouterLicenseLifecycleRewrite(t *testing.T) {
	r, _ := setupComposeLicRouter(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	req := require.New(t)

	// api.Send-200 с лицензионным кодом переписывается в 409.
	for _, tc := range []struct{ method, path string }{
		{"POST", "/namespace"},
		{"POST", "/namespace/import"},
		{"POST", "/namespace/202"},
		{"POST", "/namespace/101/clone"},
	} {
		hreq := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		req.Equal(http.StatusConflict, rr.Code, tc.path)
		req.Contains(rr.Body.String(), `"namespace_quota_exceeded"`)
	}

	// Метаданные на нелицензированном пространстве НЕ блокируются.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/namespace/202"},
		{"PATCH", "/namespace/202/translation"},
		{"DELETE", "/namespace/202"},
	} {
		hreq := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		req.Equal(http.StatusOK, rr.Code, tc.path)
	}

	// Не-пространственный маршрут (attachment) не маскируется.
	hreq := httptest.NewRequest("GET", "/attachment/55/original", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	req.Equal(http.StatusOK, rr.Code)
	req.True(strings.HasPrefix(rr.Body.String(), `{"response"`))
}

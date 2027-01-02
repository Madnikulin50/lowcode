package rest_test

// Тест монтирования лицензионного middleware в приватной группе anomaly
// (rest-api.md §5.1): бизнес-маршруты /namespace/{namespaceID}/anomaly/* под
// guard; метаданные/диагностика проходят; лицензионный отказ — 403 с
// meta.code до бизнес-хендлера.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func setupAnomalyLicRouter(t *testing.T, mode string, slots map[uint64]license.SlotInfo) *chi.Mux {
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

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				next.ServeHTTP(w, req.WithContext(intAuth.SetIdentityToContext(req.Context(), &types.User{ID: 7})))
			})
		})
		r.Use(license.NamespaceHTTPMiddleware())

		// Представительные бизнес-маршруты anomaly (guard обязан дать 403).
		r.Get("/namespace/{namespaceID}/anomaly/rule/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("rules"))
		})
		r.Post("/namespace/{namespaceID}/anomaly/rule/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("created"))
		})
		r.Get("/namespace/{namespaceID}/anomaly/", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("findings"))
		})
		r.Patch("/namespace/{namespaceID}/anomaly/{findingID}/status", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("updated"))
		})
	})
	return r
}

func TestAnomalyRouterLicenseGuard(t *testing.T) {
	r := setupAnomalyLicRouter(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	req := require.New(t)

	// Бизнес-маршруты нелицензированного пространства → 403 meta.code,
	// тело не доходит до хендлера.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/namespace/202/anomaly/rule/"},
		{"POST", "/namespace/202/anomaly/rule/"},
		{"GET", "/namespace/202/anomaly/"},
		{"PATCH", "/namespace/202/anomaly/55/status"},
	} {
		hreq := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		req.Equal(http.StatusForbidden, rr.Code, tc.path)
		req.True(strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json"))
		req.Contains(rr.Body.String(), `"namespace_not_licensed"`)
	}

	// Лицензированное пространство — хендлер работает.
	for _, tc := range []struct{ method, path, want string }{
		{"GET", "/namespace/101/anomaly/rule/", "rules"},
		{"GET", "/namespace/101/anomaly/", "findings"},
	} {
		hreq := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		req.Equal(http.StatusOK, rr.Code, tc.path)
		req.Equal(tc.want, rr.Body.String())
	}

	// Глобальный отказ лицензии → 403 даже на лицензированном пространстве.
	rt := license.Default()
	snap := *rt.Snapshot()
	snap.StaticDenyCode = license.CodeExpired
	rt.Replace(&snap)

	hreq := httptest.NewRequest("GET", "/namespace/101/anomaly/", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)
	req.Equal(http.StatusForbidden, rr.Code)
	req.Contains(rr.Body.String(), `"license_expired"`)
}

var _ = context.Background

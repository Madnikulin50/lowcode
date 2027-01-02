package license

// Тесты NamespaceHTTPMiddleware и captureSmallJSON (contracts/rest-api.md
// §5.1–5.4): бизнес-отказы 403 до handler, перезапись lifecycle 200→409/403,
// бизнес-ветка без обёртки ResponseWriter (Flusher/стриминг сохраняются).
//
// Регистрация маршрутов — плоская (как в production: MountRoutes генерирует
// прямые пути на общем chi-роутере), middleware — уровня r.Use.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func setupMiddlewareEnv(t *testing.T) {
	t.Helper()
	orig := Default()
	t.Cleanup(func() { SetDefault(orig) })

	rt := NewRuntime("enforce", nil)
	exp := rt.EffectiveNow().Add(24 * time.Hour)
	rt.Replace(&Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: rt.EffectiveNow(), NotBefore: rt.EffectiveNow(), ExpiresAt: &exp, GraceHours: 72,
		Slots: map[uint64]SlotInfo{
			101: {NamespaceID: 101, Slug: "allowed", SlotKey: "s:0"},
		},
		Agents: map[string][]string{},
	})
	SetDefault(rt)
}

type countingHandler struct {
	count *atomic.Int32
	body  []byte
	code  int
}

func (h countingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.count.Add(1)
	if h.code != 0 {
		w.WriteHeader(h.code)
	}
	if h.body != nil {
		_, _ = w.Write(h.body)
	}
}

// stubSendHandler имитирует generated handler с api.Send: всегда HTTP 200,
// тело — переданный JSON.
func stubSendHandler(count *atomic.Int32, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	}
}

func TestNamespaceHTTPMiddlewareBlocksBusiness(t *testing.T) {
	setupMiddlewareEnv(t)

	var calls atomic.Int32
	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Get("/namespace/{namespaceID}/record/", countingHandler{count: &calls}.ServeHTTP)

	// Бизнес-путь нелицензированного пространства → 403, handler не вызван.
	req := httptest.NewRequest("GET", "/namespace/202/record/", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("status: got %d want 403", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); !bytes.HasPrefix([]byte(ct), []byte("application/json")) {
		t.Fatalf("content-type: %q", ct)
	}
	var body struct {
		Error struct {
			Message string         `json:"message"`
			Meta    map[string]any `json:"meta"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("body not json object: %v (%s)", err, rr.Body.String())
	}
	if body.Error.Meta["code"] != CodeNamespaceNotLicensed {
		t.Fatalf("meta.code: %v", body.Error.Meta["code"])
	}
	if calls.Load() != 0 {
		t.Fatalf("handler called %d times", calls.Load())
	}

	// Разрешённое пространство → handler вызван.
	req = httptest.NewRequest("GET", "/namespace/101/record/", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if calls.Load() != 1 || rr.Code != http.StatusOK {
		t.Fatalf("allowed ns: calls=%d code=%d", calls.Load(), rr.Code)
	}
}

// Регрессия монтирования в проде: middleware стоит внутри compose REST,
// смонтированного как "/api/compose", и видит полный путь запроса
// ("/api/compose/namespace/..."), а не относительный "/namespace/...".
func TestNamespaceHTTPMiddlewareMountedApiPrefix(t *testing.T) {
	setupMiddlewareEnv(t)

	var calls atomic.Int32
	r := chi.NewRouter()
	r.Route("/api/compose", func(r chi.Router) {
		r.Use(NamespaceHTTPMiddleware())
		r.Get("/namespace/{namespaceID}/record/", countingHandler{count: &calls}.ServeHTTP)
	})

	req := httptest.NewRequest("GET", "/api/compose/namespace/202/record/", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("status: got %d want 403", rr.Code)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler called %d times", calls.Load())
	}

	// anomaly-монтирование без /compose ("/api/namespace/...").
	r2 := chi.NewRouter()
	r2.Route("/api", func(r chi.Router) {
		r.Use(NamespaceHTTPMiddleware())
		r.Get("/namespace/{namespaceID}/anomaly/rule/", countingHandler{count: &calls}.ServeHTTP)
	})
	req = httptest.NewRequest("GET", "/api/namespace/202/anomaly/rule/", nil)
	rr = httptest.NewRecorder()
	r2.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("anomaly status: got %d want 403", rr.Code)
	}
}

func TestNamespaceHTTPMiddlewareStreamingUnwrapped(t *testing.T) {
	setupMiddlewareEnv(t)

	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Get("/namespace/{namespaceID}/record/", func(w http.ResponseWriter, _ *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusPartialContent)
		f.Flush()
		_, _ = w.Write(bytes.Repeat([]byte("x"), 200*1024))
	})

	req := httptest.NewRequest("GET", "/namespace/101/record/", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusPartialContent {
		t.Fatalf("status: %d", rr.Code)
	}
	if rr.Body.Len() != 200*1024 {
		t.Fatalf("streamed bytes: %d", rr.Body.Len())
	}
}

func TestNamespaceHTTPMiddlewareMetadataWhitelist(t *testing.T) {
	setupMiddlewareEnv(t)

	var calls atomic.Int32
	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Get("/namespace/{namespaceID}", countingHandler{count: &calls, body: []byte(`{"ok":1}`)}.ServeHTTP)
	r.Patch("/namespace/{namespaceID}/translation", countingHandler{count: &calls, body: []byte(`{"ok":1}`)}.ServeHTTP)
	r.Delete("/namespace/{namespaceID}", countingHandler{count: &calls, body: []byte(`{"ok":1}`)}.ServeHTTP)

	// Метаданные на нелицензированном пространстве не блокируются.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/namespace/202"},
		{"PATCH", "/namespace/202/translation"},
		{"DELETE", "/namespace/202"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || calls.Load() == 0 {
			t.Fatalf("%s %s: code=%d calls=%d", tc.method, tc.path, rr.Code, calls.Load())
		}
		calls.Store(0)
	}
}

func TestNamespaceHTTPMiddlewareClonePrecheck(t *testing.T) {
	setupMiddlewareEnv(t)

	var calls atomic.Int32
	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Post("/namespace/{namespaceID}/clone", countingHandler{count: &calls}.ServeHTTP)

	// /clone нелицензированного → 403 до handler (пред-проверка источника).
	req := httptest.NewRequest("POST", "/namespace/202/clone", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden || calls.Load() != 0 {
		t.Fatalf("clone blocked: code=%d calls=%d", rr.Code, calls.Load())
	}

	// /clone разрешённого → проходит (captureSmallJSON внутри).
	req = httptest.NewRequest("POST", "/namespace/101/clone", nil)
	rr = httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if calls.Load() != 1 {
		t.Fatalf("clone allowed: calls=%d", calls.Load())
	}
}

func TestNamespaceHTTPMiddlewareLifecycleRewrite(t *testing.T) {
	setupMiddlewareEnv(t)

	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	var calls atomic.Int32
	r.Post("/namespace", stubSendHandler(&calls, `{"error":{"message":"quota","meta":{"code":"namespace_quota_exceeded"}}}`).ServeHTTP)
	r.Post("/namespace/import", stubSendHandler(&calls, `{"error":{"message":"slug","meta":{"code":"namespace_slug_not_licensed"}}}`).ServeHTTP)
	r.Post("/namespace/import/{sessionID}", stubSendHandler(&calls, `{"error":{"message":"run","meta":{"code":"namespace_quota_exceeded"}}}`).ServeHTTP)
	r.Post("/namespace/{namespaceID}", stubSendHandler(&calls, `{"error":{"message":"slot","meta":{"code":"license_slot_conflict"}}}`).ServeHTTP)
	r.Post("/namespace/{namespaceID}/versions/{versionID}", stubSendHandler(&calls, `{"error":{"message":"rollback","meta":{"code":"license_revision_rollback"}}}`).ServeHTTP)

	for _, tc := range []struct {
		path string
		code int
	}{
		{"/namespace", 409},
		{"/namespace/import", 409},
		{"/namespace/import/abc", 409},
		{"/namespace/202", 409},
		{"/namespace/202/versions/3", 409},
	} {
		req := httptest.NewRequest("POST", tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != tc.code {
			t.Fatalf("%s: got %d want %d (%s)", tc.path, rr.Code, tc.code, rr.Body.String())
		}
		var body struct {
			Error struct {
				Meta map[string]any `json:"meta"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: body: %v", tc.path, err)
		}
		if body.Error.Meta["code"] == "" {
			t.Fatalf("%s: meta.code lost", tc.path)
		}
	}
}

func TestNamespaceHTTPMiddlewareLifecycle403Codes(t *testing.T) {
	setupMiddlewareEnv(t)

	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	var calls atomic.Int32
	// Глобальный отказ на lifecycle update нелицензированного пространства.
	r.Post("/namespace/{namespaceID}", stubSendHandler(&calls, `{"error":{"message":"x","meta":{"code":"namespace_not_licensed"}}}`).ServeHTTP)

	req := httptest.NewRequest("POST", "/namespace/202", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("namespace_not_licensed lifecycle must be 403, got %d", rr.Code)
	}
}

func TestNamespaceHTTPMiddlewareNonLicenseUntouched(t *testing.T) {
	setupMiddlewareEnv(t)

	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	var calls atomic.Int32
	r.Post("/namespace", stubSendHandler(&calls, `{"response":{"id":"501"}}`).ServeHTTP)
	r.Post("/namespace/{namespaceID}", stubSendHandler(&calls, `{"error":{"message":"x","meta":{"code":"field_validation_failed"}}}`).ServeHTTP)
	r.Post("/namespace/{namespaceID}/record", stubSendHandler(&calls, `{"error":{"message":"not allowed"}}`).ServeHTTP)
	r.Get("/namespace/{namespaceID}/record", stubSendHandler(&calls, `{"error":{"message":"g","meta":{"code":"license_grace_active"}}}`).ServeHTTP)

	cases := []struct {
		method, path, want string
	}{
		{"POST", "/namespace", `{"response":{"id":"501"}}`},
		{"POST", "/namespace/101", `{"error":{"message":"x","meta":{"code":"field_validation_failed"}}}`},
		{"POST", "/namespace/101/record", `{"error":{"message":"not allowed"}}`},
		{"GET", "/namespace/101/record", `{"error":{"message":"g","meta":{"code":"license_grace_active"}}}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status rewritten: %d", tc.path, rr.Code)
		}
		if rr.Body.String() != tc.want {
			t.Fatalf("%s: body changed:\n got %s\nwant %s", tc.path, rr.Body.String(), tc.want)
		}
	}
}

func TestNamespaceHTTPMiddlewareOverflowPassthrough(t *testing.T) {
	setupMiddlewareEnv(t)

	big := append([]byte(`{"data":"`), bytes.Repeat([]byte("y"), 5*1024*1024)...)
	big = append(big, []byte(`"}`)...)

	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Post("/namespace", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(big)
	})

	req := httptest.NewRequest("POST", "/namespace", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status: %d", rr.Code)
	}
	if !bytes.Equal(rr.Body.Bytes(), big) {
		t.Fatalf("body corrupted: got %d bytes", rr.Body.Len())
	}
}

func TestNamespaceHTTPMiddlewareInvalidNamespaceID(t *testing.T) {
	setupMiddlewareEnv(t)

	var calls atomic.Int32
	r := chi.NewRouter()
	r.Use(NamespaceHTTPMiddleware())
	r.Get("/namespace/{namespaceID}/record/", countingHandler{count: &calls, body: []byte("ok")}.ServeHTTP)
	r.Post("/namespace/import", countingHandler{count: &calls, body: []byte("ok")}.ServeHTTP)

	// Невалидный {namespaceID} на бизнес-маршруте — без маскировки: запрос
	// уходит в роутер/handler штатно.
	for _, path := range []string{"/namespace/abc/record/", "/namespace/0/record/"} {
		req := httptest.NewRequest("GET", path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Body.String() != "ok" {
			t.Fatalf("%s: business handler must run: %q", path, rr.Body.String())
		}
	}
	// Коллекционный lifecycle работает.
	req := httptest.NewRequest("POST", "/namespace/import", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Fatalf("collection lifecycle: code=%d body=%q", rr.Code, rr.Body.String())
	}
}

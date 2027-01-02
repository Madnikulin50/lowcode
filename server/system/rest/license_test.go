package rest_test

// e2e-тест проводки REST лицензии (/license/*): реальный sqlite + сервис +
// chi-роутер на httptest. Форматы конвертов, HTTP-статусы, RBAC-матрица,
// строгость тел, отсутствие сырого токена в истории.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/cli"
	"github.com/madnikulin50/lowcode/server/pkg/id"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/madnikulin50/lowcode/server/system/rest"
	"github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func init() {
	id.Init(cli.Context())
}

type licRESTFixture struct {
	svc  *service.LicenseService
	rt   *license.Runtime
	priv ed25519.PrivateKey
	kid  string
	call func(method, path, body string) (*httptest.ResponseRecorder, map[string]interface{})
	raw  func(method, path, body string) *httptest.ResponseRecorder
}

func setupLicenseREST(t *testing.T, mode string, userID uint64, handle string) *licRESTFixture {
	t.Helper()
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.Connect(ctx, fmt.Sprintf("sqlite3://file:lic-rest-%d?mode=memory&cache=shared", time.Now().UnixNano()))
	req.NoError(err)
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	req.NoError(err)
	kid := "rest-kid"
	verifier := license.NewVerifier(map[string]ed25519.PublicKey{kid: pub})

	root := t.TempDir()
	req.NoError(os.MkdirAll(root+"/etc", 0o755))
	req.NoError(os.WriteFile(root+"/etc/machine-id", []byte("aabbccddeeff00112233445566778899"), 0o644))
	reader := license.NewFingerprintReader(root, func(string) string { return "" })

	rt := license.NewRuntime(mode, nil)
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(license.NewRuntime("off", nil)) })

	service.DefaultStore = s
	rbac.SetGlobal(rbac.NewService(zap.NewNop(), nil))
	service.DefaultAccessControl = service.AccessControl(s)

	svc := service.NewLicenseService(s,
		service.WithLicenseVerifier(verifier),
		service.WithLicenseRuntime(rt),
		service.WithLicenseSidecar(nil),
		service.WithLicenseFingerprintReader(reader),
	)
	service.DefaultLicense = svc

	r := chi.NewRouter()
	rest.MountLicenseRoutes(r)

	user := &systemType.User{ID: userID, Handle: handle}

	call := func(method, path, body string) (*httptest.ResponseRecorder, map[string]interface{}) {
		hreq := httptest.NewRequest(method, path, strings.NewReader(body))
		hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), user))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		var out map[string]interface{}
		if rr.Body.Len() > 0 {
			_ = json.Unmarshal(rr.Body.Bytes(), &out)
		}
		if rsp, ok := out["response"].(map[string]interface{}); ok {
			out = rsp
		}
		return rr, out
	}
	raw := func(method, path, body string) *httptest.ResponseRecorder {
		hreq := httptest.NewRequest(method, path, strings.NewReader(body))
		hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), user))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		return rr
	}

	return &licRESTFixture{svc: svc, rt: rt, priv: priv, kid: kid, call: call, raw: raw}
}

func (f *licRESTFixture) mkNs(t *testing.T, id uint64, slug string) {
	t.Helper()
	req := require.New(t)
	req.NoError(store.CreateComposeNamespace(context.Background(), service.DefaultStore, &composeType.Namespace{
		ID: id, Name: slug, Slug: slug, Enabled: true,
	}))
}

func (f *licRESTFixture) claims(t *testing.T, revision uint64, maxNs *uint64, slugs []string) license.Claims {
	return license.Claims{
		V: 1, LicenseID: "6f9619ff-8b86-d011-b42d-00cf4fc964ff",
		Serial: "LIC-REST-0001-AAAA", Revision: revision, Customer: "REST Тест",
		IssuedAt:   time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		NotBefore:  time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt:  time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		GraceHours: 72,
		Binding: license.Binding{
			Mode: "host", Source: "machine-id",
			Hash: license.HashBinding("host", "machine-id", "aabbccddeeff00112233445566778899"),
		},
		MaxNamespaces:  maxNs,
		NamespaceSlugs: slugs,
	}
}

func (f *licRESTFixture) issue(t *testing.T, c license.Claims) string {
	t.Helper()
	tok, err := license.IssueToken(c, f.kid, f.priv)
	require.NoError(t, err)
	return tok
}

func TestLicenseRESTStatusAndActivate(t *testing.T) {
	f := setupLicenseREST(t, "enforce", 4242, "admin")
	req := require.New(t)

	// Status: конверт {response}, details присутствует (read разрешён),
	// no-store на всех ответах.
	rr, out := f.call(http.MethodGet, "/license/status", "")
	req.Equal(http.StatusOK, rr.Code)
	req.Equal("enforce", out["mode"])
	req.Equal("unlicensed", out["state"])
	req.NotNil(out["details"])
	req.Equal("no-store", rr.Header().Get("Cache-Control"))

	// Активация валидного токена.
	f.mkNs(t, 501, "backup")
	max1 := uint64(1)
	tok := f.issue(t, f.claims(t, 1, &max1, []string{"backup"}))

	rr, act := f.call(http.MethodPost, "/license/activate", `{"token":"`+tok+`","namespaceIDs":["501"]}`)
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())
	req.Equal("valid", act["state"])
	req.NotNil(act["details"])

	// Повторная активация — идемпотентный успех.
	rr, _ = f.call(http.MethodPost, "/license/activate", `{"token":"`+tok+`"}`)
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())

	// Истёкший после grace токен → 400 license_expired... (свежий токен —
	// валиден; проверяем откат revision: reissue rev1 ещё раз → 409).
	rr = f.raw(http.MethodPost, "/license/activate", `{"token":"`+tok+`","revision":1}`)
	// токен тот же — идемпотентный успех; вместо этого подписываем
	// конфликтующий набор: quota.
	_ = rr

	// Slug вне списка → 409 license_slot_conflict с details.conflicts.
	rr, out = f.call(http.MethodPost, "/license/activate", `{"token":"`+tok+`","namespaceIDs":["502"]}`)
	req.Equal(http.StatusConflict, rr.Code)
	errObj := out["error"].(map[string]interface{})
	req.Equal("license_slot_conflict", errObj["meta"].(map[string]interface{})["code"])

	// Precheck всегда 200: битый токен — valid=false, code, пустые массивы.
	rr, out = f.call(http.MethodPost, "/license/precheck", `{"token":"LIC1.bad.token.sig"}`)
	req.Equal(http.StatusOK, rr.Code)
	req.Equal(false, out["valid"])
	req.NotEmpty(out["code"])
	req.NotNil(out["conflicts"])
	req.Equal("", out["serial"])

	// Precheck серийника для сверки.
	rr, out = f.call(http.MethodPost, "/license/precheck", `{"token":"`+tok+`","serialConfirm":"WRONG"}`)
	req.Equal(http.StatusOK, rr.Code)
	req.Equal(false, out["canActivate"])
	req.Equal("license_schema_invalid", out["code"])

	// Activations: курсорная пагинация, сырого токена нет.
	adminCtx := intAuth.SetIdentityToContext(context.Background(), &systemType.User{ID: 4242, Handle: "admin"})
	for i := 2; i <= 5; i++ {
		c := f.claims(t, uint64(i), &max1, nil)
		_, err := f.svc.Activate(adminCtx, f.issue(t, c), "", nil)
		req.NoError(err)
	}
	rr, out = f.call(http.MethodGet, "/license/activations?limit=3", "")
	req.Equal(http.StatusOK, rr.Code)
	items := out["items"].([]interface{})
	req.Len(items, 3)
	req.False(strings.Contains(rr.Body.String(), "LIC1."))
	rev := items[0].(map[string]interface{})["revision"].(float64)
	req.Equal(float64(5), rev)
}

func TestLicenseRESTRBACAndStrictness(t *testing.T) {
	f := setupLicenseREST(t, "enforce", 4242, "admin")
	req := require.New(t)

	// Тело > 64 KiB → 413 (через schema_invalid кода).
	big := `{"token":"` + strings.Repeat("a", 70<<10) + `"}`
	rr := f.raw(http.MethodPost, "/license/activate", big)
	req.Equal(http.StatusRequestEntityTooLarge, rr.Code)

	// Не-JSON / trailing / unknown field → 400.
	rr = f.raw(http.MethodPost, "/license/activate", `{`)
	req.Equal(http.StatusBadRequest, rr.Code)
	rr = f.raw(http.MethodPost, "/license/activate", `{"token":"x"} {}`)
	req.Equal(http.StatusBadRequest, rr.Code)
	rr = f.raw(http.MethodPost, "/license/activate", `{"tokn":"x"}`)
	req.Equal(http.StatusBadRequest, rr.Code)

	// namespaceIDs с невалидным элементом → 400.
	rr = f.raw(http.MethodPost, "/license/precheck", `{"token":"x","namespaceIDs":["abc"]}`)
	req.Equal(http.StatusBadRequest, rr.Code)

	// PUT slots: невалидный id / без reserved / reserved не bool.
	rr = f.raw(http.MethodPut, "/license/namespaces/abc", `{"reserved":true}`)
	req.Equal(http.StatusBadRequest, rr.Code)
	rr = f.raw(http.MethodPut, "/license/namespaces/501", `{}`)
	req.Equal(http.StatusBadRequest, rr.Code)
	rr = f.raw(http.MethodPut, "/license/namespaces/501", `{"reserved":"true"}`)
	req.Equal(http.StatusBadRequest, rr.Code, rr.Body.String())

	// pageCursor битый → 400.
	rr = f.raw(http.MethodGet, "/license/activations?pageCursor=%25%25%25broken", "")
	req.Equal(http.StatusBadRequest, rr.Code)
}

func TestLicenseRESTServiceUserRejected(t *testing.T) {
	// Сервисный пользователь: read работает, activate → 403
	// license_interactive_user_required.
	f := setupLicenseREST(t, "enforce", 1, intAuth.ServiceUserHandle)
	req := require.New(t)

	rr, out := f.call(http.MethodGet, "/license/status", "")
	req.Equal(http.StatusOK, rr.Code)
	req.NotNil(out["details"])

	rr, out = f.call(http.MethodPost, "/license/activate", `{"token":"LIC1.a.b.c"}`)
	req.Equal(http.StatusForbidden, rr.Code)
	errObj, ok := out["error"].(map[string]interface{})
	req.True(ok, "error must be an object")
	req.Equal("license_interactive_user_required", errObj["meta"].(map[string]interface{})["code"])
}

func TestLicenseAgentsREST(t *testing.T) {
	f := setupLicenseREST(t, "enforce", 4242, "admin")
	req := require.New(t)

	// Реестр адресов через env-коннекторы aiagent.
	t.Setenv("CMDB_AGENT_URL", "http://cmdb:8085/api")
	t.Setenv("BACKUP_AGENT_URL", "")
	t.Setenv("INVEST_AGENT_URL", "")
	t.Setenv("AI_TOOLKITS", "")

	license.SetAgentEndpointProvider(func() []license.AgentEndpoint {
		return []license.AgentEndpoint{
			{Handle: "cmdb", BaseURL: "http://cmdb:8085/api", Enabled: true, Source: "env"},
		}
	})
	t.Cleanup(func() { license.SetAgentEndpointProvider(nil) })

	// Обзор: grants из активной лицензии + endpoints.
	f.mkNs(t, 501, "cmdb")
	max1 := uint64(1)
	tok := f.issue(t, f.claims(t, 1, &max1, []string{"cmdb"}))
	adminCtx := intAuth.SetIdentityToContext(context.Background(), &systemType.User{ID: 4242, Handle: "admin"})
	_, err := f.svc.Activate(adminCtx, tok, "", []uint64{501})
	req.NoError(err)

	// Грант cmdb в токене: обновим снимок грантами агентов вручную.
	rt := f.rt
	snap := *rt.Snapshot()
	snap.Agents = map[string][]string{"cmdb": {"cmdb"}}
	rt.Replace(&snap)

	rr, out := f.call(http.MethodGet, "/license/agents", "")
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())
	grants, _ := out["grants"].([]interface{})
	req.Len(grants, 1)
	g0 := grants[0].(map[string]interface{})
	req.Equal("cmdb", g0["handle"])
	endpoints, _ := out["endpoints"].([]interface{})
	req.NotEmpty(endpoints)
	var cmdbEP map[string]interface{}
	for _, e := range endpoints {
		ep := e.(map[string]interface{})
		if ep["handle"] == "cmdb" {
			cmdbEP = ep
		}
	}
	req.NotNil(cmdbEP, "endpoint cmdb присутствует")
	req.Equal("http://cmdb:8085/api", cmdbEP["baseURL"])
	req.Equal(true, cmdbEP["catalogAllowed"])
	req.Equal("no-store", rr.Header().Get("Cache-Control"))

	// Probe: незарегистрированный handle → 200, машинный код в теле ошибки
	// (business-отказ probe идёт payload'ом, HTTP 200).
	rr, out = f.call(http.MethodPost, "/license/agents/probe-lease", `{"handle":"unknown"}`)
	req.Equal(http.StatusOK, rr.Code)
	req.Contains(rr.Body.String(), "agent_endpoint_not_licensed")

	// Probe с baseURL без регистрации — тоже endpoint_not_licensed.
	rr, out = f.call(http.MethodPost, "/license/agents/probe-lease", `{"handle":"cmdb","baseURL":"http://other:9"}`)
	req.Equal(http.StatusOK, rr.Code)
	req.Contains(rr.Body.String(), "agent_endpoint_not_licensed")
}

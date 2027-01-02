package rest

// Лицензионные тесты прокси ПТО (US2, FR-030/FR-031, agent-permit.md §7.2):
// внешний guard по namespaceID, выпуск permit в RoundTrip после Director,
// диагностика/worker-results без permit, 0 запросов при отказе.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type ptoUpstream struct {
	srv  *httptest.Server
	hits atomic.Int32
	mu   sync.Mutex
	last struct {
		method string
		path   string
		lease  string
		body   []byte
	}
}

func newPtoUpstream(t *testing.T) *ptoUpstream {
	t.Helper()
	u := &ptoUpstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		u.mu.Lock()
		u.last.method = r.Method
		u.last.path = r.URL.EscapedPath()
		u.last.lease = r.Header.Get(license.HeaderLicenseLease)
		u.last.body = b
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"fromUpstream":true}`))
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func setupPtoLicEnv(t *testing.T, mode string, agents map[string][]string, slots map[uint64]license.SlotInfo, baseURL string) {
	t.Helper()

	rt := license.NewRuntime(mode, nil)
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 72,
		Slots: slots, Agents: agents,
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	license.SetAgentEndpointProvider(func() []license.AgentEndpoint {
		return []license.AgentEndpoint{{Handle: "pto", BaseURL: baseURL, Enabled: true, Source: "env"}}
	})
	t.Cleanup(func() { license.SetAgentEndpointProvider(nil) })

	t.Setenv("AGENT_SHARED_SECRET", "pto-lic-secret")
	t.Setenv("LICENSE_LEASE_SECRET", "")
}

type namespaceSvcStub struct {
	composeService.NamespaceService
	st store.Storer
}

func (n *namespaceSvcStub) FindByID(ctx context.Context, id uint64) (*composeType.Namespace, error) {
	return store.LookupComposeNamespaceByID(ctx, n.st, id)
}

func stringsReader(s string) io.Reader { return strings.NewReader(s) }

func sha256sum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ptoTestHandler — минимальный аналог MountPtoProxyRoutes для теста.
func ptoTestHandler(rawBase string, _ uint64) http.Handler {
	proxy, err := buildPtoAgentProxy(rawBase)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := ptoInnerPath(req.URL.Path)
		if isPtoProtected(req.Method, path) {
			if err := checkPtoProxyLicense(req.Context(), req, rawBase); err != nil {
				if code := license.CodeOf(err); code != "" {
					license.WriteHTTPError(w, http.StatusForbidden, err)
					return
				}
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		proxy.ServeHTTP(w, req)
	})
}

func TestPtoProxyLicenseGuardAndPermit(t *testing.T) {
	upstream := newPtoUpstream(t)
	setupPtoLicEnv(t, "enforce",
		map[string][]string{"pto": {"pto"}},
		map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "pto"}},
		upstream.srv.URL)

	st, err := sqliteConnectPTO("file:pto-lic-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "?mode=memory&cache=shared")
	require.NoError(t, err)
	require.NoError(t, store.Upgrade(context.Background(), zap.NewNop(), st))
	require.NoError(t, store.CreateComposeNamespace(context.Background(), st, &composeType.Namespace{
		ID: 101, Name: "pto", Slug: "pto", Enabled: true,
	}))
	prevNS := composeService.DefaultNamespace
	composeService.DefaultNamespace = &namespaceSvcStub{st: st}
	t.Cleanup(func() { composeService.DefaultNamespace = prevNS })

	h := ptoTestHandler(upstream.srv.URL, 101)

	// Защищённый путь без namespaceID в enforce → 403, 0 запросов.
	req := httptest.NewRequest(http.MethodGet, "/compose/pto/kits/k1/vor.xlsx", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
	require.Equal(t, int32(0), upstream.hits.Load())

	// С namespaceID лицензированного пространства → permit на upstream.
	req = httptest.NewRequest(http.MethodGet, "/compose/pto/kits/k1/vor.xlsx?namespaceID=101", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, int32(1), upstream.hits.Load())

	upstream.mu.Lock()
	lease := upstream.last.lease
	upstream.mu.Unlock()
	claims, err := license.VerifyLeaseToken(license.DeriveLeaseKey("pto-lic-secret"), lease)
	require.NoError(t, err)
	require.Equal(t, "pto", claims.H)
	require.Equal(t, "GET", claims.M)
	require.True(t, claims.ST || claims.BH != "", "permit present")
	require.Equal(t, "/kits/k1/vor.xlsx", upstreamPath(t, upstream))

	// Диагностика status — без permit.
	req = httptest.NewRequest(http.MethodGet, "/compose/pto/kits/k1/status?namespaceID=101", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	upstream.mu.Lock()
	lease2 := upstream.last.lease
	upstream.mu.Unlock()
	require.Empty(t, lease2, "diagnostic without permit")
}

func upstreamPath(t *testing.T, u *ptoUpstream) string {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last.path
}

func TestPtoProxyBodyHashPermit(t *testing.T) {
	upstream := newPtoUpstream(t)
	setupPtoLicEnv(t, "enforce",
		map[string][]string{"pto": {"*"}},
		map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "pto"}},
		upstream.srv.URL)

	st, err := sqliteConnectPTO("file:pto-lic-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "?mode=memory&cache=shared")
	require.NoError(t, err)
	require.NoError(t, store.Upgrade(context.Background(), zap.NewNop(), st))
	require.NoError(t, store.CreateComposeNamespace(context.Background(), st, &composeType.Namespace{
		ID: 101, Name: "pto", Slug: "pto", Enabled: true,
	}))
	prevNS := composeService.DefaultNamespace
	composeService.DefaultNamespace = &namespaceSvcStub{st: st}
	t.Cleanup(func() { composeService.DefaultNamespace = prevNS })

	h := ptoTestHandler(upstream.srv.URL, 101)

	body := `{"operation":"start"}`
	req := httptest.NewRequest(http.MethodPost, "/compose/pto/kits/k1/processing?namespaceID=101", stringsReader(body))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)

	upstream.mu.Lock()
	lease := upstream.last.lease
	gotBody := upstream.last.body
	upstream.mu.Unlock()
	require.Equal(t, body, string(gotBody), "body forwarded intact")

	claims, err := license.VerifyLeaseToken(license.DeriveLeaseKey("pto-lic-secret"), lease)
	require.NoError(t, err)
	require.False(t, claims.ST)
	sum := sha256sum(gotBody)
	require.Equal(t, sum, claims.BH, "BH = SHA-256 фактического тела")
	require.Equal(t, "101", claims.NS)
}

func sqliteConnectPTO(dsn string) (store.Storer, error) {
	return sqlite.Connect(context.Background(), "sqlite3://"+dsn)
}

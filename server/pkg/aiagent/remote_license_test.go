package aiagent

// Лицензионные тесты удалённых ИИ-инструментов (US2, FR-030): каталог
// фильтруется по грантам, вызов нелицензированного агента до сети отклоняется
// (0 запросов), разрешённый вызов несёт permit, диагностический GET без permit.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

type licAgentSrv struct {
	srv  *httptest.Server
	hits atomic.Int32
	mu   sync.Mutex
	last struct {
		lease string
		path  string
	}
}

func newLicAgentSrv(t *testing.T, handle string) *licAgentSrv {
	t.Helper()
	a := &licAgentSrv{}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		a.mu.Lock()
		a.last.lease = r.Header.Get(license.HeaderLicenseLease)
		a.last.path = r.URL.EscapedPath()
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		switch {
		case r.URL.Path == "/meta":
			_, _ = io.WriteString(w, `{"handle":"`+handle+`","name":"`+handle+`","components":[{"type":"`+handle+`/op","service":"`+handle+`","operation":"op","fields":[{"key":"namespaceID","label":"ns","required":true}]}],"skills":[],"licenseLease":"LICLEASE1","licenseLeaseRequired":false}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"jobID":"j-1","status":"completed"}`)
		default:
			_, _ = io.WriteString(w, `{"jobID":"j-1","status":"running"}`)
		}
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func setupAILicEnv(t *testing.T, mode string, agents map[string][]string, slots map[uint64]license.SlotInfo, endpoints []license.AgentEndpoint) {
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

	license.SetAgentEndpointProvider(func() []license.AgentEndpoint { return endpoints })
	t.Cleanup(func() { license.SetAgentEndpointProvider(nil) })

	t.Setenv("AGENT_SHARED_SECRET", "aiagent-lic-secret")
	t.Setenv("LICENSE_LEASE_SECRET", "")
	t.Setenv("AI_TOOLKITS", "")
}

func TestCallRemoteLicenseDeniesBeforeNetwork(t *testing.T) {
	srv := newLicAgentSrv(t, "cmdb")
	setupAILicEnv(t, "enforce",
		map[string][]string{}, // нет грантов
		nil,
		[]license.AgentEndpoint{{Handle: "cmdb", BaseURL: srv.srv.URL, Enabled: true}})

	out := callRemote(context.Background(), "cmdb", srv.srv.URL, "op", "", "", map[string]string{"namespaceID": "101"})
	require.Contains(t, out, "agent_not_licensed")
	require.Equal(t, int32(0), srv.hits.Load(), "0 сетевых запросов")

	// С грантом и слотом — проходит с permit.
	setupAILicEnv(t, "enforce",
		map[string][]string{"cmdb": {"cmdb"}},
		map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "cmdb"}},
		[]license.AgentEndpoint{{Handle: "cmdb", BaseURL: srv.srv.URL, Enabled: true}})

	out = callRemote(context.Background(), "cmdb", srv.srv.URL, "op", "", "", map[string]string{"namespaceID": "101"})
	require.NotContains(t, out, "not licensed")
	require.Equal(t, int32(1), srv.hits.Load())

	srv.mu.Lock()
	lease := srv.last.lease
	srv.mu.Unlock()
	claims, err := license.VerifyLeaseToken(license.DeriveLeaseKey("aiagent-lic-secret"), lease)
	require.NoError(t, err)
	require.Equal(t, "cmdb", claims.H)
	require.Equal(t, "101", claims.NS)
}

func TestCheckAgentCatalogFiltersKits(t *testing.T) {
	srv := newLicAgentSrv(t, "backup")
	setupAILicEnv(t, "enforce",
		map[string][]string{"cmdb": {"*"}}, // backup не лицензирован
		nil,
		[]license.AgentEndpoint{
			{Handle: "cmdb", BaseURL: srv.srv.URL, Enabled: true},
			{Handle: "backup", BaseURL: srv.srv.URL, Enabled: true},
		})

	rt := license.Default()
	require.True(t, rt.CheckAgentCatalog("cmdb", srv.srv.URL))
	require.False(t, rt.CheckAgentCatalog("backup", srv.srv.URL), "backup без гранта не публикуется")
	require.False(t, rt.CheckAgentCatalog("cmdb", "http://unknown:9"))

	// off — всё открыто.
	setupAILicEnv(t, "off", nil, nil,
		[]license.AgentEndpoint{{Handle: "backup", BaseURL: srv.srv.URL, Enabled: true}})
	require.True(t, license.Default().CheckAgentCatalog("backup", srv.srv.URL))
}

func TestRemoteLeaseMetaRecorded(t *testing.T) {
	srv := newLicAgentSrv(t, "cmdb")
	ctx := context.Background()

	if _, err := FetchRemoteMeta(ctx, srv.srv.URL, ""); err != nil {
		t.Fatal(err)
	}
	lease, required := LastRemoteLeaseMeta(srv.srv.URL)
	require.Equal(t, "LICLEASE1", lease)
	require.False(t, required)
}

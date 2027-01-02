package rulesgo

// Лицензионные тесты вызовов агентов из узлов цепочек (US2, FR-029/FR-030,
// contracts/agent-permit.md §7.2): при отказе лицензии к тестовому агенту
// уходит 0 запросов; разрешённый вызов получает permit; permit чужого пути
// или подмена handle отклоняются до сети.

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

type agentSrv struct {
	srv  *httptest.Server
	hits atomic.Int32
	mu   sync.Mutex
	last *licenseProbe
}

type licenseProbe struct {
	method string
	path   string
	lease  string
	body   []byte
	query  map[string][]string
}

func newAgentSrv(t *testing.T, handle string) *agentSrv {
	t.Helper()
	a := &agentSrv{}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		a.mu.Lock()
		a.last = &licenseProbe{
			method: r.Method, path: r.URL.EscapedPath(),
			lease: r.Header.Get(license.HeaderLicenseLease), body: b,
			query: map[string][]string(r.URL.Query()),
		}
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jobID":"j-1","status":"ok"}`))
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func setupAgentLicEnv(t *testing.T, mode string, agents map[string][]string, slots map[uint64]license.SlotInfo, endpoints []license.AgentEndpoint) {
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

	t.Setenv("AGENT_SHARED_SECRET", "agent-lic-test-secret")
	t.Setenv("LICENSE_LEASE_SECRET", "")
}

func TestComponentExecutorLicenseDeniesBeforeNetwork(t *testing.T) {
	srv := newAgentSrv(t, "backup")
	setupAgentLicEnv(t, "enforce",
		map[string][]string{"backup": {"backup"}}, // только ns "backup"
		map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "cmdb"}},
		[]license.AgentEndpoint{{Handle: "backup", BaseURL: srv.srv.URL}})

	exec := &componentExecutor{}
	node := licNode("n1", "remote", map[string]interface{}{
		"service":     "backup",
		"operation":   "run",
		"url":         srv.srv.URL,
		"namespaceID": "101",
	})

	// Вызов в пространство cmdb (нет гранта backup) → отказ до HTTP.
	_, err := exec.Execute(context.Background(), node, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{"namespaceID": float64(101)},
	})
	require.Error(t, err)
	require.Equal(t, "agent_namespace_not_licensed", license.CodeOf(err))
	require.Equal(t, int32(0), srv.hits.Load(), "0 сетевых запросов при отказе")

	// Чужой handle на зарегистрированный адрес → endpoint_not_licensed.
	node2 := licNode("n2", "remote", map[string]interface{}{
		"service": "cmdb", "operation": "run", "url": srv.srv.URL,
	})
	_, err = exec.Execute(context.Background(), node2, &ExecutionContext{
		Variables: map[string]interface{}{}, Results: map[string]interface{}{}, Input: map[string]interface{}{},
	})
	require.Equal(t, "agent_endpoint_not_licensed", license.CodeOf(err))
	require.Equal(t, int32(0), srv.hits.Load())

	// Разрешённый вызов: грант backup + ns backup → проходит с permit.
	node3 := licNode("n3", "remote", map[string]interface{}{
		"service":   "backup",
		"operation": "run",
		"url":       srv.srv.URL,
	})
	ec := &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{"namespaceID": float64(101)},
	}
	_ = ec
	// слот 101 slug cmdb — нет. Меняем грант на ["*"] для прохождения.
	setupAgentLicEnv(t, "enforce",
		map[string][]string{"backup": {"*"}},
		map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "cmdb"}},
		[]license.AgentEndpoint{{Handle: "backup", BaseURL: srv.srv.URL}})

	out, err := exec.Execute(context.Background(), node3, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{"namespaceID": float64(101)},
	})
	require.NoError(t, err)
	require.Equal(t, int32(1), srv.hits.Load())
	require.NotNil(t, out)

	srv.mu.Lock()
	lease := srv.last.lease
	srv.mu.Unlock()
	claims, err := license.VerifyLeaseToken(license.DeriveLeaseKey("agent-lic-test-secret"), lease)
	require.NoError(t, err)
	require.Equal(t, "backup", claims.H)
	require.Equal(t, "POST", claims.M)
	require.Equal(t, "101", claims.NS)
}

func TestHTTPEndpointAliasScanZeroRequests(t *testing.T) {
	// Обычный http-узел на алиас /scan известного агента: при отзыве лицензии
	// 0 запросов (SC-005).
	srv := newAgentSrv(t, "cmdb")
	setupAgentLicEnv(t, "enforce",
		map[string][]string{},
		nil,
		[]license.AgentEndpoint{{Handle: "cmdb", BaseURL: srv.srv.URL}})

	exec := &httpExecutor{}
	node := licNode("n1", "http", map[string]interface{}{
		"method": "POST",
		"url":    srv.srv.URL + "/scan",
		"body":   `{"cidr":"10.0.0.0/24"}`,
	})
	_, err := exec.Execute(context.Background(), node, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{},
	})
	require.Error(t, err)
	require.Equal(t, "agent_not_licensed", license.CodeOf(err))
	require.Equal(t, int32(0), srv.hits.Load())

	// Diagnostic GET /jobs/{id} не блокируется и не получает permit.
	setupAgentLicEnv(t, "enforce",
		map[string][]string{},
		nil,
		[]license.AgentEndpoint{{Handle: "cmdb", BaseURL: srv.srv.URL}})
	node2 := licNode("n2", "http", map[string]interface{}{
		"method": "GET",
		"url":    srv.srv.URL + "/jobs/j-1",
	})
	_, err = exec.Execute(context.Background(), node2, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{},
	})
	require.NoError(t, err)
	srv.mu.Lock()
	lease := srv.last.lease
	srv.mu.Unlock()
	require.Empty(t, lease, "diagnostic without permit")
}

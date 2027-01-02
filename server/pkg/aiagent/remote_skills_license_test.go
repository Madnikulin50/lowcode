package aiagent

// Лицензионные тесты удалённых skills (US2): ListSkills фильтрует по
// сервису-владельцу без HTTP; GetSkill повторно проверяет владельца до сети.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

func setupSkillsLicEnv(t *testing.T, mode string, agents map[string][]string, endpoints []license.AgentEndpoint) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"handle":"onlyaskill","description":"A","version":1,"body":"body-from-agent"}`)
	}))
	t.Cleanup(srv.Close)

	rt := license.NewRuntime(mode, nil)
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 72,
		Agents: agents,
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	license.SetAgentEndpointProvider(func() []license.AgentEndpoint { return endpoints })
	t.Cleanup(func() { license.SetAgentEndpointProvider(nil) })
	return srv
}

func TestRemoteSkillsLicenseFilter(t *testing.T) {
	srv := setupSkillsLicEnv(t, "enforce",
		map[string][]string{"alpha": {"*"}}, // beta не лицензирован
		[]license.AgentEndpoint{
			{Handle: "alpha", BaseURL: srvURLAlpha, Enabled: true},
			{Handle: "beta", BaseURL: srvURLBeta, Enabled: true},
		})

	// Каталог: только навыки лицензированного владельца.
	remoteSkillsMu.Lock()
	remoteSkills["alpha"] = remoteSkillEntry{base: srvURLAlpha, infos: []SkillInfo{{Handle: "onlyaskill", Description: "A", Version: 1}}}
	remoteSkills["beta"] = remoteSkillEntry{base: srvURLBeta, infos: []SkillInfo{{Handle: "onlybskill", Description: "B", Version: 1}}}
	remoteSkillsMu.Unlock()
	t.Cleanup(func() {
		remoteSkillsMu.Lock()
		delete(remoteSkills, "alpha")
		delete(remoteSkills, "beta")
		remoteSkillsMu.Unlock()
	})

	list, err := (remoteSkillSource{}).ListSkills(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "onlyaskill", list[0].Handle)

	// GetSkill нелицензированного владельца — отказ до HTTP.
	_, err = (remoteSkillSource{}).GetSkill(context.Background(), "onlybskill", 0)
	require.Error(t, err)

	_ = srv
}

const (
	srvURLAlpha = "http://alpha-svc:9001"
	srvURLBeta  = "http://beta-svc:9002"
)

func TestRemoteSkillsGetCallsOwner(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, `{"handle":"onlyaskill","description":"A","version":1,"body":"body"}`)
	}))
	t.Cleanup(srv.Close)

	setupSkillsLicEnv(t, "enforce",
		map[string][]string{"alpha": {"*"}},
		[]license.AgentEndpoint{{Handle: "alpha", BaseURL: srv.URL, Enabled: true}})

	remoteSkillsMu.Lock()
	remoteSkills["alpha"] = remoteSkillEntry{base: srv.URL, infos: []SkillInfo{{Handle: "onlyaskill", Description: "A", Version: 1}}}
	remoteSkillsMu.Unlock()
	t.Cleanup(func() {
		remoteSkillsMu.Lock()
		delete(remoteSkills, "alpha")
		remoteSkillsMu.Unlock()
	})

	sk, err := (remoteSkillSource{}).GetSkill(context.Background(), "onlyaskill", 0)
	require.NoError(t, err)
	require.Equal(t, "body", sk.Body)
	require.Equal(t, int32(1), hits.Load())
}

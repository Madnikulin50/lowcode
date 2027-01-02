package rest

// Тест живого каталога узлов с лицензионным фильтром (US2, FR-030):
// нелицензированный агент не публикует узлы; Service вне лицензии отфильтрован.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

func TestFetchLiveAgentNodeTypesLicenseFilter(t *testing.T) {
	var cmdbHits, backupHits atomic.Int32
	srvCmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cmdbHits.Add(1)
		_, _ = io.WriteString(w, `{"components":[{"type":"cmdb/live-scan","label":"scan","service":"cmdb"}]}`)
	}))
	t.Cleanup(srvCmdb.Close)
	srvBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		_, _ = io.WriteString(w, `{"components":[{"type":"backup/run","label":"run","service":"backup"}]}`)
	}))
	t.Cleanup(srvBackup.Close)

	t.Setenv("CMDB_AGENT_URL", srvCmdb.URL)
	t.Setenv("BACKUP_AGENT_URL", srvBackup.URL)

	rt := license.NewRuntime("enforce", nil)
	now := time.Now().UTC()
	exp := now.Add(24 * time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 72,
		Agents: map[string][]string{"cmdb": {"*"}}, // backup не лицензирован
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	license.SetAgentEndpointProvider(func() []license.AgentEndpoint {
		return []license.AgentEndpoint{
			{Handle: "cmdb", BaseURL: srvCmdb.URL, Enabled: true},
			{Handle: "backup", BaseURL: srvBackup.URL, Enabled: true},
		}
	})
	t.Cleanup(func() { license.SetAgentEndpointProvider(nil) })

	defs := fetchLiveAgentNodeTypes()
	require.Len(t, defs, 1)
	require.Equal(t, "cmdb/live-scan", defs[0].Type)
	require.Equal(t, int32(0), backupHits.Load(), "нелицензированный агент — 0 запросов")
	require.Equal(t, int32(1), cmdbHits.Load())
}

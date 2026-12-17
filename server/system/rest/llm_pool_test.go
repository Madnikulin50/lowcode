package rest_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/madnikulin50/lowcode/server/system/rest"
	"github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLlmPoolREST(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	k := make([]byte, 32)
	_, err := rand.Read(k)
	req.NoError(err)
	req.NoError(secrets.SetKeysForTest([]string{base64.StdEncoding.EncodeToString(k)}))
	defer secrets.SetKeysForTest(nil)

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))
	models, _, err := store.SearchLlmModels(ctx, s, systemType.LlmModelFilter{Deleted: filter.StateInclusive})
	req.NoError(err)
	for _, m := range models {
		req.NoError(store.DeleteLlmModel(ctx, s, m))
	}
	servers, _, err := store.SearchLlmServers(ctx, s, systemType.LlmServerFilter{Deleted: filter.StateInclusive})
	req.NoError(err)
	for _, srv := range servers {
		req.NoError(store.DeleteLlmServer(ctx, s, srv))
	}

	acRBAC := rbac.NewService(zap.NewNop(), nil)
	rbac.SetGlobal(acRBAC)
	service.DefaultStore = s
	service.DefaultAccessControl = service.AccessControl(s)
	service.DefaultLlmPool = service.LlmPool()

	r := chi.NewRouter()
	rest.MountLLMPoolRoutes(r)

	roleID := uint64(900)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(roleID, "llm-rest-admins"))
	req.NoError(acRBAC.Grant(ctx,
		rbac.AllowRule(roleID, systemType.ComponentRbacResource(), "llm-servers.search"),
		rbac.AllowRule(roleID, systemType.ComponentRbacResource(), "llm-server.create"),
		rbac.AllowRule(roleID, systemType.ComponentRbacResource(), "llm-server.test"),
		rbac.AllowRule(roleID, systemType.ComponentRbacResource(), "llm-models.search"),
		rbac.AllowRule(roleID, systemType.LlmServerRbacResource(0), "read"),
		rbac.AllowRule(roleID, systemType.LlmServerRbacResource(0), "update"),
		rbac.AllowRule(roleID, systemType.LlmServerRbacResource(0), "delete"),
		rbac.AllowRule(roleID, systemType.LlmServerRbacResource(0), "test"),
		rbac.AllowRule(roleID, systemType.LlmModelRbacResource(0), "read"),
		rbac.AllowRule(roleID, systemType.LlmModelRbacResource(0), "update"),
	))

	admin := &systemType.User{ID: 4242}
	admin.SetRoles(roleID)
	denied := &systemType.User{ID: 9999}

	call := func(u *systemType.User, method, path, body string) (int, map[string]interface{}) {
		hreq := httptest.NewRequest(method, path, strings.NewReader(body))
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

	// Unauthorized user gets rejected (SC-005; Corteza api.Send returns errors in the "error" field).
	_, out := call(denied, http.MethodGet, "/llm/servers", "")
	req.NotNil(out["error"], "expected RBAC error for list")
	_, out = call(denied, http.MethodPost, "/llm/servers", `{"handle":"x","name":"X","url":"http://127.0.0.1:11434"}`)
	req.NotNil(out["error"], "expected RBAC error for create")

	// Create
	code, out := call(admin, http.MethodPost, "/llm/servers", `{"handle":"gpu","name":"GPU","url":"http://127.0.0.1:19999","secret":"tok"}`)
	req.Equal(http.StatusOK, code, "%v", out)
	req.Equal("••••••••", out["secret"])
	id := out["id"].(string)

	// Duplicate URL -> notUnique error
	_, out = call(admin, http.MethodPost, "/llm/servers", `{"handle":"gpu2","name":"GPU2","url":"http://127.0.0.1:19999"}`)
	req.NotNil(out["error"], "expected duplicate URL error")

	// List
	code, out = call(admin, http.MethodGet, "/llm/servers", "")
	req.Equal(http.StatusOK, code)
	req.Len(out["servers"], 1)

	// Probe unreachable saved server -> 200 with ok=false
	code, out = call(admin, http.MethodPost, "/llm/servers/"+id+"/test", "")
	req.Equal(http.StatusOK, code)
	req.Equal(false, out["ok"])

	// Status
	code, out = call(admin, http.MethodGet, "/llm/status", "")
	req.Equal(http.StatusOK, code)
	req.Equal(float64(1), out["enabledServers"])

	// Update (keep secret via mask)
	code, out = call(admin, http.MethodPut, "/llm/servers/"+id, `{"handle":"gpu","name":"GPU renamed","url":"http://127.0.0.1:19999","secret":"••••••••"}`)
	req.Equal(http.StatusOK, code, "%v", out)
	req.Equal("GPU renamed", out["name"])
	req.Equal(true, out["secretSet"])

	// Delete
	code, _ = call(admin, http.MethodDelete, "/llm/servers/"+id, "")
	req.Equal(http.StatusOK, code)
	req.False(llmpool.Default.HasEnabledServers())
}

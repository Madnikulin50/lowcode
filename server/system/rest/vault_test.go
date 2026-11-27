package rest_test

// e2e-тест проводки vault REST: реальный sqlite store + реальный сервис +
// chi-роутер на httptest. Проверяет монтирование маршрутов, JSON-форматы и
// сквозное поведение «создать → список → reveal → обновить → удалить».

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
	"github.com/madnikulin50/lowcode/server/pkg/cli"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/id"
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

func init() {
	id.Init(cli.Context())
}

func TestVaultREST(t *testing.T) {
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

	service.DefaultStore = s
	rbac.SetGlobal(rbac.NewService(zap.NewNop(), nil))
	service.DefaultAccessControl = service.AccessControl(s)
	service.DefaultVault = service.Vault()

	r := chi.NewRouter()
	rest.MountVaultRoutes(r)

	// авторизация — через identity в контексте (мидлвара стоит выше,
	// на уровне полного роутера; здесь проверяем саму проводку)
	user := &systemType.User{ID: 4242}
	call := func(method, path, body string) (*httptest.ResponseRecorder, map[string]interface{}) {
		hreq := httptest.NewRequest(method, path, strings.NewReader(body))
		hreq = hreq.WithContext(intAuth.SetIdentityToContext(hreq.Context(), user))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, hreq)
		var out map[string]interface{}
		if rr.Body.Len() > 0 {
			_ = json.Unmarshal(rr.Body.Bytes(), &out)
		}
		// api.Send оборачивает payload в {"response": ...}
		if rsp, ok := out["response"].(map[string]interface{}); ok {
			out = rsp
		}
		return rr, out
	}

	// create
	rr, item := call(http.MethodPost, "/vault/items", `{"kind":"password","name":"db","secret":"p@ss","username":"root"}`)
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())
	req.NotEmpty(item["vaultItemID"])
	req.Equal(secrets.Mask, item["secret"])
	itemID := item["vaultItemID"].(string)

	// list — значение замаскировано
	rr, out := call(http.MethodGet, "/vault/items", "")
	req.Equal(http.StatusOK, rr.Code)
	set := out["set"].([]interface{})
	req.Len(set, 1)
	req.Equal(secrets.Mask, set[0].(map[string]interface{})["secret"])

	// reveal — единственная точка открытого значения
	rr, out = call(http.MethodPost, "/vault/items/"+itemID+"/reveal", "")
	req.Equal(http.StatusOK, rr.Code)
	req.Equal("p@ss", out["secret"])

	// update без secret — значение сохраняется
	rr, item = call(http.MethodPut, "/vault/items/"+itemID, `{"kind":"password","name":"db2","secret":""}`)
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())
	req.Equal("db2", item["name"])

	rr, out = call(http.MethodPost, "/vault/items/"+itemID+"/reveal", "")
	req.Equal(http.StatusOK, rr.Code)
	req.Equal("p@ss", out["secret"], "empty secret must keep the old value")

	// update с новым secret — версия пишется
	rr, _ = call(http.MethodPut, "/vault/items/"+itemID, `{"kind":"password","name":"db2","secret":"n3w"}`)
	req.Equal(http.StatusOK, rr.Code)
	rr, out = call(http.MethodGet, "/vault/items/"+itemID+"/versions", "")
	req.Equal(http.StatusOK, rr.Code)
	req.Len(out["set"].([]interface{}), 2, "create + one secret change (the keep-old update writes no version)")

	// shares: выдать reveal другому пользователю нельзя от чужого имени,
	// но владелец может управлять шерингом
	rr, share := call(http.MethodPut, "/vault/items/"+itemID+"/shares", `{"userID":"777","level":"reveal"}`)
	req.Equal(http.StatusOK, rr.Code, rr.Body.String())
	req.Equal("reveal", share["level"])

	rr, out = call(http.MethodGet, "/vault/items/"+itemID+"/shares", "")
	req.Equal(http.StatusOK, rr.Code)
	req.Len(out["set"].([]interface{}), 1)

	// delete
	rr, _ = call(http.MethodDelete, "/vault/items/"+itemID, "")
	req.Equal(http.StatusOK, rr.Code)

	rr, out = call(http.MethodGet, "/vault/items", "")
	req.Empty(out["set"].([]interface{}))
}

package rest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/madnikulin50/lowcode/server/system/rest"
	"github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// setupAiWorkerREST готовит стенд: SQLite, RBAC с админской и «только call»
// ролями, маршруты. Возвращает роутер и пользователей.
func setupAiWorkerREST(t *testing.T) (*require.Assertions, *chi.Mux, *systemType.User, *systemType.User) {
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))

	acRBAC := rbac.NewService(zap.NewNop(), nil)
	rbac.SetGlobal(acRBAC)
	service.DefaultStore = s
	service.DefaultAccessControl = service.AccessControl(s)

	adminRole := uint64(920)
	callOnlyRole := uint64(921)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(adminRole, "ai-admins"), rbac.CommonRole.Make(callOnlyRole, "callers"))
	req.NoError(acRBAC.Grant(ctx,
		rbac.AllowRule(adminRole, systemType.ComponentRbacResource(), "ai-workers.search"),
		rbac.AllowRule(adminRole, systemType.ComponentRbacResource(), "ai-worker.create"),
		rbac.AllowRule(adminRole, systemType.AiWorkerRbacResource(0), "read"),
		rbac.AllowRule(adminRole, systemType.AiWorkerRbacResource(0), "update"),
		rbac.AllowRule(adminRole, systemType.AiWorkerRbacResource(0), "delete"),
		rbac.AllowRule(adminRole, systemType.ComponentRbacResource(), "ai-worker-pipelines.search"),
		rbac.AllowRule(adminRole, systemType.ComponentRbacResource(), "ai-worker-pipeline.create"),
		rbac.AllowRule(adminRole, systemType.AiWorkerPipelineRbacResource(0), "read"),
		rbac.AllowRule(adminRole, systemType.AiWorkerPipelineRbacResource(0), "update"),
		rbac.AllowRule(adminRole, systemType.AiWorkerPipelineRbacResource(0), "delete"),
		rbac.AllowRule(adminRole, systemType.ComponentRbacResource(), "ai-worker-runs.read"),
		rbac.AllowRule(callOnlyRole, systemType.AiWorkerRbacResource(0), "call"),
	))

	service.DefaultAiWorkers = service.AiWorkers()
	service.DefaultAiWorkerPipelines = service.AiWorkerPipelines()
	service.DefaultAiWorkerRuns = service.AiWorkerRuns()

	r := chi.NewRouter()
	rest.MountAiWorkerRoutes(r)

	admin := &systemType.User{ID: 8181}
	admin.SetRoles(adminRole)
	caller := &systemType.User{ID: 8282}
	caller.SetRoles(callOnlyRole)
	return req, r, admin, caller
}

func doCall(r *chi.Mux, u *systemType.User, method, path, body string) (int, map[string]interface{}) {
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

// 7.1: CRUD работников, права, дубликат handle, отключённый работник.
func TestAiWorkersREST(t *testing.T) {
	req, r, admin, caller := setupAiWorkerREST(t)

	// без прав — отказ
	_, out := doCall(r, caller, http.MethodGet, "/ai-workers/", "")
	req.NotNil(out["error"], "list must require ai-workers.search")

	// создание
	code, out := doCall(r, admin, http.MethodPost, "/ai-workers/", `{"handle":"estimator","name":"Сметчик","systemPrompt":"Считай сметы","enabled":true,"namespaces":["42"]}`)
	req.Equal(http.StatusOK, code, "%v", out)
	workerID := out["id"].(string)
	req.Equal("estimator", out["handle"])

	// дубликат handle
	_, out = doCall(r, admin, http.MethodPost, "/ai-workers/", `{"handle":"ESTIMATOR","name":"Дубль","systemPrompt":"x"}`)
	req.NotNil(out["error"], "duplicate handle must be rejected")

	// конфликт со встроенным агентом
	_, out = doCall(r, admin, http.MethodPost, "/ai-workers/", `{"handle":"assistant","name":"X","systemPrompt":"x"}`)
	req.NotNil(out["error"], "builtin agent handle must be rejected")

	// чтение и правка
	code, out = doCall(r, admin, http.MethodGet, "/ai-workers/"+workerID, "")
	req.Equal(http.StatusOK, code)
	code, out = doCall(r, admin, http.MethodPut, "/ai-workers/"+workerID, `{"handle":"estimator","name":"Сметчик v2","systemPrompt":"Считай сметы","enabled":false,"namespaces":["42"]}`)
	req.Equal(http.StatusOK, code, "%v", out)
	req.Equal("Сметчик v2", out["name"])

	// отключение отдельной операцией
	code, out = doCall(r, admin, http.MethodPost, "/ai-workers/"+workerID+"/disable", "")
	req.Equal(http.StatusOK, code, "%v", out)
	req.Equal(false, out["enabled"])

	// удаление
	code, _ = doCall(r, admin, http.MethodDelete, "/ai-workers/"+workerID, "")
	req.Equal(http.StatusOK, code)
	_, out = doCall(r, admin, http.MethodGet, "/ai-workers/"+workerID, "")
	req.NotNil(out["error"], "deleted worker must be gone")
}

// 7.1: запуск отключённого работника отклоняется; журнал фиксирует denied.
func TestAiWorkerCallDisabled(t *testing.T) {
	req, r, admin, _ := setupAiWorkerREST(t)

	code, out := doCall(r, admin, http.MethodPost, "/ai-workers/", `{"handle":"eng","name":"Инженер","systemPrompt":"p","enabled":false,"namespaces":["42"]}`)
	req.Equal(http.StatusOK, code, "%v", out)

	_, out = doCall(r, admin, http.MethodPost, "/ai-workers/eng/call", `{"input":"вопрос","namespaceID":"42"}`)
	req.NotNil(out["error"], "disabled worker call must be denied: %v", out)
}

// 7.2: пользователь видит только свои записи; чужая по ID — как несуществующая.
func TestAiWorkerRunsVisibility(t *testing.T) {
	req, r, admin, caller := setupAiWorkerREST(t)
	ctx := context.Background()

	// две записи: своя у caller, чужая у admin
	s := service.DefaultStore
	req.NoError(store.CreateAiWorkerRun(ctx, s, &systemType.AiWorkerRun{
		ID: 1, Kind: "worker", UserID: 8282, NamespaceID: 42,
		SubjectHandle: "eng", SubjectName: "Инженер", Status: "done", Request: "мой вопрос",
		TokensIn: 100, TokensOut: 20,
	}))
	req.NoError(store.CreateAiWorkerRun(ctx, s, &systemType.AiWorkerRun{
		ID: 2, Kind: "worker", UserID: 8181, NamespaceID: 42,
		SubjectHandle: "law", SubjectName: "Юрист", Status: "done", Request: "чужой вопрос",
		TokensIn: 300, TokensOut: 40,
	}))
	// шаг конвейера не должен идти отдельной строкой
	req.NoError(store.CreateAiWorkerRun(ctx, s, &systemType.AiWorkerRun{
		ID: 3, Kind: "pipeline_step", ParentID: 9, UserID: 8282, NamespaceID: 42,
		SubjectHandle: "eng", SubjectName: "Инженер", Status: "done", Request: "шаг",
	}))

	code, out := doCall(r, caller, http.MethodGet, "/ai-worker-runs", "")
	req.Equal(http.StatusOK, code)
	set := out["set"].([]interface{})
	req.Len(set, 1, "only own top-level runs")
	req.Equal("мой вопрос", set[0].(map[string]interface{})["request"])

	// свою запись видит по ID, чужая — как несуществующая
	code, _ = doCall(r, caller, http.MethodGet, "/ai-worker-runs/1", "")
	req.Equal(http.StatusOK, code)
	_, out = doCall(r, caller, http.MethodGet, "/ai-worker-runs/2", "")
	req.NotNil(out["error"], "other user's run must not be revealed")

	// scope=all без права аудита — отказ
	_, out = doCall(r, caller, http.MethodGet, "/ai-worker-runs?scope=all", "")
	req.NotNil(out["error"])

	// админ с правом аудита видит всё
	code, out = doCall(r, admin, http.MethodGet, "/ai-worker-runs?scope=all", "")
	req.Equal(http.StatusOK, code)
	req.Len(out["set"].([]interface{}), 2)

	// сводка расхода требует права аудита
	_, out = doCall(r, caller, http.MethodGet, "/ai-worker-runs/stats", "")
	req.NotNil(out["error"])
	code, out = doCall(r, admin, http.MethodGet, "/ai-worker-runs/stats", "")
	req.Equal(http.StatusOK, code)
	stats := out["stats"].([]interface{})
	req.Len(stats, 1, "общая сводка — одна строка")
	row := stats[0].(map[string]interface{})
	req.Equal(float64(2), row["runs"])
	req.Greater(row["tokensIn"], float64(0))
}

// 7.10: отмена — только свой конвейер в работе; повторная отмена отказ.
func TestAiWorkerRunCancel(t *testing.T) {
	req, r, admin, caller := setupAiWorkerREST(t)
	ctx := context.Background()

	s := service.DefaultStore
	req.NoError(store.CreateAiWorkerRun(ctx, s, &systemType.AiWorkerRun{
		ID: 10, Kind: "pipeline", UserID: 8282, NamespaceID: 42,
		SubjectHandle: "review", SubjectName: "Оценка", Status: "running", Request: "тема",
	}))
	req.NoError(store.CreateAiWorkerRun(ctx, s, &systemType.AiWorkerRun{
		ID: 11, Kind: "pipeline", UserID: 8282, NamespaceID: 42,
		SubjectHandle: "review", SubjectName: "Оценка", Status: "done", Request: "тема",
	}))

	// чужая запись — как несуществующая
	_, out := doCall(r, admin, http.MethodPost, "/ai-worker-runs/10/cancel", "")
	req.NotNil(out["error"])

	// завершённую нельзя отменить
	_, out = doCall(r, caller, http.MethodPost, "/ai-worker-runs/11/cancel", "")
	req.NotNil(out["error"])

	// выполняющийся конвейер без живого менеджера: отмена как несуществующая,
	// сверка при загрузке пометит запись прерванной
	_, out = doCall(r, caller, http.MethodPost, "/ai-worker-runs/10/cancel", "")
	req.NotNil(out["error"], "%v", out)
}

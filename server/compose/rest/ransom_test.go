package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	anomalyService "github.com/madnikulin50/lowcode/server/anomaly/service"
	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// doRansom — запрос к ransom-handlers с chi-параметрами, возвращает
// развёрнутое тело ответа (api.Send JSON).
func doRansom(t *testing.T, handler http.HandlerFunc, body string, params map[string]string) (map[string]interface{}, int) {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	} else {
		r = httptest.NewRequest(http.MethodPost, "/", nil)
	}
	r = withChiParams(r, params)
	r = r.WithContext(auth.SetIdentityToContext(r.Context(), auth.Authenticated(900, 1)))
	w := httptest.NewRecorder()
	handler(w, r)
	var top map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &top)
	// Corteza api.Send: HTTP 200 всегда; успех — {"response": ...},
	// ошибка — {"error": ...}.
	if resp, ok := top["response"].(map[string]interface{}); ok {
		return resp, http.StatusOK
	}
	if e, ok := top["error"].(map[string]interface{}); ok {
		msg, _ := e["message"].(string)
		return map[string]interface{}{"error": msg}, statusFromErrorMessage(msg)
	}
	return top, w.Code
}

// statusFromErrorMessage — тестовая эвристика кода по тексту ошибки
// (HTTP-статусы в api.Send отключены, код живёт только в теле).
func statusFromErrorMessage(msg string) int {
	switch {
	case strings.Contains(msg, "not allowed"):
		return http.StatusForbidden
	case strings.Contains(msg, "invalid") || strings.Contains(msg, "too long"):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func withRansomSeams(t *testing.T) {
	t.Helper()
	prevLoad := composeService.RansomLoadIncident
	prevAuth := composeService.RansomIncidentAuthorizeStatusChange
	prevSet := composeService.SetRansomIncidentStatus
	t.Cleanup(func() {
		composeService.RansomLoadIncident = prevLoad
		composeService.RansomIncidentAuthorizeStatusChange = prevAuth
		composeService.SetRansomIncidentStatus = prevSet
	})
}

func TestRansomIncidentStatusValidation(t *testing.T) {
	req := require.New(t)
	withRansomSeams(t)

	// пустой статус → 400
	resp, code := doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"5","status":""}`, map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusBadRequest, code)
	req.Contains(resp["error"], "invalid status")

	// недопустимый статус → 400
	resp, code = doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"5","status":"new"}`, map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusBadRequest, code)
	req.Contains(resp["error"], "invalid status")

	// невалидный namespaceID → 400
	_, code = doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"5","status":"acknowledged"}`, map[string]string{"namespaceID": "0"})
	req.Equal(http.StatusBadRequest, code)

	// невалидный incidentID → 400
	_, code = doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"abc","status":"acknowledged"}`, map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusBadRequest, code)

	// comment > 1000 → 400
	long := make([]byte, 1001)
	for i := range long {
		long[i] = 'x'
	}
	payload, _ := json.Marshal(map[string]string{"incidentID": "5", "status": "acknowledged", "comment": string(long)})
	_, code = doRansom(t, ransomIncidentStatusHandler, string(payload), map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusBadRequest, code)
}

func TestRansomIncidentStatusSuccessAndRBAC(t *testing.T) {
	req := require.New(t)
	withRansomSeams(t)

	incident := &composeTypes.Record{ID: 5, NamespaceID: 100, ModuleID: 203}
	composeService.RansomLoadIncident = func(_ context.Context, nsID, incidentID uint64) (*composeTypes.Record, *composeTypes.ModuleField, error) {
		return incident, &composeTypes.ModuleField{Name: "status"}, nil
	}
	called := ""
	composeService.SetRansomIncidentStatus = func(_ context.Context, nsID, incidentID uint64, status, comment, actor string) (*composeTypes.Record, error) {
		called = status
		return incident, nil
	}

	// 200: успешная смена статуса
	composeService.RansomIncidentAuthorizeStatusChange = func(context.Context, *composeTypes.Record, *composeTypes.ModuleField) bool {
		return true
	}
	resp, code := doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"5","status":"acknowledged","comment":"принято в работу"}`,
		map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusOK, code)
	req.Equal("acknowledged", called)
	req.Equal("acknowledged", resp["status"])

	// 403: без права
	called = ""
	composeService.RansomIncidentAuthorizeStatusChange = func(context.Context, *composeTypes.Record, *composeTypes.ModuleField) bool {
		return false
	}
	resp, code = doRansom(t, ransomIncidentStatusHandler,
		`{"incidentID":"5","status":"acknowledged"}`,
		map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusForbidden, code)
	req.Empty(called, "смена статуса не должна вызываться без права")
}

func TestRansomScanSyslogRBACAndRun(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok && rs.DB != nil {
			if c, ok := rs.DB.(interface{ Close() error }); ok {
				_ = c.Close()
			}
		}
	})
	req.NoError(store.Upgrade(ctx, zap.NewNop(), s))
	req.NoError(store.CreateComposeNamespace(ctx, s,
		&composeTypes.Namespace{ID: 100, Name: "backup", Slug: "backup"},
		&composeTypes.Namespace{ID: 101, Name: "syslog-analysis", Slug: "syslog-analysis"},
	))
	req.NoError(store.CreateComposeModule(ctx, s,
		&composeTypes.Module{ID: 201, NamespaceID: 100, Handle: "ransom_rules"},
		&composeTypes.Module{ID: 210, NamespaceID: 101, Handle: "syslog_events"},
	))

	prevStore := composeService.DefaultStore
	composeService.DefaultStore = s
	t.Cleanup(func() { composeService.DefaultStore = prevStore })

	// rbac: изначально без прав → 403
	var (
		bypassRole = &sysTypes.Role{ID: 424242, Handle: auth.BypassRoleHandle}
		authRoleID = uint64(1)
	)
	rbacService := rbac.NewService(zap.NewNop(), nil)
	rbacService.UpdateRoles(
		rbac.BypassRole.Make(bypassRole.ID, bypassRole.Handle),
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
	)
	rbac.SetGlobal(rbacService)
	composeService.DefaultAccessControl = composeService.AccessControl(s)
	t.Cleanup(func() { composeService.DefaultAccessControl = nil })

	identity := auth.Authenticated(900, authRoleID)
	prevScanner := anomalyService.DefaultRansomScanner
	anomalyService.DefaultRansomScanner = anomalyService.Scanner(zap.NewNop(), s, &scanFakeRecords{})
	t.Cleanup(func() { anomalyService.DefaultRansomScanner = prevScanner })

	_ = identity
	resp, code := doRansom(t, ransomScanSyslogHandler, `{}`, map[string]string{"namespaceID": "100"})
	_ = resp
	req.Equal(http.StatusForbidden, code, "без права update на ransom_rules скан не запускается")

	// выдаём authenticated-роли (в сессии тестового пользователя) update → 200
	req.NoError(rbacService.Grant(ctx,
		rbac.AllowRule(authRoleID, composeTypes.ModuleRbacResource(100, 201), "update"),
	))
	rbacService.UpdateRoles(
		rbac.BypassRole.Make(bypassRole.ID, bypassRole.Handle),
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
	)
	resp, code = doRansom(t, ransomScanSyslogHandler, `{"windowSec":600}`, map[string]string{"namespaceID": "100"})
	req.Equal(http.StatusOK, code)
	req.Equal(false, resp["skipped"])
	req.Contains(resp, "rowsRead")
}

// scanFakeRecords — Find возвращает пустые наборы (достаточно для 200-прогона
// wiring-теста; глубокая логика покрыта anomaly/service тестами).
type scanFakeRecords struct{ composeService.RecordService }

func (scanFakeRecords) Find(_ context.Context, flt composeTypes.RecordFilter) (composeTypes.RecordSet, composeTypes.RecordFilter, error) {
	return composeTypes.RecordSet{}, flt, nil
}
func (scanFakeRecords) Create(_ context.Context, rec *composeTypes.Record) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	return rec, &composeTypes.RecordValueErrorSet{}, nil
}
func (scanFakeRecords) Update(_ context.Context, rec *composeTypes.Record) (*composeTypes.Record, *composeTypes.RecordValueErrorSet, error) {
	return rec, &composeTypes.RecordValueErrorSet{}, nil
}

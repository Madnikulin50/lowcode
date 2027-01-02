package rest

// Тест лицензионной обработки ошибок запуска цепочки (specs/010 US1):
// лицензионный отказ цепочки — реальный HTTP 403 с meta.code (не 200-конверт
// api.Send); обычные сбои цепочки идут прежним путём.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/compose/mcp/handlers"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/pkg/rulesgo"
	"github.com/stretchr/testify/require"
)

func setupRuleChainLic(t *testing.T, mode string, slots map[uint64]license.SlotInfo) *RuleChain {
	t.Helper()

	rt := license.NewRuntime(mode, nil)
	exp := time.Now().UTC().Add(time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: slots, Agents: map[string][]string{},
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	registry := rulesgo.NewRegistry()
	// Узел-шпион, исполнение которого докажет прохождение guard.
	registry.Register("spy", &spyExecutor{})

	engine := rulesgo.NewEngineWithPersistence(registry, nil)
	engine.RegisterChain(&rulesgo.Chain{
		ID:          "lic-chain",
		Name:        "license chain",
		NamespaceID: 202,
		EntryNode:   "n1",
		Nodes: []rulesgo.ChainNode{
			{ID: "n1", Type: "spy"},
		},
		Edges: []rulesgo.ChainEdge{},
	})

	prev := handlers.RuleEngine
	handlers.SetRuleEngine(engine)
	t.Cleanup(func() { handlers.SetRuleEngine(prev) })

	return &RuleChain{}
}

type spyExecutor struct{ called *bool }

func (s *spyExecutor) Execute(ctx context.Context, node rulesgo.ChainNode, ec *rulesgo.ExecutionContext) (map[string]interface{}, error) {
	if s.called != nil {
		*s.called = true
	}
	return map[string]interface{}{"ok": true}, nil
}

func TestRuleChainRunLicenseErrorHTTPStatus(t *testing.T) {
	rc := setupRuleChainLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})

	r := chi.NewRouter()
	r.Post("/rulechain/{chainID}/run", rc.Run)

	// Цепочка с namespaceID=202 без слота → 403 meta.code namespace_not_licensed.
	hreq := httptest.NewRequest(http.MethodPost, "/rulechain/lic-chain/run", strings.NewReader(`{}`))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)

	require.Equal(t, http.StatusForbidden, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json"))
	require.Contains(t, rr.Body.String(), `"namespace_not_licensed"`)
}

func TestRuleChainRunOrdinaryErrorUnchanged(t *testing.T) {
	rc := setupRuleChainLic(t, "off", nil)

	r := chi.NewRouter()
	r.Post("/rulechain/{chainID}/run", rc.Run)

	// Цепочка не найдена — прежний api.Send путь (HTTP 200 + error-конверт).
	hreq := httptest.NewRequest(http.MethodPost, "/rulechain/missing/run", strings.NewReader(`{}`))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, hreq)

	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"error"`)
	require.NotContains(t, rr.Body.String(), `"namespace_not_licensed"`)
}

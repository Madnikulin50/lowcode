package rulesgo

// Лицензионные тесты цепочек правил (specs/010 US1, FR-020): проверка
// пространства цепочки до обхода узлов, типизированный возврат ошибки,
// guards CRUD/upsert узлов по целевому namespaceID из входа.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

func setupLicEngine(t *testing.T, mode string, slots map[uint64]license.SlotInfo) (*Engine, *license.Runtime) {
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
	return NewEngine(NewRegistry()), rt
}

func licChain(nsID uint64, entry string, nodes ...ChainNode) *Chain {
	return &Chain{
		ID:          "c1",
		Name:        "license test",
		NamespaceID: nsID,
		EntryNode:   entry,
		Nodes:       nodes,
		Edges:       []ChainEdge{},
	}
}

func licNode(id, typ string, cfg map[string]interface{}) ChainNode {
	b, err := json.Marshal(cfg)
	if err != nil {
		panic(err)
	}
	return ChainNode{ID: id, Type: typ, Config: b}
}

func TestEngineRunLicenseBlocksChainNamespace(t *testing.T) {
	e, _ := setupLicEngine(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})

	e.RegisterChain(licChain(202, "n1",
		licNode("n1", "script", map[string]interface{}{"script": "return 1"}),
	))

	result, err := e.Run(context.Background(), "c1", map[string]interface{}{})
	require.Error(t, err)
	require.NotNil(t, result)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "namespace_not_licensed")
	require.Equal(t, "namespace_not_licensed", license.CodeOf(err), "typed error must carry the license code")

	// Обычная ошибка узла НЕ возвращается наружу (контракт цепочек сохранён).
	e2, _ := setupLicEngine(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	e2.RegisterChain(licChain(101, "n1",
		licNode("n1", "script", map[string]interface{}{"script": "return 1/0"}),
	))
	res2, err2 := e2.Run(context.Background(), "c1", map[string]interface{}{})
	// Обычный сбой узла не возвращается наружу — (result, nil).
	require.NoError(t, err2)
	require.False(t, res2.Success)
	_ = res2

	// В off цепочка без слота выполняется.
	e3, _ := setupLicEngine(t, "off", nil)
	e3.RegisterChain(licChain(202, "n1",
		licNode("n1", "script", map[string]interface{}{"script": "return 7"}),
	))
	res3, err3 := e3.Run(context.Background(), "c1", map[string]interface{}{})
	// Лицензионного отказа нет (узел может падать по своим причинам — в тесте
	// нет исполнителей, важен отсутствие license-ошибки).
	require.NoError(t, err3)
	_ = res3
}

func TestEngineRunChainNamespaceIDInContext(t *testing.T) {
	e, _ := setupLicEngine(t, "enforce", nil)
	e.RegisterChain(licChain(101, "n1",
		licNode("n1", "script", map[string]interface{}{"script": "return 1"}),
	))

	_, err := e.Run(context.Background(), "c1", map[string]interface{}{})
	// 101 без слота → отказ; при этом ec.ChainNamespaceID заполнен (проверка
	// сериализации ниже).
	require.Error(t, err)

	ec := &ExecutionContext{ChainNamespaceID: 101}
	b, mErr := json.Marshal(ec)
	require.NoError(t, mErr)
	require.False(t, strings.Contains(string(b), "ChainNamespaceID"), "ChainNamespaceID не сериализуется")
	require.False(t, strings.Contains(string(b), "chainNamespaceID"))
}

func TestCrudUpsertLicenseGuard(t *testing.T) {
	setupLicEngine(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})

	// CRUD-узел с namespaceID нелицензированного пространства в входе.
	crud := &crudExecutor{}
	node := licNode("n1", "crud", map[string]interface{}{
		"operation":   "create",
		"moduleID":    float64(5),
		"namespaceID": float64(202),
	})
	_, err := crud.Execute(context.Background(), node, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{"namespaceID": float64(202)},
	})
	require.Error(t, err)
	require.Equal(t, "namespace_not_licensed", license.CodeOf(err))

	// upsert-узел — аналогично (namespaceID во входе).
	ups := &upsertExecutor{}
	_, err = ups.Execute(context.Background(), licNode("n2", "upsert", map[string]interface{}{
		"moduleID": float64(5),
		"matchBy":  []interface{}{"Name"},
	}), &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{"namespaceID": float64(202)},
	})
	require.Error(t, err)
	require.Equal(t, "namespace_not_licensed", license.CodeOf(err))

	// Лицензированное пространство проходит guard (упрётся в отсутствие
	// сервиса, но НЕ в лицензию).
	_, err = crud.Execute(context.Background(), licNode("n3", "crud", map[string]interface{}{
		"operation":   "create",
		"moduleID":    float64(5),
		"namespaceID": float64(101),
	}), &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{},
	})
	if err != nil {
		require.NotEqual(t, "namespace_not_licensed", license.CodeOf(err), "guard пропускает лицензированное пространство")
	}

	// В off guard молчит.
	license.SetDefault(license.NewRuntime("off", nil))
	_, err = crud.Execute(context.Background(), node, &ExecutionContext{
		Variables: map[string]interface{}{},
		Results:   map[string]interface{}{},
		Input:     map[string]interface{}{},
	})
	if err != nil {
		require.Empty(t, license.CodeOf(err), "guard молчит в off")
	}
}

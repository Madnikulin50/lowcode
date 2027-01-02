package handlers

import (
	"context"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/system/service"
)

type aiWorkerMemSource struct {
	defs map[string]*aiworker.Definition
}

func (s *aiWorkerMemSource) Get(_ context.Context, handle string) (*aiworker.Definition, error) {
	d, ok := s.defs[aiworker.NormalizeHandle(handle)]
	if !ok {
		return nil, aiworker.ErrNotFound
	}
	return d, nil
}

type aiWorkerMemJournal struct{ recs []*aiworker.Record }

func (j *aiWorkerMemJournal) Begin(_ context.Context, r *aiworker.Record) error {
	r.ID = uint64(len(j.recs) + 1)
	j.recs = append(j.recs, r)
	return nil
}

func (j *aiWorkerMemJournal) Finish(_ context.Context, r *aiworker.Record) error { return nil }

// 7.5: MCP-инструмент ai_worker_call — успешный вызов и отказ по праву.
func TestAiWorkerCallTool(t *testing.T) {
	src := &aiWorkerMemSource{defs: map[string]*aiworker.Definition{
		"est": {ID: 5, Handle: "est", Name: "Сметчик", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
	}}
	allowAll := func(context.Context, aiworker.Definition) bool { return true }
	allowNone := func(context.Context, aiworker.Definition) bool { return false }

	newRunner := func(canCall aiworker.CallPermission) {
		service.DefaultAiWorkerRunner = &aiworker.Runner{
			Source:  src,
			Gate:    aiworker.Gate{CanCall: canCall, License: license.NewRuntime("off", nil)},
			Journal: &aiWorkerMemJournal{},
			Agent: func(_ context.Context, _ aiagent.AgentConfig, _ string, _ map[string]interface{}) *aiagent.AgentResult {
				return &aiagent.AgentResult{Success: true, Output: "ответ работника", Model: "main", LLMCalls: 1}
			},
		}
	}
	defer func() { service.DefaultAiWorkerRunner = nil }()

	caller := intAuth.Authenticated(77, 1)
	ctx := intAuth.SetIdentityToContext(context.Background(), caller)

	// успешный вызов
	newRunner(allowAll)
	res, err := handleAiWorkerCall(ctx, callWith(map[string]interface{}{
		"worker":      "est",
		"input":       "посчитай смету",
		"namespaceID": "42",
	}))
	if err != nil {
		t.Fatal(err)
	}
	txt := resultText(t, res)
	if !strings.Contains(txt, "ответ работника") {
		t.Fatalf("result = %q", txt)
	}

	// отказ по праву: ответ содержит код отказа, модель не вызвана
	newRunner(allowNone)
	called := false
	service.DefaultAiWorkerRunner.Agent = func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		called = true
		return &aiagent.AgentResult{Success: true}
	}
	res, err = handleAiWorkerCall(ctx, callWith(map[string]interface{}{
		"worker":      "est",
		"input":       "посчитай смету",
		"namespaceID": "42",
	}))
	if err != nil {
		t.Fatal(err)
	}
	txt = resultText(t, res)
	if !strings.Contains(txt, "denied") || !strings.Contains(txt, aiworker.DenyNoPermission) {
		t.Fatalf("denial result = %q", txt)
	}
	if called {
		t.Fatal("denied call must not reach the model")
	}
}

// 7.5: инструменты зарегистрированы в MCP-сервере.
func TestAiWorkerToolsRegistered(t *testing.T) {
	s := server.NewMCPServer("test", "0")
	initAiWorkers(context.Background(), s)
	tools := s.ListTools()
	for _, name := range []string{"ai_worker_call", "ai_worker_pipeline_start"} {
		if _, ok := tools[name]; !ok {
			t.Fatalf("tool %q not registered", name)
		}
	}
}

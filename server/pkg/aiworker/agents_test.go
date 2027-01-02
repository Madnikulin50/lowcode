package aiworker

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

// fakeAgentLic — переключаемая проверка лицензии агентов: позволяет
// имитировать отзыв гранта после сборки набора инструментов.
type fakeAgentLic struct {
	mu   sync.Mutex
	deny map[string]error
}

func (f *fakeAgentLic) CheckAgent(handle, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deny[handle]
}

func (f *fakeAgentLic) revoke(handle string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deny == nil {
		f.deny = map[string]error{}
	}
	f.deny[handle] = err
}

func agentTestCatalog() *aiagent.Catalog {
	cat := aiagent.NewCatalog()
	cat.Register(aiagent.ToolKit{
		Name: "cmdb",
		Tools: []chat.ToolDef{{
			Name:        "cmdb_scan",
			Description: "Scan a CIDR range",
			Handler:     func(context.Context, map[string]string) string { return "scanned" },
		}},
	})
	cat.Register(aiagent.ToolKit{
		Name: "invest",
		Tools: []chat.ToolDef{{
			Name:    "invest_evm",
			Handler: func(context.Context, map[string]string) string { return "evm" },
		}},
	})
	return cat
}

func agentToolNames(tools []chat.ToolDef) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}

func TestAgentToolsExcludesUnlicensedAgent(t *testing.T) {
	lic := &fakeAgentLic{deny: map[string]error{
		"invest": &license.CodeError{Code: license.CodeAgentNotLicensed, Message: "agent is not licensed"},
	}}
	tools := AgentTools(agentTestCatalog(), lic, []string{"cmdb", "invest"}, testCaller)
	if names := agentToolNames(tools); len(names) != 1 || names[0] != "cmdb_scan" {
		t.Fatalf("tools = %v, want only cmdb_scan", names)
	}
}

func TestAgentToolsExcludesAgentNotLicensedForNamespace(t *testing.T) {
	lic := &fakeAgentLic{deny: map[string]error{
		"cmdb": &license.CodeError{Code: license.CodeAgentNamespaceNotLicensed, Message: "agent is not licensed for this namespace"},
	}}
	if tools := AgentTools(agentTestCatalog(), lic, []string{"cmdb"}, testCaller); len(tools) != 0 {
		t.Fatalf("tools = %v, want none", agentToolNames(tools))
	}
}

func TestAgentToolsLicensedAgentCallable(t *testing.T) {
	tools := AgentTools(agentTestCatalog(), &fakeAgentLic{}, []string{"cmdb"}, testCaller)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", agentToolNames(tools))
	}
	out := tools[0].Handler(context.Background(), map[string]string{})
	if !strings.Contains(out, "scanned") {
		t.Fatalf("handler = %q", out)
	}
	if !strings.Contains(out, `<data source="agent" name="cmdb">`) {
		t.Fatalf("agent answer must be wrapped as a data block: %q", out)
	}
}

// FR-030: набор выдан до отзыва гранта — сам вызов всё равно отклоняется
// кодом отказа лицензирования.
func TestAgentToolsCallDeniedAfterRevoke(t *testing.T) {
	lic := &fakeAgentLic{}
	tools := AgentTools(agentTestCatalog(), lic, []string{"cmdb"}, testCaller)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", agentToolNames(tools))
	}

	lic.revoke("cmdb", &license.CodeError{Code: license.CodeAgentNotLicensed, Message: "agent is not licensed"})
	out := tools[0].Handler(context.Background(), map[string]string{})
	if !strings.Contains(out, license.CodeAgentNotLicensed) {
		t.Fatalf("call = %q, want code %q", out, license.CodeAgentNotLicensed)
	}

	lic.revoke("cmdb", &license.CodeError{Code: license.CodeAgentNamespaceNotLicensed, Message: "agent is not licensed for this namespace"})
	out = tools[0].Handler(context.Background(), map[string]string{})
	if !strings.Contains(out, license.CodeAgentNamespaceNotLicensed) {
		t.Fatalf("call = %q, want code %q", out, license.CodeAgentNamespaceNotLicensed)
	}
}

func TestAgentToolsUnknownAgentSkipped(t *testing.T) {
	if tools := AgentTools(agentTestCatalog(), &fakeAgentLic{}, []string{"ghost"}, testCaller); len(tools) != 0 {
		t.Fatalf("tools = %v, want none", agentToolNames(tools))
	}
	if tools := AgentTools(agentTestCatalog(), &fakeAgentLic{}, []string{"cmdb", "cmdb"}, testCaller); len(tools) != 1 {
		t.Fatalf("dup handles: tools = %v", agentToolNames(tools))
	}
}

func TestAgentToolsNoAgents(t *testing.T) {
	if tools := AgentTools(agentTestCatalog(), &fakeAgentLic{}, nil, testCaller); tools != nil {
		t.Fatalf("tools = %v, want nil", agentToolNames(tools))
	}
}

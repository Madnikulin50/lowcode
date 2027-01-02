package aiworker

import (
	"context"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

func noopTool(name string, mutating bool) chat.ToolDef {
	return chat.ToolDef{
		Name:     name,
		Mutating: mutating,
		Handler:  func(context.Context, map[string]string) string { return "ok" },
	}
}

func toolNames(defs []chat.ToolDef) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

func TestCompileMapsFields(t *testing.T) {
	def := Definition{
		Handle:       "  Estimator ",
		Name:         "Сметчик",
		Role:         "Считает сметы",
		SystemPrompt: "  Ты сметчик.  ",
		Model:        "qwen3:8b",
		MaxSteps:     7,
	}
	cfg := Compile(def, CompileOptions{})

	if cfg.Name != "estimator" {
		t.Errorf("Name = %q, want estimator", cfg.Name)
	}
	if cfg.Description != "Считает сметы" {
		t.Errorf("Description = %q", cfg.Description)
	}
	if cfg.SystemPrompt != WithDataBlockRule("Ты сметчик.") {
		t.Errorf("SystemPrompt = %q", cfg.SystemPrompt)
	}
	if !strings.Contains(cfg.SystemPrompt, "<data>") || !strings.Contains(cfg.SystemPrompt, "Ты сметчик.") {
		t.Errorf("SystemPrompt must keep the worker prompt and add the data rule: %q", cfg.SystemPrompt)
	}
	if cfg.Model != "qwen3:8b" {
		t.Errorf("Model = %q, want a literal model passed through", cfg.Model)
	}
	if cfg.MaxSteps != 7 {
		t.Errorf("MaxSteps = %d", cfg.MaxSteps)
	}
	if len(cfg.Toolkits) != 0 || len(cfg.Skills) != 0 {
		t.Errorf("a worker must not pull toolkits or skills from the global catalog: %v %v", cfg.Toolkits, cfg.Skills)
	}
}

func TestCompileDescriptionFallsBackToName(t *testing.T) {
	cfg := Compile(Definition{Handle: "h", Name: "Юрист", SystemPrompt: "p"}, CompileOptions{})
	if cfg.Description != "Юрист" {
		t.Errorf("Description = %q, want the display name when no role is set", cfg.Description)
	}
	cfg = Compile(Definition{Handle: "h", SystemPrompt: "p"}, CompileOptions{})
	if cfg.Description != "h" {
		t.Errorf("Description = %q, want the handle when neither role nor name is set", cfg.Description)
	}
}

func TestCompileResolvesModelLikeSpec(t *testing.T) {
	for _, alias := range []string{"", chat.RoleMCPAgent, "mcp-agent", chat.RoleComposeChat} {
		got := Compile(Definition{Handle: "h", SystemPrompt: "p", Model: alias}, CompileOptions{}).Model
		want := aiagent.ResolveSpecModel(alias)
		if got != want || got == "" {
			t.Errorf("model %q compiled to %q, want %q", alias, got, want)
		}
		if chat.IsRole(got) {
			t.Errorf("model %q compiled to the unresolved role %q", alias, got)
		}
	}
}

func TestCompileDropsMutatingToolsByDefault(t *testing.T) {
	tools := []chat.ToolDef{
		noopTool("search_records", false),
		noopTool("update_record", true),
		// a source that does not declare Mutating, caught by the name rule
		noopTool("delete_page", false),
		noopTool("module_orders_create_record", false),
	}

	got := toolNames(Compile(Definition{Handle: "h", SystemPrompt: "p"}, CompileOptions{Tools: tools}).Tools)
	if len(got) != 1 || got[0] != "search_records" {
		t.Errorf("read-only worker got %v, want only search_records", got)
	}
}

func TestCompileKeepsMutatingToolsOnlyWhenAllowed(t *testing.T) {
	tools := []chat.ToolDef{noopTool("search_records", false), noopTool("update_record", true)}
	def := Definition{Handle: "h", SystemPrompt: "p", Tools: ToolSet{Mutating: true}}

	if got := toolNames(Compile(def, CompileOptions{Tools: tools}).Tools); len(got) != 2 {
		t.Errorf("mutating worker got %v, want both tools", got)
	}
	// a pipeline strips mutation no matter what the worker allows
	if got := toolNames(Compile(def, CompileOptions{Tools: tools, ReadOnly: true}).Tools); len(got) != 1 || got[0] != "search_records" {
		t.Errorf("read-only run got %v, want only search_records", got)
	}
}

func TestCompiledAgentStillAsksBeforeMutating(t *testing.T) {
	tools := []chat.ToolDef{noopTool("update_record", true)}
	def := Definition{Handle: "h", SystemPrompt: "p", Tools: ToolSet{Mutating: true}}
	cfg := Compile(def, CompileOptions{Tools: tools})

	needs := aiagent.NeedsConfirmFromToolDefs(cfg.Tools)
	if !needs([]aiagent.Call{{Name: "update_record"}}) {
		t.Error("a mutating call must still require the user's confirmation")
	}
}

func TestValidateRequiredFields(t *testing.T) {
	errs := Definition{}.Validate(func(string) bool { return false })
	fields := map[string]string{}
	for _, e := range errs {
		fields[e.Field] = e.Code
	}
	if fields["handle"] != FieldRequired || fields["systemPrompt"] != FieldRequired {
		t.Errorf("empty definition errors = %v, want required handle and systemPrompt", fields)
	}

	if errs := (Definition{Handle: "ok", SystemPrompt: "p"}).Validate(func(string) bool { return false }); len(errs) != 0 {
		t.Errorf("valid definition rejected: %v", errs)
	}
}

func TestValidateHandleFormat(t *testing.T) {
	cases := map[string]bool{
		"estimator": true,
		"legal-2":   true,
		"a_b":       true,
		"Estimator": true, // normalized to lower case before the check
		"-bad":      false,
		"has space": false,
		"кириллица": false,
		"a/b":       false,
	}
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	cases[string(long)] = false

	for handle, ok := range cases {
		errs := Definition{Handle: handle, SystemPrompt: "p"}.Validate(func(string) bool { return false })
		if ok && len(errs) != 0 {
			t.Errorf("handle %q rejected: %v", handle, errs)
		}
		if !ok && (len(errs) != 1 || errs[0].Code != FieldInvalid) {
			t.Errorf("handle %q accepted or wrong error: %v", handle, errs)
		}
	}
}

func TestValidateRejectsBuiltinAgentHandle(t *testing.T) {
	builtin := aiagent.BuiltinSpecs()
	if len(builtin) == 0 {
		t.Fatal("no built-in agents to test against")
	}

	// the default check covers every built-in agent, case-insensitively
	for _, spec := range builtin {
		for _, handle := range []string{spec.Handle, " " + upper(spec.Handle)} {
			errs := Definition{Handle: handle, SystemPrompt: "p"}.Validate(nil)
			if len(errs) != 1 || errs[0].Code != FieldReserved {
				t.Errorf("handle %q of a built-in agent accepted: %v", handle, errs)
			}
		}
	}

	if errs := (Definition{Handle: "risk-analyst", SystemPrompt: "p"}).Validate(nil); len(errs) == 0 {
		t.Error("risk-analyst must be reserved")
	}
	if errs := (Definition{Handle: "my-own-worker", SystemPrompt: "p"}).Validate(nil); len(errs) != 0 {
		t.Errorf("a free handle was rejected: %v", errs)
	}
}

func TestValidateNegativeLimits(t *testing.T) {
	errs := Definition{Handle: "h", SystemPrompt: "p", MaxSteps: -1, MaxTokens: -5}.Validate(func(string) bool { return false })
	if len(errs) != 2 {
		t.Errorf("negative limits produced %d errors, want 2: %v", len(errs), errs)
	}
}

func TestLicenseKey(t *testing.T) {
	if got := (Definition{}).LicenseKey(); got != CustomLicenseKey {
		t.Errorf("worker without a template has key %q, want %q", got, CustomLicenseKey)
	}
	if got := (Definition{TemplateKey: "estimator"}).LicenseKey(); got != "estimator" {
		t.Errorf("templated worker has key %q", got)
	}
}

func TestToolSetHasTools(t *testing.T) {
	if (ToolSet{Mutating: true}).HasTools() {
		t.Error("the mutating flag alone does not give the worker any tool")
	}
	for name, ts := range map[string]ToolSet{
		"modules":   {Modules: []ModuleRef{{NamespaceID: 1, ModuleID: 2}}},
		"agents":    {Agents: []string{"assistant"}},
		"documents": {Documents: true},
		"web":       {WebSearch: true},
	} {
		if !ts.HasTools() {
			t.Errorf("%s must count as tools", name)
		}
	}
}

func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

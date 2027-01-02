package aiworker

import "testing"

func TestCheckModelToolsSupport(t *testing.T) {
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	withTools := Definition{Model: "plain-model", Tools: ToolSet{Documents: true}}
	noTools := Definition{Model: "plain-model"}

	if err := CheckModel(withTools, yes); err != nil {
		t.Fatalf("supported model rejected: %v", err)
	}
	err := CheckModel(withTools, no)
	if err == nil || err.Code != FieldToolsUnsupported || err.Field != "model" {
		t.Fatalf("want tools_unsupported on model, got %v", err)
	}
	// without tools the model's tool support is irrelevant
	if err := CheckModel(noTools, no); err != nil {
		t.Fatalf("worker without tools must not be checked: %v", err)
	}
	// a mutating flag alone does not need tool calling
	if err := CheckModel(Definition{Model: "m", Tools: ToolSet{Mutating: true}}, no); err != nil {
		t.Fatalf("mutating flag alone must not be checked: %v", err)
	}
}

func TestCheckModelPassesResolvedName(t *testing.T) {
	var got string
	spy := func(m string) bool { got = m; return true }
	_ = CheckModel(Definition{Model: "some-model:7b", Tools: ToolSet{WebSearch: true}}, spy)
	if got != "some-model:7b" {
		t.Fatalf("support check got %q", got)
	}
}

func TestIsFallback(t *testing.T) {
	def := Definition{Model: "main-model"}
	if IsFallback(def, "main-model") {
		t.Fatal("same model is not a fallback")
	}
	if IsFallback(def, "MAIN-MODEL") {
		t.Fatal("comparison is case-insensitive")
	}
	if !IsFallback(def, "backup-model") {
		t.Fatal("different model is a fallback")
	}
	if IsFallback(def, "") {
		t.Fatal("unknown actual model is not a fallback")
	}
}

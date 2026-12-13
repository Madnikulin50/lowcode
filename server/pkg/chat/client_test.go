package chat

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
)

func TestModelBase(t *testing.T) {
	cases := map[string]string{
		"qwen3:8b":                               "qwen3",
		"Qwen3:8b-q4_K_M":                        "qwen3",
		"library/qwen3:8b":                       "qwen3",
		"llama3-groq-tool-use:8b":                "llama3-groq-tool-use",
		"registry.ollama.ai/library/qwen2.5:14b": "qwen2.5",
		"deepseek-r1":                            "deepseek-r1",
	}
	for in, want := range cases {
		if got := modelBase(in); got != want {
			t.Errorf("modelBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestToolsAllowlisted(t *testing.T) {
	yes := []string{
		"qwen3:8b",
		"qwen2.5:7b",
		"qwen2.5-coder:7b",
		"llama3.1:8b",
		"llama3-groq-tool-use:8b",
		"mistral:7b",
	}
	for _, name := range yes {
		if !toolsAllowlisted(name) {
			t.Errorf("toolsAllowlisted(%q) = false, want true", name)
		}
	}
	no := []string{"phi3:mini", "nomic-embed-text", "llava:7b", "deepseek-r1:latest"}
	for _, name := range no {
		if toolsAllowlisted(name) {
			t.Errorf("toolsAllowlisted(%q) = true, want false", name)
		}
	}
}

func TestToolsDenied(t *testing.T) {
	if !toolsDenied("deepseek-v2") {
		t.Fatal("deepseek-v2 should be denied")
	}
	if !toolsDenied("deepseek-v2:latest") {
		t.Fatal("deepseek-v2:latest should be denied")
	}
	if !toolsDenied("deepseek-r1") {
		t.Fatal("deepseek-r1 should be denied")
	}
	if !toolsDenied("deepseek-r1:latest") {
		t.Fatal("deepseek-r1:latest should be denied")
	}
	if !toolsDenied("deepseek-r1-distill-qwen:7b") {
		t.Fatal("deepseek-r1 distill variants should be denied")
	}
	if toolsDenied("qwen3:8b") {
		t.Fatal("qwen3:8b should not be denied")
	}
}

func TestModelSupportsToolsDeniedOverridesCache(t *testing.T) {
	// denylist must win even without talking to Ollama
	if ModelSupportsTools("deepseek-v2") {
		t.Fatal("deepseek-v2 must not support tools")
	}
	if ModelSupportsTools("deepseek-r1") {
		t.Fatal("deepseek-r1 must not support tools")
	}
	if ModelLikelySupportsTools("deepseek-r1:latest") {
		t.Fatal("deepseek-r1 must not be reported as tool-capable")
	}
}

func TestToolsSupportedFromCaps(t *testing.T) {
	if toolsSupportedFromCaps("deepseek-r1", []string{"completion", "tools", "thinking"}, true) {
		t.Fatal("denylist must win even if /api/show reports tools")
	}
	if !toolsSupportedFromCaps("qwen3:8b", []string{"completion", "tools", "thinking"}, true) {
		t.Fatal("qwen3 with tools capability must be enabled")
	}
	if toolsSupportedFromCaps("qwen3:8b", []string{"completion", "thinking"}, true) {
		t.Fatal("must not allowlist-override a successful /api/show without tools")
	}
	if !toolsSupportedFromCaps("qwen3:8b", nil, false) {
		t.Fatal("allowlist fallback when Ollama is unreachable")
	}
	if toolsSupportedFromCaps("deepseek-r1", nil, false) {
		t.Fatal("denied model must stay disabled when Ollama is unreachable")
	}
	if toolsSupportedFromCaps("phi3:mini", nil, false) {
		t.Fatal("unknown family must not get tools via allowlist fallback")
	}
}

func TestModelsToolsMapDenied(t *testing.T) {
	m := ModelsToolsMap([]string{"deepseek-r1", "deepseek-r1:latest", "deepseek-v2"})
	for name, on := range m {
		if on {
			t.Fatalf("ModelsToolsMap(%q) = true, want false", name)
		}
	}
}

func TestPickInstalledModel(t *testing.T) {
	installed := []string{
		"qwen3:latest",
		"qwen3:32b",
		"deepseek-r1:latest",
		"llama3.2:latest",
	}
	cases := map[string]string{
		"qwen3:latest":    "qwen3:latest",
		"qwen3:8b":        "qwen3:latest",
		"qwen3":           "qwen3:latest",
		"qwen3:32b":       "qwen3:32b",
		"deepseek-r1:7b":  "deepseek-r1:latest",
		"missing:latest":  "",
		"llama3.2:latest": "llama3.2:latest",
	}
	for in, want := range cases {
		if got := pickInstalledModel(in, installed); got != want {
			t.Errorf("pickInstalledModel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModelNamesMatch(t *testing.T) {
	if !modelNamesMatch("deepseek-r1:latest", "deepseek-r1:latest") {
		t.Fatal("exact should match")
	}
	if !modelNamesMatch("qwen3", "qwen3:latest") {
		t.Fatal("tagless vs :latest should match")
	}
	if modelNamesMatch("qwen3:8b", "qwen3:latest") {
		t.Fatal("size tag vs :latest must not match without resolve")
	}
	if modelNamesMatch("qwen3:8b", "qwen3:32b") {
		t.Fatal("different sizes must not match")
	}
}

func TestIsLikelyChatModel(t *testing.T) {
	if isLikelyChatModel("nomic-embed-text:latest", "nomic-bert") {
		t.Fatal("embed models must be excluded")
	}
	if isLikelyChatModel("x/z-image-turbo:latest", "") {
		t.Fatal("image models must be excluded")
	}
	if !isLikelyChatModel("deepseek-r1:latest", "qwen3") {
		t.Fatal("chat models must be included")
	}
}

func TestPreferDefaultModel(t *testing.T) {
	t.Setenv("CHAT_MODEL", "deepseek-r1:latest")
	got := preferDefaultModel([]string{"qwen3.6:latest", "deepseek-r1:latest", "llama3.2:latest"})
	if got[0] != "deepseek-r1:latest" {
		t.Fatalf("default should be first, got %v", got)
	}
}

func TestDefaultModelName(t *testing.T) {
	t.Setenv("CHAT_MODEL", "")
	if DefaultModelName() != DefaultModel {
		t.Fatalf("DefaultModelName() = %q, want %q", DefaultModelName(), DefaultModel)
	}
	t.Setenv("CHAT_MODEL", "llama3.1:8b")
	if DefaultModelName() != "llama3.1:8b" {
		t.Fatalf("CHAT_MODEL override failed: %q", DefaultModelName())
	}
}

func TestModelForRoleUsesConfig(t *testing.T) {
	t.Setenv("CHAT_MODEL", "")
	SetConfigProvider(func() Config {
		return Config{
			Enabled: true,
			Catalog: []CatalogEntry{
				{Name: "qwen3:8b", Enabled: true},
				{Name: "deepseek-r1", Enabled: false},
			},
			Roles: RoleModels{ComposeChat: "qwen3:8b", MCPAgent: "deepseek-r1"},
		}
	})
	t.Cleanup(func() { SetConfigProvider(nil) })

	if got := ModelForRole(RoleComposeChat); got != "qwen3:8b" {
		t.Fatalf("compose.chat = %q", got)
	}
	// disabled role assignment falls back to DefaultModel
	if got := ModelForRole(RoleMCPAgent); got != DefaultModel {
		t.Fatalf("mcp.agent disabled fallback = %q, want %q", got, DefaultModel)
	}
}

// TestResolveModelDistinguishesRoleFromLiteral pins the bug behind every
// built-in agent spec (defs/*.yaml) setting `model: mcp.agent`: that's a
// role alias meaning "whatever mcp.agent currently points at", not a model
// literally named "mcp.agent" - passing it straight to Ollama 404s ("model
// 'mcp.agent' not found"), which a rulechain "ai" node then sees as an
// empty ai_response rather than a visible error (see NewClientNoThink).
func TestResolveModelDistinguishesRoleFromLiteral(t *testing.T) {
	t.Setenv("CHAT_MODEL", "")
	SetConfigProvider(func() Config {
		return Config{
			Enabled: true,
			Catalog: []CatalogEntry{{Name: "qwen3:8b", Enabled: true}},
			Roles:   RoleModels{MCPAgent: "qwen3:8b"},
		}
	})
	t.Cleanup(func() { SetConfigProvider(nil) })

	if got := ResolveModel(RoleMCPAgent); got != "qwen3:8b" {
		t.Fatalf("ResolveModel(role alias) = %q, want the resolved model %q, not the alias itself", got, "qwen3:8b")
	}
	if got := ResolveModel(""); got != "qwen3:8b" {
		t.Fatalf("ResolveModel(\"\") = %q, want the mcp.agent role's model %q", got, "qwen3:8b")
	}
	// A literal model name an agent spec set explicitly must pass through
	// unchanged, even one that happens not to be the current role default.
	if got := ResolveModel("deepseek-r1"); got != "deepseek-r1" {
		t.Fatalf("ResolveModel(literal model) = %q, want it unchanged", got)
	}
}

func TestNormalizeOllamaBaseURL(t *testing.T) {
	cases := map[string]string{
		"":                       "http://127.0.0.1:11434",
		"localhost":              "http://localhost:11434",
		"127.0.0.1:11434":        "http://127.0.0.1:11434",
		"http://ollama:11434":    "http://ollama:11434",
		"http://ollama:11434/":   "http://ollama:11434",
		"https://ollama.example": "https://ollama.example:443",
		"host.docker.internal":   "http://host.docker.internal:11434",
	}
	for in, want := range cases {
		if got := normalizeOllamaBaseURL(in); got != want {
			t.Errorf("normalizeOllamaBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEffectiveOllamaURLFromHost(t *testing.T) {
	SetConfigProvider(func() Config { return Config{Enabled: true} })
	t.Cleanup(func() { SetConfigProvider(nil) })
	t.Setenv("OLLAMA_URL", "")
	t.Setenv("OLLAMA_HOST", "10.0.0.5:11434")
	if got := EffectiveOllamaURL(); got != "http://10.0.0.5:11434" {
		t.Fatalf("EffectiveOllamaURL() = %q", got)
	}
	t.Setenv("OLLAMA_URL", "http://from-url:11434")
	if got := EffectiveOllamaURL(); got != "http://from-url:11434" {
		t.Fatalf("OLLAMA_URL should win: %q", got)
	}
}

func TestIsTimeout(t *testing.T) {
	if IsTimeout(nil) {
		t.Fatal("nil should not be timeout")
	}
	if !IsTimeout(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded should be timeout")
	}
	if IsTimeout(io.EOF) {
		t.Fatal("EOF should not be timeout")
	}
}

func resetOllamaBalancer() {
	ollamaBackendMu.Lock()
	ollamaInFlight = map[string]int{}
	ollamaBackendMu.Unlock()
	atomic.StoreInt64(&ollamaURLRoundRobin, 0)
}

func TestPickOllamaBackendLeastInFlight(t *testing.T) {
	SetConfigProvider(func() Config { return Config{Enabled: true} })
	t.Cleanup(func() { SetConfigProvider(nil); resetOllamaBalancer() })
	resetOllamaBalancer()
	t.Setenv("OLLAMA_URL", "http://primary:11434")
	t.Setenv("OLLAMA_URL_2", "")
	t.Setenv("OLLAMA_MODEL_2", "")
	t.Setenv("OLLAMA_URL_3", "")
	t.Setenv("OLLAMA_MODEL_3", "")

	if u, m := pickOllamaBackend("qwen3.5"); u != "http://primary:11434" || m != "qwen3.5" {
		t.Fatalf("single backend = %q, %q", u, m)
	}

	t.Setenv("OLLAMA_URL_2", "http://192.168.173.78:11434")
	t.Setenv("OLLAMA_MODEL_2", "qwen3.5:gpu")
	// Кэшированный клиент без генерации не должен занимать слот.
	for i := 0; i < 3; i++ {
		pickOllamaBackend("qwen3.5")
	}
	resetOllamaBalancer()

	c1 := &Client{baseURL: "http://primary:11434"}
	c2 := &Client{baseURL: "http://192.168.173.78:11434"}
	c1.acquire()
	c2.acquire()
	if u, _ := pickOllamaBackend("qwen3.5"); u != "http://primary:11434" {
		t.Fatalf("tie should go round-robin to primary, got %q", u)
	}
	c3 := &Client{baseURL: "http://primary:11434"}
	c3.acquire()
	// Освобождаем GPU (повторный Close идемпотентен): primary=2, gpu=0.
	c2.Close()
	c2.Close()
	if u, m := pickOllamaBackend("qwen3.5"); u != "http://192.168.173.78:11434" || m != "qwen3.5:gpu" {
		t.Fatalf("least-in-flight picked %q, %q; want idle GPU", u, m)
	}
	c1.Close()
	c3.Close()
	unused := &Client{baseURL: "http://192.168.173.78:11434"}
	unused.Close()
	ollamaBackendMu.Lock()
	left := ollamaInFlight["http://192.168.173.78:11434"]
	ollamaBackendMu.Unlock()
	if left != 0 {
		t.Fatalf("unused client Close must not decrement inFlight: %d", left)
	}

	t.Setenv("OLLAMA_URL_3", "192.168.173.69:11434")
	resetOllamaBalancer()
	want3 := []string{"http://primary:11434", "http://192.168.173.78:11434", "http://192.168.173.69:11434"}
	var clients []*Client
	for i, w := range want3 {
		u, _ := pickOllamaBackend("qwen3.5")
		if u != w {
			t.Fatalf("3 backends call %d = %q, want %q", i, u, w)
		}
		c := &Client{baseURL: u}
		c.acquire()
		clients = append(clients, c)
	}
	for _, c := range clients {
		c.Close()
	}
}

func TestNewClientStructuredForPromptRouting(t *testing.T) {
	SetConfigProvider(func() Config { return Config{Enabled: true} })
	t.Cleanup(func() { SetConfigProvider(nil); resetOllamaBalancer() })
	resetOllamaBalancer()
	t.Setenv("OLLAMA_URL", "http://primary:11434")
	t.Setenv("OLLAMA_URL_2", "http://secondary:11434")
	t.Setenv("OLLAMA_MODEL_2", "qwen3.5:gpu")
	t.Setenv("OLLAMA_URL_3", "")
	t.Setenv("OLLAMA_LARGE_PROMPT_BYTES", "")

	big := 200 * 1024
	cli, err := NewClientStructuredForPrompt("qwen3.5", nil, big)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if cli.Model() != "qwen3.5" {
		t.Fatalf("default large prompt should pin to primary model, got %q", cli.Model())
	}

	t.Setenv("OLLAMA_LARGE_PROMPT_BYTES", "0")
	resetOllamaBalancer()
	cli1, err := NewClientStructuredForPrompt("qwen3.5", nil, big)
	if err != nil {
		t.Fatal(err)
	}
	defer cli1.Close()
	if cli1.Model() != "qwen3.5" {
		t.Fatalf("first call = %q, want primary qwen3.5", cli1.Model())
	}
	cli2, err := NewClientStructuredForPrompt("qwen3.5", nil, big)
	if err != nil {
		t.Fatal(err)
	}
	defer cli2.Close()
	if cli2.Model() != "qwen3.5:gpu" {
		t.Fatalf("second large prompt with limit=0 should reach secondary, got %q", cli2.Model())
	}
}

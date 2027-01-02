package license

// Тесты нормализации URL, longest-prefix с границей сегмента, неоднозначности
// и классификации доступа (contracts/agent-permit.md §5.3, §7.1, D-14).

import (
	"net/url"
	"testing"
)

func TestCleanAgentBaseURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://h:80/api/", "http://h/api"},
		{" http://h:80/api ", "http://h/api"},
		{"HTTP://H:80/API/", "http://h/API"}, // путь сохраняет регистр
		{"https://h:443/api/", "https://h/api"},
		{"https://h:80/api", "https://h:80/api"}, // нестандартный порт сохраняется
		{"http://h:8085/api///v1/./", "http://h:8085/api/v1"},
		{"http://h/", "http://h"},
		{"http://h", "http://h"},
	}
	for _, tc := range cases {
		got, err := CleanAgentBaseURL(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q: got %q want %q", tc.in, got, tc.want)
		}
		if cleanBase(tc.in) != got {
			t.Fatalf("cleanBase(%q) disagrees with CleanAgentBaseURL", tc.in)
		}
	}

	for _, bad := range []string{"", "ftp://h/api", "://bad", "/relative/path", "http://", "http://h:abc/api"} {
		if _, err := CleanAgentBaseURL(bad); err == nil {
			t.Fatalf("%q must fail", bad)
		}
		if cleanBase(bad) != "" {
			t.Fatalf("cleanBase(%q) must be empty on error", bad)
		}
	}
}

func TestResolveAgentEndpointIn(t *testing.T) {
	entries := []AgentEndpoint{
		{Handle: "backup", BaseURL: "http://backup:8085"},
		{Handle: "cmdb", BaseURL: "http://cmdb:8085/api"},
		{Handle: "cmdbv2", BaseURL: "http://cmdb:8085/api"}, // тот же префикс → ambiguous
	}

	h, base, known, amb := resolveAgentEndpointIn(entries, "http://backup:8085/jobs")
	if !known || amb || h != "backup" || base != "http://backup:8085" {
		t.Fatalf("backup: %q %q %v %v", h, base, known, amb)
	}

	// Граница сегмента: /api2 не матчит базу /api.
	if _, _, known, _ := resolveAgentEndpointIn(entries[:2], "http://cmdb:8085/api2/jobs"); known {
		t.Fatal("/api2 must not match base /api")
	}

	// Неоднозначность двух handle на один префикс.
	_, _, known, amb = resolveAgentEndpointIn(entries, "http://cmdb:8085/api/jobs")
	if !known || !amb {
		t.Fatalf("ambiguous expected: known=%v amb=%v", known, amb)
	}

	// Неизвестный адрес.
	if _, _, known, _ := resolveAgentEndpointIn(entries, "http://other:9/x"); known {
		t.Fatal("unknown URL must not resolve")
	}
}

func TestClassifyAgentHTTPAccess(t *testing.T) {
	u := func(raw string) *url.URL {
		p, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	cases := []struct {
		method, raw, base string
		want              AgentAccessKind
	}{
		{"GET", "http://h/health", "http://h", AgentAccessDiagnostic},
		{"GET", "http://h/meta", "http://h", AgentAccessDiagnostic},
		{"GET", "http://h/jobs", "http://h", AgentAccessDiagnostic},
		{"GET", "http://h/jobs/abc", "http://h", AgentAccessDiagnostic},
		{"GET", "http://h/jobs/abc/items", "http://h", AgentAccessDiagnostic},
		{"GET", "http://h/jobs/abc/sub", "http://h", AgentAccessOperation},
		{"POST", "http://h/jobs", "http://h", AgentAccessOperation},
		{"GET", "http://h/api/jobs/abc", "http://h/api", AgentAccessDiagnostic},
		{"POST", "http://h/api/scan", "http://h/api", AgentAccessOperation},
		{"GET", "http://h/scan", "http://h", AgentAccessOperation}, // GET-алиас старта
		{"GET", "http://h/vor.xlsx", "http://h", AgentAccessResult},
		{"GET", "http://h/files/a/b.xlsx", "http://h", AgentAccessResult},
	}
	for _, tc := range cases {
		if got := ClassifyAgentHTTPAccess(tc.method, u(tc.raw), tc.base); got != tc.want {
			t.Fatalf("%s %s (base %s): got %d want %d", tc.method, tc.raw, tc.base, got, tc.want)
		}
	}
}

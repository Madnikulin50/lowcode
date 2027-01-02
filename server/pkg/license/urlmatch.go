package license

// Нормализация адресов агентов, longest-prefix с границей сегмента и
// классификация HTTP-доступа (contracts/agent-permit.md §5.3, §7.1, D-14).

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

type (
	// AgentEndpoint — запись реестра известных адресов агентов.
	AgentEndpoint struct {
		Handle  string `json:"handle"`
		BaseURL string `json:"baseURL"`
		Enabled bool   `json:"enabled"`
		Source  string `json:"source"`
	}

	// AgentAccessKind — вид доступа к агенту (FR-031/data-model.md §9.3).
	AgentAccessKind int
)

const (
	AgentAccessDiagnostic AgentAccessKind = iota
	AgentAccessOperation
	AgentAccessResult
)

var diagJobRe = regexp.MustCompile(`^/jobs/[^/]+$`)
var diagJobItemsRe = regexp.MustCompile(`^/jobs/[^/]+/items$`)

// CleanAgentBaseURL нормализует базовый URL агента: lower схема/хост,
// удаление дефолтного порта, path.Clean, без завершающего слэша.
func CleanAgentBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty agent URL")
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", err
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme: %q", u.Scheme)
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("missing host")
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return "", fmt.Errorf("invalid host")
	}

	port := u.Port()
	if port != "" {
		if !isDigits(port) {
			return "", fmt.Errorf("invalid port")
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			port = ""
		}
	}

	p := path.Clean("/" + strings.TrimPrefix(u.Path, "/"))
	if p == "/" || p == "." {
		p = ""
	}

	out := scheme + "://" + host
	if port != "" {
		out += ":" + port
	}
	out += p
	return out, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// cleanBase — нормализация без ошибки наружу (ошибка → "").
func cleanBase(raw string) string {
	out, err := CleanAgentBaseURL(raw)
	if err != nil {
		return ""
	}
	return out
}

// resolveAgentEndpointIn ищет запись реестра, чей нормализованный базовый URL
// является префиксом fullURL по границе сегмента пути (longest-prefix, D-14).
// ambiguous — два разных handle на одинаковый максимальный префикс.
func resolveAgentEndpointIn(entries []AgentEndpoint, fullURL string) (handle, entryBaseURL string, known, ambiguous bool) {
	full := cleanBase(fullURL)
	if full == "" {
		return "", "", false, false
	}

	type cand struct {
		handle string
		base   string
	}
	var best []cand
	bestLen := -1

	for _, e := range entries {
		base := cleanBase(e.BaseURL)
		if base == "" {
			continue
		}
		if !segmentPrefix(base, full) {
			continue
		}
		l := len(base)
		if l > bestLen {
			bestLen = l
			best = []cand{{handle: e.Handle, base: base}}
		} else if l == bestLen {
			best = append(best, cand{handle: e.Handle, base: base})
		}
	}

	if len(best) == 0 {
		return "", "", false, false
	}

	// Дедуп только точных пар (handle, base): два РАЗНЫХ handle на один
	// максимальный префикс — неоднозначность, даже при одинаковой базе.
	type hb struct{ h, b string }
	seen := map[hb]bool{}
	handles := map[string]bool{}
	for _, c := range best {
		key := hb{c.handle, c.base}
		if seen[key] {
			continue
		}
		seen[key] = true
		handles[c.handle] = true
	}
	if len(handles) > 1 {
		return best[0].handle, best[0].base, true, true
	}
	return best[0].handle, best[0].base, true, false
}

// segmentPrefix — base является префиксом full по границе сегмента пути:
// либо совпадают целиком, либо следующий символ full — '/'.
func segmentPrefix(base, full string) bool {
	if !strings.HasPrefix(full, base) {
		return false
	}
	if len(full) == len(base) {
		return true
	}
	// base без пути (http://h) — граница после хоста всегда допустима.
	if !strings.Contains(base[8:], "/") {
		return true
	}
	return full[len(base)] == '/'
}

// ClassifyAgentHTTPAccess определяет вид доступа по методу и относительному
// пути относительно базы записи (§5.3).
func ClassifyAgentHTTPAccess(method string, u *url.URL, matchedEntryBaseURL string) AgentAccessKind {
	rel := u.EscapedPath()
	base := cleanBase(matchedEntryBaseURL)
	if base != "" && segmentPrefix(base, cleanBase(u.Scheme+"://"+u.Host+u.Path)) {
		if i := strings.Index(base[8:], "/"); i >= 0 {
			basePath := base[8+i:]
			rel = strings.TrimPrefix(u.Path, basePath)
			if rel == "" {
				rel = "/"
			}
		} else {
			rel = u.Path
			if rel == "" {
				rel = "/"
			}
		}
	}

	if method == httpMethodGet {
		switch rel {
		case "/health", "/meta", "/jobs":
			return AgentAccessDiagnostic
		}
		if diagJobRe.MatchString(rel) || diagJobItemsRe.MatchString(rel) {
			return AgentAccessDiagnostic
		}
	}

	if isResultDownload(rel) {
		return AgentAccessResult
	}
	return AgentAccessOperation
}

const httpMethodGet = "GET"

// isResultDownload — явно известные пути скачивания бизнес-результатов.
func isResultDownload(rel string) bool {
	for _, p := range []string{"/vor.xlsx", "/vor.json", "/extraction"} {
		if rel == p {
			return true
		}
	}
	return strings.HasPrefix(rel, "/files/") && strings.Count(rel, "/") >= 2
}

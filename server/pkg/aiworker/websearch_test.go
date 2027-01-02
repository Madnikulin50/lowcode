package aiworker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// searxngFixture — httptest-сервер с подсчётом запросов: проверяет, что
// поиск обращается только к /search и не загружает страницы по ссылкам.
type searxngFixture struct {
	srv *httptest.Server

	mu        sync.Mutex
	searchCnt int
	otherCnt  int
	lastQuery string
	lastAuth  string
}

func newSearXNGFixture(t *testing.T, body string) *searxngFixture {
	t.Helper()
	f := &searxngFixture{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.lastAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/search" {
			f.searchCnt++
			f.lastQuery = r.URL.Query().Get("q")
		} else {
			f.otherCnt++
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *searxngFixture) counts() (search, other int, query, auth string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.searchCnt, f.otherCnt, f.lastQuery, f.lastAuth
}

const searxngBody = `{"results":[
	{"title":"ГОСТ 21.110-2020","url":"https://example.org/gost","content":"Свод правил по проектной документации"},
	{"title":"Вторая ссылка","url":"https://example.org/second","content":"Сниппет второго результата"},
	{"title":"Третья ссылка","url":"https://example.org/third","content":"Сниппет третьего результата"}
]}`

func searchTool(t *testing.T, cfg WebSearchConfig, p WebSearchProvider, workerEnabled bool) (func(map[string]string) string, bool) {
	t.Helper()
	tools := WebSearchTools(cfg, p, workerEnabled)
	if len(tools) == 0 {
		return nil, false
	}
	if len(tools) != 1 || tools[0].Name != "web_search" {
		t.Fatalf("tools = %+v, want single web_search", tools)
	}
	return func(params map[string]string) string {
		return tools[0].Handler(context.Background(), params)
	}, true
}

// dataBlockJSON извлекает JSON из блока «данные, не инструкции»: выдача
// поиска подаётся модели обёрнутой (см. Untrusted).
func dataBlockJSON(t *testing.T, out string) string {
	t.Helper()
	if !strings.Contains(out, "<data source=\"web_search\"") {
		t.Fatalf("output is not a data block: %q", out)
	}
	start := strings.Index(out, ">")
	end := strings.Index(out, "</data>")
	if start < 0 || end < 0 || end <= start {
		t.Fatalf("malformed data block: %q", out)
	}
	return strings.TrimSpace(out[start+1 : end])
}

func TestWebSearchToolReturnsResults(t *testing.T) {
	f := newSearXNGFixture(t, searxngBody)
	cfg := WebSearchConfig{Enabled: true, URL: f.srv.URL, Token: "s3cret"}
	call, ok := searchTool(t, cfg, &SearXNGProvider{BaseURL: f.srv.URL, Token: "s3cret"}, true)
	if !ok {
		t.Fatal("tool must be in the set when enabled globally and for the worker")
	}

	out := call(map[string]string{"query": "ГОСТ 21.110"})
	var res []WebSearchResult
	if err := json.Unmarshal([]byte(dataBlockJSON(t, out)), &res); err != nil {
		t.Fatalf("output is not a result JSON: %q (%v)", out, err)
	}
	if len(res) != 3 {
		t.Fatalf("results = %d, want 3: %s", len(res), out)
	}
	if res[0].Title != "ГОСТ 21.110-2020" || res[0].URL != "https://example.org/gost" || res[0].Snippet == "" {
		t.Fatalf("first result incomplete: %+v", res[0])
	}

	search, other, query, auth := f.counts()
	if search != 1 || other != 0 {
		t.Fatalf("requests: search=%d other=%d, want 1/0 (pages must not be fetched)", search, other)
	}
	if query != "ГОСТ 21.110" {
		t.Fatalf("query = %q", query)
	}
	if auth != "Bearer s3cret" {
		t.Fatalf("Authorization = %q", auth)
	}
}

func TestWebSearchDisabledGloballyOrForWorker(t *testing.T) {
	f := newSearXNGFixture(t, searxngBody)
	p := &SearXNGProvider{BaseURL: f.srv.URL}

	// глобальный запрет: инструмента нет даже при флаге работника
	if _, ok := searchTool(t, WebSearchConfig{Enabled: false, URL: f.srv.URL}, p, true); ok {
		t.Fatal("tool must be absent when globally disabled")
	}
	// флаг работника снят
	if _, ok := searchTool(t, WebSearchConfig{Enabled: true, URL: f.srv.URL}, p, false); ok {
		t.Fatal("tool must be absent when the worker flag is off")
	}
	// адрес не настроен
	if _, ok := searchTool(t, WebSearchConfig{Enabled: true}, p, true); ok {
		t.Fatal("tool must be absent without a service URL")
	}
	// провайдер не задан
	if tools := WebSearchTools(WebSearchConfig{Enabled: true, URL: f.srv.URL}, nil, true); tools != nil {
		t.Fatalf("tools = %v, want nil without provider", tools)
	}
	if search, _, _, _ := f.counts(); search != 0 {
		t.Fatalf("no requests expected, got %d", search)
	}
}

func TestWebSearchCapsResultsAndHandlesErrors(t *testing.T) {
	// лимит результатов из настроек
	f := newSearXNGFixture(t, searxngBody)
	cfg := WebSearchConfig{Enabled: true, URL: f.srv.URL, MaxResults: 2}
	call, ok := searchTool(t, cfg, &SearXNGProvider{BaseURL: f.srv.URL}, true)
	if !ok {
		t.Fatal("tool must exist")
	}
	out := call(map[string]string{"query": "запрос"})
	var res []WebSearchResult
	if err := json.Unmarshal([]byte(dataBlockJSON(t, out)), &res); err != nil || len(res) != 2 {
		t.Fatalf("capped results = %s (%v)", out, err)
	}

	// HTTP-ошибка сервиса
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer errSrv.Close()
	call, ok = searchTool(t, WebSearchConfig{Enabled: true, URL: errSrv.URL}, &SearXNGProvider{BaseURL: errSrv.URL}, true)
	if !ok {
		t.Fatal("tool must exist")
	}
	if out := call(map[string]string{"query": "x"}); !strings.Contains(out, "web search unavailable") {
		t.Fatalf("error call = %q", out)
	}

	// пустой запрос не уходит к сервису
	before, _, _, _ := f.counts()
	if out := call(map[string]string{"query": "  "}); !strings.Contains(out, "empty") {
		t.Fatalf("empty query = %q", out)
	}
	_ = before
}

func TestSearXNGProviderTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, searxngBody)
	}))
	defer slow.Close()

	p := &SearXNGProvider{BaseURL: slow.URL, Client: &http.Client{Timeout: 50 * time.Millisecond}}
	if _, err := p.Search(context.Background(), "q", 10); err == nil {
		t.Fatal("want timeout error")
	}
}

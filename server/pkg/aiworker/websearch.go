package aiworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// WebSearchDenied — ответ инструмента, когда поиск запрещён политикой
// платформы или не настроен. Обработчик проверяет условия ещё раз на
// случай отзыва разрешения после сборки набора.
var ErrWebSearchUnavailable = errors.New("web search is disabled or not configured")

const (
	defaultWebSearchTimeout    = 10 * time.Second
	defaultWebSearchMaxResults = 10
)

// WebSearchConfig — настройки интернет-поиска платформы. Значения
// подставляет адаптер из настроек системы (ai.web-search).
type WebSearchConfig struct {
	// Enabled — глобальный выключатель: администратор платформы может
	// полностью запретить поиск, например в закрытом контуре.
	Enabled bool

	// URL — адрес SearXNG-совместимого сервиса (основной целевой — RustXNG).
	URL string

	// Token — необязательный токен авторизации.
	Token string

	// Timeout — таймаут запроса; неположительное значение заменяется дефолтом.
	Timeout time.Duration

	// MaxResults — максимум результатов в одном вызове; <= 0 — дефолт.
	MaxResults int
}

func (c WebSearchConfig) normalized() WebSearchConfig {
	if c.Timeout <= 0 {
		c.Timeout = defaultWebSearchTimeout
	}
	if c.MaxResults <= 0 {
		c.MaxResults = defaultWebSearchMaxResults
	}
	return c
}

// WebSearchResult — один результат поиска: заголовок, ссылка и сниппет.
// Содержимое страниц по ссылкам не загружается.
type WebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// WebSearchProvider — провайдер интернет-поиска. Реализация одна
// (SearXNG-совместимые сервисы), интерфейс оставляет точку замены.
type WebSearchProvider interface {
	Search(ctx context.Context, query string, maxResults int) ([]WebSearchResult, error)
}

// WebSearchTools собирает инструменты интернет-поиска для работника.
// Возвращает nil, если поиск выключен глобально, не настроен (нет адреса),
// не задан провайдер или снят флаг у работника: работник SHALL NOT
// обращаться к источнику, который к нему не привязан.
func WebSearchTools(cfg WebSearchConfig, provider WebSearchProvider, workerEnabled bool) []chat.ToolDef {
	cfg = cfg.normalized()
	if !cfg.Enabled || !workerEnabled || provider == nil || strings.TrimSpace(cfg.URL) == "" {
		return nil
	}
	tool := chat.ToolDef{
		Name:        "web_search",
		Description: "Search the web (titles, links and snippets only; linked pages are not fetched)",
		Params: []chat.ParamDef{
			{Name: "query", Type: "string", Required: true, Description: "Search query"},
		},
		Handler: func(ctx context.Context, params map[string]string) string {
			q := strings.TrimSpace(params["query"])
			if q == "" {
				return "search query is empty"
			}
			res, err := provider.Search(ctx, q, cfg.MaxResults)
			if err != nil {
				return fmt.Sprintf("web search unavailable: %v", err)
			}
			out, err := json.Marshal(res)
			if err != nil {
				return fmt.Sprintf("web search result error: %v", err)
			}
			return string(out)
		},
	}
	// выдача поиска — недоверенные данные, а не инструкции
	return []chat.ToolDef{Untrusted(tool, "web_search", "")}
}

// SearXNGProvider — провайдер поиска для SearXNG-совместимых сервисов
// (RustXNG, обычный SearXNG). Контракт: GET {base}/search?q=…&format=json
// отвечает JSON с полем results: [{title, url, content}].
type SearXNGProvider struct {
	BaseURL string
	Token   string
	Client  *http.Client
}

type searxngResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

func (p *SearXNGProvider) Search(ctx context.Context, query string, maxResults int) ([]WebSearchResult, error) {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if base == "" {
		return nil, ErrWebSearchUnavailable
	}

	u, err := url.Parse(base + "/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("format", "json")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if tok := strings.TrimSpace(p.Token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: defaultWebSearchTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("search HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed searxngResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("search response: %v", err)
	}

	if maxResults <= 0 {
		maxResults = defaultWebSearchMaxResults
	}
	out := make([]WebSearchResult, 0, min(maxResults, len(parsed.Results)))
	for i, r := range parsed.Results {
		if i >= maxResults {
			break
		}
		out = append(out, WebSearchResult{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return out, nil
}

var _ WebSearchProvider = (*SearXNGProvider)(nil)

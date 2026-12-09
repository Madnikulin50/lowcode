// Package llm — транспорт вызова модели для three-agent пайплайна через
// платформенный AI-шлюз (POST /compose/ai/responses), а не напрямую через
// провайдера: модель и её настройки живут в настройках платформы.
package llm

import (
	"log"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Config — подключение к платформе.
type Config struct {
	// BaseURL — origin платформы (как у sdk.Client, например http://server:80);
	// префикс /compose или /api/compose определяется пробой, как в sdk.
	BaseURL string
	Token   string
	// Agent — имя AI-агента платформы (пусто = workflow-llm, без инструментов).
	Agent string
	// Timeout на один вызов модели.
	Timeout time.Duration
}

// Transport — three.Transport через платформенный шлюз.
type Transport struct {
	cfg    Config
	client *http.Client
	base   string
}

// New — конструктор.
func New(cfg Config) *Transport {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Minute
	}
	return &Transport{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
}

// discover — найти рабочий префикс compose API (/, /api).
func (t *Transport) discover(ctx context.Context) (string, error) {
	if t.base != "" {
		return t.base, nil
	}
	raw := strings.TrimRight(strings.TrimSpace(t.cfg.BaseURL), "/")
	raw = strings.TrimSuffix(raw, "/compose")
	raw = strings.TrimSuffix(raw, "/api")
	for _, origin := range []string{raw, raw + "/api"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/compose/namespace/?limit=1", nil)
		if err != nil {
			continue
		}
		if t.cfg.Token != "" {
			req.Header.Set("Authorization", "Bearer "+t.cfg.Token)
		}
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound && !strings.Contains(strings.ToLower(string(body)), "<html") {
			t.base = origin
			return origin, nil
		}
	}
	return "", fmt.Errorf("no Compose API at %s", t.cfg.BaseURL)
}

// Call — один вызов модели; тело запроса и конверт ответа — форма OpenAI
// Responses API (её же ждёт three.RoleExecutor).
func (t *Transport) Call(body pyx.M) (pyx.M, error) {
	return t.call(body, false)
}

func (t *Transport) call(body pyx.M, retried bool, truncRetry ...int) (pyx.M, error) {
	truncAttempts := 0
	if len(truncRetry) > 0 {
		truncAttempts = truncRetry[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), t.cfg.Timeout)
	defer cancel()
	base, err := t.discover(ctx)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":             pyx.GetS(body, "model"),
		"max_output_tokens": pyx.Get(body, "max_output_tokens"),
		"input":             pyx.Get(body, "input"),
		"text":              pyx.Get(body, "text"),
	}
	if t.cfg.Agent != "" {
		payload["agent"] = t.cfg.Agent
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/compose/ai/responses", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if t.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+t.cfg.Token)
	}
	res, err := t.client.Do(req)
	if err != nil {
		// Сеть/таймаут: исход запроса неизвестен — платный вызов мог дойти.
		return nil, fmt.Errorf("openai_response_unknown: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	res.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("openai_response_unknown: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		// Не-JSON тела (dev-страницы, 401 «token is unauthorized» без code) —
		// единственный след причины в полевых условиях: фиксируем статус и head.
		log.Printf("ai gateway non-200: status=%d body=%s", res.StatusCode, truncate(string(data), 300))
		code := "openai_response_unknown"
		message := ""
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &envelope) == nil && envelope.Error.Code != "" {
			// Шлюз ответил определённо: вызов не состоялся.
			code = envelope.Error.Code
			message = envelope.Error.Message
		}
		if res.StatusCode >= 500 && code == "openai_response_unknown" {
			return nil, fmt.Errorf("openai_response_unknown: gateway %d", res.StatusCode)
		}
		// Сообщение шлюза («model not found», OOM, …) — в лог: голый код
		// ai_call_failed не даёт понять причину без ручной диагностики.
		if message != "" {
			log.Printf("ai gateway error: %s: %s", code, truncate(message, 300))
		}
		// Быстрый 5xx = генерация не началась (модель грузится, runner
		// занят): одна внутренняя повторная попытка дешевле цикла задания.
		if res.StatusCode >= 500 && !retried {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Second):
			}
			return t.call(body, true)
		}
		return nil, &contracts.RuleBlock{Code: code}
	}
	var envelope pyx.M
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&envelope); err != nil {
		return nil, fmt.Errorf("openai_response_unknown: invalid envelope: %w", err)
	}
	envelope = normalizeNumbers(envelope).(pyx.M)
	// Fail-fast против молчаливого усечения промпта: если модель получила
	// заметно меньше токенов, чем весит запрос, дальнейшая валидация ответа
	// бессмысленна — она будет про контекст, которого модель не видела.
	// Порог 8 байт/токен — с запасом от реальных 4–6 для нашего JSON.
	// Усечение на локальной ollama — ДИНАМИЧЕСКОЕ: когда рядом резидентна
	// чужая модель, ollama режет окно ниже номинального и для ПРОВЕРЕННО
	// влезающего промпта возвращает маленький input_tokens. Это временно —
	// два повтора с паузой дешевле, чем остановка всего задания.
	if usage, ok := envelope["usage"].(pyx.M); ok {
		if inputTokens := pyx.Num(pyx.Get(usage, "input_tokens")); inputTokens > 0 {
			if int64(len(raw)) > inputTokens*8 {
				// До 5 повторов с паузой 45с: динамическое урезание окна
				// (чужая резидентная модель) живёт, пока идет чужая сессия;
				// её keep-alive истекает за ~5–8 мин — прогон дожидается
				// тихого окна вместо остановки задания.
				if truncAttempts < 5 {
					log.Printf("prompt truncated (input=%d raw=%d) — retry %d/5 in 45s", inputTokens, len(raw), truncAttempts+1)
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(45 * time.Second):
					}
					return t.call(body, retried, truncAttempts+1)
				}
				return nil, &contracts.RuleBlock{Code: "prompt_truncated"}
			}
		}
	}
	return envelope, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// normalizeNumbers — json.Number → int64/float64 (pyx-ожидания исполнителя).
func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case pyx.M:
		for k, x := range t {
			t[k] = normalizeNumbers(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = normalizeNumbers(x)
		}
		return t
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
		f, _ := t.Float64()
		return f
	default:
		return v
	}
}

// Status — загруженные в Ollama модели (через шлюз): чужие модели означают
// конкуренцию за CPU/RAM — причина затяжных вызовов, видимая в UI.
func (t *Transport) Status(ctx context.Context) ([]string, error) {
	base, err := t.discover(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/compose/ai/status", nil)
	if err != nil {
		return nil, err
	}
	if t.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+t.cfg.Token)
	}
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

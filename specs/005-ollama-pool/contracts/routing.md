# Contracts: Внутренний контракт маршрутизации (`pkg/chat` ↔ `pkg/llmpool`)

**Фича**: `specs/005-ollama-pool` | **Дата**: 2026-12-15

## 1. Границы пакетов

- `server/pkg/llmpool` — независимый пакет: типы снапшота, выбор сервера,
  live-метрики, health-check, OpenAI-совместимый HTTP/SSE-клиент. Не импортирует
  `system/*`, `compose/*`, `store/*`.
- `server/system/service/llm_pool.go` — владеет персистентностью, RBAC,
  шифрованием секретов и сидированием; публикует снапшот в `llmpool.Default`.
- `server/pkg/chat` — вызывает `llmpool.Default` при каждом LLM-вызове.

## 2. Запрос маршрута

```go
type RouteRequest struct {
    Model       string // уже разрешённое через ResolveModel имя модели (без ролей)
    Structured  bool   // нужен grammar / json_schema (format != nil)
    NeedsTools  bool   // планируется native tool calling
    NeedsVision bool   // в сообщениях есть изображения
    PromptBytes int    // суммарный размер текста промпта (для MaxPromptBytes)
    MaxTokens   int    // ожидаемый потолок вывода (учитывается в проверке окна)
}

type Candidate struct {
    ServerID     uint64
    ServerHandle string
    Backend      string // "ollama" | "openai"
    BaseURL      string
    Secret       string // расшифрованный токен (только в памяти)
    ModelName    string // фактическое имя модели на этом сервере
    NumCtx       int    // эффективное окно (сервер → env)
    Priority     int
    InFlight     int
}

type Lease struct {
    Candidate Candidate
    Attempt   int  // 1 — первичный выбор, >1 — повтор
    Fallback  bool // true, если ModelName != RouteRequest.Model
    // Release вызывается ровно один раз по завершении попытки (идемпотентен).
    // err == nil → успех; иначе обновляет счётчики ошибок и cooldown.
    Release func(err error)
}
```

## 3. Методы пула

- `llmpool.Default.Acquire(ctx context.Context, req RouteRequest, exclude map[uint64]bool) (*Lease, error)`
  - `exclude` — ID серверов, уже давших транзиентный сбой в рамках этого вызова.
  - Если кандидатов нет: возвращает типизированную ошибку:
    - `ErrNoHealthyServer` → HTTP 503 `llm_pool_exhausted` («нет доступных LLM-серверов»);
    - `ErrModelNotInPool` → HTTP 503 `model_unavailable` (модель и её fallback отсутствуют на всех серверах);
    - `ErrCapabilityMismatch` → HTTP 400/503 `model_capability_mismatch` (модель есть, но не поддерживает `structured`/`tools` или промпт больше окна).
- `llmpool.Default.ApplySnapshot(snap *Snapshot)` — атомарная замена реестра;
  вызывается `system/service` после каждой мутации и после health-цикла.
- `llmpool.Default.ReportFailure(serverID uint64, err error)` — помечает сбой
  вызова (cooldown / consecutiveFails).
- `llmpool.Default.Status() PoolStatus` — срез для REST `/llm/status` и
  `/compose/ai/status`.

## 4. Цикл выполнения попытки в `chat.Client`

```text
attempts = 0
exclude = {}
loop:
    lease, err = pool.Acquire(ctx, routeReq, exclude)
    if err != nil: return err
    attempts++
    backend = cachedBackend(lease.Candidate) // ключ: serverID + URL + secretHash + model
    resp, err = backend.Generate(ctx, msgs, opts) // или backend.Stream(...)
    if err == nil:
        lease.Release(nil)
        return resp
    lease.Release(err)
    if ctx.Err() != nil: return ctx.Err()
    if isPromptContextExceeded(err):
        if largerWindowCandidateExists(): exclude[lease.ServerID] = true; continue
        return ErrPromptContextExceeded(err)
    if !isTransient(err) || attempts >= maxAttempts (default 3):
        return err
    exclude[lease.ServerID] = true
    goto loop
```

### Правила для `Stream`

- `lease` удерживается до закрытия `StreamReader` (`sr.Close()`) либо до `io.EOF`.
- Если ошибка произошла **до выдачи первого чанка** потребителю — выполняется
  тот же цикл повтора (`exclude[serverID] = true`).
- Если потребитель уже получил ≥1 чанк — повтор запрещён; ошибка возвращается
  как есть, `lease.Release(err)` вызывается при закрытии стрима.

## 5. Обратная совместимость публичных функций `pkg/chat`

| Функция | Новое поведение |
|---|---|
| `NewClient`, `NewClientNoThink`, `NewClientStructured` | Возвращают пуловый `*Client`; выбор сервера откладывается до первого вызова |
| `NewClientStructuredForPrompt` | Передаёт `PromptBytes` в `RouteRequest`; лимит `OLLAMA_LARGE_PROMPT_BYTES` применяется как `MaxPromptBytes` сервера `default`, если он не задан явно |
| `Client.Model()` | Возвращает запрошенную модель (`wantModel`), чтобы кэш `aiagent.clientForRun` работал без изменений |
| `Client.BaseURL()` (если используется) | Возвращает URL последнего выбранного сервера или `""` до первого вызова |
| `DiscoverModels()` / `AvailableModels()` | Объединение chat-моделей по всем `healthy`/`unknown` включённым серверам пула; при пустом пуле — прежний прямой запрос к `EffectiveOllamaURL()` |
| `ModelChoices()` | Роли + объединённый каталог пула (с учётом `ai.catalog`) |
| `ModelSupportsTools(name)` | `true`, если хотя бы один доступный сервер с моделью `name` сообщает capability `tools` |
| `IsModelLoaded(name)` / `WarmUp(name)` / `EnsureWarm(ctx, name)` | Проверяют/прогревают модель на всех здоровых серверах, где она установлена (ошибка прогрева одного сервера логируется и не валит весь вызов, если модель прогрета хотя бы на одном) |

## 6. Совместимость AI Responses-шлюза (`compose/rest/ai_responses.go`)

- Формат запроса/ответа `/compose/ai/responses` не меняется.
- Код `prompt_context_exceeded` (HTTP 400) сохраняется.
- При исчерпании пула возвращается HTTP 503 с кодом `ai_pool_exhausted` или
  `model_unavailable` (вместо таймаута).
- В ответ добавляется необязательное поле `llm_server` (handle сервера, без URL
  и секретов) для диагностики; ПТО-воркер его игнорирует.

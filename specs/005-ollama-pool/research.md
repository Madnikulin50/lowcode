# Research: Пул Ollama-серверов с балансировкой и управлением

**Дата**: 2026-12-15 | **Фича**: `specs/005-ollama-pool`

Все технические неопределённости сняты при чтении кодовой базы (`server/pkg/chat`,
`server/pkg/aiagent`, `server/compose/rest/ai_responses.go`,
`server/compose/service/service.go`, `server/system/{types,service,rest}`,
`client3/web/admin/src/views/System/AI`). Открытых `NEEDS CLARIFICATION` не
осталось.

## 1. Точка внедрения маршрутизации

- **Decision**: Единая точка маршрутизации — `server/pkg/chat` (`Client`).
  `Client` становится пуловым прокси: хранит параметры генерации
  (`wantModel`, `thinking`, `format`, `numPredict`, `repeatPenalty`), а на
  каждый `Generate` / `Stream` / `Ask` / `AskWithMessages` /
  `AskStreamWithMessages` запрашивает у `llmpool` слот сервера и вызывает
  конкретный бэкенд-клиент. Публичные конструкторы `NewClient`,
  `NewClientNoThink`, `NewClientStructured`, `NewClientStructuredForPrompt`
  и методы сохраняют сигнатуры.
- **Rationale**: Все потребители платформы уже идут через `pkg/chat`:
  - compose chat (`compose/service/chat.go:775`, `compose/mcp/bridge.go:106`);
  - workflow-шаги `aiAsk`/`aiExtract`/`aiClassify` и rule chain `ai`/`ai.operation`
    → `aiagent.Agent.clientForRun` (`pkg/aiagent/agent.go:184`) → `chat.NewClientNoThink`;
  - AI Responses-шлюз ПТО (`compose/rest/ai_responses.go:214`) →
    `chat.NewClientStructuredForPrompt`;
  - выбор модели в редакторах → `chat.ModelChoices()` / `AvailableModels()`.
- **Alternatives considered**:
  - *Отдельный HTTP-прокси-сервис перед Ollama*: добавляет сетевой хоп и ещё
    один компонент для деплоя; не видит контекст возможностей модели и
    per-call настройки (`thinking`, `format`, `NumCtx`).
  - *Правка каждого потребителя по отдельности*: нарушает SC-004 и плодит
    расхождения в retry-логике.

## 2. Почему текущего механизма `OLLAMA_URL_2`/`_3` недостаточно

- **Decision**: Заменить статичный env-список (`pickOllamaBackend` в
  `client.go:306`) на динамический реестр в БД; env-переменные остаются только
  источником первичного сидирования.
- **Rationale**: Сейчас балансировка:
  - ограничена максимум 3 серверами и захардкожена в цикле `for _, idx := range []string{"2", "3"}`;
  - не знает, какие модели реально установлены на сервере (`OLLAMA_MODEL_2`
    подменяет имя вслепую — если модели там нет, вызов падает);
  - выбирает бэкенд один раз при создании `Client`, а `aiagent` кэширует
    клиент (`a.client`) — при смерти сервера агент продолжает ходить на мёртвый
    URL;
  - не умеет повторять вызов на другом сервере, не умеет fallback на другую
    модель, не умеет health-check и наблюдаемость;
  - `NewClientStructuredForPrompt` жёстко привязывает большие промпты к
    `EffectiveOllamaURL()`, минуя балансировку.
- **Alternatives considered**: Оставить env как основной источник (вариант B
  из спеки) — отклонён пользователем в пользу БД + UI (FR-014).

## 3. Устранение циклического импорта между `pkg/chat` и `system/service`

- **Decision**: Новый пакет `server/pkg/llmpool` не зависит от `system/service`
  и `store`. Он хранит в памяти неизменяемый снапшот реестра (`atomic.Pointer[Snapshot]`)
  и предоставляет `SetSnapshotProvider` / `ApplySnapshot` + `Default` пул.
  `system/service` при старте и после каждой мутации реестра публикует снапшот
  в `llmpool.Default`, а `pkg/chat` вызывает `llmpool.Default.Acquire(ctx, req)`.
- **Rationale**: `system/service/service.go` уже импортирует `pkg/chat`
  (`wireChatAIConfig`), а `pkg/chat` не может импортировать `system/service`.
  Снапшот в памяти даёт выбор сервера за микросекунды без запросов к БД на
  каждый LLM-вызов.
- **Alternatives considered**: Чтение реестра из БД на каждый вызов — лишняя
  нагрузка на горячем пути; перенос всего `pkg/chat` внутрь `system` —
  масштабный и рискованный рефакторинг.

## 4. Алгоритм балансировки и учёт приоритетов

- **Decision**: Двухступенчатый выбор среди здоровых, включённых серверов,
  имеющих подходящую модель и возможности:
  1. Отбраковка: сервер `enabled`, не `unhealthy` (статус `unknown` до первой
     проверки допускается), `in_flight < max_in_flight` (если `max_in_flight > 0`),
     модель `enabled`, возможности соответствуют запросу (`structured`,
     `tools`, `vision`), размер промпта `<= server.max_prompt_bytes` (если
     `max_prompt_bytes > 0`).
  2. Сортировка: сначала минимальный `in_flight`; при равенстве — минимальный
     `priority` (число; по умолчанию 100, меньше = важнее); при равенстве —
     round-robin (атомарный счётчик, как в текущем `pickOllamaBackend`).
  - Для строгого сценария «основной + резерв» администратор задаёт основному
    серверу `max_in_flight` (например, 2 на GPU) и более высокий `priority`
    (меньшее число): пока основной не переполнен, весь трафик идёт на него;
    при переполнении излишек уходит на резервный.
- **Rationale**: Ровно сохраняет поведение `TestPickOllamaBackendLeastInFlight`
  (равная нагрузка распределяется по кругу — SC-002; простаивающий сервер
  предпочитается занятому), добавляет приоритет и жёсткий потолок слотов.
  Не требует сложных весовых формул, поведение объяснимо администратору.
- **Alternatives considered**:
  - *Строгий порядок по `priority` при любом `in_flight`*: при двух серверах с
    разным приоритетом второй простаивал бы вечно (кроме сбоя первого), а при
    параллельных вызовах первый перегружался бы.
  - *Взвешенный least-loaded (`in_flight / weight`)*: неочевидная динамика при
    смене весов, сложнее тестировать и объяснять.

## 5. Повторы при сбоях и mid-stream failover

- **Decision**: Классификация ошибок вызова на три класса:
  1. **Транзиентные / инфраструктурные** (dial error, connection refused/reset,
     EOF до первого токена, HTTP 502/503/504, 429 rate limit, 404 «model not
     found» на конкретном сервере): сервер помечается подозрительным
     (временный cooldown `LLM_POOL_COOLDOWN`, default 30s, либо `unhealthy`
     после N подряд), слот освобождается, вызов повторяется на следующем
     подходящем сервере той же модели, затем — по fallback-цепочке моделей.
     Общий бюджет повторов на вызов: до 3 попыток (`LLM_POOL_MAX_ATTEMPTS`),
     в пределах дедлайна `ctx`.
  2. **Переполнение контекста** (`prompt is longer than the context length`,
     `exceed_context_size_error`): повтор на сервер с той же ёмкостью окна
     бессмыслен; пробуем сервер с большим `context_window` (если есть), иначе
     возвращаем `ErrPromptContextExceeded` — шлюз `/ai/responses` по-прежнему
     отдаёт `400 prompt_context_exceeded`.
  3. **Ошибки запроса / отмена клиентом** (4xx кроме 429, `context.Canceled`):
     без повтора.
  - Для `Stream`: повтор допускается **только если ни один чанк ещё не был
    выдан потребителю**. После первого чанка обрыв стрима возвращается
    вызывающему как ошибка (чтобы не склеивать два разных ответа модели).
- **Rationale**: Сохраняет инвариант `writeAIStructuredError` для ПТО и не
  дублирует частично сгенерированный текст в SSE-чате.
- **Alternatives considered**: Повтор внутри `RunStructured`/`aiagent` —
  не покрывает compose chat и заставляет каждый уровень знать о серверах.

## 6. Поддержка OpenAI-совместимых бэкендов без новых зависимостей

- **Decision**: В `pkg/llmpool` реализуется компактный клиент
  `openaiClient` под тот же внутренний интерфейс бэкенда (`Generate`, `Stream`)
  поверх `net/http`:
  - endpoint: `POST {baseURL}/v1/chat/completions` (если `baseURL` уже
    заканчивается на `/v1`, суффикс не дублируется);
  - авторизация: `Authorization: Bearer <decrypted secret>`;
  - тело: `model`, `messages`, `stream`, `tools` (при наличии),
    `response_format: {"type":"json_schema","json_schema":{...}}` (когда
    задан `format` и модель заявлена как `structured`), `stream_options:
    {"include_usage":true}`, `max_tokens` (из `numPredict`);
  - стрим: построчный разбор `data: {...}` SSE → `schema.Message` (content,
    reasoning_content, tool_calls, finish_reason, usage);
  - discovery: `GET {baseURL}/v1/models`.
- **Rationale**: В `server/vendor/github.com/cloudwego/eino-ext/components/model`
  есть только `ollama`; `openai`-пакета нет. Конституция запрещает тянуть новые
  зависимости без необходимости; 200–300 строк стандартного HTTP/SSE кода
  закрывают vLLM, LM Studio, llama.cpp и Ollama `/v1` без риска конфликтов
  версий в vendor.
- **Alternatives considered**: `eino-ext/components/model/openai` + `openai-go`
  — отклонено из-за раздувания vendor; поддержка только Ollama — отклонена
  пользователем (FR-016).

## 7. Хранение секретов доступа к серверам

- **Decision**: В `pkg/secrets` добавляются `EncryptLLMServer(id, plain)` /
  `DecryptLLMServer(id, ct)` с AAD `corteza:llm-server:<id>`. В БД поле
  `system_llm_servers.secret` имеет `json:"-"`; сервисный слой возвращает
  `secrets.Mask` при чтении, при обновлении маска или пустая строка оставляет
  старый шифротекст (keep-old), явный `clearSecret: true` очищает. Расшифровка
  происходит только в момент публикации снапшота в память `llmpool`.
- **Rationale**: Тот же проверенный паттерн, что и у vault (`VaultAAD`), без
  fallback в plaintext (конституция IV).
- **Alternatives considered**: Ссылка на vault-item — добавляет лишнюю связность
  для простого bearer-токена; plaintext в БД — запрещено конституцией.

## 8. Сидирование из env и совместимость

- **Decision**: При старте (`system/service.wireChatAIConfig` / `Activate`),
  если `system_llm_servers` пуста:
  1. Создаётся сервер `default` с URL `chat.EffectiveOllamaURL()` (учитывает
     `ai.ollama-url` → `OLLAMA_URL` → `OLLAMA_HOST` → `127.0.0.1:11434`),
     `max_prompt_bytes = OLLAMA_LARGE_PROMPT_BYTES` (default 100 КБ; 0 —
     без лимита).
  2. Если заданы `OLLAMA_URL_2` / `OLLAMA_URL_3`, создаются серверы с их
     `max_prompt_bytes` и начальным алиасом модели `OLLAMA_MODEL_2` / `_3`
     (как необязательный pinned tag для discovery).
  3. Выполняется первичный discovery моделей.
  Если таблица не пуста — env-переменные не переопределяют пул.
  `chat.EffectiveOllamaURL()` сохраняется для RAG-embedder
  (`compose/service/service.go:257`) и обратной совместимости; в UI настроек
  `ai.ollama-url` помечается как «используется только при пустом пуле».
- **Rationale**: FR-011 и User Story 5: существующие установки (включая test13
  с GPU `.78` и CPU-нодами) продолжают работать после обновления без ручных
  действий, а затем администратор управляет ими через UI.
- **Alternatives considered**: Перенос RAG-embedder на пул в этой же фиче —
  расширяет scope на embedding-маршрутизацию (оставлено как follow-up).

## 9. Глобальный семафор `/compose/ai/responses` и конкурентность

- **Decision**: Глобальный `aiResponsesSem` сохраняется как защита процесса,
  но ограничение параллелизма переносится на серверы (`max_in_flight`).
  Если `AI_RESPONSES_CONCURRENCY` не задан явно и пул содержит хотя бы один
  сервер с `max_in_flight > 0`, ёмкость семафора = сумма `max_in_flight`
  (минимум 2). В `GET /compose/ai/status` добавляется секция `pool`
  (серверы, `inFlight`, `maxInFlight`, `models`, счётчики ошибок).
- **Rationale**: Сейчас дефолт `AI_RESPONSES_CONCURRENCY=2` намеренно душил
  CPU-Ollama; с пулом из GPU + CPU двух серверов глобальный лимит 2 не даст
  использовать GPU на полную. Серверный лимит точнее отражает ёмкость каждой
  ноды (AGENTS.md: GPU `.78` — concurrency 1..2, CPU — 1).

## 10. Health-check и обнаружение возможностей моделей

- **Decision**: Фоновый цикл `llmpool.HealthMonitor` (интервал
  `LLM_POOL_HEALTH_INTERVAL`, default 30s; таймаут 5s):
  - **Ollama**: `GET /api/tags` (список моделей) + `GET /api/ps` (загруженные
    в память модели и их размер). Для новых или ещё не проинспектированных
    моделей лениво вызывается `POST /api/show`: `capabilities` (`tools`,
    `vision`, `thinking`, `completion`) и `model_info` (ключ
    `*.context_length` → `context_window`). `supports_structured` для Ollama =
    true по умолчанию (grammar через `format` поддерживается всеми моделями).
  - **OpenAI**: `GET /v1/models`; возможности (`structured`, `tools`,
    `context_window`) задаются администратором вручную (по умолчанию
    `structured=false`, `tools=true`, `context_window=0` = неизвестно).
  - Ручные правки `context_window`, `capabilities`, `fallback_model`,
    `enabled` в `system_llm_models` не затираются повторным discovery.
- **Rationale**: Автоматизирует рутину для Ollama, не выдумывает метаданные
  для OpenAI-совместимых endpoint'ов (которые их не отдают).
- **Alternatives considered**: Выполнять тестовую генерацию при каждом
  health-check — сжигает GPU/VRAM и мешает рабочим запросам; только `/api/ps`
  — не показывает установленные, но не загруженные модели.

## 11. REST, RBAC и UI

- **Decision**:
  - Hand-written REST `/system/llm/...` в `server/system/rest/llm_pool.go` по
    образцу `vault.go` (legacy codegen для REST не запускается — конституция III).
  - RBAC-операции на `corteza::system:llm-server`: `read`, `create`, `update`,
    `delete`, `test`; на `corteza::system:llm-model`: `read`, `update`.
    Права проверяются на сервисном слое (как в vault), а не только в UI.
  - Запись действий `system:llm-server.create|update|delete|test` и
    `system:llm-model.update` в actionlog.
  - UI: компонент `CLlmPoolEditor.vue` на странице Admin → System → AI
    (`views/System/AI/Index.vue`), рядом с существующими `CAIModelsEditor`,
    `CAIToolkitsEditor`, `CAIAgentsEditor`. Клиент — hand-written методы в
    `client3/lib/js/src/api-clients/system.ts`.
- **Rationale**: Единое место администрирования ИИ уже существует; раздел
  встраивается туда без новых пунктов меню и маршрутов верхнего уровня.

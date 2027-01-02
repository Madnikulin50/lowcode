# Chat & MCP conventions

## Tech stack
- **Ollama** runs on `http://localhost:11434`
- **Default model**: `deepseek-v2` (set in `server/compose/service/chat.go`)
- **Model override**: wrap `<model>modelname</model>` in prompt
- **LLM client**: `github.com/cloudwego/eino-ext/components/model/ollama` in `server/pkg/chat/client.go`

## LLM server pool (пул Ollama / OpenAI-совместимых серверов, specs/005-ollama-pool)

Платформа поддерживает реестр множества LLM-серверов с балансировкой, health-check, возможностями моделей и fallback-цепочками:

- **Хранение**: таблицы `system_llm_servers` и `system_llm_models` (типы `system/types/llm_pool.go` — `LlmServer`, `LlmModel`; codegen def `llm-server`/`llm-model` в `server/codegen/def/system.go`; ручные Store-адаптеры `store/adapters/rdbms/system_llm_{servers,models}.go`, регистрация в `rdbms.gen.go`). Внешний ключ моделей в БД — `rel_server`.
- **Ядро маршрутизации** (`server/pkg/llmpool`, не импортирует `system/*` и `store/*` — иначе цикл с `pkg/chat`): неизменяемый `Snapshot` в `atomic.Pointer`, live-счётчики `inFlight`/`totalCalls`/`totalErrors`/cooldown в памяти (сбрасываются при рестарте), кольцевой буфер последних 200 `RouteEvent`. Выбор сервера: фильтр по `Enabled`/health/`MaxInFlight`/`MaxPromptBytes`/capabilities/окну → `inFlight` ↑ → `Priority` ↑ (меньше = выше) → round-robin. Инкремент `p.rr` выполняется только в `Acquire`, а read-only `CheckRoute` (вызывается в `pooledStream` перед созданием `Pipe`) курсор не двигает — иначе пара CheckRoute+Acquire всегда давала чётный сдвиг и round-robin залипал на одном сервере (поймано на test13). Fallback-цепочка `LlmModel.FallbackModel` — до 4 звеньев с защитой от циклов.
- **`chat.Client` как прокси** (`pkg/chat/client.go` + `pool_client.go`): если в `llmpool.Default` есть включённые серверы, `NewClient*` возвращают пуловый клиент; выбор сервера происходит **на каждый вызов** (`AcquireWait` → кэшированный бэкенд → `Release`), поэтому кэш `aiagent.clientForRun` не привязывает агента к мёртвому серверу. **`AcquireWait`** ждёт свободного слота (при `MaxInFlight`, cooldown или временном `unhealthy`) с backoff 250 мс и broadcast-уведомлением `notifyCh` при `Release`/`SetHealth`/`ApplySnapshot`, ограничено `ctx` и `LLM_POOL_ACQUIRE_TIMEOUT` (default 10m); постоянные ошибки (`ErrModelNotInPool`, `CapabilityError`) возвращает сразу. При занятых слотах `Acquire` возвращает `ErrPoolBusy` (маппится в `ai_pool_exhausted` только после исчерпания ожидания). В `pooledStream` до старта горутины вызывается `CheckCapabilities` (игнорирует занятость/health и проверяет только модель/возможности/окно), а не `CheckRoute`. **Cooldown** (`LLM_POOL_COOLDOWN`, default 30s) ставится в `finishAttempt` только на транзиентные сбои (`ErrKindTransient`), а не на `context.Canceled` или `prompt_context_exceeded`. Повторы (до `LLM_POOL_MAX_ATTEMPTS`, default 3) — только на транзиентные сбои (connection reset, 429, 5xx, 404 model not found) и **только до первого чанка стрима**. `NewClientStructuredForPrompt` передаёт размер промпта в селектор вместо жёсткой привязки к `EffectiveOllamaURL()`. Если пул пуст (unit-тесты/утилиты без БД) — прежний путь через `pickOllamaBackend` и `OLLAMA_URL_2`/`_3`.
- **Транспорт Ollama**: `normalizeOllamaErrorTransport` в `pool_client.go` заменяет не-JSON тела ошибок (4xx/5xx от nginx/Ollama) на `{"error":"HTTP <code>: ..."}` — иначе `eino-contrib/ollama` возвращает `unmarshal: invalid character` и теряет HTTP-статус. **Ручной патч vendor**: в `server/vendor/github.com/eino-contrib/ollama/api/client.go` (метод `stream`) последний `return nil` заменён на `return scanner.Err()` — без этого при mid-stream обрыве TCP (`unexpected EOF`) клиент молча возвращал `nil`, и обрезанный ответ выглядел как штатно завершённый (проверять после `go mod vendor`!). Шлюз `compose/rest/ai_responses.go` (`runAISchemaCall`) дополнительно повторяет транзиентные обрывы стрима с нуля на другой ноде пула (только для однотонных schema-вызовов без инструментов; до `AI_RESPONSES_RETRIES`, default 2, с backoff 1с/2с; буфер `sb` создаётся заново на каждую попытку — частичный текст не склеивается). Семафор конкурентности — динамический `aiLimiter` (`ai_concurrency.go`), ёмкость пересчитывается при каждом захвате: явный env `AI_RESPONSES_CONCURRENCY` либо сумма `MaxInFlight` включённых серверов пула (для безлимитных по 2, минимум 2).
- **OpenAI-совместимые бэкенды** (`pkg/llmpool/openai_client.go`): внутренний клиент `/v1/chat/completions` (JSON + SSE, `tools`, `response_format.json_schema`, `stream_options.include_usage`) без новых внешних зависимостей; частичные `tool_calls` собираются и отдаются одним чанком в конце стрима. Discovery — `GET /v1/models` (возможности `structured`/`contextWindow` задаются вручную, `ManualCaps=true` защищает от затирания discovery).
- **Health-check** (`pkg/llmpool/health.go`): фоновый цикл (`LLM_POOL_HEALTH_INTERVAL`, default 30s; таймаут 5s), cooldown после сбоя вызова — `LLM_POOL_COOLDOWN` (default 30s). Для Ollama — `/api/tags` + ленивый `/api/show` (capabilities, `*.context_length`). Если `/api/tags` висит/падает, но лёгкий `/api/ps` отвечает (свежий таймаут 3s через `context.WithoutCancel`), сервер остаётся `healthy` и работает по ранее сохранённому списку моделей (`probed == nil` не затирает каталог в БД; поймано на Ollama 0.40.22 на `.78`, где `/api/tags` дедлочился при живом `/api/chat`). Ручное добавление модели: `POST /system/llm/servers/{id}/models` (`{name}`, RBAC `llm-server.update`, `Discovered=false`, `ManualCaps=true`) + кнопка `+` в UI. Перевод в `unhealthy` — только после `LLM_POOL_HEALTH_FAIL_THRESHOLD` (default 2) подряд неудачных проб И при `inFlight == 0` (нагруженная нода с активными генерациями не выбрасывается из пула одним таймаутом пробы).
- **Секреты**: Bearer-токены серверов — только через `pkg/secrets` (`EncryptLlmServer`/`DecryptLlmServer`, AAD `corteza:llm-server:<id>`), наружу только `secrets.Mask`, keep-old при маске/пустой строке, `clearSecret=true` очищает.
- **Сидирование из env**: при старте (`system/service.Initialize`), если таблица серверов пуста (включая soft-deleted), создаются `default` (`chat.EffectiveOllamaURL()`, `MaxPromptBytes` из `OLLAMA_LARGE_PROMPT_BYTES`, default 100 КБ) и `env-secondary-2`/`_3` (`OLLAMA_URL_2`/`_3` + `OLLAMA_MODEL_2`/`_3`). Непустой реестр env не переопределяет. `chat.EffectiveOllamaURL()` по-прежнему используется RAG-embedder'ом (`compose/service/service.go`).
- **RBAC** (конституция VII): коллекционные операции висят на `corteza::system` (`llm-servers.search`, `llm-server.create`, `llm-server.test`, `llm-models.search` — НЕ на узле `llm-server` без `/*`, т.к. `isLeaf` в `ruleIndex` обрывает спуск к `/*`-потомкам!); элементные — на `corteza::system:llm-server` (`read`, `update`, `delete`, `test`) и `corteza::system:llm-model` (`read`, `update`). Для `GET /llm/models` также достаточно `corteza::automation:workflow` `create`.
- **REST**: hand-written `server/system/rest/llm_pool.go` → `/system/llm/servers[...]`, `/system/llm/models[...]`, `/system/llm/status`; ошибки — через `api.Send` (HTTP 200 + `{"error": ...}`). В `POST /compose/ai/responses` добавлено поле `llm_server`, ошибки маппятся в `ai_pool_exhausted`/`model_unavailable` (503), `model_capability_mismatch`/`prompt_context_exceeded` (400); семафор `AI_RESPONSES_CONCURRENCY` без явного env масштабируется под сумму `MaxInFlight` здоровых серверов.
- **Клиент и UI**: hand-written методы `llmPool*` в `client3/lib/js/src/api-clients/system.ts`; компонент `client3/web/admin/src/components/Settings/System/CLlmPoolEditor.vue` на странице Admin → System → AI (автообновление статуса каждые 5 с, модалки сервера и модели на Bootstrap 5 `Modal`); i18n `pool.*` в `locale/{ru,en}/corteza-webapp-admin/system.ai.yaml` (+ синхронная копия в `server/pkg/locale/src/`). NB: ключи `pool.*` и остальные ключи `system.ai.yaml` должны лежать на верхнем уровне namespace (`pool.title`, а не `editor.pool.title`), т.к. `useI18n().t('pool.title')` не применяет `i18nOptions.keyPrefix`; языки в локали на стенде ограничиваются `LOCALE_LANGUAGES` (на test13 поставлено `ru,en`, иначе `en` отдаётся как `null`). Исправлены два предсуществующих бага, ломавших запуск админки: в `admin/src/components/faIcons.js` были неимпортированные `faRadar` (Pro-иконка, заменена на `faCircleRadiation` + алиас `radar`), `faVial`, `faWarehouse`, `faFileContract` (`ReferenceError` при старте); в `admin/vite.config.js` `base: './'` давал `./webapp-assets` при серверном `<base href="/admin/">` → JS уходил в `/admin/webapp-assets/*` (SPA fallback с `text/html`), заменено на `base: '/'` (сервер раздаёт общие ассеты из `/webapp-assets/`, а `index.html` кэшируется в `serve.go` при старте — после замены нужен перезапуск сервера).

## Chat tools (`server/compose/service/`)

### Static tools (`chat_tools.go` — `AllChatToolDefs()`)
18 tools: read/list/search/create/update/delete for modules, pages, charts.
Parameters are flat strings. Return JSON or user‑friendly text.
List functions return entity set; on empty set return `"No X found"` text.

### Dynamic per‑module tools (`chat.go` — `getTools()`)
Generated at runtime by querying `DefaultModule.Find`:
- `show_module_{handle}`, `module_search_{handle}`
- `module_{handle}_records`, `module_{handle}_create_record`, `module_{handle}_update_record`, `module_{handle}_delete_record`, `module_{handle}_duplicate_record`

`module_create_record` with empty `values` prints available fields.

`module_{handle}_duplicate_record` (specs/001-duplicate-record) копирует запись через `record.Duplicate` (`compose/service/record_duplicate.go`): значения полей переносятся (unique → суффикс « (копия)» с retry по `duplicateValue`/`store.ErrNotUnique`; Secret — в памяти, в ответе маска через `MaskRecordSecrets`; File — второй фазой новыми вложениями + Update), системные атрибуты проставляет штатный `Create` (RBAC, ревизии, bumpRecordCache). ReadOnly-модули отклоняются.

### Confirmation
Подтверждение управляется флагом `Mutating` в `chat.ToolDef` (`aiagent.NeedsConfirmFromToolDefs`), а не префиксом имени.
Flow: LLM suggests action → stream asks for "да" → re‑entry with tool call.
Явный флаг стоит у всех мутирующих инструментов — включая неочевидные: `send_mail` (тулкит `compose.mail`, отправка письма — внешний побочный эффект без префикса `create_`/`delete_`), а в `automation`-тулките — `create_workflow`, `create_ai_workflow`, `create_workflow_from_template` (подтверждение по флагу, а не по префиксу имени).

## MCP handlers (`server/compose/mcp/handlers/`)

### Static tools (`modules.go`, `pages.go`, `charts.go`)
Same 18 CRUD tools as chat, with `namespaceID` as explicit param.

### Dynamic per‑module tools (`records.go` — `initModuleRecords()`)
Generated at startup, mirrors chat dynamic tools:
- `module_{handle}_records`, `module_{handle}_search`, `module_{handle}_create_record`, `module_{handle}_update_record`, `module_{handle}_delete_record`, `module_{handle}_duplicate_record`

MCP duplicate возвращает `{record, warnings}` с маской Secret (`makeDuplicateRecordResult`).

### Transport
- STDIO: optional (`MCP_STDIO=true`)
- SSE: optional (`MCP_SSE_ADDR=:9090`)
- See `server/compose/mcp/index.go`

### Shared helpers (`ctrl.go`)
- `withAuth(ctx)` — injects auth identity
- `getString/parseUint64/argsMap` — extract typed args from `CallToolRequest`
- `jsonResult(textResult/errorResult)` — wrap response

## Adding a new entity
1. Create `chat_{entity}.go` handlers in `service/` with `chat{Action}{Entity}` funcs
2. Add tool defs in `service/chat_tools.go` → `AllChatToolDefs()` includes them
3. Create `handlers/{entity}.go` in `mcp/handlers/` with `init{Entity}()` + handler funcs
4. Add `init{Entity}(ctx, s)` call in `handlers/index.go`

## Spec-driven development (spec-kit)

Фичи, баги и оценка идей ведутся через GitHub spec-kit (процесс SDD). Всё
скаффолдено в `.specify/` (шаблоны, скрипты, конституция, расширения) и
`.kimi-code/skills/speckit-*` — project skills, вызываются как
`/skill:speckit-<команда>`.

- **CLI**: `specify` 1.4.5, установлен через `uv tool install specify-cli==1.4.5`
  (версия запинена — у всей команды одинаковая; обновление: `uv tool install
  specify-cli==<new> --force` + `specify integration upgrade kimi`).
- **Флоу фичи**: `/skill:speckit-specify` → (опц. `speckit-clarify`) →
  `speckit-plan` → `speckit-tasks` → (опц. `speckit-analyze`) →
  `speckit-implement` → `speckit-converge`. Артефакты: `specs/<NNN>-<slug>/`.
- **Баги** (расширение bug): `speckit-bug-assess` → `bug-fix` → `bug-test`;
  отчёты в `.specify/bugs/<slug>/`, успех = вердикт `verified`.
- **Идеи** (расширение assess): `speckit-assess-intake` → `research` →
  `define` → `shape` → `decide` (go / needs-clarification / kill).
- **Конституция**: `.specify/memory/constitution.md` (v1.0.0) — 8 принципов:
  артефакты на русском; зелёные тесты/сборки; codegen-дисциплина; секреты
  только через pkg/secrets; коммиты по CONTRIBUTING.md; Vue 3 + Bootstrap 5 +
  i18n ru/en; RBAC и подтверждения mutating-действий; AGENTS.md как мастер.
  Обновление — только через `/skill:speckit-constitution` (semver версии).
- Конституция читается всеми speckit-командами на каждом шаге — правила
  языка и quality gates оттуда действуют на все артефакты.

## Репозитории агентов (specs/006-agents-external-repos, 2026-12-18)

Код агентов живёт **вне этой монорепы** — каждый агент в своём git-репозитории
(`github.com/Madnikulin50/pnp-*`, public), история коммитов сохранена через
`git filter-repo`. Платформа собирается и тестируется без каталога агентов;
контракт агент↔платформа — HTTP API (enroll, `/api/meta`, операции).

| Репозиторий | Было в монорепе | Образ |
|-------------|-----------------|-------|
| `pnp-agent-sdk` | `agents/sdk` + `agents/Makefile.inc` | — (модуль `github.com/madnikulin50/pnp-agent-sdk`, semver-теги) |
| `pnp-backup` | `agents/backup` (+ `compose/`, docker-compose с MinIO) | `docker.io/madnikulin50/pnp-backup` |
| `pnp-backup-verify` | `agents/backup-verify` | `pnp-backup-verify` |
| `pnp-cmdb` | `agents/cmdb` | `pnp-cmdb` |
| `pnp-invest` | `agents/invest` | `pnp-invest` |
| `pnp-pto` | `agents/pto` | `pnp-pto` |
| `pnp-stroykontrol` | `agents/stroykontrol` (+ `skills/`) | `pnp-stroykontrol` |
| `pnp-checkkit` | `agents/checkkit` (библиотека) | — |
| `pnp-calc-evm` | `agents/services/calc-evm` | `pnp-calc-evm` |
| `pnp-scan-cidr` | `agents/services/scan-cidr` | `pnp-scan-cidr` |
| `pnp-syslog` | `agents/syslog` (Rust) | `pnp-syslog` |
| `pnp-compose-dspm` | `agents/dspm` (compose-only) | — |
| `pnp-compose-faris` | `agents/faris` (compose-only) | — |

Ключевые правила:

- Зависимости Go-агентов — только теги (`require github.com/madnikulin50/pnp-agent-sdk v1.0.0`), `replace` в закоммиченном go.mod запрещены (CI проверяет); локальная разработка с правкой SDK — временный replace не для коммита (см. README pnp-agent-sdk).
- Релиз агента — тег `vX.Y.Z` в его репозитории: CI (`test.yml` на PR, `release.yml` на тег) публикует образ `pnp-<agent>:X.Y.Z` + `:latest` в Docker Hub; релиз платформы не нужен.
- Минимально требуемые версии платформой — `docs/agents/compatibility.md`; стенды (`docker-conf/test*`/`agents/docker-compose.yml`-наследие) потребляют только опубликованные образы.
- Руководство разработчика агентов — `docs/agents.md` (пути `pnp-*` эквивалентны бывшим `agents/*`).
- Разделы ниже («Remote agents», «ПТО-агент» и др.) описывают поведение агентов; исходники — в соответствующих репозиториях.

Краткая матрица совместимости (минимальные версии, полная — `docs/agents/compatibility.md`): все агенты `>= 1.0.0` (backup, backup-verify, cmdb, invest, pto, stroykontrol, checkkit, calc-evm, scan-cidr, syslog); обновляется в том же изменении платформы, которое требует новую версию агента.

Локальная отладка агентов в IDE: каждый репозиторий агента содержит `.run/` (GoLand), `.vscode/launch.json` (VSCode), `.env.example`; каноничный гайд — README `pnp-agent-sdk` («Отладка агентов в IDE»).

## Kafka ingest (прием данных из Kafka, specs/002-kafka-ingest)

Managed consumer на модуль: конфиг в `ModuleConfigConnector` (type `kafka` +
`kafkaEnabled`, `kafkaRuleChainID`/`kafkaWorkflowRef` (взаимоисключающие),
`kafkaRunAsUserID` (обязателен при включении; UI подставляет текущего
пользователя), `kafkaMaxAttempts` (0 → 3), `kafkaDLQ` (*bool, nil → true),
SASL — `kafkaUsername`/`kafkaPassword` или `secretRefs["kafkaPassword"]`).

- **Сервис** `kafkaIngest` (`compose/service/kafka_ingest.go`, глобал
  `DefaultKafkaIngest`): пул подписок по moduleID; reconcile из пост-коммит
  хуков `module.Create`/`updater` и из compose `Activate` (`ReconcileAll`).
  Цикл: FetchMessage → process → CommitMessages (коммит только после успеха);
  ошибки чтения — backoff до 30с; попытки обработки ≤ maxAttempts с backoff →
  DLQ → коммит; ошибка DLQ — без коммита. Паника consumer'а логируется со
  стеком и не роняет сервер.
- **Обработка** (`process`): chain (`DefaultRuleEngine.RunWithLog`, вход —
  envelope `topic/key/value/partition/offset/json`, результат —
  `ChainResult.Output`) → workflow (`automationService.ExecWorkflowByRef`,
  результат — `Results`) → direct (JSON value → `mapToRecordSet` →
  `record.Create`). В chain/workflow переменные с именами полей модуля →
  значения записи; `__skip` truthy — осознанное отклонение (счётчик skipped,
  коммит). Запись — от run-as identity (`kafkaRunAsLookup`, паттерн
  workflow.go: ServiceUser-lookup → полные роли).
- **DLQ**: лениво создаваемый модуль `kafka_dlq` в namespace (конверт +
  error + source_module); пишется под `auth.ServiceUser()` (в тестах
  системные пользователи и bypass-роль регистрируются вручную:
  `auth.SetSystemUsers/SetSystemRoles` + `rbac.BypassRole.Make` в
  rbacService — иначе "not allowed to create modules").
- **Валидация конфига**: `validateModuleConnectorConfig` в module.Create и
  handleUpdate (тексты ошибок RU — contracts/kafka-ingest-config.md).
- **REST**: `GET /namespace/{ns}/module/{id}/kafka-ingest/status`
  (rest/kafka_ingest.go, hand-written) — state/lastError/counters в памяти
  (сбрасываются при рестарте). Проверка соединения — существующий
  `POST /connector/test` (`testKafka`: dial + ReadPartitions).
- **UI**: ConnectorSettings.vue — kafka-секция (SASL, переключатель приема,
  run-as/attempts/chain/workflow/DLQ, кнопка статуса); клиентский метод
  `kafkaIngestStatus` — hand-written в api-clients/compose.ts.
- **Тесты**: `kafka_ingest_test.go` — фейковый `kafkaMessageReader`
  (переменная-фабрика `newKafkaMessageReader`), подмена
  `kafkaRunAsLookup`/`workflowExec`; модуль для reconcile загружать с
  Fields (`modSvc.FindByID`), иначе маппинг/обработка видят пустой Fields.

## Vue 2 → Vue 3 Conversion Summary

### Completed (all files in `PageBlocks/` and subdirs)
All Vue 2 components converted to Vue 3 `<script setup>` + Composition API + Bootstrap 5 (no Bootstrap-Vue). Key conversions:

- **PageBlocks/base.vue** → uses `usePageBlockBase` composable
- **PageBlocks/Wrap/** → Card.vue, Plain.vue, index.js all converted
- **PageBlocks/index.js** → functional component, no `Vue.component`
- **PageBlocks/Navigation/** → Base, Configurator, NavTypes all converted
- **PageBlocks/Comment/Base.vue** → `<script setup>`, `$root` events → `window` events
- **PageBlocks/Shared/** → AutomationButtons, AutomationTab, AutomationTabButtonEditor
- **PageBlocks/RecordListBase.vue** (~3,268 lines) → largest, fully converted
- **PageBlocks/RecordListConfigurator.vue** (~1,387 lines) → fully converted
- **PageBlocks/RecordList/** → Prefilter, CustomFilterPreset, CustomSummary
- **PageBlocks/ProgressBase.vue, ProgressConfigurator.vue**
- **PageBlocks/RecordBase, RecordEditor, RecordConfigurator**
- **PageBlocks/RecordRevisionsBase, RecordRevisionsConfigurator**
- **PageBlocks/RecordOrganizerBase, RecordOrganizerConfigurator**
- **PageBlocks/Report/Base, Configurator**
- **PageBlocks/SocialFeedBase, SocialFeedConfigurator**
- **PageBlocks/TabsBase, TabsConfigurator**
- **PageBlocks/ChartBase, ContentBase, FileBase, GeometryBase, IFrameBase, MetricBase**
- **Public/** → AiChat, Attachment, Block/Modal, Grid, Scenarios
- **Public/Record/** → BulkEdit, Exporter, Importer, Modal
- **Drafts/** → CDraftButton, CDraftSidebar, DraftItem, Drafts
- **Translator/** → CTranslatorButton, CTranslatorForm, CTranslatorModal, Editable

### Conversion patterns applied
- `b-*` components → Bootstrap 5 native HTML/CSS classes
- `extends: base` → `usePageBlockBase()` composable
- `mixins` → imported utility functions
- `mapGetters/mapActions` → `useStore()` with store getters/actions
- `$root.$on/$emit/$off` → `window.addEventListener/dispatchEvent/removeEventListener`
- `$t()` → `useI18n()`
- `$auth`, `$ComposeAPI`, `$router` → `inject()`
- `data` → `ref()` / `reactive()`
- `beforeDestroy` → `onBeforeUnmount`
- `ml-*/mr-*/pl-*/pr-*` → `ms-*/me-*/ps-*/pe-*`
- `font-weight-bold` → `fw-bold`

## Objective
- Завершить сборку всех webapp (Vite) после Vue 2→3 миграции — исправить все ошибки разрешения зависимостей и импортов

## Important Details
- compose `vite.config.js` использует алиасы: `corteza-lib/vue/dist` → `../../../lib/vue/dist` (workspace root), `corteza-webapp-compose` → `.`, `corteza-webapp-compose/src/stores` → `src/store`
- rollup сборка lib/vue external'ит белый список; commonjs плагин с `defaultIsModuleExports: false`
- `tsconfig.json` в lib/vue: `"declaration": false`
- `src/stores/` → `src/store/` (без 's') — старые Vuex модули стали Pinia stores
- `@tiptap/*` версии должны совпадать между lib/vue и webapp (symlink или установка)
- `brace` и `ace-builds` нужны для vue3-ace-editor (CAceEditor)
- Bootstrap CSS импортирован в `main.js` — `.form-switch` стили теперь в бандле (bootstrap-vue-next.css их не содержит)
- `<b-form-checkbox switch>` не работает (switch prop как атрибут без значения); все заменены на нативный `div.form-check.form-switch > input[type=checkbox]`
- `BFormCheckbox` удалён из `main.js` — больше не регистрируется
- `form-check-input-v3` → `form-check-input` в 4 компонентах lib/vue (иначе `.form-switch .form-check-input` селектор Bootstrap не срабатывает)
- `#toolbar` Teleport warning — безвредная гонка при монтировании; фикс: `<div id="toolbar">` добавлен в `index.html` (всегда существует)

## Work State
### Completed
- **record cache (этапы 1–2)**: `server/pkg/recordcache` — кэш-слой для чтений compose-записей с generation-инвалидацией (схема: `docs/architecture/record-cache.md`). Ключ `Key{Kind, ModuleID, RolesHash, QueryHash}` (sha1 канонического JSON фильтра + роли в ключе); entry валидна, пока `Entry.Gen == Generation(module)`. Счётчики живут в backend'е (memory-мапа / Redis INCR в этапе 6), **не в БД** — DAL-записи и `store.Tx` на разных коннекциях; рестарт pod'а обнуляет и кэш, и счётчики консистентно. `Cache.Do` — singleflight (x/sync, в vendor) + double-check + generation до `fn` (entry не претендует на записи, прилетевшие во время запроса). Бампы `svc.bumpRecordCache(moduleID)` во всех write-путях `record.go` (create/update/processDelete/processUndelete/Iterator write-actions/Organize/CreateSynthetic/RemoveSynthetic; Bulk и RestoreRevision идут через внутренние create/update; import/ETL — этап 3). Fail-safe: неизвестный backend (redis до этапа 6) → кэш disabled, не memory. Конфиг: `RECORD_CACHE_ENABLED` (default off) / `RECORD_CACHE_BACKEND` / `*_TTL`. Тесты `pkg/recordcache` (key stability, expiry, singleflight, bump-invalidation, disabled, env)
- **compose i18n.js**: создан
- **compose vite.config**: алиас `stores`→`store`; PostCSS `.cjs`
- **autoprefixer/rtlcss**: установлены
- **portal-vue@3.0.0**: установлен
- **base.vue → useViewerBase**: вынесен компосабл; 11 импортов обновлены
- **lib/vue stores**: 3 Vuex → Pinia
- **lib/vue rollup.config**: external белый список + `defaultIsModuleExports: false`
- **lib/vue index.ts**: re-exports `CortezaAPI`, `useSettings`, `mixins`, Pinia stores
- **CAceEditor.vue**: `import { VAceEditor }` fix; brace dynamic imports → template literal
- **useSettings composable**: создан
- **lib/vue node_modules**: symlinks для axios, i18next-pseudo, @vue-leaflet/vue-leaflet, vue-color, @popperjs/core, ace-builds, @tiptap/*
- **compose node_modules**: установлены brace, ace-builds, vue3-ace-editor, @tiptap/*, axios, i18next-pseudo, @vue-leaflet/vue-leaflet
- **✅ compose сборка**: успешно (422 модуля, 7.03s)
- **Switch fix**: Bootstrap CSS импортирован; все `<b-form-checkbox switch>` → нативный `.form-switch`; `BFormCheckbox` удалён; `form-check-input-v3` → `form-check-input`
- **CProgress `size="sm"`**: новый prop; Number.vue передаёт `size="sm"` вместо инлайн-стилей; label без `/100%` суффикса
- **Card.vue null-safety**: optional chaining на `block.style?.border?.enabled`
- **Index.vue #toolbar z-order**: перемещён перед `<router-view>`
- **Teleport warning устранён**: `<div id="toolbar">` добавлен в `index.html`
- **IFrameBase.vue**: добавлен `inject` в импорт из `vue`
- **Card.vue все computed**: `props.block` → `props.block?.` optional chaining везде (было `Cannot read properties of undefined (reading 'style')`)
- **MetricBase.vue guard filter**: добавлена проверка `!props.record` перед `evaluatePrefilter` для `${record`/`${ownerID}` ссылок
- **ProgressBase.vue guard filter**: то же самое
- **RecordListBase/RecordOrganizerBase record-var race**: hard-throw `${record`/`${ownerID}` в `prepRecordList`/`expandFilter` срабатывал в immediate-watcher до загрузки записи на record-страницах → uncaught error + сломанный блок; теперь бросается только на non-record pages (`!isOnRecordPage` / `page.moduleID === NoID`), на record-страницах `evalPrefilterOrSkip` skip-ит до прихода записи (refField → фильтр `false`). Заодно в locale yaml (root + `server/pkg/locale/src`) убраны литеральные `${...}` из `invalidRecordVar`/`invalidOwnerVar` — ломали компилятор vue-i18n ("Message compilation error")
- **✅ Module Create fix**: copy-paste bug in `module_field.go` — `encodeTranslationsMetaPrefix` и `encodeTranslationsMetaSuffix` использовали `LocaleKeyModuleFieldMetaHintView.Path` вместо `MetaPrefix`/`MetaSuffix`, создавая дубликаты ключей `meta.hint.view` → `unique_violation` на `resource_translations_uniqueTranslation` constraint; первая ошибка глоталась `errorHandler`(`return nil`), транзакция абортилась, последующие запросы падали с `current transaction is aborted`
- **PostgreSQL errorHandler fix**: `unique_violation` теперь возвращает `store.ErrNotUnique.Wrap(implErr)` вместо `nil`, чтобы не оставлять транзакцию в абортированном состоянии незаметно
- **Builder.vue modals**: переписаны 3 модала с CSS show/hide на Bootstrap Modal API (`import { Modal }`) — watch на refs, hidden.bs.modal listeners, dispose/unmount
- **Edit.vue autocomplete fix**: `import autocomplete` удалён (Vue 2 миксин → мигрирован на inline-функции с `getCurrentInstance`)
- **FontAwesome icon picker**: добавлен в Edit.vue для страниц; sidebar (`NamespaceSidebar.vue`) отображает fontawesome иконки; `faIcons.js` — добавлены solid иконки (faEnvelope, faClock и др.)
- **`fas radar` warning**: `radar` — Font Awesome Pro иконки (в free-solid-svg-icons 6.7.2 её нет); backup-провижининг ставил `icon: 'radar'` кнопке «Аудит» RuleChain-блока → "Could not find icon". Фикс: в `pages.mjs` иконка заменена на `circle-radiation`, а в `faIcons.js` зарегистрирован алиас `{prefix:'fas', iconName:'radar', icon: faCircleRadiation.icon}` — уже provisioned БД рендерятся без правки данных
- **Conditional fields (условная видимость полей)**: Vue 2 миксин `mixins/conditionalFields.js` (мёртвый код после миграции) портирован в композабл `src/composables/useFieldConditions.js` и подключён в `RecordEditor.vue` + `RecordBase.vue` (`canDisplay` = RBAC + условие). Правила из `block.options.fieldConditions` (секция «Условные поля» в Record-конфигураторе) оцениваются пакетно через `$SystemAPI.expressionEvaluate` (debounce 300 мс; триггеры: mount, deep-watch `record.values`, window-событие `record-field-change`); falsy → поле скрыто, `clearOnHide`/`clearConditionalFieldsOnHide` обнуляют значение. Переменные: `record`, `user`, `screen` (width/height/userAgent/breakpoint). Правила матчатся по fieldID (конфигуратор) или по имени поля (JSON-провижининг); аргументы принимаются геттерами (внутри `toValue`, НЕ `unref` — иначе геттер-функция не разыгрывается и условия молча не работают). Выражения: `record.values.type == "fs"`, `in ["smb","s3"]`, `||`/`&&` — всё поддерживается
- **✅ Все webapp собраны**:
  - **compose** — ✅ (422 модуля, 7.03s)
  - **admin** — ✅ (1341 модуль, 10.89s)
  - **discovery** — ✅ (693 модуля, 12.70s)
  - **one** — ✅ (606 модулей, 11.94s)
  - **privacy** — ✅ (617 модулей, 11.75s)
  - **reporter** — ✅ (1175 модулей, 15.73s)
  - **workflow** — ✅ (657 модулей, 17.57s)

### Active
- (none)

### Blocked
- (none)

## Next Move
- Протестировать собранные webapp в браузере — проверить функциональность модалов в Builder.vue, иконок страниц, и отсутствие vue-i18n `label.search` ошибок в консоли

## AI steps in automation workflows

Functions `aiAsk`, `aiExtract`, `aiClassify`, `aiTool`, `aiRagSearch`, `aiRunCalls` (`server/automation/automation/ai_handler.{yaml,go,gen.go}`; `.gen.go` is produced from the yaml by `make codegen-legacy`). They run on `aiagent.DefaultRegistry()`; no agent named = tool-less `workflow-llm`. Shared prompt/JSON/retry contract: `server/pkg/aiagent/structured.go` (also used by rulesgo `ai.operation`).

- Every LLM step has a deadline (`timeoutSec`, default 5 min). Mutating actions need `allowMutating`.
- **Approval flow**: `aiAsk` with `deferConfirm` (no `allowMutating`) returns `needsApproval`, `pendingCalls`, `summary` instead of failing → gateway → prompt step (owner = approver) → `aiRunCalls` executes the approved calls (only tools the agent owns).
- Rule chain node `workflow` runs a workflow (ID or handle) via `service.ExecWorkflowByRef`; the reverse bridge is the `compose.runRuleChain` function.

## Suspended sessions survive restarts

Sessions waiting on a delay/prompt are persisted to `automation_states` (`wfexec.Session.Snapshots`/`Restore`, `automation/service/session_persist.go`) and restored in `service.Activate`. Only the awaited states survive (not in-flight parallel branches); states inside loops cannot be restored; a session whose workflow is gone/changed is marked failed. Vars from JSON need `ResolveTypes(Registry().Type)`.
`store/adapters/rdbms/rdbms.gen.go` is hand-maintained: a new codegen'd resource also needs its `Store` methods (see `automation_states.go`).

## Triggering and running AI workflows (Phase 3)

- **Events** (`server/pkg/wfevent`, hand-written, not codegen): `anomaly:finding` (`onCreate`, `onReopen`), `risk:assessment` (`onAssessed`, `onEscalated`). Plain-data events; constraints are `<prop>.<field>` (e.g. `finding.severity`). Emitted from `anomaly/service/scanner.go` (`upsertFinding`) and `compose/service/risk_events.go` (`SaveRiskAssessment`, the single path for auto-recalc and the manual Assess endpoint). They are listed in the editor via `automation/rest/eventTypes.go` (`customEventTypeDefinitions`, outside `eventTypes.gen.go`) and require run-as on the workflow (`validateWorkflowTriggers`). Event variables are readable as `finding.severity`; use `toPlainJSON(finding)` (not `toJSON`, which keeps the `@type` envelope) to put them in a prompt.
- **Run from outside**: MCP `workflow_list|run|session|templates|install_template`; chat/agent toolkit `workflows` (`compose/service/chat_workflows.go`, in the `assistant` agent; `run_workflow` and `install_workflow_template` are Mutating → need "да"). Shared by both: `ExecWorkflowByRef`, `ListWorkflowBriefs`, `WorkflowSessionBrief`, `InstallAITemplate` in `automation/service`.
- **Templates** (`automation/service/ai_templates.go`): `anomaly-explain`, `risk-escalation-review`. Installed disabled, run as the installer; the final log steps are placeholders for the real action. Add a template = builder func + entry in `aiTemplates` + an end-to-end case in `ai_templates_test.go` (it converts the graph and runs it with a scripted LLM).
- **Remote agents** (cmdb, backup, backup-verify, invest) are steps via `aiTool` (`cmdb_scan`, `backup_run`, `backup_verify`, `invest_evm`, ...: same tools the LLM sees, from the catalog). Async ones return a job ID; poll `<kit>_job_status` in a loop with a delay step. Backup agent also exposes `backup_vault`/`backup_scan` (scan + WORM-copy snapshot into the object-lock vault, ClamAV sidecar via `--clamav`), `backup_clean_point` (latest clean restore point after ransomware), `backup_verify`/`backup_verify_due` (restore drills: L1 integrity, L2 docker boot; sandbox via `DOCKER_HOST`), `backup_browse` (list snapshot contents), `backup_extract` (restore a single file/subtree without a full restore; `extractTo` empty returns content inline), `backup_audit` (find data not covered by any enabled fs/smb source — audit_scopes/audit_findings modules; **оценка критичности находок** (2026-11-16): `classify.go` `assessFile` — правила по имени/каталогам/расширению/возрасту → `criticality` low|medium|high|critical + класс данных + `reasons`; `pii.go` `scanFilePII` — контентное детектирование ПДн (СНИЛС/ИНН/паспорт/телефон/email/карта Луна + ключевые слова; текст ≤2 МБ и office-zip docx/xlsx/odt/ods) при `content_scan=1` на области (fs-only) → эскалация до personal_special/critical; сводка с `byCriticality`/`coveredByCriticality`/`piiScanned`; поля `criticality`/`reasons` в audit_findings, `content_scan` в audit_scopes; **async job**: раньше был sync с 30-секундным таймаутом цепочки и падал на больших деревьях; теперь findings пишутся в audit_findings потоково во время прогона (8 воркеров), сводка — в `JobStatus.Summary` → `GET /api/jobs/{id}` (`Agent.StartAudit`/`runAudit`, callback URL намеренно не ставится — инжеста джобов нет), лимит 10000 находок за прогон с флагом `truncated` в сводке, env `BACKUP_AUDIT_MAX_FINDINGS` перекрывает; запуск цепочки снаружи — `POST /compose/rulechain/backup-audit-due/run` с `{"authToken":"<jwt>"}` в теле — Bearer из заголовка в конверт не попадает, агент без токена падает с "corteza is not configured (no token)"; **запуск одной области** — параметр `scopeID` у `backup/audit` (явный запуск по ID идёт даже для выключенной области), цепочка `backup-audit-scope` + кнопка «Запустить аудит» на карточке области (`context: { scopeID: '${recordID}' }`); `scanFilePII` только `IsRegular()` + дедлайн 5 с (`scanFilePIITimed`) — FIFO/сокеты/FUSE не должны вешать аудит (поймано на /tmp с зависшим FUSE-чтением)), `backup_compliance` (facts snapshot for the Приказ-117 backup plan), `backup_archive_manifest` (HMAC-signed SHA-256 file manifest for legal-valid archives), `backup_destroy` (retirement destruction; vault legal hold blocks it); fs sources pick backup engine per policy — `archive` (full tar.gz), `restic` (increment), `kopia` (content-defined chunking + dedup + mandatory client-side encryption; scan/vault not applicable for encrypted chunks, retention via `kopia snapshot expire` + full maintenance); policies support `exclude` globs (path.Match + dir-name subtree, applied to tar walkers and restic/kopia `--exclude`) and explicit `destinations` (module `destinations`, types: `minio` (S3-compatible), `local`, `nfs` (server:/export → mountpoint, auto-mount attempt), `sftp`, `smb`, `rclone` (any rclone remote), `webdav`; fields per type: endpoint/host/URL, port, bucket, path, share, remote, options; `default` flag, `backup/dest-test` checks and writes `last_check*`; resolution: `backup/run` `destinationID` param → `policies.destination` → legacy `dest_bucket` → default destination → agent env `MINIO_*`; `dest_prefix` on the policy overrides the destination prefix; snapshots record `destination`/`dest_type`/`s3_endpoint` (locator: s3 endpoint, file://, sftp://, rclone:, smb://) /`s3_bucket` (bucket/root) — restore/prune/scan/verify/extract reconnect via the destination record for non-S3 (creds are never denormalized) and via endpoint+bucket for S3 — `storeForSnapshot`/`destinationForSnapshot`; storage backends implement the `Storage` interface (storage.go): ObjectStore (s3), FileStore (local/nfs), SFTPStore (pkg/sftp, key/password/ssh-agent), SMBStore (go-smb2), RcloneStore (exec rclone), WebDAVStore (gowebdav); vault copies from another endpoint stream through the agent `VaultStore.CopyRetainedFrom`, same endpoint uses server-side copy; engine repos are type-aware: restic supports minio/local/nfs/sftp/rclone (`engineRepoFor` builds ResticRepo{Repo,Env,KeyFile}), kopia minio/local/nfs/sftp (`kopiaConnectArgs`), smb/webdav destinations require engine=archive or an rclone remote; `migrate-destinations.mjs` converts legacy `dest_bucket` policies); sources add `saas` (Bitrix24 REST / IMAP / CalDAV export, incremental by `last_sync`) and `kubernetes` (manifest dump/apply via dynamic client, kubeconfig in credentials `extra`). В compose-прoviжининге backup (`pnp-backup/compose/`, helpers `recordBlock`) на Record-блоки страниц источника/политики/восстановления навешаны `fieldConditions` (условная видимость полей по `record.values.type`/`vault`/`verify`/`dest_type`, все с `clearOnHide`) — UI показывает только поля, relevantные выбранному типу. Все 10 Record-блоков карточек (source/destination/policy/job/snapshot/restore/verify-report/backup-request/agent/credential) дополнительно имеют `hideEmptyFields: true` и блокировку полей, которые пишет только агент: `readOnlyFields` (source: last_sync; destination: last_check*; policy: last_run; restore: status/progress/error/message/started_at/finished_at; agent: last_seen/status/capabilities/hostname/url) либо `readOnly: true` на всю карточку (job, snapshot, verify-report). `RecordBase.isFieldEditable` теперь тоже учитывает `readOnly`/`readOnlyFields` (инлайн-редактирование). Это UI-слой; серверная гарантия — только module-level `records.readOnly` (jobs), для остального нужен field-level RBAC (не сделано) (опция «Скрывать пустые поля» — работает в режиме просмотра, `RecordBase.visibleFields` фильтрует пустые; в редакторе не применяется). Важно: `config.records.readOnly=true` на модуле заставляет сервер отдавать `canUpdateRecordValue=false` на ВСЕ поля (`server/compose/rest/module.go:208`) — редактор тогда рисует не-редактируемую ветку и input-полей нет; apply.mjs теперь принудительно ставит `records.readOnly=false` для sources (у jobs readOnly=true намеренно — записи пишет агент).
- **Webhook** trigger: the existing system sink (`SinkOnRequest`) already starts a workflow from an HTTP call.

## Editors and observability for AI steps (Phase 4)

- **AI call trace**: `aiagent.CallTrace` (`pkg/aiagent/trace.go`) — agent, model, attempts, LLM calls, prompt/completion tokens (`AgentResult` now carries `Model/LLMCalls/PromptTokens/CompletionTokens`, accumulated in `runtime.go`), duration, tools, rejected answers, prompt/response truncated to `TracePreviewLimit`. Workflow `aiAsk|aiExtract|aiClassify` return it as the `trace` result (so it lands in the session stacktrace frame results when tracing is on); rule chain `ai`/`ai.operation` report it through a context sink (`rulesgo/trace_sink.go`) into `NodeResult.Trace`, which — unlike `Output` — survives a failed node. `NodeResult.DurationMs` is recorded for every node.
- **Per-call model**: `aiagent.ContextWithModel(ctx, model)`; `Agent.clientForRun(ctx)` honours it. (A `<model>` tag in the prompt is only understood by compose chat, not by the agent runtime — don't use it for steps/nodes.) `ai.operation` now runs on `aiagent.RunStructured` like the workflow steps; the bridge is `compose/mcp/ai_call.go`.
- **Editors**: rule chain node catalog gets live agent/model choices and the `timeout`/`optional` fields (`compose/rest/rulechain_ai.go`, `chat.ModelChoices`); workflow function list gets agent/model pick-lists (`automation/rest/function.go`, copy-on-write) and param label/description/textarea hints from `ai_handler.yaml` (`ai_handler.gen.go` is generated from it by `make codegen-legacy`).
- **Test buttons** (real model, nothing saved, data changes forced off): rule chain `POST /admin/rulechain/node-test` (ai nodes only, `Engine.ExecuteNode`), workflow `POST /ai/functions/{ref}/test` (aiAsk/aiExtract/aiClassify/aiRagSearch only; needs permission to create workflows). Hand-written API client methods `ruleChainNodeTest` / `aiStepTest` live in `client3/lib/js/src/api-clients` outside the generated parts — re-add them if the client is regenerated.
- **Viewers**: compose rule chain editor (`RuleChainAiTrace.vue`, run history, test modal, node "Try this node"); admin session editor (`CSessionAiSteps.vue`, reads the stacktrace — only present when the workflow has tracing on).

## Prompt library, evaluation and AI-assisted authoring (Phase 5)

- **Prompt library**: named, versioned prompts in `automation_prompt_versions` (`automation/types/prompt.go`, service `automation/service/prompt.go`, store `store/adapters/rdbms/automation_prompt_versions.go`). Versions are immutable; one per handle is active; rollback = `Activate`. Steps and nodes use a prompt as `@prompt:<handle>` (active) or `@prompt:<handle>@<n>` (pinned) in their prompt argument — resolved by `aiagent.ResolvePrompt` in the workflow `ai*` functions and the rule chain `ai`/`ai.operation` nodes (library text first, then `{{variables}}`); an unknown reference fails the step, it is never sent to the model as text. The trace records `promptRef` ("handle@version"). Read = may search workflows, write = may create workflows. Surfaces: MCP `prompt_*`, chat/agent toolkit `prompts` (`save_prompt`/`activate_prompt` are Mutating).
- **Evaluation**: `aiagent.RunEval` runs golden cases (`inputs` + `expect` fields and/or `contains` phrases; strings compared ignoring case) and reports pass rate and tokens; `prompt_eval` / `evaluate_prompt` compare versions on the same cases. Cases belong to a version and carry forward unless replaced. Retries are off by default in an eval so it measures the prompt, not the retry loop.
- **AI authoring**: the workflow assistant writes a *flow description* (named steps, `=`-prefixed expressions, `flow` links) instead of raw step JSON; `CompileAIFlow` (`automation/service/ai_authoring.go`) checks functions, arguments, results and connections, then validates with the real converter, and reports issues by step name. Tools: `list_ai_functions`, `validate_ai_workflow`, `create_ai_workflow`, `list_ai_templates`, `create_workflow_from_template` (the `create_*` ones ask for "да"). Result is always created disabled and runs as the user.
- **Code generation — two generators**: `make codegen` (Go, `server/codegen`) does types/store/model for the registered resources; `make codegen-legacy` generates `*_handler.yaml` → `*_handler.gen.go`, `types.yaml` → `type_set.gen.go`, REST, events. The legacy one also rewrites unrelated generated files (and may create case-colliding duplicates such as `DalSchemaAlteration.go`): after running it, check `git status` and revert what you did not mean to change. `store/adapters/rdbms/rdbms.gen.go` is hand-maintained, so a new resource also needs its `Store` methods (copy the `automationSession` section, see `automation_states.go`).
- **Not done**: structured tool parameters are supported by `chat.ParamDef.Type` but most older tools still declare strings; a compose-chat assistant for page blocks beyond what the toolkits offer.

## Budget, chain authoring, typed tool parameters, streaming (Phase 5 follow-up)

- **AI budget** (`pkg/aiagent/budget.go`): caps LLM calls and tokens per *run* (a workflow session, a rule chain run); all AI steps of the run share one `Budget` on the context. Check happens before a call, charge after (a run can overshoot by its last call); a retry loop draws on the same budget. Workflow: `meta.aiBudget {maxTokens, maxLLMCalls}` (set in the workflow configurator), built per session in `session.Watch` (`workflow.aiBudgetFor`) and on restore; chain: `config.aiBudget` (chain editor). Platform default: env `AI_MAX_TOKENS_PER_RUN`, `AI_MAX_LLM_CALLS_PER_RUN`. Models that report no usage can only be held to the call count. A restored session starts with a fresh budget. `BudgetedRunner` wraps any `Runner`.
- **Rule chain authoring**: `rulesgo.ValidateChain` checks a chain against the node catalog (types, required/enum/number/bool settings, edges, reachability, `@prompt:` refs) — errors block saving, warnings do not. The catalog is injected (`handlers.SetRuleChainCatalog`, `service.SetRuleChainCatalog`, both set from `compose/rest`'s `MountRuleChainAdminRoutes`) because it lives in `compose/rest`. NB: execution uses a *second* registry — `rulesgo.RemoteCatalog()` in `server/pkg/rulesgo/default.go` (service/operation/async/ingest per remote type, wired in `DefaultRegistry`). A remote node type missing from `RemoteCatalog()` passes validation and saving but fails at run time with "unknown node type"; static fallback palette = `compose/rest/rulechain_agent_nodes.go`, live agents add theirs via `fetchLiveAgentNodeTypes` (`GET /meta`). MCP: `rulechain_node_types`, `validate_rule_chain`, and `create_rule_chain` now validates first (with no catalog it saves as before and says it did not check). Assistant toolkit `rulechains`. NB: an edge `condition` is the *name* of a variable, followed when non-empty — not an expression.
- **Typed tool parameters**: `ParamDef.Type` may be `string` (default), `json` (text containing JSON, as before), `number`, `integer`, `boolean`, `array`, `object`, `objects`; handlers still receive text (`chat.ParamString`: composites as JSON, whole numbers without exponent). Keep IDs as strings — large numbers lose precision.
- **Streaming progress**: `aiagent.ContextWithProgress` puts a `ProgressFunc` on the context; `Agent.RunConfirmed` then generates as a stream and reports status/tokens/reasoning, `RunStructured` reports each attempt. `api.NewSSE` writes the events (same `data: {...}\n\n` framing as chat). Endpoints with `?stream=1`: workflow step test, rule chain node test, prompt eval (per case). Client: `postForEvents` in `lib/js/src/api-clients/sse.ts` (fetch-based; tests: `npx mocha --import=tsx src/api-clients/sse.test.ts`).
- **Prompt library UI**: admin app, Automation → Prompts (`views/Automation/Prompts`, `components/Prompts/PromptEval.vue`); REST `/prompts/...` in `automation/rest/prompts.go`. Evaluation goes through `service.SetPromptEvalRunner` (default: agent registry).

## Skills

A skill is a named, versioned set of instructions that an agent loads when a task calls for it (`server/pkg/aiagent/skills.go`, `skill_run.go`, `skillfmt.go`). Stored in the **prompt library** (`automation_prompt_versions`, `kind = "skill"`, plus `requires` and `resources` JSON columns), so versions, activation/rollback and permissions are the prompt library's (read = may search workflows, write = may create workflows). `promptLibrary.Skills()` is the view that sees only skills; a handle is a prompt or a skill, never both, and `@prompt:x` never resolves to a skill. Service: `automation/service/skill.go` (limits: 50 files, 100 KB a file, 512 KB in all; text only, no script execution). New columns on the existing table come from `fix_2026_10_00_extendAutomationPromptVersionsForSkills` (`upgrade_fixes.go`).

- **Format**: `SKILL.md` = YAML header (`name`, `description` = *when to use it*, optional `requires`) + markdown; with files a zip (SKILL.md at the root or one directory down). `ImportSkill` / `ExportSkill` (service), REST `POST /skills/import`, `GET /skills/{handle}/export`, MCP `skill_import|export`.
- **Sources** (`aiagent.SetSkillSource`, first wins): `db` (the library), `file` (`AI_SKILLS_DIR`: `<name>.md` or `<name>/SKILL.md` + files; read on every call), `remote` (agents publish `skills` in `/api/meta`, bodies from `GET /api/skills/{handle}`; `pnp-agent-sdk` `Service.Skills(...)`, `server/pkg/aiagent/remote_skills.go`). Files without a valid header are reported and skipped.
- **Universal agent**: `AgentSpec.Skills` (`["*"]` = all; the `assistant` has it). The system prompt carries only the catalog; the agent gets `list_skills`, `load_skill`, `read_skill_resource`. `load_skill` returns the instructions, the file list, and activates the skill's `requires` toolkits: `run()` adds them to the tool set from the next turn (`SkillRun` on `Options.Skills`/ctx, `withExtraTools`). Skills do not widen rights: tools they bring are confirmed like any other (`Mutating` still needs the yes). `ExecApproved` accepts the toolkits of skills the agent may load; compose chat (`AttachSkills`) stores loaded skills in `pendingToolCalls` and restores them on "да".
- **Chosen skill** (no catalog): workflow `aiAsk|aiExtract|aiClassify` param `skill`, rule chain `ai` / `ai.operation` field `skill` (`handle` or `handle@version`) → `aiagent.ContextWithSkill`; its text goes into the prompt and its tools are available from turn one. `ai_handler.gen.go` was edited by hand for the new param (mirrors the yaml).
- **Trace**: `AgentResult.Skills` / `CallTrace.Skills` ("handle@version").
- **Authoring**: MCP `skill_*`, assistant toolkit `skills` (`chat_skills.go`: `list_skill_library`, `get_skill`, `save_skill`, `import_skill`, `activate_skill`; the saving ones are Mutating — NB `list_skills` is the agent's catalog tool, a different thing). Admin UI: Automation → Skills (`views/Automation/Skills`, `components/Skills/CSkillEditorInfo.vue`), agent skills in Settings → AI agents; client methods `skill*` in the hand-written block of `api-clients/automation.ts`.
- **Not done**: eval of skills (prompt eval cases do not apply to a skill yet), binary resources, running scripts from a skill.
- **Stroykontrol skills**: `pnp-stroykontrol/skills/<handle>/SKILL.md` (designer-analyst, estimator, reviser, process-engineer, procurement, read-drawings, estimator-kp with `price-lists.md`), loadable with `AI_SKILLS_DIR=pnp-stroykontrol/skills` (test: `TestStroykontrolSkillsLoad`). The original documents are kept in `skills/_source/`; edit the SKILL.md files, not those.

## Secret module fields (encrypted record values)

Kind `Secret` для полей модулей compose — секреты в записях без открытого текста в БД:

- **Крипто** (`server/pkg/secrets`): AES-256-GCM, формат `enc1.<keyIdx>.<nonce>.<ct>` (base64url), AAD = namespaceID. Ключи из env `SECRET_FIELD_KEY` (base64, 32 байта) или `SECRET_FIELD_KEYS` (список, новый первым — первый шифрует, остальные для расшифровки/ротации). Без ключей запись Secret-полей падает с честной ошибкой, fallback в plaintext нет.
- **Границы**: шифрование в `compose/dalutils` (`encryptRecordSecrets` в `recToGetters`, расшифровка в `WalkIterator`/`ComposeRecordsFind`) — сервисный слой и автоматизация работают с plaintext в памяти. dal-маппинг (`moduleFieldToAttribute`, case `secret`) — TypeText + `Filterable=false`/`Sortable=false` (фильтр/сортировка по полю отклоняются dal: "can not be used in query expression").
- **REST** (`compose/rest/record_secrets.go`): по умолчанию значения заменяются маской `secrets.Mask` (`••••••••`); полное значение — только по `?exposeSecrets=1` И с правом обновления записи (`exposeSecretsAllowed` в `makePayload` — покрывает list/read/create/update ответы). Export маскирует всегда (обход `n.Resource` после envoy decode), Revisions — маскирующий итератор (`revisionsMaskIterator`).
- **Обновление**: клиент присылает маску → сервис оставляет старое значение (keep-old в `recordUpdate`); пустая строка = очистить. Ревизии: снапшот пишется шифротекстом (`cloneRecordWithDecryptedSecrets` для честного диффа + `encryptRevisionSecretChanges`).
- **UI**: `ModuleFieldSecret` (`client3/lib/js/src/compose/types/module-field/secret.ts`, в `base.ts` Secret добавлен в unsortable/unfilterable kinds), компоненты `ModuleFields/Editor|Viewer/Secret.vue` (password-input, кнопка «подгрузить текущее значение» через `?exposeSecrets=1`), i18n `fieldKinds.Secret` + `kind.secret.*` (locale/en|ru/corteza-webapp-compose). Kind нельзя сменить у существующего поля с данными — пересоздание поля.
- **Миграция значений**: старые plaintext-значения остаются читаемыми (`Decrypt` → `ErrNotEncrypted` пропуск), шифруются при следующем обновлении записи.
- Первый пользователь: `password` назначений backup (`pnp-backup/compose/fields.mjs`, kind `Secret`).

## Versioning and history

- **Record revisions** (`server/pkg/revisions`, `compose/service/record_revisions.go`): per-module opt-in (`RecordRevisions.Enabled`). `revisions.Rollback` rebuilds the field values at a revision from the current ones by walking newer `updated` deltas backwards; `record.RestoreRevision` saves the result through the normal `Update` (new revision, RBAC, events). REST `POST .../record/{id}/revisions/{revision}/restore` (in `rest.yaml`; NB re-running `make codegen-legacy` rewrites `compose/rest/request/record.go` and drops the hand-added `RecordFilter` of `RecordRead` — restore it from git). Hard delete is recorded as `hard-deleted` (modules without soft delete). MCP: `module_{handle}_record_revisions`, `module_{handle}_restore_record` (only for modules with revisions on).
- **Page / module / chart versions** (`compose/service/resource_version.go`, table `compose_resource_versions`, codegen def `resource-version`): every create/update (and page-layout create/update for a page) saves a JSON snapshot as the next version; identical consecutive snapshots are skipped, 200 kept per resource. Page snapshot = page + its layouts; restore goes through `DefaultPage/Module/Chart.Update` (so it is itself a new version; restoring a module removes fields missing from the version). Recording is best-effort — a failure is logged, never fails the save. REST is hand-written (`compose/rest/resource_versions.go`: `GET/POST /namespace/{ns}/{page|module|chart}/{id}/versions[/{n}[/restore]]`), client methods `resourceVersions|resourceVersion|resourceVersionRestore` are hand-written in `api-clients/compose.ts`. Tools `list_resource_versions`, `restore_resource_version` (Mutating) in `compose/service/tool_versions.go`, shared by the assistant toolkit `compose.schema` and MCP. UI: `CVersionHistory.vue` opened from `EditorToolbar` (props `history-kind|history-namespace-id|history-resource-id`) in the page, module and chart editors; diff in `src/lib/json-diff.js`.
- **Prompts / skills**: `Prune(handle, keep)` (service + `POST /prompts|skills/{handle}/prune`) drops the oldest versions except the active one; admin `VersionTools.vue` shows a line diff against the previous version and the prune control.
- **File versions** (File field option `versioning` + `maxVersions`): `compose_attachment.version_group/version`; `attachment.CreateRecordAttachmentVersion` / `ListVersions` / `prepareVersion` (`compose/service/attachment.go`), REST `POST .../record/attachment/{id}/version` and `GET .../record/{recordID}/attachment/{id}/versions` (in `rest.yaml`; NB legacy codegen drops the hand-added `RecordFilter` in `compose/rest/request/record.go` again). "Current" is whatever the record value points to; restoring = the client puts that attachment ID in the value and saves the record. Import/export keeps chains (`importedVersionLinks`). UI `ModuleFields/FileVersions.vue`; MCP `list_file_versions`.
- **Rule chain versions** reuse `compose_resource_versions` with type `rulechain` (resource ID = row ID of `compose_rule_chain`); recorded in `RuleChainDBPersist.upsert`; REST `/admin/rulechain/{chainID}/versions[/n[/restore]]` (restore lives in `rulechain_admin.go` because the engine is there: it re-registers and persists the chain). UI: `CVersionHistory.vue` with the `adapter` prop.
- **Workflow versions**: table `automation_workflow_versions` (`WorkflowVersion`, codegen def `workflow_version`), `automation/service/workflow_version.go` (hook in `workflow.updater` and `Create`), REST `/workflows/{id}/versions[/n[/restore]]` (`automation/rest/workflow_versions.go`). Snapshot = handle, meta, steps, paths, scope, trace, keepSessions; restore deliberately keeps Enabled, RunAs, owner and triggers as they are. UI: `web/workflow/src/components/WorkflowVersions.vue` (bottom bar of the editor).
- **Record drafts on the server**: table `compose_record_drafts` (`RecordDraft`), `compose/service/record_draft.go` (private per user; saving needs update on the record / create on the module; 200 per user, 1 MB each), REST `/record-drafts` (`compose/rest/record_drafts.go`). The `lib/vue` drafts store (`store/drafts`) writes through after 1.5 s of quiet, loads and merges on `init({ composeAPI })` (`sync.ts`: newer copy wins), and keeps the browser copy as a cache; with no API or an unreachable server it stays local-only.
- `ai_handler.gen.go` was checked against `ai_handler.yaml` with `make codegen-legacy`: identical.

## Built-in vault (хранилище паролей и секретов, 2026-11-22)

Платформенный ресурс `system` — персональное/командное хранилище секретов (вариант B). Три таблицы: `system_vault_items` (метаданные + шифрованное значение), `system_vault_shares` (кому/уровень), `system_vault_item_versions` (история значений, 20 последних). Codegen def — `server/codegen/def/system.go` (handles `vault-item|vault-share|vault-item-version`); RDBMS-адаптеры написаны руками (`store/adapters/rdbms/system_vault_*.go`, образец — compose_record_drafts.go). **Важно: в schema-тегах форма `dal=<spec>` через `=`** (`dal=text:255`); голый `dal:text` превращается в флаг и атрибут молча выпадает из DAL-модели (без колонки в таблице).

- **Крипто** (`pkg/secrets`): AES-256-GCM, те же env-ключи `SECRET_FIELD_KEY(S)`; добавлены `EncryptVault/DecryptVault` со scoped AAD `corteza:vault:<itemID>` (шифротекст не переносим между элементами). Ключи без изменений — ротация = рестарт с новым ключом первым в списке + `POST /vault/rotate-keys` (перешифровка всех значений и версий, RBAC-оп `keys.rotate`).
- **ACL** (`system/service/vault.go`, три суммирующихся слоя): владелец (полный) → шеринг уровня `read|reveal|manage` по user/role → RBAC-правила на `corteza::system:vault-item` (read/reveal/update/delete/share/keys.rotate — добавлены в `access_control.gen.go` List(), методы — ручные в `access_control.go`). Удалить может только владелец или RBAC delete.
- **Маскирование на сервисной границе**: `VaultItem.Secret` всегда `json:"-"` и `secrets.Mask` наружу; открытое значение отдаёт только `Reveal` — единственная точка расшифровки для клиента, каждый вызов (включая отказ) пишется в actionlog (`system:vault.reveal`, severity Warning; все действия — `system/service/vault_actions.go`, hand-written по образцу generated). Update: пустой secret/маска = keep-old, иначе новая версия.
- **REST** (hand-written, `system/rest/vault.go`, смонтировано в `system/rest/router.go`): `GET/POST /vault/items`, `GET/PUT/DELETE /vault/items/{id}`, `POST .../reveal`, `.../shares` (GET/PUT/DELETE), `.../versions` (GET + `POST .../versions/{v}/restore`), `POST /vault/rotate-keys`. Клиент: hand-written методы `vault*` в `client3/lib/js/src/api-clients/system.ts` (+ пересборка `yarn build:dev` в lib/js).
- **MCP** (`compose/mcp/handlers/vault.go`, 10 инструментов `vault_*`) и **chat** (`compose/service/chat_vault.go`, те же инструменты; `vault_reveal/create/update/delete/share/restore` — Mutating с подтверждением «да»). MCP-ответы содержат только маску.
- **UI**: compose webapp — `client3/web/compose/src/views/Vault/Index.vue` (маршрут `/vault`, ссылка в avatar-dropdown в `views/Layout.vue`; RU-литералы без locale-файлов). Подписи/шеринг по ролям (роли грузятся `roleList`), восстановление версий.
- **Тесты**: `system/service/vault_test.go` (sqlite in-memory: CRUD, шеринги по уровням, версии, restore, RBAC wildcard, ротация ключей с проверкой расшифровки только новым ключом), `system/rest/vault_test.go` (httptest по chi-проводке + JSON-форматы). NB: в тест-бинаре нужен `id.Init(cli.Context())` и `rbac.SetGlobal(...)`.

## i18n fixes (2026-11-17, translation review)

Found during a platform-wide translation gap review (static scan of `$t()` keys vs `locale/{ru,en}/**` + live browser pass on compose). Three infrastructure bugs in `client3/lib/vue/src/i18n.ts` (dist rebuilt, `yarn test` 61/61, verified live):

- **Scalar parent shadowing**: flat merge put `label: Метка` (top-level scalar from `datasources.yaml`/`scenarios.yaml`) next to `label.search: Поиск`. vue-i18n path-walks dotted keys, so `obj.label['search']` resolved to `String.prototype.search` → `t('label.search')` CRASHED the renderer ("String.prototype.search called on null"); other `label.*` keys returned defaults/missing. Fix: `dropScalarParents()` strips any scalar key that is a prefix-parent of other keys after namespace merge.
- **Short-alias pollution**: `mergeMessages` dropped the first segment of every key, so 2-level keys like `block.aiChat.label` injected global scalars (`label = ИИ-ассистент`) with the same effect. Fix: only add the alias when it still contains a dot.
- **resolveScoped swallowed global translations**: components with `i18nOptions.namespaces` call `$t(key, 'EnglishDefault')`; the scoped probe passed the string default into `t(ns.key, params)`, and vue-i18n returns a string second arg as the fallback for missing keys — so `module.resourceList.pagination.prev` "resolved" to `'Previous'` and the real global key never fired. Fix: probe scoped keys without a string default, fall through to global `t(key, params)`.

Effect: e.g. modules list footer now renders «13 Модули / Предыдущая Следующая». NB: webapps use `client3/lib/vue/dist` (rebuilt via `yarn build:dev` in `client3/lib/vue`); the workspace-root `lib/vue` copy from earlier notes does not exist.

Remaining real gaps (scan reports in `/tmp/i18n-report-v2/`): raw keys shown in UI — compose ~250 (ConnectorSettings 73, ModuleFields Configurator/String 22, WorkflowEditor embed 17, Risk/Factors 14, GenericChart 12, Pages/RAG 11, ...), admin 32 (RuleChain Index 21), workflow 4, privacy 1, reporter 1; plus EN-only keys not in RU (compose 5, admin 8) and `ru==en` untranslated values (compose 838, admin 1302, workflow 226 — includes intentional terms). `label.search` key itself now works.

## Translation gaps fixed (2026-11-21..23)

All of the above gaps closed (scanner `/tmp/i18n-scan2.mjs`, reports `/tmp/i18n-report-v2/`):

- **Missing keys added (ru+en)**: compose ConnectorSettings (`module.yaml connector.*`, 73), ModuleFields String JSON-режим (`field.yaml kind.string.*`), embedded WorkflowEditor (`workflow.yaml` notification/filter/import/editor), Risk factors (`general.yaml riskFactor.*`), RAG (`page.yaml pages.rag.*`), chart metric types (map/calendar/gantt/boxplot/candlestick/gradient), `namespace.import.connection/importData`, ETL, rulechain runs, namespace rag.documents, block variables/aiChat temperature+confidence, admin ruleChain.* (21, `automation.workflows.yaml`), sidebar.density, mfa (new `mfa.yaml`), table (new `table.yaml`), settings list titles, workflow steps value/list/sidebar, reporter builder cancel-button. Fixed broken key `calculateМеткаCount`→`calculateLabelCount` in compose chart.yaml.
- **Code fixes**: privacy `notification:list.load.error` → `notification.list.load.error`; compose Namespace/Edit `notification.namespace.createAppFailed` → `notification.createAppFailed`.
- **D-category (en values inside ru yaml) translated**: workflow 226→4, discovery/one→0, privacy 90→5, reporter 109→2, compose 859→95, admin 1305→88; remainder is intentional (ID/YAML/URL/placeholders/SQL functions/BCC etc). Helper: `/tmp/apply-translations.py` (dotted-key yaml rewriter, quote-preserving; NB it does not handle multi-line folded scalars — left-over continuation lines broke `federation.nodes.yaml`/`internal.yaml`/`system.connections.yaml`, fixed by hand).
- `server/pkg/locale/src/{ru,en}` re-synced from root `locale/` (gitignored build copy for embedded FS); verified served bundles on `:3333/system/locale/...` contain new keys. En locale also filled for every new key.
- Remaining known-untranslated: dynamic keys `form.<prop>.checkbox.label` (admin connection editor checkboxes) — enumerable only at runtime; ~190 legit identical values.

## Block min heights (2026-12-01)

Минимальная высота блоков на страницах compose зависит от типа (specs/003-block-min-height):

- **Таблица** `MIN_ROWS_BY_KIND` (строки сетки, 1 строка = 10 px) и хелперы `minRowsForKind` / `minRowsForBlock` / `defaultRowsForBlock` — в `client3/web/compose/src/lib/block-layout.js`. Диапазон: 5 строк (Automation/RuleChain/...) → 30 (Geometry/RecordGraph/AiChat); тип вне таблицы — глобальный минимум 5 строк (50 px).
- **Применение**: `Grid.vue` ставит per-item `:min-h="minRowsForBlock(block)"` (было константно 5); `Builder.vue` `calculateNewBlockPosition` даёт новому блоку `defaultRowsForBlock` = max(15, минимум) вместо фикс. 15.
- **Override**: `block.style.minHeight` (строка, px) — поле «Минимальная высота» в общем `Configurator.vue`; пусто = дефолт типа. Валидация тихая, на чтении (D7): нечисловое/отрицательное → дефолт типа, < 50 px → 5 строк, иначе ceil(px/10). Покрыт клонированием/экспортом/версиями автоматически (стиль едет в JSON страницы).
- **Существующая геометрия** не клампится при просмотре (FR-007) — минимум применяется только в точках изменения (ресайз/добавление); CSS `min-height` на десктопе не используется (сетка абсолютная → перекрытие соседа).

## ПТО-агент (pnp-pto, 2026-11-28…12-01)

Порт python-системы ПТО (ОКН: комплект ПД → черновик ВОР) на Go + платформу. Стенд test13 (docker-conf/test13, БД test13, namespace `pto`).

- **Архитектура**: HTTP API (`internal/api`, `/kits/*`) + воркер очереди (`internal/worker`: claim → intake (sha256-инвентарь из MinIO) → prep (pdfcpu/pdftoppm/tesseract) → `three.Execute` (роли reader/composer/reviewer) → доставка `three.Body` → зеркало в compose). Очередь `inzh.*` (queue.Migrate, миграции 001–008); журнал платных вызовов `inzh.agent_calls` неизменяем; рестарт-устойчивость: `ResetUnconfirmedCalls` (requested/unknown/failed без raw output) при re-claim.
- **LLM — только через платформу**: шлюз `POST /compose/ai/responses` (`server/compose/rest/ai_responses.go`, Responses-API форма; auth обязателен). Schema-вызовы — `chat.NewClientStructured`: thinking off + Ollama grammar (`format`), схема НЕ дублируется текстом в промпт (экономит ~12k токенов). `OLLAMA_NUM_CTX` (env сервера, test13=45056), `AI_WARMUP_AT_START=false` (опциональный прогрев при старте), `KeepAlive=6ч`. qwen3:8b мусорит, рабочая модель `qwen3.5:latest` (`PTO_AI_MODEL` у агента). Транспорт агента (`internal/llm`) падает с `prompt_truncated`, если usage.input_tokens < 3000 при большом весе запроса (у ollama для grammar-стрима usage иногда невалиден).
- **BatchPolicy** `INZH-PAGE-BATCHES-2026.12-01.1`: pagesPerPart **5** (не 20 из python-референса) — 20-страничная часть (90–150 КБ) не влезает в окно локальной модели; это была НАСТОЯЩАЯ причина всех «ошибок модели» (input ровно 8194 токена, правила с 84-го КБ промпта).
- **Большие таблицы и надёжность трёх ролей** (`internal/three`):
  - `numbered_tables.go` (`prep.ExtractNumberedTableRows`) + `cartogram_legend.go` (`prep.ExtractCartogramLegendRows`) + `numbered_table_facts.go` (`ensureNumberedTableFacts`): геометрический разбор нумерованных таблиц (1..N, N≥3) и легенды картограмм дефектов (`- наименование <число><единица>`, слитно или с пробелом, порядок «левая колонка → правая») через `pdftotext -bbox-layout`. На стр. 131 Жуковского — 19/19 работ ВОР, на стр. 133 («Ведомость ремонтных работ» приямка) — 7/7 **работ** `kind=work` (заголовок «Ведомость ремонтных работ» важнее материальных существительных; `numberedTable` не отбрасывается `IsMaterialName` на чертежах), на стр. 104–108 — 42/42 строки картограмм (включая `83,18 м²` мощения на стр. 108).
  - `composer_groups.go`: `composerRelevantFacts` убирает штампы/`header_info` и параметры без количеств из входа композитора; при >8 фактах композиция идёт чанками по **6** фактов (`composer.three.gNNN`); `partitionEntitiesForFactChunks` закрепляет сущности только за своим чанком, а `scopeComposerGroupContext` сужает `coverage`/`documents`/`pdComments`/`unknowns`/`constraints` до страниц/объектов/сущностей группы (284 КБ → десятки КБ). На шлюзе `outputCap` композитора 8192 токена (как у ревьюера). `mergeComposerOutputs` дедуплицирует строки, убирает денежные (`руб`/`₽`) псевдоработы и нормализует `compositionScope`.
  - `table_rows.go` (`ensureQuantityFactRows`): детерминированно восстанавливает пропущенные моделью табличные строки и чинит неверные привязки/единицы/`operationChoice`/`technologyBasis`; стабильные ID `fact:fNNN` и сущности `hydrated:fact:fNNN` (`kind=work_scope`, значения — десятичные **строки**, иначе `vor.SourceValue` отклоняет float64), привязка `fact:fNNN` к факту — строго по индексу. Разные фасады (`Фасад в Осях …` из `object` или `prepared.pages[].nativeText`) не склеиваются в одну строку. `parseFactQuantity` ищет число с конца statement, включая хвостовое `<число> <единица>` без тире/двоеточия (кроме `мм`/`см`, чтобы ширина дефекта не стала объёмом; не цепляет `1–2 атм` / `СВАО-3М`).
  - `entity_hydrate.go` + `satellites.go` (`ApplyAnswers`/`finalizeParameterAnswers`): гидратация `entity.values.quantity` из statement-фактов до `CompositionResolve`/`NumericReviewResult`; инженерные ответы с числовым `answer` и `parameterBindings` применяются и к существующим, и к синтетическим сущностям (`matched_answer`).
  - `reader_validation.go` (`bindNativeSourceTokens`, `INZH-READER-VALIDATION-2026.11-06.2`): детерминированная привязка пустых `sourceTokens` по страницам `sourceRefs` сущности — точное совпадение `SourceDecimal` и `Unit` в `nativeLines` (либо `ocrLines` confidence 80..100 без конфликта с native, ≤1 якоря на страницу); `vor.NumericReviewResult` остаётся строгим верификатором явных якорей, якоря модели не перезаписываются. `SourceNameContextFacts` вырезает `sourceTokens` из промптов композитора/ревьюера — автопривязка не инвалидирует оплаченные вызовы и не раздувает контекст. Пул читателя захватывает семафор до запуска горутин.
  - Порт-фиксы формул: `formula.CheckRow` сравнивает `Unit(ParameterUnit(...))` (как python `unit(parameter_unit(...))`); `смена`/`мес` → `set` в `formula.Unit` и `MeasurementField`; пустой `technologyNote` (`""`/`"Не указано"`) не требует `technologyBasis`. `MergeReadings`: разные `type`/`revision`/`isCurrent`/`readable` листов **одного `fileId`** — не конфликт идентичности (`readable`/`isCurrent` по ИЛИ, `type`/`revision` — majority-голосование с фильтром мусора `plausibleRevision`; `conflictingReadings` → `blocked_draft` только при разных `fileId` под одним `id`).
  - Ревьюер: пакеты дробятся до **5** строк (`pNNNN.sK`, `reviewerPacketMaxRows`), `PackedData` сужает `clarifications` до сущностей пакета (`scopeClarifications`); пропущенные моделью `ruleChecks` заполняются `pass`, если все `rowChecks`/`entityChecks` пройдены (иначе `needs_review`). `RestorePacket` сравнивает факты через `sameCanonicalNumbers` (JSONB `UseNumber` в `queue.scanAgentCall`), т.к. `1.0` ≠ `1` в каноническом JSON. В recovery ранний выход только при `context[key] == nil`, а не при пустом срезе (`entities: []`, `scopePages: []`). В `providerState`/`providerStateFor` служебные `_pendingEngineeringAnswers`/`readingEvidence` не отправляются модели.
  - **Сверка программных количеств (2026-12-12, `review_reconcile.go`)**: локальная 7B-модель ревьюера часто ставит `needs_review` с самопротиворечивыми причинами («Нарушений не выявлено», «Противоречие статуса insufficient_data») на строки `MEASURED-QUANTITY`, чьи числа уже доказаны `matched_native` (`quantityInputAllowed=true`). `FinishRows` доверяет точному токену источника, если в `reason` нет другого десятичного числа (`reviewCheckDisputesValue`); висячие `questionIds` (ID ограничений/удалённых сущностей) и автозаполненные `ruleChecks` такую строку не блокируют; `internal_check`/`source_note` из `questionReconciliation` считаются закрытыми (открытыми остаются только `needs_engineer`). `CalculateVor` мутирует `row.inputs` в карту — `rowEntityBindings` поддерживает обе формы. Прочее: `NumberedTableEvidenceLines` (`prep`) добавляет точные строки `pdftotext -bbox-layout` в `PageEvidence` (одиночная «1» из `1 шт.` иначе удаляется фильтром `^\d+$` как номер страницы); `matchNamedNativeToken` привязывает `1 шт.` к своей строке таблицы, а `distinctDiscreteOperations` не группирует разные штучные работы как повторный обмер; `ensureQuantityFactRows` отправляет в карантин (`unverified:fact:fNNN` → вопрос инженеру) факты, чьего числа нет на страницах с читаемым текстом, чистит ложные `coveredByNorm`/`consumptionNormId="/norm"` и спекулятивные материалы без входов; `RecoverConstraintApprovalFlags` снимает `requiresApproval` с информационных упоминаний ОКН; `RecoverReviewerQuestionEchoes` убирает дубли вопросов читателя в ответе ревьюера; `RestorePacket`/`PendingPackets` для `completed`-вызовов пересобирают пакет и перевалидируют сохранённый ответ без нового вызова модели. Зеркалирование (`internal/api/api.go`): `pto_job` при завершении получает `progress=100`/`phase=done`, а `mirrorQuestions` пишет в `pto_question` только actionable-вопросы (текст из `missingItem`+`requestedDocumentOrParameter`+`reason`, без `internal_check`). Проверено на test13: Ректорский домик — 32/32 `confirmed`, Жуковский 8с3 — 60/60 `confirmed` (19/19 работ стр. 131), 2 открытых вопроса инженеру (галлюцинации `29,45 м` на стр. 108 и `0 м²` на стр. 136 в PDF отсутствуют).
- **Сверка с ВОР/ЛСР заказчика XLSX (2026-12-12, `internal/xlsx/read.go` + `internal/three/vor_comparison.go`)**: `xlsx.ReadSheets` читает листы XLSX без внешних зависимостей (`SheetGrid`, алиас `stdxml` — в `xlsx.go` есть функция `xml`). Воркер (`loadComparisonFiles`) берёт `.xlsx` из `kits/{kitId}/originals/` в MinIO (в `manifest.files` они не входят — `prep` принимает только PDF/изображения/docx) и передаёт в `ExecuteOptions.ComparisonFiles`. `AttachVorComparison` сопоставляет лист `ВОР` (позиции `N.N[*]`, глобальное жадное назначение пар по схожести названий + синонимы + точное число/единица) и лист `Картограммы дефектов` (заголовок с ≥2 колонками `стр. N`) с итоговыми строками, записывает `row.comparison` и `result.vorComparison` (числа из эталона в расчёт не переносятся). Позиции `*` без строки в ПД помечаются `customer_calculated` (расчёт сметчика). `vor.json` отдаёт `comparison`, блок `PtoVorBase.vue` показывает сводку сверки, список расчётных позиций сметчика и колонку «Сверка с ВОР заказчика». На test13 Жуковский: 26/30 позиций ВОР заказчика совпадают (19 ВОР ПД + 7 приямок), 4 позиции `*` — расчёт сметчика, 42/42 ячеек картограмм совпадают.
- **Recovery-цепочка** (`internal/three/snapshot_recovery.go`, вызывается в AcceptOutput/NormalizeWire до ValidateResponse, всё журналируется в metrics): эхо снапшота/partId (модель копирует соседний хеш), `RecoverFileIDPrefixes` (`#f1`/`@f1` → известный `fileId`), `RecoverEmptyRequiredStrings` **до** `RecoverUnknownRowRefs` (иначе `ruleChecks` ссылаются на удалённые пустые строки → `rule_check_row_unknown`), дубли ruleChecks, покрытие правил (пропущенные → needs_review «не проверено моделью», unknown → drop), висячие rowIds в unknowns/ruleChecks, sourceRefs вне доставленных страниц части (печатные номера листов; элемент без допустимых ссылок отбрасывается), пустые entityId в parameterBindings (grammar Ollama не навязывает minLength), `RecoverDuplicateDocuments` (восстановление `documents[].id` по `fileId`, когда для файла ровно один документ, а модель написала плейсхолдер `doc_0`), `RecoverReaderEnvelope` (оболочка `role`/`partId`/`contractVersion`/`inputSnapshotSha256` и обязательные массивы после обрыва по `num_predict`, снятие пустых `tokenId`, `region: null`, удаление оборванных фактов/сущностей, восстановление пустого `documents` из `data.documents`; `RecoverCoverageToScope` ставит `read`, а не `unreadable`, если факты добрались до последней страницы части). `ResetUnconfirmedCalls` сохраняет обрезанные JSON-объекты (`{...`) для `SalvageTruncatedJSON` и удаляет только `received` без JSON-объекта. Принцип: чинить только детерминированно и консервативно; содержание не выдумывать.
- **Платформенные адаптации очереди**: `kit_id` без UNIQUE (миграция 008, история запусков); `ResetAgentCall` при `three_agent_paid_request_mismatch` на реплее — JSONB-раундтрип меняет каноническую форму чисел (612 vs 612.0), дайджест расходится при идентичном содержимом; локальный вызов бесплатен → сброс+перезапрос вместо стопа. `queue.Prepared` декодирует с UseNumber.
- **UI**: дашборд «Обзор» (метрики + очереди действий), карточка комплекта (этап-бейдж, «Остановка» с issue_text/action_text из каталога `assets/config/stop-codes.json`, блоки PtoVor + PtoActions «Перезапустить/Скачать xlsx»), inbox вопросов, ИИ-расход. Раскладки — 48-колоночная сетка (row 10px), RecordList ≥32 единиц = 5 строк. Провижининг `pnp-pto/compose/apply.mjs`, загрузка комплектов `load-project.mjs` (NFC-имена, манифест с пинами, `PTO_ONLY`/`PTO_JOB_SUFFIX`/`PTO_KITS_JSON`, `comparisonFiles` для эталонных xlsx). Прокси `server/compose/rest/pto_proxy.go` (`/compose/pto/*` → PTO_AGENT_URL, auth) — браузер ходит только через платформу.
- **sdk**: `FilterRecords` = параметр `query=` (DAL-выражения; `filter[]=` REST игнорирует!), строки в одинарных кавычках (двойные DAL отклоняет); `UpdateValues` мержит существующие значения (required-поля валидируются по payload).
- **Ловушки**: `pdfseparate` (poppler) на больших САПР-томах (ПД ТКР5-1.2, 128 МБ) копирует общий граф объектов каталога в каждую страницу — 278 страниц по 127 МБ (~54 минуты CPU, риск ENOSPC на 15-ГБ tmpfs); для PDF ≥16 МБ `splitPagesPDFSeparate` использует `pdftocairo -pdf -f i -l i` (4 потока, ~100 КБ/страница, текст и вектор сохраняются) с fallback-контролем размера для малых файлов; `PTO_WORKER` по умолчанию `true` — контейнер `test13-pto-1` сам обрабатывает очередь (плюс хостовый воркер `:8102`, разводятся DB-лизами); `threeAgentPolicy`/`batchProcessing` требуют `kit.discipline == "ОКН"` (профиль пилота); xlsx не поддержан как геометрический вход пайплайна (pilot_format_not_supported), используется только для сверки; `docker compose restart` НЕ перечитывает .env (нужен up -d); `docker cp` webapp сливает старые бандлы (чистить webapp-assets); GoLand-сервер :3333 держит старый бинарь — «у меня 404» = рестартануть дебаг; locale: файл = namespace (`ptoVor.yaml` → `ptoVor.*`, ключи в block.yaml отдаются как `block.*`). Полный `make ddebug` сервера пересобирает Chrome/libredwg (git clone с GitHub >15 мин) и пакует весь workspace в build context — при правках только Go-сервера быстрее патч-образ за 2 секунды: `cd server && make build`, затем в каталоге с одним бинарём `Dockerfile` (`FROM madnikulin50/pnp-lowcode:2026.09.20` + `COPY lowcode-server /pnp/lowcode-server--linux-amd64`) → `docker build -t madnikulin50/pnp-lowcode:2026.09.20 .` → `docker compose up -d server`. При жадном grammar-декодировании (`temperature=0`) на плотных штампах чертежей модель может зацикливаться на повторении строк фактов до упора в `num_predict` — в `server/pkg/chat/client.go` для schema-вызовов ставится `repeat_penalty=1.1` (`OLLAMA_REPEAT_PENALTY`); усечённые по `num_predict` ответы агент восстанавливает через `SalvageTruncatedJSON` + дедуп `assignmentFacts`.
- **Большие ПД и устойчивость токенов/контекста (2026-12-14, прогон ИССО КЖ1.13 и ТКР5-1.2 на test13)**:
  - `prep/page_reading.go` (`dropGarbledNativeLines`, ключ кэша `lazyocr2`): один битый глиф САПР (`U+FFFD`) больше не стирает все `nativeLines` страницы — отбрасываются только повреждённые строки, чистые числовые остаются для `bindNativeSourceTokens` (`BoundedPage` учитывает `prepText` в `byteLimit`). Иначе все гидратированные количества обнулялись с `source_binding_missing`.
  - Ролевые бюджеты промпта (`execution.go`): `PromptBytesBudget = 88 КБ` (композитор, вывод до 8192), `ReaderReviewerPromptBytesBudget = 104 КБ` (читатель/ревьюер, вывод до 4096 в `ai_responses.go`). Закреплённые `rules` (~43 КБ) + `Instructions("reviewer")` (~7,5 КБ) + `calculationTemplates` (~12,5 КБ) уже занимают ~63 КБ.
  - Пакеты ревьюера на больших ПД (`reviewer_context.go`, `execute.go`): `packedDataByteBudget = 44 КБ` (`trimPackedDataToBudget` по приоритету сокращает глобальные вопросы без привязок → `relatedObjectRows` → непривязанные комментарии/ограничения → вспомогательные блоки → `assignmentFacts` → непривязанные ограничения → `documents[].sourceRefs[:2]`); `capReviewerOriginals(..., 5)` — вспомогательные блоки иначе подтягивают 24–100 страниц оригиналов и ломают проверку `available < len(aids)*512`. Диагностический лог `context_size_limit` / `reviewer_packet_size_limit` печатает расклад размеров.
  - Порядок recovery (`snapshot_recovery.go`): `RecoverSpacedFileIDs` (`" f 1 "` → `"f1"`) вызывается до `RecoverReaderEnvelope`; `RecoverRowCheckCoverage` заполняет пустые `checkedSourceRefs` у `pass` только из `originalPages` (иначе `needs_review`), т.к. `RecoverReviewerForeignRefs` отрабатывает раньше него.
  - Эксплуатация Ollama на test13: стабильная конфигурация — только GPU `192.168.173.78:11434` (`qwen3.5:latest`, `OLLAMA_NUM_CTX=45056`, `AI_RESPONSES_CONCURRENCY=1`, `PTO_READER_PARALLEL=1`, проброс в `docker-conf/test13/docker-compose.yml`). CPU-Ollama (локальная и `.69`) под длительными grammar-вызовами с окном 45k деградируют/зависают (0% CPU или зависание context-shift). При зависании раннера `.78` (`expires_at` в прошлом, процесс в `Stopping...`) — `POST /api/generate {"model":"qwen3.5:latest","keep_alive":0}` и ожидание до ~4 мин (холодная загрузка весов в VRAM после рестарта Ollama — до ~9 мин).
  - **Правило ручных правок `inzh.jobs`**: перед любым `UPDATE` останавливать ВСЕ воркеры (`docker stop test13-pto-1` И хостовый `:8102` — любой из них может перехватить задание!). `Claim` берёт `running`/`delivering` только при `lease_until < now()` (не `IS NULL`) — для немедленного перезапуска ставить `lease_until = now() - interval '1 minute'`.
  - **Фильтрация параметров в ВОР (`table_rows.go`, `entity_hydrate.go`, 2026-12-14)**: читатель часто помечает размеры конструкций как `kind="parameter"` («Ширина габарита: 12,3 м», «сваи диаметром 1,2 м»), но в одностраничных КП (Ректорский домик, где `ExtractNumberedTableRows` даёт 0 строк) с `kind="parameter"` приходят и настоящие работы («Промывка цоколя — 93,00 м²»). Поэтому `parseQuantityFacts` не отбрасывает `parameter` по kind, а пропускает только размерные подписи (`dimParameterRe`: ширина/высота/толщина/длина/диаметр/радиус/размер/схема/габарит/траектория, snake_case-теги вроде `PS_piles`) либо несовпадающие с `fact.work` (`factMatchesWorkLabel` со стеммингом окончаний); `numberedTable=true` и пустой `kind` сохраняются. В Go RE2 `\b` — ASCII-only, для кириллицы нужны `(?:^|[^\p{L}])…(?:$|[^\p{L}])`. `unitFirstQtyRe` имеет границу перед единицей («Том 3.10» ≠ `3.1 м`); `isObjectListNumber` не даёт прочитать «опоры № 1, …, 18п и 19л» как `19 л`. SHA256 документа в `object` (`cleanFactObject`) не становится `objectId` — `fallbackFactObjectID` берёт сущность `kind="object"` (не только `object_info`); точные дубли фактов схлопываются `factDedupKey` внутри `parseQuantityFacts` (индексы `fact:fNNN` согласованы с `hydrateEntityQuantities`).
  - Итог прогона: **РД КЖ1.13** (`isso-3-10-kzh1-13`) — **5/5 строк ВОР `confirmed`** (сваи опор 17п/18п/19п: 50 шт, 65,12 м³, 25 шт, 30,27 м³, 25 шт); **ПД ТКР5-1.2** (`isso-3-10-tkr5-1-2`, 279 стр., 94 части чтения, 447 фактов) — в комплекте только ПД без ведомости объёмов: после фильтрации 15 ложных `parameter`-строк («Создание путепровода», «19 л» и т.п.) остались **2 честные строки `insufficient_data`** + вопросы инженеру о недостающих размерах/РД (`three_agent_partial_result` → статус `review`; пересчёт на сохранённых `agent_calls` занимает ~3 мин без новых вызовов модели).

## Syslog-агент и аналитика в реальном времени (specs/004-syslog-analysis, 2026-12-15)

Стенд **test14** (`docker-conf/test14/`, БД `test14`, порт `28089`): платформа +
single-node Kafka 4.0 (KRaft) + ClickHouse 25.8 + Rust-агент `pnp-syslog`
(пространство `syslog-analysis`, модуль `syslog_events`).

- **Rust-агент** (`pnp-syslog`, НЕ на Go `pnp-agent-sdk`): `rdkafka 0.40`
  (идемпотентный `FutureProducer`, `acks=all`), чтение journald через
  `journalctl --follow -o json --all` (`--lines=0` при первом старте,
  `--after-cursor` при рестарте) с fallback на `/var/log/syslog` (`notify 9`).
  Курсор (`/data/state.json`, атомарный `tmp → fsync → rename`) продвигается
  **только после delivery report ACK Kafka**. Runtime-образ `ubuntu:26.04` с
  пакетом `systemd` (совпадение с systemd 259 хоста Ubuntu 26.04). Статус:
  `GET :8091/healthz` и `GET :8091/status`. Нормализация шаблона
  (`messageTemplate`: `<UUID>`, `<IP>`, `<HEX>`, `<PATH>`, `<NUM>`) — в агенте.
  Локальные тесты: `PATH="$HOME/.local/bin:$PATH" cargo test` (`cmake`
  установлен через `uv tool install cmake`).
- **ClickHouse DAL — грабли**:
  - драйвер требует blank-import в `server/app/store.go` (без него `unknown store type`);
  - wrapper принимает только native-протокол `clickhouse://…:9000/…` (HTTP 8123 не принимает);
  - поля модуля — с `config.dal.encodingStrategy.plain.ident`, текстовые колонки в DDL — только `String` (**не** `LowCardinality(String)`, иначе `ColumnFits` зацикливает `ALTER`);
  - `ColumnFits` в `drivers/clickhouse/dialect.go` расширен совместимостью `uint8`/`uint32` → `float64`/`uint64`;
  - TTL и `ORDER BY (timestamp, hostname, process, id)` задаются явным DDL (`pnp-syslog/compose/clickhouse-ddl.mjs`), авто-DDL их не умеет;
  - поля `messageTemplate` и `cursor` в модуле имеют `kind: Text` (в CH это тот же `String`), потому что `RunXSS` санитизирует `kind: String` как HTML и вырезает плейсхолдеры `<NUM>`/`<IP>`;
  - `config.records.readOnly=true` блокирует Update/Delete в сервисном слое, но НЕ `Create` — kafka-ingest работает.
- **Шифрование DSN DAL-подключений** (принцип IV): `pkg/secrets/dal_connection.go`
  (`EncryptDalConnectionDSN`/`DecryptDalConnectionDSN`/`MaskDalConnectionDSN`/
  `KeepOldDalConnectionPassword`, AAD `corteza:dal-connection:<id>`) подключено в
  `system/service/dal_connection.go` (encrypt на create/update, decrypt внутри
  `dalConnectionReplace`, keep-old при маске/пустом пароле), маска в
  `system/rest/dal_connection.go` `makePayload`; миграция
  `fix_2026_12_15_encryptDalConnectionDSNs` в `upgrade_fixes.go`. NB: `url.Parse`
  отклоняет сырую маску `••••••••` в userinfo — `dsnPassword` кодирует её перед разбором.
  Если процесс стартует на общей БД без `SECRET_FIELD_KEY` (например, GoLand на `test14`),
  нерасшифровываемое внешнее DAL-подключение пропускается с warning в логе (без fallback в
  plaintext и без падения сервера; primary — строго). NB: в `dalConnectionReplace` ошибку
  дешифрования держать в локальной `decErr`, а не в именованном возврате `err` (иначе голый
  `return` вернёт её после `continue`).
- **TOP-N в `record/report`**: `GET …/record/report` принимает `limit` (1..1000)
  и `sort` (`count DESC` / `<metricAlias> ASC|DESC`, белый список в
  `parseReportSort`); `Record.ReportWithOptions` сохраняет совместимость со
  старым `Report`. В UI проброшено через `options.reportLimit`/`reportSort`
  блоков Chart/Metric (`ChartBase.vue`, `MetricBase.vue`, `lib/js` chart/metric
  types + `api-clients/compose.ts`). В `dimensionFunctions` добавлены `MINUTE`/`HOUR`.
- **Оконные аномалии** (`server/anomaly/service/window_{detector,scanner}.go`):
  детекторы `frequency_spike`, `error_spike`, `new_pattern`, `noisy_process`
  (тикер 1 мин рядом с 5-минутным точечным сканером, watermark в `Baseline.state`,
  Welford σ + `minSamples`/`minCount`/`minAbsDelta`, обучение baseline только на
  нормальных окнах, автозакрытие после 3 тихих окон). У `AnomalyFinding`
  добавлена колонка `subject_key` (`SubjectKey`, миграция
  `fix_2026_12_15_extendAnomalyFindingsForWindowSubject`); upsert оконных находок
  по `(ruleID, subjectKey)` со `status IN ('new','acknowledged')`, точечные
  находки (`subjectKey == ""`) — по-прежнему по `(ruleID, recordID)`.
  Ручной запуск: hand-written `POST /namespace/{ns}/anomaly/scan-window`
  (`anomaly/rest/window_scan.go`, без правки `rest.yaml`).
- **Провижининг и проверки**: `pnp-syslog/compose/apply.mjs` (DAL + DDL +
  модуль + 6 графиков + страницы overview/events/anomalies + 4 правила, всё с
  `refreshRate: 5`). Сборка сервера — `docker-conf/test14/build-server-image.sh`
  (NB: Docker из snap не видит `/tmp` хоста — build context создаётся в
  `docker-conf/test14/data/build-*`; бинарник собирается напрямую `go build` в
  temp-файл, т.к. `make build` кладёт его в `server/dist/lowcode-server-<ver>-linux-amd64`).
  E2E: `pnp-syslog/tests/e2e_{ingest,dashboard,anomalies,durability}.mjs`, `load.sh`.
- **Найдено при живом E2E на test14 (2026-12-16)**:
  - миграция колонки `anomaly_findings.subject_key` обязана быть в `fixesPre` (`upgrade_fixes.go`), т.к. `createTablesFromModels` создаёт новые индексы codegen-моделей до `fixesPost`; в Postgres `TypeText{HasDefault:true, DefaultValue:""}` рендерится как `DEFAULT ""` (ошибка `zero-length delimited identifier`), поэтому колонка добавляется как nullable с бэкфиллом `''` (в `auxAnomalyFinding` — `string`);
  - ClickHouse-драйвер: `TypeTimestamp.Encode` конвертирует RFC3339-строки в `time.Time` UTC (ClickHouse не парсит `T`/`Z` в `DateTime64` из текста); `ColumnAdd` — свой `addColumn` без `NOT NULL` и с `Nullable(T)`; QL `INTERVAL n UNIT` → `toInterval<Unit>(n)` (`ql.go`);
  - `kafkaIngest.ReconcileAll` при старте сервера читает `store.SearchComposeModules` + `SearchComposeModuleFields` (у `DefaultModule.Find` `loadNamespace(0)` всегда падает с `invalid or missing namespace ID`); DLQ-модуль использует реальный ID primary-подключения (`primaryConnectionID`), а не `1`, и применяет свои schema alterations;
  - `systemFieldEncoding` модуля `syslog_events` опускает также `namespaceID`, `moduleID`, `meta`; после сохранения модуля `apply.mjs` применяет очередь `POST /system/dal/schema/alterations/apply`;
  - DAL QL экранирует строки ТОЛЬКО обратным слэшем (`\'`, `\\`), НЕ `''` — иначе `pkg/ql` паникует `index out of range [-1]` (`qlQuote` в `window_scanner.go`); относительное окно — `DATE_SUB(NOW(), INTERVAL 1 HOUR)`;
  - в `docker-conf/test14/.env` `HTTP_BASE_URL=/` (полный URL ломает `options.CleanBase` и вешает API на `/http:/...`); `security_opt: no-new-privileges:true` в snap-Docker на Ubuntu 26.04 даёт `exec: operation not permitted` (достаточно `cap_drop: [ALL]`);
  - провижининг без UI-сессии — через `POST /agents/enroll` с `X-Agent-Secret: $AGENT_SHARED_SECRET` (`helpers.mjs mintToken`); `page.moduleID > 0` — только одна record-страница на модуль (`events`), у `overview`/`anomalies` он не задаётся.
  - **Критично для провижининга страниц**: `Public/Pages/View.vue` `prepareBlocks()` сопоставляет `layout.blocks` с `page.blocks` строго по `blockID`. Поэтому при `ensurePage` блокам страницы обязательно присваиваются числовые строковые ID (`withBlockIDs`: `'1'..'N'`), а в `layout.blocks` кладутся ТОЛЬКО `{ blockID, xywh }` с теми же ID (`layoutBlocks`). Если сохранить страницу без `blockID` (сервер назначит свои `31..40`), а раскладку — с пустыми `blockID`, страница в UI будет полностью пустой. `PageUpdate.moduleID` принимает строку (`json:",string"`), `snowflakeJSON` для страниц НЕ применять.
- **Если страницы дашборда пустые в UI (2026-12-17)**:
  - в образе `2026.09.20` был старый webapp-бандл без блока `Anomaly` и `reportLimit`/`reportSort` — `build-server-image.sh` теперь запекает свежий `client3/web/compose/dist` (с очисткой `webapp-assets`); после обновления бандла в браузере нужен hard refresh (Ctrl+Shift+R);
  - `Metric`-блок принимает элементы `{ metricField: 'count', operation: 'count', dimensionField: '', role: 'hero', showLabel: true, valueStyle, drillDown }` (НЕ `field`/`aggregate`);
  - `RecordList.options.fields` — массив объектов `[{ name: '...' }]`, а не строк;
  - в `RecordReport.Fill` (`compose/rest/request/record.go`) нужно явно парсить `limit`/`sort` из query — добавления полей в struct недостаточно;
  - `ensureDLQModule` при перепривязке DLQ-модуля обязан передавать реальный `ns` в `DalModelReplace` (`ModulesToModelSet` разыменовывает `ns.Slug`).
- **Связка GoLand (`:3333`) + Vite dev-сервер (`:8081`)**: DAL-подключения и модели живут в памяти каждого серверного процесса. Для работы GoLand на хосте с инфраструктурой в Docker в `docker-conf/test14/docker-compose.yml` проброшены порты хоста: ClickHouse native `127.0.0.1:19000→9000` (9000 занят MinIO) и Kafka `127.0.0.1:19092→19092` (listener `HOST://127.0.0.1:19092`). Чтобы GoLand автоматически получал `SECRET_FIELD_KEY`/`AGENT_SHARED_SECRET` (без ручного ввода в UI, где пары нужны через `;` без `export`), создан симлинк `bin/.env -> ../docker-conf/test14/.env`: рабочий каталог конфигурации `test14` — `bin/`, Corteza сам вызывает `cli.LoadEnv(".")` при старте и не перезаписывает переменные GoLand (`bin/.gitignore` игнорирует всё). Без `SECRET_FIELD_KEY` GoLand пропускает зашифрованный DSN, и графики показывают `model {<connID> <modID> corteza::compose:module map[]} does not exist`. После рестарта GoLand один раз выполнить:
  `API_BASE=http://127.0.0.1:3333/api CLICKHOUSE_ADDR=127.0.0.1:19000 KAFKA_BROKERS=127.0.0.1:19092 node pnp-syslog/compose/apply.mjs`.
  При переключении обратно на Docker `:28089` запустить `apply.mjs` с адресами по умолчанию (`clickhouse:9000` / `kafka:9092`); `ensureDalConnection` сам обновит DSN (сравнивает DSN без пароля). `apply.mjs` в конце делает smoke-запрос `record/report?limit=1`.
  - **Паника `pkg/dal.(*Datasource).Analyze` (`def_datasource.go:57`) при недоступном ClickHouse**: `dal.ReplaceConnection` намеренно не возвращает ошибку при сбое `connect()` внешнего DAL-подключения (чтобы issue было видно в UI и сервер стартовал), но кладёт в реестр `ConnectionWrap` с `connection == nil`. Проверки `cw == nil` в `bindDatasourceConnections`/`getConnection` этого не ловили → SIGSEGV при первом `record/report` (в т.ч. из фонового `PagesRAGService.StartDailyCrawl` через 1 мин после старта) и `dlv` останавливал весь процесс (`STAT t`, `ptrace_stop`, `:3333` переставал отвечать). Исправлено (2026-12-17): `connectionUnavailableErr` (возвращает причину из `SearchConnectionIssues`) в `bindDatasourceConnections`/`getConnection`, guard `cw.connection == nil` в `Datasource.Analyze`/`init`, guard `c != nil` в `validateModel` и `cIndex[m.ConnectionID]` в `validateNewSensitivityLevels`; в `PagesRAGService` добавлен per-block `recover` (`fetchBlockData`) и Debug-лог ошибок `Report`. Тесты: `pkg/dal/conn_unavailable_test.go`, `compose/service/pages_rag_test.go`. Если GoLand упал под `dlv` — процесс висит в `ptrace_stop`, нужен Stop + повторный Debug в GoLand.
  - **DAL/ClickHouse согласование схемы при живом провижининге (2026-12-17)**:
    - `POST /system/dal/schema/alterations/apply` читает ID **только из query** (`alterationID[]`), JSON-тело игнорируется (`DalSchemaAlterationApply.Fill`) — иначе применяются ВСЕ ожидающие alterations в БД (включая чужой `modelAdd` на primary → `model not found`);
    - `dal.ReplaceConnection` теперь прогревает кэш моделей нового драйвера (`AssertSchemaAlterations` + `CreateModel` для существующих таблиц): иначе новый RDBMS/ClickHouse-драйвер имел пустой `c.models`, а `ReplaceModel`/`ReloadModel` при наличии ожидающих alterations выходили до `UpdateModel` → `model <ident> - (<id>) not loaded`;
    - ClickHouse `information_schema.TableLookup` теперь подгружает `system.data_skipping_indices` — раньше `t.Indexes` всегда был пуст, и каждое сохранение модуля генерировало повторные `indexAdd`;
    - `clickhouse-ddl.mjs` использует `Decimal(15, 3)` для `severity`/`pid` (совпадает с дефолтом `precision: 3` в Number-полях UI, иначе `assertAlterationAttributeAdd` с обратными аргументами `ColumnFits(col, auxCol)` бесконечно просит `attributeReType`);
    - `ensureModule` в `helpers.mjs` мержит `config.dal` глубоко, чтобы не затирать `dal.indexes`, заданные в UI;
    - в GoLand `HTTP_WEBAPP_ENABLED=false`, поэтому API смонтирован в корень (`/compose/...`, `/system/...`), без `/api`; браузер на `:8081` ходит напрямую на `http://localhost:3333` (`window.CortezaAPI` в `public/config.js`), а `apply.mjs` нужно запускать с `API_BASE=http://127.0.0.1:3333` (без `/api`).
  - **Высоты блоков в провижининге**: в `Common/Grid.vue` `row-height = 10px` (`xywh[3]` — в строках по 10 px, `min-h` при просмотре не клампит авторскую высоту). Для дашбордов задавать Metric `h >= 12` (120 px), Chart `h >= 22..28` (220–280 px), RecordList `h >= 32..48`; `h=6`/`h=10` визуально схлопывает блоки (заголовок + `p-2` съедают почти всю высоту).
  - **Drill-down «События» в `AnomalyBase.vue` (2026-12-17)**: синтетический блок для `magnify-page-block` обязательно создавать через `new compose.PageBlockRecordList({...})` (как в `MetricBase.vue`), а не plain-объектом — иначе `RecordListBase.vue` падает на `options.fields.length` / `editFields.map` / `searchableFields.length` из-за отсутствия дефолтов. NB: `?magnifiedBlockID=anomaly-sources-<id>` в URL не восстанавливается после F5 (`Modal.vue` ищет блок только в `page.blocks`), нужно кликнуть кнопку из списка находок повторно.
  - **Переход «События» из Центра аномалий (`Admin/Anomaly/Index.vue`)**: маршрут страницы в Compose — `name: 'page'` с числовым `pageID` (маршрута `namespace.page` НЕТ — `RouterLink` на него роняет рендер `CResourceList` с `No match for ...`). Ссылка строится через `usePageStore` (страница `handle === 'events'` для `moduleID` находки, fallback — любая страница этого модуля) с `query: { filter: sourceFilter }`. `RecordListBase.vue` поддерживает `?filter=<DAL-выражение>` в URL: оборачивает в `(...)` и добавляет через `AND` к `queryToFilter`, показывает dismissible-бейдж (`recordList.urlFilter.*`) и перезапрашивает список при смене параметра.
  - **Проваливание (drill-down) на графиках и метриках (2026-12-17)**: включается `options.drillDown.enabled = true` (`blockID: ''` → модалка с `RecordList`, либо ID RecordList-блока на той же странице → фильтрация на месте). В `ChartBase.vue` `drillDown` значение измерения экранируется через `escapeQlString` (иначе `messageTemplate` с `\`/`'` ломает QL); для модификатора `MINUTE` фильтр `(DATE_FORMAT(timestamp, '%Y-%m-%d %H:%i:00') = '<bucket>')` работает в `record/list`. Если `recordListOptions.fields` пуст — подставляются `timestamp, hostname, process, severityLabel, message` (что есть в модуле), `presort: 'timestamp DESC'`, `perPage: 25`, скрыты Add/Import; то же в `MetricBase.vue`.

## Лицензирование пространств и агентов (specs/010-namespace-agent-licensing)

Офлайн-лицензирование по серийному номеру с привязкой к железу/контейнеру
(Ed25519-подписанный токен `LIC1`, код запроса `LICREQ1`, вендорский CLI
`server/cmd/license-tool`). Режимы `LICENSE_MODE=off|warn|enforce` (дефолт
`off`); коммерческая поставка задаёт `enforce`. Реестр адресов агентов и
проверки US2 (`CheckAgentOperation`/`CheckAgentBaseURL`/`CheckAgentCatalog`/
`PrepareAgentHTTPCall` с выпуском permit `X-License-Lease` = `LICLEASE1`,
HMAC из `LICENSE_LEASE_SECRET`/`AGENT_SHARED_SECRET`) — в `server/pkg/license`
(agent_runtime.go/lease.go/urlmatch.go); провайдер адресов подключается из
`system/service.Initialize` через `license.SetAgentEndpointProvider(aiagent.AgentEndpoints)`.
Прокси ПТО несёт `permitRoundTripper` (выпуск permit после Director на
защищённых путях). UI: Admin → System → Лицензия (5 вкладок), баннер и экран
`license.blocked` в compose. Ловушки: `sqlite.ConnectInMemory` использует
`file::memory:?cache=shared` (одна БД на процесс тестов — выделять уникальные
имена `file:<name>?mode=memory&cache=shared`); chi `r.Use` выполняется до
роутинга (RoutePattern пуст) — middleware пространств классифицирует по пути
(`apiRelativeNamespacePath` режет полный путь `/api/compose/namespace/...` /
`/api/namespace/...` по последнему вхождению `/namespace` — иначе прод-классификация
молча пропускает всё); go через snap сломан — `/snap/go/current/bin/go`; docker —
`/snap/docker/current/bin/docker`. Найдено живым E2E (T079, 2026-12-31): (1) ID-колонки
license-таблиц — только `dal=id|ref:<ресурс>|userref` (`dal=number` рендерит int4,
снежные ID падают с out-of-range; починено `fix_2026_12_31_widenLicenseTablesIdColumns`);
(2) `api.Send` терял `meta.code` обёрнутых `*license.CodeError` — `writeHttpJSON`
(pkg/errors) извлекает код ДО Safe/mask-пересборки и эмитит `{message, meta.code}`,
иначе captureSmallJSON не переписывает 409; (3) compose `accessControl` дообретён
ручным `CanReadLicense` (`access_control_license.go`, НЕ в *.gen.go) — без него
type-assertion в F-фильтре namespace.Find всегда false и админ лицензии не видит
нелицензированные пространства; (4) `SetNamespaceSlot` после коммита делает
синхронный `ReloadSnapshot` (FR-042 — иначе снятие слота видно только после
фонового тика); (5) API не принимает session-cookie (SPA ходит по JWT): для curl-тестов
OAuth2 authorization_code через `GET /auth/oauth2/default-client?redirect_uri=...` →
`POST /auth/oauth2/default-client` (Basic client_id:secret, `grant_type=authorization_code`,
обязателен `redirect_uri`) → `Authorization: Bearer`; session-cookie сервер ставит
с `Path=/auth` (логин POST на `/auth/login`); (6) `container-cgroup-id` в образе с
cgroup v2 недоступен — `request-code` падает `binding_source_unavailable`, рабочий
фолбэк `host/machine-id`, но license-tool требует `-allow-source-warning`
(машин-id контейнера не host-mounted — все контейнеры одного образа делят отпечаток!);
перепроверка привязки идёт фоновым тиком ≤60с с кэшем источника 5 мин — детект
смены/восстановления machine-id занимает до ~5 мин (по спеке). Найдено браузерным
проходом T112 (2027-01-02): (1) в webapp НЕТ `window.Corteza` — API-клиенты висят на
`window.__SystemAPI/__ComposeAPI` (ставит main.js перед mount); обращения вида
`window.Corteza.SystemAPI` молча ломали весь UI лицензирования (пункт меню «Лицензия»
скрыт навсегда, страница пустая) — исправлено на `__SystemAPI` в 5 файлах; (2) scoped
i18n: компоненты с `i18nOptions.namespaces` обязаны звать `$t('licensePage.title')`
(плагет пробует `ns.key`), синтаксис `$t('ns:key')` НЕ поддерживается — сырые ключи в UI;
(3) вкладка «Права агентов» была недостижима (ветка `activeTab==='agents'` без пункта
в `tabs`) + ключи упрятаны в `licensePage.overview.agents.*` по вложенности yaml;
(4) webapp в образе сервера отдаётся из `/pnp/webapp/<app>/` со СТАРЫМ общим
`/pnp/webapp/webapp-assets/` — патч-образы обязаны копировать dist в оба места
(`COPY webapp-admin /pnp/webapp/admin` + `COPY webapp-admin/webapp-assets/ /pnp/webapp/webapp-assets/`,
иначе сервер молча отдаёт старый бандл), а `docker build -q` молча фейлится — собирать
с выводом; (5) кэш метаданных permit агента (`leaseSupport`) обновляется только на
старте сервера и при смене AI-настроек (PATCH `/api/system/settings/` values
`[{name,value}]` триггерит RefreshRemotesNow).
Проверка permit на агентах (`AGENT_LICENSE_REQUIRED=true`): реализовано в `pnp-agent-sdk/license_lease.go` (middleware + probe + fail-fast env + APIError для конверта ошибок платформы) и кастомных роутерах `pnp-cmdb`/`pnp-invest`/`pnp-pto`; SDK-only агенты закрыты штатным mountAPI SDK. Релизный пакет US3 опубликован (2027-01-01): SDK тег `v1.1.0` (GitHub Release) и образы `madnikulin50/pnp-{backup,cmdb,invest,pto,calc-evm,scan-cidr}:1.1.0` — фактические версии и правила совместимости в `docs/agents/compatibility.md`; включать `AGENT_LICENSE_REQUIRED=true` только на образах >= 1.1.0 с совпадающим `AGENT_SHARED_SECRET`.

## ИИ-работники (openspec/changes/add-ai-workers, 2026-12-29…2027-01-02)

Профильные ИИ-эксперты платформы (инженер, сметчик, юрист) + конвейеры + база
знаний документов. Спека: `openspec/changes/add-ai-workers`
(proposal/design/specs/tasks, все 58 задач выполнены, архивировать после
приёмки). Документация администратора: `manual/ru/markdown/modules/devops-guide/pages/ai-workers.md`.

- **Домен** (`server/pkg/aiworker`, не импортирует `system`/`compose`): `Definition`+
  `Gate` (право `call` + список namespace + лицензия) + `Runner` (журнал, бюджет,
  ReadOnly) — файлы `definition.go/access.go/run.go`; инструменты знаний
  (`modules.go` — обёртка допуска по модулям поверх `search_records`,
  `agents.go` — агенты платформы из каталога с двойной лицензионной проверкой
  FR-030, `websearch.go` — SearXNG-провайдер, `datablock.go` — блоки «данные,
  не инструкции», обязательные разделы добавляет система); база знаний
  (`knowledge.go`/`indexer.go`/`documents.go` — разделы `aiworker:<workerID>`
  в общем `data/rag.db`, статусы queued/indexing/ready/error/needs_reindex,
  свип штампа модели, сверка после рестарта); конвейер
  (`pipeline.go`/`pipeline_manager.go` — шаблоны с подстановками
  `{{topic}}/{{instruction}}/{{previous}}/{{steps}}`, синтезатор без
  инструментов, семафор `ai.max-concurrent-pipelines`, отмена, Recover помечает
  прерванные).
- **Лицензирование**: отдельная карта `claims.workers` (ключ = `template_key`
  или `custom`, НЕ handle — `pkg/license`, `CheckWorker`/`AllowsWorkerInList`),
  гранты видны на странице «Лицензия» (`details.workers` в статусе).
- **Системный слой**: сервисы `system/service/ai_worker*.go`, REST
  `system/rest/ai_worker*.go` (работники, конвейеры, журнал `ai-worker-runs`
  неизменяем, `scope=mine|all`, `stats`, `cancel`; документы multipart, маршрута
  скачивания намеренно нет); рантайм собирается в compose
  (`compose/service/ai_worker_runtime.go` — ToolBuilder замыкается на
  compose-инструменты, поэтому wiring живёт там, глобалы — в system/service).
- **Эмбеддинги через пул**: `RouteRequest.NeedsEmbedding` (selector отделяет
  embedding-модели от чатовых), `llmpool.Embedder` (Ollama `/api/embeddings` и
  OpenAI `/v1/embeddings`, failover), настройка `ai.embed-model` (default
  `nomic-embed-text`); при пустом пуле — прежний путь `rag.NewEmbedder(
  chat.EffectiveOllamaURL())` (RAG страниц и документов работников).
- **UI**: админка «ИИ → Работники/Конвейеры/Журнал» (`views/System/AI/*`,
  компоненты `components/AiWorkers/*`, новые namespace `system.ai-workers|
  ai-pipelines|ai-runs` в `admin/src/i18n.js`); compose-чат: переключатель
  «Ассистент/Работник/Конвейер» + «Мои запуски» (опрос 2 с до финального
  статуса) в `Public/Page/AiChat/{WorkerLauncher,MyRuns}.vue`, endpoint
  `GET /compose/namespace/{id}/ai-workers` (только доступные вызывающему).
- **Тесты**: `go test ./pkg/aiworker ./pkg/llmpool` (e2e работника с
  документом и конвейера — `e2e_test.go`, `pipeline_e2e_test.go` с поддельной
  моделью), REST-тесты `system/rest/ai_worker*_test.go`, compose
  `chat_ai_workers_test.go`, MCP `handlers/ai_worker_test.go`; клиент
  `client3/lib/js` (mocha, 224 теста); webapp на **vitest** (`web/admin` и
  `web/compose`, `tests/unit/components/**`; jest-харнесс админки был сломан —
    нет runner'а, заменён на vitest, `@vue/test-utils` v2, стабы b-* требуют
  `renderStubDefaultSlot: true`).
- **Локали**: ключи ru/en на верхнем уровне namespace; серверная копия
  `server/pkg/locale/src/{ru,en}` обновлена руками для изменённых файлов
  (make-таргета синка нет). NB: значения с `: ` кавычковать — иначе yaml ломается.
- **Ловушки**: токены с `workers` старые серверы отвергнут (DisallowUnknownFields)
  — выпускать только обновлённым; загрузка документа требует доступной модели
  эмбеддингов (enqueue отклоняет, иначе status=error с причиной); enforce-режим
  скрывает нелицензированных работников из списков, админ видит с пометкой;
  go через snap сломан — `/snap/go/current/bin/go`.

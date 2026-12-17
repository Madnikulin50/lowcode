---
description: "План задач: Пул Ollama-серверов с балансировкой и управлением"
---

# Tasks: Пул Ollama-серверов с балансировкой и управлением

**Input**: Design documents from `/specs/005-ollama-pool/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: Проект уже содержит тесты (`system/service/vault_test.go`, `pkg/chat/client_test.go`), а конституция II требует зелёных `go test ./...` и `yarn test`. Задачи на тесты включены как обязательные проверки каждой истории (без строгого TDD).

**Organization**: Задачи сгруппированы по пользовательским историям (US1–US5) для независимой реализации и проверки. Источник ограничений полей — `data-model.md` (`LLMServer.*`, `LLMModel.*`).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Можно выполнять параллельно (разные файлы, нет незавершённых зависимостей)
- **[Story]**: Идентификатор пользовательской истории (US1–US5)
- В каждой задаче указан точный путь файла

## Path Conventions

- Backend: `server/...` (модуль `github.com/madnikulin50/lowcode/server`, vendor обязателен)
- API-клиент: `client3/lib/js/src/...`
- Admin UI: `client3/web/admin/src/...`
- Локализация: `locale/{ru,en}/...` и `server/pkg/locale/src/{ru,en}/...`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Подготовка ресурсов codegen и каркаса пакета маршрутизации

- [X] T001 Добавить описания ресурсов `llm-server` (`LLMServer`) и `llm-model` (`LLMModel`) в компонент `System` в `server/codegen/def/system.go` по `data-model.md` (использовать `AttributesFromStruct` по образцу `vault-item`; RBAC-операции `llm-server`: `read`, `create`, `update`, `delete`, `test`; `llm-model`: `read`, `update`)
- [X] T002 Создать структуру типов `LLMServer`, `LLMServerFilter`, `LLMModel`, `LLMModelFilter` в `server/system/types/llm_pool.go` со всеми полями, JSON-тегами (`json:"...,string"` для ID) и схемными тегами `dal=<spec>` через `=` по `data-model.md` §1 (типы снапшотов живут в `pkg/llmpool`, см. T010 — `pkg/llmpool` не импортирует `system/*`)
- [X] T003 Создать каркас пакета `server/pkg/llmpool/` (`doc.go`, `types.go`, `pool.go`, `selector.go`, `health.go`) и тестовую директорию `server/system/service/` (файлы тестов добавляются в фазах историй); убедиться, что `cd server && go build ./pkg/llmpool/...` проходит

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Персистентность, шифрование секретов и типы, без которых нельзя начинать истории

**⚠️ CRITICAL**: Ни одна пользовательская история не начинается до завершения этой фазы

- [X] T004 [P] Реализовать scoped-шифрование токенов серверов `EncryptLLMServer(id uint64, plaintext string)` / `DecryptLLMServer(id uint64, value string)` с AAD `corteza:llm-server:<id>` в `server/pkg/secrets/secrets.go` (по образцу `EncryptVault`/`VaultAAD`) и добавить тест на невозможность переноса шифротекста между ID в `server/pkg/secrets/secrets_test.go` (ограничение `LLMServer.Secret` в `data-model.md`: AES-256-GCM, без fallback в plaintext)
- [X] T005 Запустить `cd server && make codegen` для генерации типов/store-интерфейсов ресурсов `llm-server` и `llm-model`; проверить `git status` и откатить все изменения, не относящиеся к `llm-server`/`llm-model` (конституция III: не запускать `make codegen-legacy`); убедиться, что сгенерированы `server/store/llm_servers.gen.go`, `server/store/llm_models.gen.go`, RBAC-константы `LLMServerRbacResource`/`LLMModelRbacResource` в `server/system/types/`
- [X] T006 Реализовать ручной Store-адаптер `systemLLMServers` в `server/store/adapters/rdbms/system_llm_servers.go` по образцу `server/store/adapters/rdbms/system_vault_items.go`: `CreateLLMServer`, `UpdateLLMServer`, `UpsertLLMServer`, `DeleteLLMServer`, `LookupLLMServerByID`, `LookupLLMServerByHandle`, `LookupLLMServerByURL`, `SearchLLMServers`; учесть частичные уникальные индексы `unique_handle` и `unique_url` с `WHERE deleted_at IS NULL` и constraint-check `checkLLMServerConstraints` (ограничения `LLMServer.Handle`, `LLMServer.URL` в `data-model.md` §1.1)
- [X] T007 Реализовать ручной Store-адаптер `systemLLMModels` в `server/store/adapters/rdbms/system_llm_models.go`: `CreateLLMModel`, `UpdateLLMModel`, `UpsertLLMModel`, `DeleteLLMModel`, `LookupLLMModelByID`, `SearchLLMModels`, `DeleteLLMModelsByServerID` (мягкое удаление при удалении сервера); учесть `unique_server_model(server_id, lower(name)) WHERE deleted_at IS NULL` и фильтры `ServerID`, `Name`, `Enabled` (ограничения `LLMModel.ServerID`, `LLMModel.Name` в `data-model.md` §1.2)
- [X] T008 Зарегистрировать интерфейсы `store.LLMServers` и `store.LLMSModels` вручную в `server/store/adapters/rdbms/rdbms.gen.go` (по образцу секции vault) и убедиться, что `cd server && go build ./store/...` проходит
- [X] T009 [P] Добавить ручные методы проверки прав `CanReadLLMServer`, `CanCreateLLMServer`, `CanUpdateLLMServer`, `CanDeleteLLMServer`, `CanTestLLMServer`, `CanReadLLMModel` (включая альтернативное право `corteza::automation:workflow` `create` для `GET /llm/models` по `contracts/llm-pool-api.md`), `CanUpdateLLMModel` в `server/system/service/access_control.go` и зарегистрировать новые операции в списке `List()` в `server/system/types/access_control.gen.go` (конституция VII: права не расширяются молча)
- [X] T010 [P] Реализовать типы ядра пула в `server/pkg/llmpool/types.go`: `BackendKind` (`ollama`|`openai`), `HealthState` (`unknown`|`healthy`|`unhealthy`|`disabled`), `Capabilities{Structured, Tools, Vision, Embedding bool, ContextWindow int}`, неизменяемые `ServerSnapshot` / `ModelSnapshot` / `Snapshot`, `RouteRequest`, `Candidate`, `Lease`, `RouteEvent` (без промптов и ответов) и типизированные ошибки `ErrNoHealthyServer`, `ErrModelNotInPool`, `ErrCapabilityMismatch`, `ErrPromptContextExceeded` по `contracts/routing.md` §1–3

**Checkpoint**: Фундамент готов — `go build ./...` в `server/` проходит, можно начинать пользовательские истории

---

## Phase 3: User Story 1 — Реестр и управление серверами в пуле (Priority: P1) 🎯 MVP

**Goal**: Администратор регистрирует Ollama/OpenAI-серверы через UI и REST, видит их статус доступности и автоматически обнаруженные модели; изменения применяются без перезапуска платформы

**Independent Test**: Добавить два сервера через Admin → System → AI, проверить корректность статусов и списков моделей, отказ при дублировании URL и `403` для пользователя без прав (сценарии US1 в `quickstart.md`)

### Tests for User Story 1

- [X] T011 [P] [US1] Написать unit-тесты сервиса реестра `server/system/service/llm_pool_test.go` (sqlite in-memory по образцу `vault_test.go`): CRUD, нормализация URL, отклонение дубликата `LLMServer.URL` и `LLMServer.Handle` (FR-009), keep-old при маске/пустом секрете, `clearSecret=true`, ошибка записи секрета без `SECRET_FIELD_KEY`, маскирование наружу, отказ без RBAC-прав
- [X] T012 [P] [US1] Написать unit-тесты health/discovery `server/pkg/llmpool/health_test.go` на `httptest`-заглушках: Ollama `/api/tags` + `/api/show` (capabilities `tools`/`vision`/`thinking`, `*.context_length`), OpenAI `GET /v1/models`, переходы `unknown → healthy → unhealthy → healthy`, сохранение ручных правок `LLMModel.ManualCaps` (ограничения `LLMModel.ManualCaps`, `LLMModel.Discovered`, `LLMModel.LastSeenAt` в `data-model.md` §1.2)

### Implementation for User Story 1

- [X] T013 [US1] Реализовать in-memory снапшот и runtime-состояние в `server/pkg/llmpool/pool.go`: `Pool` с `atomic.Pointer[Snapshot]`, `ApplySnapshot`, `Status`, `ReportFailure`, карта `ServerRuntime` (`Health`, `InFlight`, `TotalCalls`, `TotalErrors`, `ConsecutiveFails`, `CooldownUntil`) по `data-model.md` §2.1; нулевой `Pool` безопасен до первого снапшота
- [X] T014 [US1] Реализовать health-monitor и discovery в `server/pkg/llmpool/health.go`, `server/pkg/llmpool/ollama_probe.go`, `server/pkg/llmpool/openai_probe.go`: периодический цикл (`LLM_POOL_HEALTH_INTERVAL`, default 30s; таймаут 5s), проба `GET /api/tags` + `GET /api/ps` + ленивый `POST /api/show` для Ollama и `GET /v1/models` для OpenAI; обновление `LLMServer.LastCheckedAt` / `LLMServer.LastError` по итогам пробы и upsert обнаруженных моделей через callback (`LLMModel.Discovered=true`, `LLMModel.LastSeenAt=now`) без затирания `LLMModel.ManualCaps`, `LLMModel.FallbackModel` и `LLMModel.Enabled` (ограничения — `data-model.md` §1)
- [X] T015 [US1] Реализовать сервис `LLMPoolService` в `server/system/service/llm_pool.go`: `List`, `FindByID`, `Create`, `Update`, `Delete`, `TestConnection`, `RefreshModels`, `ListModels`, `UpdateModel`, `PublishSnapshot`; валидация полей строго по `data-model.md` §1 (`LLMServer.Handle` — regex `[a-z0-9][a-z0-9_-]*`, длина ≤64, обязателен; `LLMServer.Name` — обязателен, ≤255; `LLMServer.Backend` — `ollama`|`openai`, default `ollama`; `LLMServer.URL` — обязателен, нормализация схемы/порта/trailing slash; `LLMServer.Priority` — default 100; `LLMServer.MaxInFlight`, `LLMServer.MaxPromptBytes`, `LLMServer.NumCtx` — `>= 0`; `LLMModel.ContextWindow` — `>= 0`; `LLMModel.FallbackModel` — ≤255, обнаружение циклов), шифрование `LLMServer.Secret` через `EncryptLLMServer`, маскирование через `secrets.Mask`, запись в actionlog через `server/system/service/llm_pool_actions.go`
- [X] T016 [US1] Написать actionlog-обёртки `server/system/service/llm_pool_actions.go` (hand-written по образцу `vault_actions.go`) для действий `system:llm-server.create|update|delete|test` и `system:llm-model.update` из `contracts/llm-pool-api.md`; в свойствах изменения секрета фиксировать только `secretChanged: bool`
- [X] T017 [US1] Реализовать hand-written REST-обработчики в `server/system/rest/llm_pool.go` и смонтировать `MountLLMPoolRoutes(r)` в защищённой группе `server/system/rest/router.go`: все эндпоинты и форматы ответов из `contracts/llm-pool-api.md` (`GET/POST /llm/servers`, `GET/PUT/DELETE /llm/servers/{id}`, `POST /llm/servers/{id}/test`, `POST /llm/servers/test-draft`, `GET /llm/models`, `PUT /llm/models/{id}`), маппинг `store.ErrNotUnique` → 409, ошибок RBAC → 403
- [X] T018 [P] [US1] Написать REST-тесты `server/system/rest/llm_pool_test.go` (`httptest` + chi + sqlite in-memory по образцу `server/system/rest/vault_test.go`): проверка JSON-форматов, кодов 400/403/404/409 и отсутствия открытого секрета в ответах
- [X] T019 [P] [US1] Добавить hand-written методы `llmPoolServers`, `llmPoolServerCreate`, `llmPoolServerRead`, `llmPoolServerUpdate`, `llmPoolServerDelete`, `llmPoolServerTest`, `llmPoolServerTestDraft`, `llmPoolModels`, `llmPoolModelUpdate` в блок вне генерации `client3/lib/js/src/api-clients/system.ts` (сигнатуры в `contracts/llm-pool-api.md`)
- [X] T020 [US1] Создать компонент `client3/web/admin/src/components/Settings/System/CLlmPoolEditor.vue` (`<script setup>` + Bootstrap 5): таблица серверов (статус-бейдж, URL, backend, priority, модели, кнопки Test / Refresh / Edit / Delete / Add), модалка сервера на нативном `Modal` из `bootstrap` с кнопкой «Проверить соединение» (`test-draft`), модалка редактирования модели (возможности, `contextWindow`, `fallbackModel`, `enabled`); парольное поле токена с placeholder маски и чекбоксом очистки
- [X] T021 [US1] Подключить `CLlmPoolEditor` на странице `client3/web/admin/src/views/System/AI/Index.vue` и добавить i18n-ключи `pool.*` в `locale/ru/corteza-webapp-admin/system.ai.yaml` и `locale/en/corteza-webapp-admin/system.ai.yaml` (конституция VI: синхронно ru+en)
- [X] T022 [US1] Прогнать `cd server && go test ./pkg/llmpool/... ./pkg/secrets/... ./system/...` и `cd client3/lib/js && yarn build:dev`, исправить замечания; убедиться по `quickstart.md` §3 (US1), что реестр работает независимо

**Checkpoint**: US1 завершена — реестр, health-check, discovery, RBAC, REST и UI управления серверами работают автономно

---

## Phase 4: User Story 2 — Автоматическая маршрутизация и балансировка запросов (Priority: P1)

**Goal**: Любой LLM-вызов платформы (чат, MCP, workflow, rule chain, ПТО-шлюз) автоматически выбирает наименее загруженный доступный сервер с нужной моделью с учётом приоритета и прозрачно повторяет безопасные вызовы на другом сервере при сбое

**Independent Test**: Два сервера с одинаковой моделью обслуживают серию вызовов поровну (разница ≤20%, SC-002); остановка одного сервера не прерывает чат и workflow (SC-001) (сценарии US2 в `quickstart.md`)

### Tests for User Story 2

- [X] T023 [P] [US2] Написать unit-тесты селектора `server/pkg/llmpool/selector_test.go`: фильтрация `disabled`/`unhealthy`/`CooldownUntil`/`max_in_flight`, least-loaded → `LLMServer.Priority` → round-robin, переполнение на резервный сервер при достижении `MaxInFlight`, идемпотентность `Lease.Release`, равномерность за 100 вызовов (SC-002), отсутствие утечек `InFlight` при панике/отмене
- [X] T024 [P] [US2] Написать integration-тесты failover в `server/pkg/chat/client_pool_test.go` на двух `httptest`-серверах: повтор при connection refused/502/503/429, запрет повтора после первого чанка стрима, отсутствие повтора при `context.Canceled` и 400, корректное освобождение слота при `io.EOF` и `Close()`, сохранение работы существующих тестов `server/pkg/chat/client_test.go` (`TestPickOllamaBackendLeastInFlight`, `TestNewClientStructuredForPromptRouting`)

### Implementation for User Story 2

- [X] T025 [US2] Реализовать `Selector` и `Pool.Acquire(ctx, req, exclude)` в `server/pkg/llmpool/selector.go` и `server/pkg/llmpool/pool.go` по `contracts/routing.md` §2–3 и `data-model.md` §3: отбор кандидатов по `Enabled`, `Health`, `CooldownUntil`, `MaxInFlight`, наличию модели; сортировка по `InFlight` ↑, `Priority` ↑, round-robin; возврат типизированных ошибок `ErrNoHealthyServer` / `ErrModelNotInPool`; увеличение `InFlight`/`TotalCalls` при выборе
- [X] T026 [US2] Реализовать классификатор ошибок `server/pkg/llmpool/errors.go`: транзиентные (dial/reset/EOF до первого токена, HTTP 429/502/503/504, 404 «model not found»), переполнение контекста (`prompt is longer than the context length`, `exceed_context_size_error`), фатальные/отмена; настройки `LLM_POOL_MAX_ATTEMPTS` (default 3) и `LLM_POOL_COOLDOWN` (default 30s)
- [X] T027 [US2] Переработать `server/pkg/chat/client.go` в пуловый прокси: `Client` хранит `wantModel`, `thinking`, `format`, `numPredict`, `repeatPenalty`; методы `Generate`, `Stream`, `Ask`, `AskWithMessages`, `AskStreamWithMessages` выполняют цикл `Acquire → cachedBackend → вызов → Release(err)` с повторами по `contracts/routing.md` §4; кэш `ollama.ChatModel` ключуется по `(serverID, baseURL, secretHash, model, numCtx)`; слот удерживается до конца генерации/`sr.Close()`
- [X] T028 [US2] Обновить вспомогательные функции `server/pkg/chat/client.go` и `server/pkg/chat/choices.go` по `contracts/routing.md` §5: `DiscoverModels`/`AvailableModels` — объединение моделей по здоровым серверам пула; `ModelSupportsTools` — по снапшоту пула; `IsModelLoaded`/`WarmUp`/`EnsureWarm` — по всем здоровым носителям модели; `ModelChoices` — роли + агрегированный каталог; проверить, что типизированные ошибки пула (`ErrNoHealthyServer`, `ErrModelNotInPool`, `ErrCapabilityMismatch`) превращаются в понятное пользователю SSE-сообщение в `server/compose/service/chat.go`, а не в молчаливый обрыв стрима (SC-006)
- [X] T029 [US2] Перевести `NewClientStructuredForPrompt` в `server/pkg/chat/client.go` на передачу `PromptBytes` в `RouteRequest` вместо жёсткой привязки `newClientOn(..., EffectiveOllamaURL(), ...)` (FR-004, FR-007)
- [X] T030 [US2] Обновить AI Responses-шлюз `server/compose/rest/ai_responses.go`: передавать `MaxOutputTokens` в оценку окна, маппить ошибки пула в понятные HTTP-ответы (`ai_pool_exhausted`/`model_unavailable` — 503, `prompt_context_exceeded` — 400), добавлять `llm_server` (handle) в ответ; масштабировать `aiResponsesSem` под сумму `MaxInFlight` активных серверов, если `AI_RESPONSES_CONCURRENCY` не задан явно (research.md §9)
- [X] T031 [US2] Прогнать `cd server && go test ./pkg/chat/... ./pkg/llmpool/... ./compose/rest/... ./pkg/aiagent/...` и проверить на двух фейковых серверах сценарии US2 из `quickstart.md` (остановка одного сервера не прерывает вызовы)

**Checkpoint**: US1 и US2 завершены — платформа автоматически балансирует нагрузку и переживает отказ сервера без правок потребителей

---

## Phase 5: User Story 3 — Выбор модели по возможностям и fallback-цепочки (Priority: P2)

**Goal**: Поддержка OpenAI-совместимых endpoint'ов (vLLM, LM Studio) наравне с Ollama; маршрутизация с учётом `structured`, `tools`, `vision`, `context_window`, `max_prompt_bytes`; автоматический переход по fallback-цепочке моделей

**Independent Test**: Задать fallback `modelA → modelB`, отключить сервер с `modelA` — вызовы обслуживаются `modelB`; schema-вызов не уходит на сервер с `structured=false`; промпт больше окна выбирает носитель с большим `context_window` или возвращает ошибку до генерации (сценарии US3 в `quickstart.md`)

### Tests for User Story 3

- [X] T032 [P] [US3] Написать unit-тесты OpenAI-адаптера `server/pkg/llmpool/openai_client_test.go`: `POST /v1/chat/completions` (нормализация URL с/без `/v1`, `Authorization: Bearer`), непотоковый JSON-ответ, SSE-стрим с `data: [DONE]` и `stream_options.include_usage`, `tools`/`tool_calls`, `response_format.json_schema`, маппинг ошибок в `schema.Message`/`schema.StreamReader`
- [X] T033 [P] [US3] Написать unit-тесты возможностей и fallback в `server/pkg/llmpool/selector_test.go`: обход цепочки `LLMModel.FallbackModel` с защитой от циклов и лимитом 4 звена, фильтр `Structured`/`NeedsTools`/`NeedsVision`, проверка `PromptBytes + MaxTokens` против `LLMModel.ContextWindow` (с учётом `LLMServer.NumCtx`), выбор сервера с большим окном при `ErrPromptContextExceeded`

### Implementation for User Story 3

- [X] T034 [US3] Реализовать OpenAI-совместимый бэкенд-клиент в `server/pkg/llmpool/openai_client.go` (без новых внешних зависимостей, research.md §6): `Generate` и `Stream` под общий интерфейс бэкенда, сборка `messages`/`tools`/`response_format`/`max_tokens`, разбор SSE-чанков в `eino/schema.Message` (content, reasoning, tool_calls, finish_reason, usage)
- [X] T035 [US3] Интегрировать выбор бэкенда (`ollama` vs `openai`) в фабрику бэкендов `server/pkg/chat/client.go` (кэш по типу бэкенда и параметрам сервера), передавать `NeedsTools`, `NeedsVision` (наличие `schema.Message.Images`/`MultiContent`), `Structured`, `PromptBytes`, `MaxTokens` в `RouteRequest`
- [X] T036 [US3] Реализовать построение fallback-цепочки и проверку окна контекста в `server/pkg/llmpool/selector.go`: обход `LLMModel.FallbackModel` (максимум 4 звена, множество посещённых имён), фильтр только по включённым моделям (`LLMModel.Enabled=true`), `LLMModel.Structured`, `LLMModel.Tools`, `LLMModel.Vision`, `LLMModel.Embedding=false`, `LLMModel.ContextWindow` (оценка токенов промпта `ceil(PromptBytes/3)` + `MaxTokens`), `LLMServer.MaxPromptBytes`, `LLMServer.NumCtx`; признак `Lease.Fallback` и запись `modelRequested`/`modelUsed` в `RouteEvent` (ограничения полей — `data-model.md` §1)
- [X] T037 [US3] Реализовать маршрутизацию `ErrPromptContextExceeded` на носителя с большим `ContextWindow` в цикле повторов `server/pkg/chat/client.go` (если такого нет — возврат исходной ошибки переполнения для сохранения `400 prompt_context_exceeded` в `compose/rest/ai_responses.go`)
- [X] T038 [US3] Дополнить UI `client3/web/admin/src/components/Settings/System/CLlmPoolEditor.vue`: выбор `Backend` (`ollama`/`openai`) в модалке сервера с подсказками по URL и токену, отображение возможностей моделей (бейджи structured/tools/vision, окно контекста), редактирование `fallbackModel` с предупреждением о циклах (`warnings[]` из `PUT /llm/models/{id}`), ключи i18n в `locale/ru/corteza-webapp-admin/system.ai.yaml` и `locale/en/corteza-webapp-admin/system.ai.yaml`
- [X] T039 [US3] Прогнать `cd server && go test ./pkg/llmpool/... ./pkg/chat/...` и проверить сценарии US3 из `quickstart.md` на связке фейковый Ollama + фейковый OpenAI-совместимый сервер

**Checkpoint**: US1–US3 завершены — пул поддерживает разнородные бэкенды, возможности моделей и цепочки резервирования

---

## Phase 6: User Story 4 — Наблюдаемость пула (Priority: P2)

**Goal**: Администратор видит живую загрузку серверов, счётчики вызовов/ошибок/failover и журнал маршрутизации (без содержимого промптов)

**Independent Test**: Выполнить серию вызовов с остановкой одного сервера: на экране и в `GET /llm/status` видны активные вызовы, счётчики по серверам и цепочка событий «выбран сервер → сбой → повтор на другом» (сценарии US4 в `quickstart.md`)

### Tests for User Story 4

- [X] T040 [P] [US4] Написать unit-тест кольцевого буфера событий и агрегации метрик в `server/pkg/llmpool/pool_test.go`: ограничение 200 событиями, корректность `TotalCalls`/`TotalErrors`/`TotalRetriesServed`/`InFlight`, отсутствие гонок (`go test -race`) при параллельных `Acquire`/`Release`/`ApplySnapshot`

### Implementation for User Story 4

- [X] T041 [US4] Реализовать запись `RouteEvent` в кольцевой буфер (ёмкость 200) и метод `Pool.Status() PoolStatus` в `server/pkg/llmpool/pool.go` по `data-model.md` §2.2 и `contracts/llm-pool-api.md` (`GET /llm/status`: `enabledServers`, `healthyServers`, `totalInFlight`, `totals`, `events`)
- [X] T042 [US4] Подключить `GET /llm/status` в `server/system/rest/llm_pool.go` (право `llm-server.read`) и добавить секцию `pool` в `GET /compose/ai/status` в `server/compose/rest/ai_responses.go` (серверы, `inFlight`, `maxInFlight`, загруженные модели, счётчики); добавить метод `llmPoolStatus` в `client3/lib/js/src/api-clients/system.ts`
- [X] T043 [US4] Добавить в `client3/web/admin/src/components/Settings/System/CLlmPoolEditor.vue` панель наблюдаемости: автообновление статуса каждые 5 с (с остановкой при размонтировании), колонки «Активные / Всего / Ошибки», суммарные показатели пула и таблицу последних событий маршрутизации (время, запрошенная → фактическая модель, сервер, попытка, исход, длительность); i18n-ключи ru+en
- [X] T044 [US4] Прогнать `cd server && go test -race ./pkg/llmpool/... ./system/...` и проверить сценарии US4 из `quickstart.md`

**Checkpoint**: US1–US4 завершены — эксплуатация пула прозрачна и наблюдаема

---

## Phase 7: User Story 5 — Миграция с текущей конфигурации (Priority: P3)

**Goal**: Существующая установка с `ai.ollama-url` / `OLLAMA_URL` / `OLLAMA_HOST` / `OLLAMA_URL_2` / `OLLAMA_URL_3` продолжает работать без изменений: при пустом реестре выполняется однократное сидирование

**Independent Test**: На чистой БД с заданными env-переменными серверы появляются в реестре автоматически, LLM-вызовы работают; после добавления серверов через UI env больше не переопределяет пул (сценарии US5 в `quickstart.md`)

### Tests for User Story 5

- [X] T045 [P] [US5] Написать unit-тест сидирования в `server/system/service/llm_pool_seed_test.go`: пустая таблица + `EffectiveOllamaURL` + `OLLAMA_URL_2`/`OLLAMA_MODEL_2` + `OLLAMA_LARGE_PROMPT_BYTES` → создание серверов и начальных моделей по `data-model.md` §4; повторный старт и непустая таблица не дублируют записи и не затирают правки администратора; отсутствие env создаёт `default` на `http://127.0.0.1:11434`

### Implementation for User Story 5

- [X] T046 [US5] Реализовать `SeedFromEnvIfEmpty(ctx)` в `server/system/service/llm_pool.go` и вызвать его при старте в `wireChatAIConfig` / `Activate` в `server/system/service/service.go` (FR-011, FR-014): чтение `chat.EffectiveOllamaURL()`, `OLLAMA_URL_2`/`OLLAMA_MODEL_2`, `OLLAMA_URL_3`/`OLLAMA_MODEL_3`, `OLLAMA_LARGE_PROMPT_BYTES`; создание записей `default`, `env-secondary-2`, `env-secondary-3` (без дублей URL), начальных `LLMModel` для явно заданных `OLLAMA_MODEL_2`/`_3`, первичный discovery и `PublishSnapshot`; при непустой таблице — только `PublishSnapshot` из БД
- [X] T047 [US5] Обновить UI и подсказки совместимости в `client3/web/admin/src/components/Settings/System/CAIModelsEditor.vue` и `client3/web/admin/src/views/System/AI/Index.vue`: поле `ai.ollama-url` помечается как «резервный адрес для пустого пула / RAG-эмбеддингов», при непустом пуле показывается ссылка на блок управления пулом; i18n-ключи ru+en
- [X] T048 [US5] Проверить на тестовой БД сценарии US5 из `quickstart.md` (включая сохранение работоспособности `rag.NewEmbedder(chat.EffectiveOllamaURL(), ...)` в `server/compose/service/service.go`)

**Checkpoint**: US1–US5 завершены — обновление существующих стендов происходит без ручной миграции

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Документация, локализация, quality gates и сквозная валидация

- [X] T049 [P] Синхронизировать добавленные ключи `locale/ru/corteza-webapp-admin/system.ai.yaml` и `locale/en/corteza-webapp-admin/system.ai.yaml` в `server/pkg/locale/src/{ru,en}/` и убедиться, что все `$t('pool.*')` имеют переводы на обоих языках
- [X] T050 [P] Обновить `AGENTS.md` (конституция VIII): раздел про пул LLM-серверов (`pkg/llmpool`, `chat.Client` как прокси, таблицы `system_llm_servers`/`system_llm_models`, env-переменные `LLM_POOL_*`, поведение `ai.ollama-url` и `OLLAMA_URL_2`/`_3`, REST `/system/llm/*`, RBAC, UI в Admin → System → AI, замечание про RAG-embedder)
- [X] T051 [P] Проверить `git status` на предмет побочных изменений codegen (особенно case-коллидирующих дубликатов и перезаписанных legacy-файлов) и убедиться, что в vendor не добавлено новых внешних зависимостей
- [ ] T052 Прогнать полный набор backend-проверок `cd server && go build ./... && go test ./...` (конституция II); убедиться в отсутствии регрессий в `pkg/chat`, `pkg/aiagent`, `automation/...`, `compose/...`, `system/...`
- [X] T053 Прогнать проверки фронтенда: `cd client3/lib/js && yarn build:dev && yarn test` и `cd client3/web/admin && yarn build` (при необходимости пересобрать `client3/lib/vue` через `yarn build:dev`)
- [ ] T054 Пройти все сценарии `specs/005-ollama-pool/quickstart.md` end-to-end (локальный стенд с двумя серверами + проверка соответствия SC-001…SC-006 из `spec.md`)
- [ ] T055 Проверить UI в браузере (Admin → System → AI): открытие/закрытие модалок Bootstrap 5, валидация форм, отображение статусов и событий, переключение языка ru/en без сырых ключей

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: Нет зависимостей — начинается сразу
- **Foundational (Phase 2)**: Зависит от Setup — **блокирует все пользовательские истории** (T001–T003 → T004–T010)
- **US1 (Phase 3, P1)**: Зависит от Foundational. Даёт персистентный реестр, health-check, discovery и UI
- **US2 (Phase 4, P1)**: Зависит от US1 (использует снапшот реестра, модели и health-статусы из T013–T015)
- **US3 (Phase 5, P2)**: Зависит от US2 (расширяет `RouteRequest`, `Selector` и фабрику бэкендов в `chat.Client`)
- **US4 (Phase 6, P2)**: Зависит от US1 и US2 (события маршрутизации и счётчики появляются в `Pool.Acquire`/`Release`; UI строится на `CLlmPoolEditor`)
- **US5 (Phase 7, P3)**: Зависит от US1 и US2 (сидирование публикует снапшот в активный маршрутизатор)
- **Polish (Phase 8)**: Зависит от всех целевых историй

### User Story Dependencies

```text
Setup → Foundational → US1 (P1) → US2 (P1) → US3 (P2) ─┐
                                    │                   ├→ Polish
                                    └──────→ US4 (P2) ──┤
                                    └──────→ US5 (P3) ──┘
```

- **US1 и US2 вместе** образуют ядро ценности (P1): управляемый реестр + автоматическая балансировка и failover.
- **US3, US4, US5** можно вести параллельно разными исполнителями после завершения US2 (при согласовании общих файлов `selector.go` и `CLlmPoolEditor.vue`).

### Within Each User Story

- Сначала тесты (unit/contract/integration), затем модели/селектор, сервис, REST, клиент и UI
- Внутри задач сервисного слоя строго соблюдать ограничения `data-model.md` (`LLMServer.*`, `LLMModel.*`)
- Каждая фаза завершается прогоном проверок и checkpoint-валидацией

### Parallel Opportunities

- Phase 2: T004 (secrets) ‖ T006/T007 (RDBMS-адаптеры после T005) ‖ T009 (RBAC) ‖ T010 (типы пула)
- US1: T011 (service tests) ‖ T012 (health tests); T019 (TS-клиент) ‖ T017/T018 (REST); T020 (UI) после T019
- US2: T023 (selector tests) ‖ T024 (failover tests); T026 (errors) ‖ T028 (catalog/warmup helpers)
- US3: T032 (OpenAI client tests) ‖ T033 (capabilities/fallback tests); T034 (OpenAI client) ‖ T036 (selector)
- После US2: US3, US4 и US5 могут выполняться параллельно разными разработчиками
- Phase 8: T049 (locale) ‖ T050 (AGENTS.md) ‖ T051 (git/vendor audit)

---

## Parallel Example: User Story 2

```text
# Параллельно после завершения US1:
Task: "T023 Написать unit-тесты селектора в server/pkg/llmpool/selector_test.go"
Task: "T024 Написать integration-тесты failover в server/pkg/chat/client_pool_test.go"
Task: "T026 Реализовать классификатор ошибок в server/pkg/llmpool/errors.go"
```

## Parallel Example: User Story 3

```text
# Параллельно после завершения US2:
Task: "T032 Написать unit-тесты OpenAI-адаптера в server/pkg/llmpool/openai_client_test.go"
Task: "T033 Написать unit-тесты возможностей и fallback в server/pkg/llmpool/selector_test.go"
Task: "T034 Реализовать OpenAI-совместимый клиент в server/pkg/llmpool/openai_client.go"
```

---

## Implementation Strategy

### MVP First (User Stories 1 + 2)

1. Выполнить Phase 1: Setup (T001–T003)
2. Выполнить Phase 2: Foundational (T004–T010) — обязательный блокер
3. Выполнить Phase 3: User Story 1 (T011–T022) → **STOP and VALIDATE** (CRUD, health, discovery, UI)
4. Выполнить Phase 4: User Story 2 (T023–T031) → **STOP and VALIDATE** (балансировка, failover в чате и `/ai/responses`)
5. Уже на этом этапе платформа решает главную задачу: единый реестр серверов, автоматическое распределение нагрузки и отказоустойчивость

### Incremental Delivery

1. Setup + Foundational → фундамент готов
2. + US1 → управляемый реестр с UI и автообнаружением моделей
3. + US2 → умная маршрутизация, балансировка и retry без правок потребителей
4. + US3 → OpenAI-совместимые бэкенды, capabilities и fallback-цепочки
5. + US4 → живая наблюдаемость и журнал маршрутизации
6. + US5 → автоматическое сидирование из env для существующих инсталляций
7. Polish → документация, i18n, полные quality gates

---

## Notes

- **[P]** — разные файлы, отсутствие блокирующих зависимостей
- **[US1]–[US5]** — метки трассируемости к пользовательским историям `spec.md`
- Не запускать `make codegen-legacy` (конституция III); ручные Store-методы и ручные методы `api-clients/system.ts` сохранять
- Секреты серверов — только через `pkg/secrets`, наружу только маска (конституция IV)
- Коммиты — по CONTRIBUTING.md (imperative, ≤50 символов в subject), после зелёных проверок затронутых пакетов

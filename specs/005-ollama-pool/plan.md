# Implementation Plan: Пул Ollama-серверов с балансировкой и управлением

**Branch**: `005-ollama-pool` | **Date**: 2026-12-15 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/005-ollama-pool/spec.md`

## Summary

Вводится платформенный реестр LLM-серверов (нативный Ollama и OpenAI-совместимые
endpoint'ы) с хранением в БД, автообнаружением моделей, health-check и
балансировкой по принципу least-loaded с учётом приоритета серверов,
возможностей моделей и fallback-цепочек.

Точкой внедрения становится существующий единый клиент `server/pkg/chat`
(`Client`), через который уже проходят compose-чат, MCP-агенты, automation
workflow/rule chain (`aiagent`) и AI Responses-шлюз `/compose/ai/responses`
(ПТО). `chat.Client` превращается из обёртки над одним `ollama.ChatModel` в
пуловый прокси: на каждый вызов он запрашивает маршрут у нового пакета
`server/pkg/llmpool`, занимает слот сервера, выполняет вызов (Ollama через
существующий eino-клиент, OpenAI-совместимый — через лёгкий внутренний
HTTP/SSE-адаптер без новых внешних зависимостей) и при транзиентном сбое
прозрачно повторяет запрос на следующем подходящем сервере или модели из
fallback-цепочки.

Реестр хранится в двух таблицах (`system_llm_servers`, `system_llm_models`),
управляется через hand-written REST `/system/llm/*` (по образцу vault),
защищён RBAC, секреты доступа шифруются через `pkg/secrets`. При пустой БД
происходит однократное сидирование из `ai.ollama-url` / `OLLAMA_URL` /
`OLLAMA_URL_2` / `OLLAMA_URL_3`. Наблюдаемость и CRUD доступны на экране
Admin → System → AI.

## Technical Context

**Language/Version**: Go 1.25 (`server/`, vendor-каталог), Vue 3 (`<script setup>`) + Vite + Bootstrap 5, TypeScript (`client3/lib/js`)

**Primary Dependencies**: `github.com/cloudwego/eino` (`schema.Message`, `schema.StreamReader`), `github.com/cloudwego/eino-ext/components/model/ollama`, `github.com/eino-contrib/ollama/api`, `go.uber.org/zap`, `github.com/go-chi/chi/v5`, внутренние `pkg/secrets`, `pkg/rbac`, `pkg/actionlog`, `pkg/errors`; новых внешних Go-зависимостей не вводится

**Storage**: PostgreSQL (основная БД платформы; тесты — SQLite in-memory через `store/adapters/rdbms`); таблицы `system_llm_servers` и `system_llm_models` через `make codegen` (`server/codegen/def/system.go`) + ручные Store-адаптеры в `server/store/adapters/rdbms/`; live-состояние (in-flight, счётчики, статус health) — в памяти процесса

**Testing**: `go test ./...` в `server/` (unit: selector, health, retry/failover, OpenAI SSE-клиент; integration: sqlite in-memory store + `httptest` фейковые Ollama/OpenAI серверы; REST: `httptest` по chi-проводке), `yarn build:dev` и `yarn test` в `client3/lib/js`, сборка `client3/web/admin` через Vite

**Target Platform**: Linux server (on-prem / docker-compose стенды, включая test13 с GPU Ollama `192.168.173.78:11434` и CPU-Ollama)

**Project Type**: web-service (Go backend + Vue 3 admin UI + TS API client)

**Performance Goals**: выбор сервера < 1 мс в памяти без обращений к БД на горячем пути; health-check не мешает генерациям; отказ одного сервера добавляет к вызову только время одной неудачной попытки (connect timeout / сброс соединения)

**Constraints**: 0 новых внешних зависимостей; обратная совместимость env-конфигурации и сигнатур `chat.NewClient*`; потребители LLM не меняют код; секреты наружу только маской; long-running генерации (до 90 мин) корректно удерживают слот до `Close()`/`io.EOF`

**Scale/Scope**: 1–50 LLM-серверов, до ~20 моделей на сервер; 5 пользовательских историй, 16 функциональных требований; затрагиваются `server/pkg/chat`, новый `server/pkg/llmpool`, `server/system/{types,service,rest}`, `server/store/adapters/rdbms`, `client3/lib/js`, `client3/web/admin`, `locale/{ru,en}`, `AGENTS.md`

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Принцип | Проверка | Статус |
|---|---|---|
| I. Язык артефактов — русский | `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`, `quickstart.md` — на русском; идентификаторы/ключи i18n — на английском | PASS |
| II. Зелёные сборки и тесты | В quickstart и tasks входят `go test ./...`, `yarn build:dev` + `yarn test` (lib/js), Vite-сборка admin | PASS |
| III. Codegen-дисциплина | Новые ресурсы `llm-server`, `llm-model` — через `make codegen` (def в `server/codegen/def/system.go`); ручные Store-методы в `server/store/adapters/rdbms/` (по образцу `system_vault_items.go`); legacy codegen не запускается; ручные методы в `api-clients/system.ts` вне сгенерированных блоков | PASS |
| IV. Секреты только через `pkg/secrets` | API-токены серверов — AES-256-GCM с AAD `corteza:llm-server:<id>`, без ключей запись падает; наружу только `secrets.Mask`, keep-old при редактировании | PASS |
| V. Коммиты по CONTRIBUTING.md | Учтено при выполнении implement | PASS |
| VI. UI-конвенции Vue 3 | `<script setup>` + Composition API + нативный Bootstrap 5, Pinia/inject, i18n ru+en синхронно (`locale/{ru,en}` + `server/pkg/locale/src`) | PASS |
| VII. Контроль прав и подтверждений | RBAC на `corteza::system:llm-server` (`read`, `create`, `update`, `delete`, `test`) и `corteza::system:llm-model` (`read`, `update`); проверка на сервисе; mutating-действия в UI — только по явному клику | PASS |
| VIII. AGENTS.md — мастер-источник | Раздел про LLM/Ollama, роли, балансировку и новые REST/UI-контракты обновляется в том же изменении | PASS |

## Project Structure

### Documentation (this feature)

```text
specs/005-ollama-pool/
├── plan.md              # Этот файл (/skill:speckit-plan)
├── research.md          # Phase 0: решения и альтернативы
├── data-model.md        # Phase 1: сущности БД, рантайм-состояние, переходы
├── quickstart.md        # Phase 1: сценарии проверки end-to-end
├── contracts/
│   ├── llm-pool-api.md  # Phase 1: REST API и события actionlog
│   └── routing.md       # Phase 1: внутренний контракт chat ↔ llmpool и семантика retry
└── tasks.md             # Phase 2 (/skill:speckit-tasks)
```

### Source Code (repository root)

```text
server/
├── codegen/def/system.go                    # + ресурсы llm-server, llm-model
├── pkg/
│   ├── llmpool/                             # НОВЫЙ пакет: реестр, selector, health, метрики
│   │   ├── types.go                         # Server, Model, Capabilities, RouteRequest, Lease
│   │   ├── pool.go                          # Pool: снапшот реестра, Acquire/Release, метрики
│   │   ├── selector.go                      # least-loaded + priority + capabilities + fallback
│   │   ├── health.go                        # фоновый health-check + discovery моделей
│   │   ├── ollama_probe.go                  # /api/tags, /api/ps, /api/show
│   │   └── openai_probe.go                  # GET /v1/models + OpenAI chat adapter
│   ├── secrets/secrets.go                   # + EncryptLLMServer/DecryptLLMServer (scoped AAD)
│   └── chat/
│       ├── client.go                        # Client → пуловый прокси (retry/failover, per-call Acquire)
│       └── pool_bridge.go                   # мост chat ↔ llmpool (без циклических импортов)
├── store/
│   ├── adapters/rdbms/
│   │   ├── rdbms.gen.go                     # + регистрация Store-интерфейсов (вручную)
│   │   ├── system_llm_servers.go            # ручной Store-адаптер
│   │   └── system_llm_models.go             # ручной Store-адаптер
│   └── llm_servers.gen.go / llm_models.gen.go # сгенерированные интерфейсы Store
├── system/
│   ├── types/llm_pool.go                    # LLMServer, LLMModel + фильтры
│   ├── service/
│   │   ├── llm_pool.go                      # сервис CRUD, RBAC, маскирование, сидирование из env
│   │   ├── llm_pool_actions.go              # actionlog (hand-written)
│   │   └── service.go                       # проводка pool → chat + запуск health-loop
│   └── rest/
│       ├── llm_pool.go                      # hand-written REST /llm/*
│       └── router.go                        # MountLLMPoolRoutes(r)
└── compose/rest/ai_responses.go             # статус пула в /ai/status; конкурентность под пул

client3/
├── lib/js/src/api-clients/system.ts         # hand-written llmPool* методы
└── web/admin/src/
    ├── components/Settings/System/CLlmPoolEditor.vue  # НОВЫЙ: таблица пула, модалки, наблюдаемость
    └── views/System/AI/Index.vue            # подключение CLlmPoolEditor

locale/
├── ru/corteza-webapp-admin/system.ai.yaml   # ключи пула (ru)
└── en/corteza-webapp-admin/system.ai.yaml   # ключи пула (en)
```

**Structure Decision**: Монорепозиторий Corteza. Ядро маршрутизации выносится в
`server/pkg/llmpool` с инверсией зависимости к хранилищу (через провайдер
снапшота), чтобы `server/pkg/chat` не импортировал `system/service` и `store`
(иначе циклический импорт: `system/service` уже импортирует `pkg/chat`).
Персистентность и RBAC живут в `server/system` (как vault), UI — на существующей
странице Admin → System → AI.

## Complexity Tracking

> Нарушений конституции нет; раздел заполнен для фиксации неочевидных решений.

| Решение | Почему так | Отклонённая альтернатива |
|---|---|---|
| Внутренний OpenAI-совместимый адаптер вместо `eino-ext/components/model/openai` | В vendor нет OpenAI-модели eino; подключение `openai-go` тянет десятки новых модулей в vendor. Нам нужен один endpoint `/v1/chat/completions` (JSON + SSE) под уже используемый `schema.Message` | Добавление `eino-ext/components/model/openai` + `go mod vendor` |
| Live-метрики и health в памяти, а не в БД на каждый вызов | Генерации длятся минутами и идут параллельно; запись в БД на каждый чанк/вызов создала бы лишнюю нагрузку и блокировки. Рестарт процесса обнуляет счётчики — как и record cache (AGENTS.md) | Персистентные счётчики в PostgreSQL |

# Implementation Plan: Ночной агент покрытия unit-тестами и контроля падений

**Branch**: `008-nightly-test-agent` (ветка/worktree ещё не созданы на фазе планирования; серверная ветка `lowcode` создаётся от текущего локального `main` HEAD — с коммитами `006` — только по согласию пользователя) | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `specs/008-nightly-test-agent/spec.md`

## Summary

Фича добавляет ночного агента `pnp-testguard` — отдельный внешний Go-репозиторий (`github.com/Madnikulin50/pnp-testguard`, модуль `github.com/madnikulin50/pnp-testguard`, порт `:8110`, Docker-образ `pnp-testguard`, пространство Compose slug `testguard`), который каждую ночь: (1) прогоняет **существующие** unit-тесты всех контуров 15 репозиториев и к утреннему `readyBy` выдаёт детерминированный отчёт «что сломалось» с уведомлениями платформы; (2) систематически обходит непокрытый код и добавляет **проверенные** unit-тесты — только новые файлы и Rust суффикс-модули, никогда не правя production-код.

Ключевые решения (детали — `research.md` D-01…D-17):

- **Персистентная очередь в PostgreSQL** (схема `testguard`, `lib/pq`): `work_items` с leases/`SKIP LOCKED`, advisory leader lock, partial unique index «один активный прогон на пару репо+ветка», распределённые слоты параллелизма `resource_slots`. In-memory fallback отсутствует; без БД — readiness 503.
- **Конфигурация — штатный Compose REST**: цели/контуры/политика редактируются людьми в 10 модулях пространства `testguard` (с ревизиями у конфиг-модулей); агент читает их через сервисный клиент SDK, пишет только служебные RO-поля. Результаты зеркалятся через транзакционный `outbox` в те же модули (без `records.readOnly=true`). UI — только стандартные блоки платформы, 0 кастомного Vue, 0 правок `client3`.
- **Двухфазный конвейер**: фаза A (регрессия) всегда завершается до расхода LLM-бюджета, инкрементально сохраняется и даёт полный отчёт даже при мёртвом LLM; фаза B (покрытие) идёт порциями ≤6 кандидатов round-robin с персистентным курсором `sweep_units` (гарантированный полный обход за много ночей, ≥30% курсорных слотов), динамической верификацией кандидатов в песочнице и неизменными `patch_bundles` (совместные прогоны `PlanNextJointProbes`, выдача `individual_patch_only`, перенос черновиков `adoptDeferredDraftsForScope` между ночами без повторных вызовов LLM).
- **Песочница — собственный stdlib-клиент Docker Engine API** (unix/TLS, кадры 8 байт/16 МиБ): изолированные контейнеры (`CapDrop:[ALL]`, `User 10001:10001`, `ReadonlyRootfs`, лимиты CPU/RAM/PIDs, сеть `none` или per-attempt `Internal:true`), неизменные снимки `work.tar` (online install с `EnableICC:false` без секретов, offline прогон), prewarm `node_modules` только read-only копированием в снимок, self-check `tg-probe`, reaper строго по labels, дисковые пороги.
- **LLM — только через AI-шлюз платформы** `/compose/ai/responses` (пул серверов, балансировка, семафор): одна JSON-схема `{path, content, explanation, skipReason}` (`format.name=testguard_unit_file`), эффективное окно из `numCtx`/`maxPromptBytes` статуса пула (гейт `gatewayPatchApplied` — фаза B блокируется на старом сервере, фаза A работает), консервативный бюджет токенов с резервом в PG (`run_budgets FOR UPDATE`), circuit breaker.
- **Публикация — только явным действием человека**: операция `publish_patch` (`confirmed=true`, персональный токен `NormalUser`, проверки прав через `userClient` RBAC, Vault `Reveal` или `bot_env`), git plumbing (`commit-tree` от зафиксированного SHA), ветка только `nightly-tests/...` (non-force push с `--dry-run`), Draft PR через GitHub REST (GraphQL недоступен — trade-controls), идемпотентность и восстановление после сбоя PR после push. Никакого авто-push/PR/issues ночью, 0 новых chat/MCP-инструментов.
- **5 точечных обратно совместимых правок `lowcode`** (12 файлов, без codegen/`client3`/`vendor`/chat tools): потолок вывода `ai_responses` 12288 (потолки `inzh_*` прежние), `maxPromptBytes`/`numCtx` в статусе пула, узел `service.call` опция `testguard` + `timeoutSec`, **фикс бага `rbac.Access.UnmarshalJSON`** (молча удалял правила при выдаче через REST/UI — воспроизведён запуском), точечные правки `AGENTS.md`.

## Technical Context

**Language/Version**: Go `1.26.0` (`go.mod`; сборка агента и сервера Go 1.26.5, `CGO_ENABLED=0`, `_ "time/tzdata"`); JS ESM Node `24` (`.mjs` провижининг/prewarm на встроенных модулях, без npm-зависимостей); SQL-миграции PostgreSQL. Тестируемые стеки контуров: Go 1.25/1.26.x, mocha/tsx и vitest, Rust 1.89, Node 24 `node:test` (`.mjs`).

**Primary Dependencies**: агент — `github.com/madnikulin50/pnp-agent-sdk v1.0.0`, `github.com/lib/pq v1.10.5`, `github.com/robfig/cron/v3 v3.0.1`; всё остальное — stdlib Go (клиент Docker Engine API поверх `net/http` unix/TLS, `archive/tar`, `go/parser`+`go/ast`+`go/format`, собственный лексер Rust и JS/TS-токен сканер). `replace`-директив в коммитах запрещены. В `lowcode` новых зависимостей 0 (только stdlib). Runner-образы фиксированы digest'ами базовых образов и `runners/images.lock.json`.

**Storage**: PostgreSQL схема `testguard` — 26 таблиц: `runs`, `run_repos`, `run_scopes`, `work_items`, `candidates`, `candidate_files`, `patch_bundles`, `patch_bundle_candidates`, `sweep_cursors`, `sweep_units`, `scope_test_meta`, `scope_test_state`, `failure_items`, `outbox`, `mirror_bindings`, `mirror_attachments`, `prewarm_volumes`, `work_snapshots`, `dep_caches`, `run_budgets`, `llm_calls`, `publications`, `notifications_sent`, `resource_slots`, `schedule_state`, `missed_slots` + строго append-only `audit_events`; volume `/data` агента (bare mirrors, неизменные артефакты `.patch`/`work.tar`/логи до подтверждения заливки). Compose: 10 модулей пространства `testguard` (конфиг в `repositories`/`scopes`/`policies` с ревизиями; зеркала результатов без `records.readOnly=true` и без ревизий на потоковых таблицах); встроенный Vault платформы для git-токенов; GitHub git HTTPS + REST (только публичный API в v1).

**Testing**: `go test` (unit + табличные парсеры/гейты/state machines + интеграционные тесты против реального PostgreSQL в CI и живого Docker для sandbox/smoke — без DSN/docker явный `t.Skip` с причиной); `go vet`; `node --test compose/*.test.mjs` (8 офлайн/mock-файлов провижининга без npm-зависимостей); golden-фикстуры реальных выводов `go test -json`/TAP/vitest JSON/libtest/Node coverage (снятые на стенде **до** написания парсеров); property-тест `aiResponsesOutputCap` совместимости `inzh_*`; Go-тесты сервера (4 целевых пакета + полный `go test ./...`); офлайн/рестарт/безопасность E2E по `quickstart.md`.

**Target Platform**: Linux `amd64`; Docker-контейнеры (учтён snap-Docker Ubuntu 26.04: `group_add` GID сокета, запрет `no-new-privileges` по умолчанию, невидимость `/tmp` хоста — только volumes/tar); внешний агент — контейнер или хост; сервер платформы — существующие бинарники `corteza`.

**Project Type**: внешний продуктовый backend-сервис агента (отдельный репозиторий по конвенции `006`) + минимальные обратно совместимые правки backend `lowcode`.

**Performance Goals**: отчёт фазы A сохраняется к `readyBy` (default `09:00` Europe/Moscow) в ≥95% доступных ночей (SC-003) и инкрементально доступен сразу по мере завершения контуров; readiness/sandbox self-check < 60 с при старте; `check_target` без `smokeSuite` — секунды (дедлайн 180 с с пробным тестом); постановка `run_now`/`cancel_run` < 1 с; LLM-конкурентность default `max_llm_parallel=1` (до 2) с уважением к семафору пула; публикация типично 5–20 с (бюджет синхронного `Call` из узла 115 с, прямой REST до 8 мин).

**Constraints**: конституция I–VIII; публикация только явная человеком (`confirmed=true`, `NormalUser`), никогда авто-push/PR/issues ночью; только новые тестовые файлы и Rust суффикс-модули (0 изменённых байт production/старых тестов, 0 правок манифестов/lock/CI); изоляция песочницы offline, без секретов и docker.sock, проверяемые `Inspect` лимиты, при критическом сбое self-check — падение без fallback на хост; секреты только Vault платформы/`bot_env` секретов деплоя, никогда в PG/argv/URL/логах/публичном PR; LLM только шлюз платформы (внешних ключей у агента нет), потолки `inzh_*` неизменны; работа вне основного дерева `lowcode` (worktree от локального `main` HEAD только с согласия); GitHub GraphQL не используется; без lock-файла `web/compose` — только prewarm и честное `missing_lockfile`.

**Scale/Scope**: стартовый реестр 15 репозиториев (`lowcode` + 13 `pnp-*` + сам `pnp-testguard` с проверкой существования на GitHub), 26 контуров в seed (18 эффективно активных при созданном репо `pnp-testguard`, иначе 17; 8 выключенных/legacy у `lowcode` видны в отчёте); «покрывать все» = персистентный многоночный обход курсором с циклами и ≥30% курсорных слотов в порции, а не всё за одну ночь; дефолтные лимиты ночи `max_candidates_total=120`, `max_llm_calls_total=400`, `max_llm_tokens_total=8_000_000`, мягкий дедлайн покрытия и `finalize_reserve_minutes=30`; покрытие в % — Go и Node `.mjs`, для mocha/vitest/Rust честно `unavailable`; 10 цепочек `RuleChain` и 20 страниц Compose (10 видимых + 10 скрытых карточек).

## Constitution Check

| Принцип | Статус | Обоснование |
|---|---|---|
| I. Артефакты на русском | ✅ PASS | Все `.md` артефакты фичи на русском; код/пути/идентификаторы/сообщения коммитов — английский |
| II. Зелёные тесты/сборки перед коммитом | ✅ PASS | Гейты: `go test ./...` сервера (базовые красные — явный отчёт с доказательством базы), тесты агента с реальным PG в CI, `node --test`, smoke `apply.mjs` обязателен; тесты являются частью задач `tasks.md` |
| III. Codegen-дисциплина | ✅ PASS | Codegen ресурсов `lowcode` не запускается вообще; модули Compose создаются штатным Compose REST API, `rdbms.gen.go` не трогается |
| IV. Секреты только через `pkg/secrets`/Vault | ✅ PASS | git-токены — Vault платформы (`Reveal` под `userToken`, ACL, actionlog) или `bot_env` из секретов деплоя; без plaintext/fallback; `SECRET_FIELD_KEY` только на сервере; `defer clear` токена; `RedactText` в логах/отчётах |
| V. Коммиты по CONTRIBUTING.md | ✅ PASS | Проверка длины subject ≤50/body ≤72 в тесте/скрипте; коммиты `pnp-testguard` и правок `lowcode` — imperative, тело о «что и почему» |
| VI. Vue 3 + BS5 + i18n ru/en | ✅ PASS | 0 кастомного Vue/0 `<b-*>`: UI на штатных блоках платформы; ru/en синхронно через ресурсные переводы БД (`PATCH .../translation`) с CI `locales.test.mjs` (проверяет `ru !== en`); платформенные литералы `RuleChain.options.label`/`Select.text` — данные блока, ресурсно не переводятся (ограничение платформы, см. `provisioning-pages-i18n.md` §5.3), остальные подписи — ru/en |
| VII. RBAC + подтверждения mutating | ✅ PASS | 0 авто-push/issues; `confirmed=true` + `NormalUser` + права `userClient` + `publish_enabled` только ролью `testguard-config-admin`; `grant-rbac.mjs` вне `apply.mjs`, по умолчанию dry-run; чужие права RBAC не расширяются |
| VIII. AGENTS.md мастер-документ | ✅ PASS | `AGENTS.md` правится в том же worktree/изменении: новый раздел «Ночной тест-агент» + точечные исправления проверенных расхождений (`deepseek-v2` → `qwen3:8b`/`CHAT_MODEL`, входной `llm_server` из `/ai/responses` удалён, строка репо `pnp-testguard`) |

Нарушений конституции нет — обоснование исключений (Complexity Tracking) не требуется. Проверка выполнена до Phase 0 и повторно после Phase 1 с учётом синхронизированных контрактов.

## Project Structure

### Documentation (this feature)

```
specs/008-nightly-test-agent/
├── plan.md                        # этот файл
├── spec.md                        # User Stories US1–US4, FR-001…FR-043, SC-001…SC-008
├── research.md                    # сводный индекс решений D-01…D-17
├── research/
│   ├── 00-facts.md                # эмпирические факты репозиториев (тулчейны, тесты, lock-файлы)
│   ├── d-01-d-08.md               # D-01..D-08 (worktree, Sync-модель, схема, песочница, …)
│   ├── d-09-d-11.md               # D-09..D-11 (reaper, sandbox API, LLM-окно)
│   ├── d-12-d-13.md               # D-12..D-13 (публикация, идемпотентность)
│   ├── d-14-d-15.md               # D-14..D-15 (publish flow, аудит)
│   ├── d-16-d-17.md               # D-16..D-17 (Rust суффиксы, JS-гейты)
│   └── 90-smoke-risks.md          # ранние smoke-проверки среды (до парсеров!)
├── data-model.md                  # PG схема testguard (26 таблиц) + state machines §3 + валидация §4
├── data-model-compose.md          # 10 модулей Compose + правила типов/дефолтов
├── quickstart.md                  # runbook стенда + E2E-сценарии US1–US4
├── checklists/requirements.md     # чек-лист требований (полон, 0 открытых уточнений)
├── contracts/
│   ├── agent-operations.md        # HTTP/Sync операции агента (5 операций + publish_patch)
│   ├── ai-gateway.md              # схемы testguard_unit_file/testguard_failure_hypothesis, окно, бюджет
│   ├── patch-policy-gates.md      # статические гейты, repair, закрытый словарь outcome_code §9
│   ├── patch-build-joint.md       # assertPureAdditionsPatch, PlanNextJointProbes, individual_patch_only
│   ├── platform-changes.md        # 5 правок lowcode (12 файлов) + проверки
│   ├── provisioning-ui.md         # helpers/fields/seed, 15 целей, 26 контуров, офлайн-тесты
│   ├── provisioning-pages-i18n.md # 20 страниц, 10 цепочек RuleChain, PATCH .../translation, smoke A/B
│   ├── provisioning-rbac-smoke.md # RBAC-правила 4 ролей, grant-rbac.mjs, smoke apply.mjs
│   ├── rbac-audit-secrets.md      # серверные проверки прав, Vault Reveal, audit_events, retention
│   ├── runners-and-gates.md       # общие правила раннеров/гейтов
│   ├── runners-go-rust.md         # Go/Rust профили, парсеры, покрытие
│   ├── runners-js-node.md         # mocha/vitest/node:test профили, TAP-дерево, node_builtin_cov
│   └── sandbox-docker.md          # Docker Engine API stdlib, сети, tg-probe, reaper, work.tar
└── tasks.md                       # создаётся командой /skill:speckit-tasks следующим шагом
```

### Source Code (repository root)

**(A) Новый внешний репозиторий `pnp-testguard`** (рабочий клон `/home/maxim/work/pnp/pnp-testguard`; создаётся с согласия пользователя):

```
pnp-testguard/
├── main.go                          # wiring: config, HTTP :8110, воркеры
├── go.mod                           # go 1.26.0; pnp-agent-sdk v1.0.0, lib/pq, robfig/cron/v3
├── Dockerfile                       # non-root 10001, git + ca-certificates
├── Makefile                         # build/test/vet/migrate/smoke
├── README.md                        # назначение, env, эксплуатация
├── .env.example                     # все env с комментариями (без значений секретов)
├── .gitignore                       # compose/applied.json, .env, dist/
├── .run/                            # GoLand run configurations
├── .vscode/launch.json              # VSCode debug
├── .github/workflows/
│   ├── test.yml                     # go build/vet/test (сервис PostgreSQL) + node --test
│   └── release.yml                  # образы по тегу vX.Y.Z → X.Y.Z и :latest
├── internal/
│   ├── api/                         # HTTP /api/v1/*, SyncBackend/Backend, safeMsg ≤440 байт
│   ├── authn/                       # resolveUser (oauth2/info + /system/users/{sub})
│   ├── model/                       # доменные типы + outcome.go (закрытый словарь кодов)
│   ├── platform/                    # composeBase/systemBase автодетект, DoJSON, userClient
│   ├── queue/                       # пул PG, leases, SKIP LOCKED, leader lock, resource_slots
│   │   └── migrations/              //go:embed *.sql (26 таблиц + индексы)
│   ├── configsync/                  # реестр целей/контуров/политики из Compose + валидация
│   ├── scheduler/                   # cron/tz/DST/catch-up, schedule_state
│   ├── gitmirror/                   # bare mirrors, askpass без утечек, git archive
│   ├── sandbox/                     # оркестрация попыток, work.tar снимки, reaper, диск
│   │   └── dockerapi/               # stdlib клиент Docker Engine API
│   ├── tgprobe/                     # образ-пробник: fs/egress/loopback/limits self-check
│   ├── rustlex/                     # лексер Rust (raw strings, вложенные /* */)
│   ├── jslex/                       # JS/TS токен сканер (template literals, regex)
│   ├── runner/                      # профили/пресеты, argv, парсеры результатов (golden-тесты)
│   ├── policy/                      # RunStaticGates, choosePackageClause, secretscan
│   ├── unitctx/                     # контекст генерации, allowedTestImports, UNTRUSTED_SOURCE
│   ├── prompt/                      # сборка промптов, сокращение контекста
│   ├── llm/                         # шлюз /compose/ai/responses, бюджет, circuit breaker, salvage
│   ├── orchestrator/                # фазы A/B, flaky/novelty, retry_failed/cancel/run_now
│   ├── patchbuild/                  # Build, assertPureAdditionsPatch, round-trip
│   ├── mirror/                      # outbox publisher, mirror_bindings/attachments, latest_summary
│   ├── outbox/                      # транзакционный outbox (бакетированные воркеры)
│   ├── notify/                      # уведомления платформы, notifications_sent
│   ├── publish/                     # git plumbing, REST Draft PR, идемпотентность
│   ├── audit/                       # append-only audit_events, RedactText, grep-гарантия
│   ├── retention/                   # cleaner (не трогает активные/outbox/незалитые)
│   └── logx/                        # redact, head+tail, gzip-артефакты
├── runners/
│   ├── Dockerfile.go_base|go_pto|go_stroy|node_lowcode|node_base|rust_test
│   ├── probe/main.go                # tg-probe (образ-бинарь /usr/local/bin/tg-probe)
│   ├── build.sh                     # сборка 6 flavor → images.lock.json
│   ├── verify-images.sh             # ImageInspect ID == lock, версии, tesseract langs
│   └── prepare-web-compose-cache.mjs# prewarm volume web/compose (label prewarm_hash)
└── compose/                         # провижининг пространства testguard (Node 24 ESM, без npm-зависимостей)
    ├── helpers.mjs                  # api()/composeBase/qlString/parseValues/setOf (без секретов в argv)
    ├── fields.mjs                   # 10 модулей, поля, readOnlyFields, ревизии у конфиг-модулей
    ├── locales.mjs                  # PATCH .../translation ru/en (модули/поля/страницы/блоки/метрики)
    ├── pages.mjs                    # 20 страниц, withBlockIDs/layoutBlocks, метрики дашборда
    ├── chains.mjs                   # 10 цепочек RuleChain (service.call testguard, timeoutSec)
    ├── seed.mjs                     # 15 целей/26 контуров (существующие записи не обновляет)
    ├── rbac-rules.mjs               # 4 роли: viewer/operator/publisher/config-admin (10/12/11/18 правил)
    ├── grant-rbac.mjs               # dry-run по умолчанию; APPLY_RBAC=1 — запись; члены не удаляет
    ├── apply.mjs                    # оркестратор + smoke (каталог узлов, query/sort, 8 record/report)
    ├── helpers.test.mjs             # офлайн-тесты helpers (8 файлов *.test.mjs всего)
    ├── fields.test.mjs
    ├── locales.test.mjs
    ├── pages.test.mjs
    ├── chains.test.mjs
    ├── seed.test.mjs
    ├── grant-rbac.test.mjs
    └── archive.test.mjs             # архитектурные grep-тесты (нет psql/auth_oa2tokens в .mjs и пр.)
```

**(B) Правки `lowcode`** (worktree `/home/maxim/work/lowcode-testguard-worktree`, от локального `main` HEAD; ровно 12 файлов по `contracts/platform-changes.md`):

```
lowcode:server/compose/rest/ai_responses.go            # чистый aiResponsesOutputCap + константа 12288
lowcode:server/compose/rest/ai_responses_test.go       # новый (property-тест inzh_*)
lowcode:server/pkg/llmpool/types.go                    # ServerStatus += maxPromptBytes, numCtx
lowcode:server/pkg/llmpool/pool.go                     # копирование полей в Status()
lowcode:server/pkg/llmpool/status_fields_test.go       # новый
lowcode:server/compose/rest/rulechain_agent_nodes.go   # service.call += testguard, timeoutSec
lowcode:server/pkg/rulesgo/component_exec.go           # defaultAgentURL += testguard, componentExecTimeout
lowcode:server/pkg/rulesgo/component_exec_testguard_test.go  # новый
lowcode:server/compose/rest/rulechain_testguard_node_test.go # новый
lowcode:server/pkg/rbac/permissions.go                 # фикс Access.UnmarshalJSON (allow→Inherit)
lowcode:server/pkg/rbac/access_json_test.go            # новый
lowcode:AGENTS.md                                      # раздел агента + точечные исправления
```

**Structure Decision**: внешний репо — по конвенции `006` (агенты вынесены из монорепы; SDK по semver-тегу); `compose/` самодостаточен (ESM на встроенных модулях Node 24, 0 npm-зависимостей, офлайн-тесты `node --test`); серверные правки изолированы в worktree от локального `main`, чтобы не смешиваться с параллельными сессиями основного каталога; UI — стандартные блоки платформы вместо правок `client3` (принцип VI, 0 кастомного Vue).

## Порядок реализации и ключевые артефакты

1. **Согласие пользователя** → worktree `lowcode` от локального `main` HEAD; серверные 5 правок (12 файлов) с тестами + `AGENTS.md` в том же изменении.
2. **Каркас `pnp-testguard`**: `go.mod`, Makefile, Dockerfile, `.run`/`.vscode`/`.env.example`, CI `test.yml`/`release.yml`; runner-образы + smoke песочницы по `research/90-smoke-risks.md` (Docker API framing/limits, сети `none`/`Internal` + `tg-probe`, `EnableICC:false` online install без секретов, golden-фикстуры выводов раннеров **до** парсеров).
3. **Ядро**: миграции PG (26 таблиц) + очередь/leases/leader lock/`resource_slots`; `configsync` и валидация; `gitmirror` (askpass без утечек); профили и парсеры/покрытие; sandbox + `work.tar`; лексеры и статические гейты (`choosePackageClause`); `llm`-шлюз (бюджет/окно/backoff/`gatewayPatchApplied`).
4. **Конвейер**: оркестратор фаз A/B (US1 — самостоятельный MVP), flaky/novelty, курсор и порции, `patchbuild` + `PlanNextJointProbes` + `individual_patch_only`, `adoptDeferredDrafts`, отчёт и `computeFinalRunStatus`.
5. **Платформа**: outbox/зеркала/File и `latest_summary`, уведомления `record`, публикация (git plumbing/REST PR), RBAC/аудит/retention/scheduler (cron/DST/catch-up), `Sync` операции и `safeMsg`.
6. **Провижининг `compose/`** (весь, одной поставкой в US1): модули/страницы/цепочки/локали/seed/`grant-rbac` + офлайн-тесты; живой `apply.mjs` на стенде.
7. **Полный E2E** по `quickstart.md` (SC-001…SC-008), финальные `go test`/`node --test`/сборки. Коммиты, создание GitHub-репо `pnp-testguard`, публикация образов и внешние git-операции — только с явного согласия пользователя.

Ключевые артефакты-первоисточники: `spec.md` (требования), `research.md` + `research/*` (решения D-01…D-17), `data-model.md`/`data-model-compose.md` (схемы), `contracts/*` (контракты), `quickstart.md` (проверка). Задачи — в `tasks.md` (генерируется `/skill:speckit-tasks`).

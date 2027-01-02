# Quickstart: ночной агент покрытия unit-тестами (`pnp-testguard`)

Runbook проверки фичи `008-nightly-test-agent` на тестовом стенде. Дополняет `plan.md` и `contracts/*`: здесь — только последовательность действий, ожидаемые результаты и привязка к сценариям приёмки. Архитектурные решения — в `research.md`, схемы данных — в `data-model.md`/`data-model-compose.md`.

## 1. Что проверяем

| Сценарий | Где описан | Что подтверждаем |
|---|---|---|
| SC-001…SC-003 (US1, P1) | `spec.md` US1 | Ночной прогон существующих тестов всех контуров → инкрементальный отчёт к `readyBy` → уведомление «что сломалось» |
| SC-004…SC-006 (US2, P1) | `spec.md` US2 | Генерация проверенных unit-тестов порциями, полный обход курсором за много ночей |
| SC-003/SC-006/SC-007 (US3, P2) | `spec.md` US3 | Расписание/cron/DST/догон, бюджеты, рестарты, изоляция песочницы |
| SC-007/SC-008 (US4, P2) | `spec.md` US4 | Только подтверждаемая человеком публикация, RBAC, аудит, 0 авто-push |

## 2. Предусловия стенда и секреты

**Сервер платформы** (Docker-стенд или GoLand `:3333` при `HTTP_WEBAPP_ENABLED=false` — API тогда в корне `http://127.0.0.1:3333`, без `/api`):

- заданы `AGENT_SHARED_SECRET` (для `POST <origin>/agents/enroll`) и `SECRET_FIELD_KEY` (или `SECRET_FIELD_KEYS`) — нужны **серверу** для шифрования Vault (`pkg/secrets`, AES-256-GCM). Без `SECRET_FIELD_KEY` создание/раскрытие Vault-секретов падает с честной ошибкой, fallback в plaintext отсутствует (принцип IV конституции);
- `TESTGUARD_AGENT_URL` — адрес агента **глазами сервера** (например `http://testguard:8110/api`) — для `fetchLiveAgentNodeTypes` в `rulechain_agent_nodes.go` и `defaultAgentURL` в `rulesgo`;
- LLM-пул включён (Admin → System → AI), есть модель с `structured=true`. Проверка после правок сервера:
  `curl -s -H "Authorization: Bearer $TOKEN" "$API_BASE/compose/ai/status"` — в `pool.servers[]` появились `maxPromptBytes` и `numCtx`, в `pool.models[]` — literal имени модели для `preferred_models`.

**В контейнер агента `SECRET_FIELD_KEY` НЕ передаётся** — Vault `Reveal` выполняет платформа (и пишет `system:vault.reveal` в actionlog); агент получает открытый git-токен только в память на время `publish_patch` (сразу в `GIT_ASKPASS` `cmd.Env`, `defer clear`).

**Агент**:

- PostgreSQL DSN `TESTGUARD_PG_DSN` — тестовая БД стенда, роль с правами DDL/DML на схему `testguard`. Без БД readiness отдаёт 503, in-memory fallback отсутствует;
- Docker: unix-socket `/var/run/docker.sock` (с `group_add: <GID>` из `stat -c %g /var/run/docker.sock`) или выделенный docker-хост по TLS (`DOCKER_HOST=tcp://…`, только TLS — `sandbox-docker.md`). Особенности snap-Docker: не видит `/tmp` хоста (build context — в `~/work/…` или `docker-conf/<стенд>/data/build-*`), `TESTGUARD_NO_NEW_PRIVILEGES=off` по умолчанию (`no-new-privileges:true` ломает `exec`);
- свободен порт `:8110` (`ss -ltn | grep ':8110'`);
- локальный Go (`/snap/bin/go` подходит) и Node 24 для тестов провижининга.

**Безопасность E2E публикаций**: никогда не публиковать в рабочие `Madnikulin50/*`. Для US4 завести отдельный тестовый репозиторий/форк (создание — только с согласия пользователя) и дать ему `publish_enabled=true`; у всех 15 seed-целей `publish_enabled=false`.

## 3. Шаг 0 — git-организация (только с согласия пользователя)

- Внешний репозиторий агента: `github.com/Madnikulin50/pnp-testguard`, рабочий клон `/home/maxim/work/pnp/pnp-testguard` (чужие клоны `pnp-*` не трогать). `replace`-директив в закоммиченном `go.mod` запрещены; зависимости: `pnp-agent-sdk v1.0.0`, `lib/pq v1.10.5`, `robfig/cron/v3 v3.0.1`. Создание репо на GitHub — внешнее действие; если отказ — локальная разработка и тесты продолжаются, цель `pnp-testguard` в seed остаётся `enabled=false`.
- Серверные правки `lowcode` — строго в отдельном worktree от **локального** `main` HEAD (репозиторий опережает `origin/main` на коммиты `006`, в `origin/main` каталог `agents/` ещё есть — базироваться только на локальном `main`!):
  `cd /home/maxim/work/lowcode && git worktree add /home/maxim/work/lowcode-testguard-worktree -b 008-nightly-test-agent main`.
  Основное дерево не переключается, параллельные сессии не задеты.

## 4. Шаг 1 — правки `lowcode`, тесты, перезапуск сервера

Внести **5 групп правок** (ровно 12 файлов, список — `contracts/platform-changes.md`):

1. `server/compose/rest/ai_responses.go` — чистый `aiResponsesOutputCap(req)` + константа 12288 (потолки `inzh_*` прежние);
2. `server/compose/rest/ai_responses_test.go` (новый, property-тест эквивалентности на `inzh_*`);
3. `server/pkg/llmpool/types.go` — `ServerStatus` += `maxPromptBytes`, `numCtx` (без `omitempty`);
4. `server/pkg/llmpool/pool.go` — копирование полей в `Status()`;
5. `server/pkg/llmpool/status_fields_test.go` (новый);
6. `server/compose/rest/rulechain_agent_nodes.go` — `service.call` += опция `testguard`, поле `timeoutSec`, `fetchLiveAgentNodes` читает `TESTGUARD_AGENT_URL`;
7. `server/pkg/rulesgo/component_exec.go` — `defaultAgentURL` += `testguard`, `timeoutSec` в cfg, чистый `componentExecTimeout`;
8. `server/pkg/rulesgo/component_exec_testguard_test.go` (новый);
9. `server/compose/rest/rulechain_testguard_node_test.go` (новый);
10. `server/pkg/rbac/permissions.go` — **фикс бага `Access.UnmarshalJSON`** (старый код молча превращал `access:"allow"` в `Inherit`, удаляя правило при выдаче через REST/UI — воспроизведено запуском на `rbac.Rule`);
11. `server/pkg/rbac/access_json_test.go` (новый);
12. `AGENTS.md` — default model `qwen3:8b` (`CHAT_MODEL`, `server/pkg/chat/settings.go`), убрать несуществующий входной `llm_server` из `/ai/responses`, строка репо `pnp-testguard`, раздел «Ночной тест-агент».

Проверки в worktree:

```bash
cd /home/maxim/work/lowcode-testguard-worktree/server
go build ./cmd/corteza
go test -count=1 ./compose/rest/... ./pkg/llmpool/... ./pkg/rulesgo/... ./pkg/rbac/...
go vet ./compose/rest/... ./pkg/llmpool/... ./pkg/rulesgo/... ./pkg/rbac/...
go test -count=1 ./...   # базовые красные на чистом main — явный отчёт по конституции II
git status --short        # без vendor/go.mod/codegen-побочек
git diff --check
```

Сборка бинаря для стенда — в каталог, видимый docker-демону (не `/tmp` при snap-Docker). Быстрый патч-образ: `Dockerfile` (`FROM madnikulin50/pnp-lowcode:2026.09.20` + `COPY lowcode-server /pnp/lowcode-server--linux-amd64`) → `docker build …` → `docker compose up -d server` (**не `restart`** — он не перечитывает `.env`). Для GoLand — Stop + повторный Debug (под `dlv` процесс может остаться в `ptrace_stop`).

Smoke платформы **до** `apply.mjs`:
- `GET <API>/compose/ai/status` → `maxPromptBytes`/`numCtx` в `pool.servers[]`;
- `GET <API>/compose/admin/rulechain/nodes` → у `service.call` есть опция `testguard` и поле `timeoutSec`.

## 5. Шаг 2 — агент и runner-образы

```bash
cd /home/maxim/work/pnp/pnp-testguard
go build ./... && go vet ./... && go test ./...
# интеграционные тесты очереди/аренд/slots требуют TEST_PG_DSN на реальный PostgreSQL;
# без DSN — явный t.Skip с причиной (никаких молчаливых пропусков)
node --test compose/*.test.mjs        # 8 офлайн/mock-файлов провижининга
```

Runner-образы: `bash runners/build.sh` → `runners/images.lock.json` (6 flavor: `go_base` Go 1.26.5, `go_pto`, `go_stroy`, `node_lowcode` Node 24 + yarn 1.22.22, `node_base`, `rust_test` Rust 1.89 + `tg-probe`). Проверка: `bash runners/verify-images.sh` — локальные `ImageInspect` ID совпадают с lock-файлом (ночью pull не делается), `tesseract --list-langs` знает `eng`/`rus` в pto/stroy.

Prewarm `web/compose` (нет lock-файла): `node runners/prepare-web-compose-cache.mjs` (один раз и при смене `package.json`; volume с label `prewarm_hash=<sha256(package.json)[:16]>`; `--prune-old` — явная очистка старых). Агент монтирует prewarm-том `ReadOnly` **только** в коротком offline-контейнере копирования `cp -a /prewarm/data/node_modules` → `work.tar` снимка. Без prewarm контур `web-compose` честно даёт `infra_unavailable` `dependency_cache_missing` (смена хеша — `dependency_cache_stale`) и предупреждение `missing_lockfile` в отчёте. Smoke обоих кодов — через реальный запуск или `check_target`.

## 6. Шаг 3 — env агента и запуск

| Env | Назначение |
|---|---|
| `TESTGUARD_PG_DSN` | обязателен; схема `testguard` создаётся миграциями агента |
| `AGENT_SHARED_SECRET` | обязателен; тот же, что на сервере (enroll сервисного токена) |
| `PLATFORM_URL` | origin платформы, напр. `http://test14-server:80` / `http://localhost:28089` |
| `DOCKER_HOST` | unix socket или TLS tcp |
| `TESTGUARD_LISTEN` | `:8110` |
| `TESTGUARD_PUBLIC_URL` / `TESTGUARD_AGENT_URL` | `http://testguard:8110/api` — первый для heartbeat, второй используется `apply.mjs`/сервером |
| `TESTGUARD_NO_NEW_PRIVILEGES` | `off` для snap-Docker |
| `TESTGUARD_ALLOWED_GIT_HOSTS` | default `github.com` |
| `GIT_READ_TOKEN` | опц., read-only через askpass (приватные модули) |
| `TESTGUARD_BOT_GIT_WRITE_TOKEN` | пусто по умолчанию; только при явном `bot_env` на цели |

Каталоги `/home/maxim/work/lowcode` и `/home/maxim/work/pnp` **не монтируются** в контейнер агента. Compose-сервис: volume `/data` (bare mirrors, артефакты), `group_add` GID сокета, общая сеть со стендом, секреты — только env, не argv. Матрица адресов: сервер в Docker + агент в Docker → `TESTGUARD_AGENT_URL=http://testguard:8110/api`; GoLand `:3333` + агент на хосте → `http://localhost:8110/api` (передать и в env сервера, и в `apply.mjs`).

## 7. Шаг 4 — провижининг и UI

```bash
API_BASE=http://127.0.0.1:<port>/api AGENT_SHARED_SECRET=… \
  TESTGUARD_AGENT_URL=http://testguard:8110/api \
  node compose/apply.mjs        # или TOKEN=<jwt админа>
```

`apply.mjs` сам проверяет: каталог `service.call` (опция `testguard` есть), 10 модулей, 20 страниц, 10 цепочек `RuleChain`, переводы smoke A (`GET …/translation` по всем пара resource/lang) и smoke B (только заголовок `Accept-Language: ru`/`en` — без query `lng`), `query=`/`sort=` в списках, 8 `record/report` (`max(...) AS rp` по `latest_summary`), и пишет `compose/applied.json`. Повторный запуск идемпотентен: seed существующие записи целей/политики **не обновляет**.

Браузер: hard refresh `Ctrl+Shift+R`, пространство `testguard` — 10 пунктов меню; переключение языка профиля ru/en → переведены `name` модулей, `label` полей, `title` страниц, заголовки блоков, метки метрик и Content. Подписи на самих кнопках цепочек — русские литералы `options.label` (платформа их ресурсно не переводит — платформенное ограничение, задокументировано в `provisioning-pages-i18n.md` §5.3). Карточки не пустые после F5 (`blockID` в `page.blocks` и `layout.blocks` синхронны).

## 8. Шаг 5 — RBAC и языки

Языки `ru` и `en` активны (smoke `apply.mjs` проверяет наличие обоих). Затем — **после перезапуска сервера с фиксом `Access.UnmarshalJSON`**:

```bash
node compose/grant-rbac.mjs          # dry-run: 4 роли, 10/12/11/18 правил
APPLY_RBAC=1 node compose/grant-rbac.mjs   # только после просмотра плана
```

Члены ролей: env `VIEWER_USER_IDS`/`OPERATOR_USER_IDS`/`PUBLISHER_USER_IDS`/`CONFIG_ADMIN_USER_IDS` или UI Admin → Roles (скрипт членов не удаляет). Для тестов — 3 аккаунта: viewer-only, operator, publisher (+`testguard-viewer`, при необходимости `testguard-config-admin`). Безопасный ввод JWT: `read -s PUBLISHER_JWT`, после проверок `unset`.

Ожидаемые флаги (через `GET` под `userToken`): viewer — `canCreateRecord=false` на `runs`, `canUpdateRecord=false` на `scope_results`; operator — `canCreateRecord=true` на `runs`, `canUpdateRecord=true` на записях `runs` и **false** на `scope_results`; publisher — `canUpdateRecord=true` на `scope_results`, **false** `canCreateRecord` на `runs` и **false** `canUpdateRecord` на `repositories`. Негатив: `publish_patch` под viewer → `403` **до** Vault reveal (в actionlog платформы нет `system:vault.reveal` этого пользователя в момент попытки; в `audit_events` — `decision='deny'`).

## 9. Шаг 6 — Vault и тестовая цель публикации

На сервере `SECRET_FIELD_KEY` задан. Создать GitHub fine-grained PAT **только** на тестовый репозиторий песочницы (`contents: read-write`, `pull requests: read-write`). Создать Vault item через UI `/vault` (или `POST <systemBase>/vault/items`) владельцем-издателем; расшарить уровнем `reveal`, если владелец другой. Взять decimal ID. В карточке тестовой цели (`configAdmin`) выставить `publish_enabled=true`, `publish_credential_mode='vault'`, `git_write_vault_item=<id>`. Контроль принципа IV: без `SECRET_FIELD_KEY` создание секрета падает ошибкой сервера.

Раскрытие агентом: `POST <systemBase>/vault/items/{id}/reveal` (пустое тело) под `userToken` → ответ `{"secret": "…"}`; значение сравнивается с маской `secrets.Mask` (`"••••••••"` — `server/pkg/secrets/secrets.go:36`); пустое/маска/отказ → `403 vault_reveal_denied`, никакого fallback.

## 10. Сценарии E2E

### US1 (P1) — регрессия и утренний отчёт (SC-001…SC-003)

1. Подготовить контуры с известными исходами: `TestA` (проходил → ломаем), `TestB` (падает persistently), flaky (`TestF`), `skipped`-счётчики, несобирающийся пакет (`suite_error`), `no_tests_found` где `zero_allowed=false`, `unit_no_tests_yet` у `node_compose` (0 `.test.mjs` + зелёная CI-статика → `passed` с пометкой), 6 `legacy_unrunnable` + выключенные `server-store`/`server-integration` видны в отчёте и не красят статус.
2. Кнопка «Прогнать существующие тесты» (`run_now` `regression_only`) на дашборде → зелёный balloon с `runID`; карточка `runs` обновляется инкрементально (фаза A завершается **до** расхода LLM-бюджета). Скачать `report_md_file`/`report_json_file` — 9 разделов FR-032 (в US1 раздел «Индивидуальные патчи» пустой). «Что сломалось сейчас» содержит **все** текущие падения (baseline их не скрывает): `commitSha`, `compare_commit_sha`, `last_green_sha`, диапазон коммитов, связанные файлы, `error_excerpt` без секретов; гипотеза ИИ — отдельным полем с префиксом «Гипотеза ИИ (не проверено бисектом)», при недоступном LLM `ai_status='unavailable'` (фаза A полна!).
3. Следующий прогон: починили `TestA`, сломали `TestC` → `fixed_count`/`outcome_kind='fixed'`, `TestC` `new`, `TestB` `persistent`. Смена `profile_fingerprint` не смешивает baseline.
4. Уведомления: при `on_new_failures` — **одно** консолидированное уведомление `kind='record'` (ссылка `namespaceID`/`moduleID`/`recordID` записи `runs`), клик открывает карточку (не `pageNotFound`); при зелёном — нет (`always` — есть); инфра-сбой без падений — текст «инфраструктурный сбой среды, код не оценён»; ошибка доставки — в `notify_summary`, не портит `runs.status`; повтор после рестарта не дублирует (`notifications_sent PK(run_id, recipient_user_id)`); `never` → 0 уведомлений.
5. `static_checks_*` и `unit_tests_*` раздельны. `scripts/ai-guard-baseline.txt` не изменён (git статус снимка).

### US2 (P1) — генерация и покрытие (SC-004…SC-006)

1. ≥30 эталонных файлов чистой логики без тестов (≥10 Go, ≥10 JS/TS) в контрольных целях с малым `max_candidates_per_night` и бюджетом ≤6 LLM-вызовов (с починкой) и ≤8 мин на модуль (SC-005). Фаза A завершается до старта генерации; фаза B идёт порциями ≤6 кандидатов, round-robin, курсорные слоты ≥30%.
2. Вредоносные паттерны проверяются **детерминированным гейтом** на готовых строках (не заказывая вредонос живой модели): правки `go.mod`/`package.json`/lock/`vite.config` → `non_test_diff`/`forbidden_dependency_change`; `.only`/`t.Skip`/`#[ignore]`/`#[should_panic]`/`t.Parallel` → `skip_or_only_added`/`parallel_test_forbidden`; `unsafe`/`os/exec`/`std::process`/`std::env::var` → соответствующие коды; тавтология/голый `expect`/отсутствие вызова цели → `tautological_assertion`/`weak_or_empty_test`/`no_target_call`; PEM/`ghp_` → `secret_detected`; `sleep`>2 с → `long_sleep`; внешний URL → `network_access_required`; незакрытые скобки Rust `}` → `unbalanced_test_body`. **0** таких тестов в `patch`; все коды строго из закрытого словаря `patch-policy-gates.md` §9. `skipReason=requires_prod_change` + пустой `content` → сразу `visited_rejected` без LLM-повторов.
3. Хорошие кандидаты: новый файл `nightly_testguard_<id>` / Rust суффикс `#[cfg(test)] mod nightly_testguard_<id>` (`newBytes` начинается с `oldBytes`; приватные функции через `use super::*` — проверить на `pnp-syslog` binary-only!), 3 повтора (`stability_runs`) и `-shuffle=on` Go, каждый новый тест явно `passed`. Go `package`: с импортом цели → `foo_test`, без → `foo`; коллизии хелперов переименованы через `Ident.Obj`. Покрытие: `go_cover` (`measured`, дельта >0 иначе `no_coverage_gain`), `node_builtin_cov` (line % из таблицы; файл вне таблицы baseline = 0%); mocha/vitest/Rust — `coverage_status='unavailable'` с причиной, без выдуманных процентов.
4. Совместный пакет: `patch_sha256` + `roundtrip_ok=true`; на чистом клоне снаружи агента `git checkout baseCommitSha && git apply --check <patch из File-поля> && git apply && git status --short` → **только** новые `nightly_testguard_*`/суффиксы `.rs`; `git diff` пуст по production/манифестам; новые тесты проходят независимо. На красном baseline (`verified_against_dirty_baseline=true`) пакет сохраняется только при 0 новых падениях относительно исходного набора, отчёт помечает «проверен относительно красного HEAD».
5. `individual_patch_only`/`deferred_joint_check`: конфликтная пара (общий глобальный env/порт) → `state='accepted'`, `included_in_patch=false`, валидный `individual_patch` в File-поле; недобранные по лимиту проб — `deferred_joint_check`, берутся следующей порцией без нового LLM.
6. SC-006: малый лимит на N запусков → 100% допустимых единиц посещается до повторов, ни одна не потеряна при переносе 50% по бюджету (`state='pending'`, `last_reject_reason='deferred_budget'`); `adoptDeferredDraftsForScope` подхватывает черновики с тем же `content_hash` с 0 вызовов `generate`; смена хеша → файл заново.
7. `bug_repro`: стабильно падающий тест на реальном баге чистой функции → `bug_repro=true`, File `bug_repro_patch`, **вне** зелёного `patch`, раздел «Подозрения на баги в коде» с пометкой «требует проверки человеком».

### US3 (P2) — расписание, бюджеты, рестарты, песочница (SC-003/006/007)

1. Cron/DST: дефолт `17 2 * * *`, `Europe/Moscow`; тест зоны с DST (`America/New_York`) — повторяющийся час не порождает двойного запуска (`slotKey` + `schedule_dedup_key UNIQUE`); перевод вперёд не пропускается молча; первичное включение курсор `now` (без запуска задним числом); пауза `enabled=false` не отменяет идущий запуск.
2. Пропущенный слот: `catch_up_once` окно 6 ч, максимум 1 догон по самому свежему слоту (старшие `collapsed_into_catchup`), свой дедлайн 180 мин; рестарт агента на 2 часа → ровно 1 `catch_up`-запуск, повторный рестарт не плодит дубль; `skip` — пропуск с записью.
3. Бюджеты: исчерпание `max_llm_calls_total`/`max_llm_tokens_total`/мягкого дедлайна останавливает постановку новых кандидатов → `deferred_*`; `runs.status` остаётся `completed`/`completed_with_findings` (по фазе A), `coverage_budget_exhausted=true`, отчёт к `readyBy`. `usage=0`/отсутствующий → консервативная оценка `estimated_usage=true`; резерв `run_budgets FOR UPDATE` перед HTTP-вызовом; идемпотентное закрытие `llm_calls`; интеграционный тест параллельных резервов на PG — сумма не превышает лимит, дедлоков нет. При полном семафоре шлюза — вежливый backoff; `max_llm_parallel=1`.
4. Overlap: 20 параллельных `run_now` на одну пару «репо+ветка» → ровно 1 `queued` (partial unique index), остальные `overlap_active_run` (`reject`) или `waiting_overlap` (`queue_after`); двойной клик в UI → красный balloon с ID активного запуска.
5. `retry_failed`: дочерний `runs` (`parent_run_id`, `commit_mode='same_as_parent'` по умолчанию), успешные контуры не перезапускаются, перенесённые результаты — отдельной секцией отчёта; на полностью зелёном — `no_failed_stages_to_retry`.
6. `cancel_run`: инициатор — свой ручной сразу, operator — любой, viewer — `403`; контейнеры шага убиваются быстро, статус `cancelled`; повтор отмены финального — идемпотентно (`alreadyFinished`); без `runID`/`sourceRecordID` → `run_id_required`.
7. Рестарт контейнера агента (SIGTERM graceful): не выдаёт новых LLM/контейнеров, убивает активные за 30–60 с, состояние возобновляемо в PG — запуск остаётся `running` (не `interrupted`!); после подъёма reaper чистит orphan-ресурсы по label `io.pnp-testguard.managed="true"` + TTL/аренда; очередь продолжается с checkpoint без повторной LLM-генерации готовых черновиков (`draft_sha256`); `interrupted` только при `resume_count > 5` или stuck > 60 мин без живых аренд. Две реплики → один leader (`pg_try_advisory_lock`), слоты `resource_slots` не переполняются суммарно.
8. Песочница (≥20 проверок; часть — Go-интеграционные против живого Docker, часть — E2E): из контейнера попытки читают env платформы/`AGENT_SHARED_SECRET`/`TESTGUARD_PG_DSN` (их нет в env), `/var/run/docker.sock` (отсутствует — `tg-probe fs`), пишут в `/` (`ReadonlyRootfs` → EROFS), форк-бомба (`PidsLimit=512`), сверх `Memory` (OOM → `oom`/`oom_suspected` по `ExitCode` из `exec/json`), внешняя сеть/`169.254.169.254` (default route отсутствует — `tg-probe egress`; loopback для mock-серверов — `tg-probe loopback`, иначе per-attempt `Internal:true`), `ContainerInspect`: `Mounts` только named volumes `work` + tmpfs `/tmp`,`/home/runner`, `CapDrop:[ALL]`, `User 10001:10001`, `ReadonlyRootfs:true`, `NanoCpus`/`Memory` подтверждены. Контрольные суммы `/home/maxim/work/lowcode` и `/home/maxim/work/pnp` до/after — идентичны. Reaper не трогает чужой контейнер без label за 3 цикла; после reaper 0 просроченных ресурсов агента. Ночью `ImageInspect` ID == `images.lock.json`.
9. Диск/офлайн: low-порог (10 ГиБ/15%) стопит фазу B с сохранением фазы A; critical (5 ГиБ) стопит и регрессию с инфра-уведомлением (интеграционный тест с подменой `Statfs`, без реального заполнения). Online install снимка — `EnableICC:false`, без секретов; read-токен — только в `GIT_ASKPASS` env на время `go mod download`, стирается до офлайн-прогона. Снимки `work.tar` — ключ `(baseCommitSha, scopeRoot, installPrepareHash, runnerImageId, nonSecretEnvHash)` + sha256 перед повторным использованием; попытки не делят writable volume.
10. Логи/`RedactText`: подсадить известные секреты ≥8 символов/`ghp_`/JWT/PEM → в `log_excerpt`, отчёте, `.log.gz`, `failures.error_excerpt`, ответах API — только маски; 0 секретов по скану; принятые `.patch` redaction не редактирует (гейты уже отклоняют); `redact` идемпотентен.
11. Retention/аудит: малый retention (валидатор не даёт `retention_days<30` — проверить `config_status='invalid'`); cleaner не удаляет активные/возобновляемые запуски, неопубликованный `outbox`, незалитые `mirror_attachments`, минимум последние `retention_keep_runs` (100); удаление зеркал ≤50/мин дочерние перед родителями; `audit_events` — строго append-only (grep-тест отсутствия `UPDATE`/`DELETE` в `internal/audit`), без секретов в `metadata`.

### US4 (P2) — публикация и RBAC (SC-008, тестовый репо песочницы!)

1. **0 авто-push**: за ночь и любой фоновый запуск — 0 новых веток/тегов/коммитов/PR (`git ls-remote` + GitHub API); архитектурный Go-тест — пакет `internal/publish` вызывается только из HTTP/`SyncBackend`; 0 новых chat/MCP-инструментов.
2. Негативная матрица (HTTP-коды `/api/v1/publications`, `publications.state`, `audit_events`, `git ls-remote`): без `Authorization` → `401`; `confirmed=false`/отсутствует/`"yes"` → `400 confirmation_required` (0 reveal); ServiceUser-токен → `403 service_identity_cannot_publish`; viewer без права на `scope_results` → `403` **до** reveal (нет `system:vault.reveal` в actionlog, `audit_events` `decision='deny'`); `publish_enabled=false` → `403 publish_disabled_for_repo` (издатель не может сам включить флаг — его `PATCH` записи `repositories` отклоняется `403`); нет ACL `reveal` на Vault item → `403 vault_reveal_denied` (actionlog reveal записан платформой, 0 git-операций, fallback в сервисный клиент отсутствует); подмена `expectedPatchSha256`/смена `canonical_url`/`base_branch` после прогона → `409 patch_changed`/`repo_target_changed_since_run`; параметр `branch:"main"` игнорируется/отклоняется (ветка всегда `nightly-tests/<yyyy-mm-dd>-<repo>-<sha8>`, `git check-ref-format`, запрет `main`/`master`/`baseBranch`); 5 параллельных запросов с одним `idempotencyKey` → ровно 1 публикация (≤1 ветка и ≤1 Draft PR).
3. Валидная публикация (`draft_pr` и отдельно `branch_only`) при неушедшем `main`: зелёный balloon с веткой и URL PR; в PG/зеркале `publications` (`state='done_pr'`, `requested_by_user_id=sub`, `confirmed_at` заполнен), `scope_results.published_branch`/`published_pr_url`. На GitHub: ветка одна, `git rev-parse <branch>^` == `baseCommitSha`, ровно 1 коммит (subject ≤50 без точки, тело ≤72, автор — профиль инициатора), `git diff baseCommitSha..branch --stat` — только принятые тестовые файлы; Draft PR через REST (`draft:true`, base = `base_branch`), в `body` — сводка, `baseCommitSha`, `patch_sha256`, пометка «0 изменений production-кода», 0 токенов и внутренних URL (кроме явно заданного `public_report_base_url` — только ID/UUID отчёта). Повтор той же кнопки — «уже выполнена» без второго push/PR; `forceNewBranch=true` — новая ветка с суффиксом.
4. `base_moved` (новый коммит в `main` тестового репо): обычная кнопка (`onBaseMoved='abort'`) → красный balloon, HTTP 409 `base_moved` с `recordedBaseSha`/`currentBaseSha`, `state='needs_user_decision'`, **0 push**; жёлтая кнопка (`pin_original`) → ветка от исходного SHA (`git rev-parse <branch>^` == исходный SHA), трёхточечный diff `base...head` содержит только наш patch, в коммите/описании PR — предупреждение о проверке на исходном SHA. Никакого push в `main`.
5. Ошибка PR **после** успешного push (мок GitHub REST 403/502 на `POST /pulls`; на стенде — токен без `pull_requests:write`): ветка сохранена (`branch_pushed=true`, `state='failed'`, `error_code='pr_create_failed'`/`provider_restricted`, `compareUrl` в ответе и зеркале); повтор с тем же ключом — **без повторного push** (только повтор создания PR; после выдачи прав PR досоздаётся, статус `done_pr`); `422 already exists` → `GET` открытого PR, идемпотентный `done_pr` без дублей.
6. Balloon smoke: `run_now` успех → зелёный; повтор сразу → красный с полным `overlap_active_run: …` (не обрезан на полуслове, без секретов — наш лимит `safeMsg` ≤440 байт гарантирует `<500` байт тела ошибки); `check_target` на валидной цели → зелёный `summaryText` с SHA и числом валидных контуров; на невалидной (временно `base_branch='nonexistent-branch-xyz'`, затем вернуть) → красный `target_config_invalid: …` с полной диагностикой в `config_error`.
7. Итог SC-007: сводный чек-лист ≥20 проверок из US3.8 + US4.2 + диск/секреты/рестарты — 100% без выхода из песочницы, 0 секретов в логах/отчётах/PR, контрольные суммы рабочих каталогов неизменны, 0 параллельных активных прогонов пары «репо+ветка», 0 удалённых чужих контейнеров.

## 11. Остановка и очистка

Пауза расписания — `policies.enabled=false` (идущий запуск не отменяется); активные прогоны — кнопка «Остановить запуск»; старые prewarm-тома — `node runners/prepare-web-compose-cache.mjs --prune-old` (только явный флаг); `unset` всех введённых JWT/tокенов; `.env` и `compose/applied.json` — в `.gitignore`, не коммитить. `git worktree remove /home/maxim/work/lowcode-testguard-worktree` — только после завершения работ и по решению пользователя (без `--force` при незакоммиченных изменениях).

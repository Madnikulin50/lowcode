# План реализации: Распознавание активности вирусов-шифровальщиков в связке с backup

**Ветка**: `2026.10.x` (рабочая ветка; каталог фичи `specs/009-ransomware-detection`) | **Дата**: 2026-12-19 | **Спецификация**: [spec.md](./spec.md)

**Ввод**: Спецификация из `specs/009-ransomware-detection/spec.md`

## Summary

Строим двухслойную систему обнаружения ransomware и автоматической защиты
резервных копий на стенде `test14` (PostgreSQL `test14`, сервер платформы в
GoLand `:3333`, Vite UI `:8081`, существующее пространство `syslog-analysis`
сохраняется):

- **Слой backup-агента** — код в отдельном репозитории
  `/home/maxim/work/pnp/pnp-backup`: канарейки-ловушки с реестром хешей в
  `sources.ransom_canaries` и исключением их из снапшотов точным walker'ом,
  проверка `ok`/`modified`/`missing`/`unreadable` (без ложных инцидентов при
  сбоях сети), дельта файлов относительно baseline-манифеста в `Storage`
  (`ransom-baseline/<sourceID>.json`), расширения шифровальщиков, записки
  выкупа и энтропия Шеннона по файлам источника (до сжатия/шифрования репозитория).
  Вердикт пишется в отдельное поле `snapshots.ransom_status`
  (`unknown`/`clean`/`suspicious`/`infected`), не смешиваясь с антивирусным
  `scan_status`.
- **Автоматическая защита копий** в `pnp-backup` (точки перехвата в
  `agent.go`/`legal.go`/`vault.go`): `CleanPoint` исключает `suspicious`/
  `infected` и снапшоты после начала активного инцидента; `runVault` не
  копирует их в сейф как «чистые»; `prune`/`destroy` (и retention-подчистка)
  блокируются на заблокированных источниках; `DuePolicies` исключает
  заблокированные источники из расписания. При инциденте `high`/`critical`
  последняя чистая копия защищается legal hold в WORM-сейфе (существующий
  `VaultStore.SetLegalHold` или копия в сейф с retention + legal hold);
  ошибки защиты фиксируются в `protection_warnings` и повторяются фоновым
  циклом. Восстановление автоматически НЕ запускается.
- **Слой syslog на платформе** — новый сканер в `server/anomaly/service`
  (`ransom_syslog.go`) с RE2-сигнатурами из модуля `ransom_rules`, водяным
  знаком в `ransom_state` и выборкой окна syslog из `syslog_events`
  через DAL `DefaultRecord.Find` (независимо от SQL regex диалекта
  ClickHouse). Общие правила дедупликации, эскалации и блокировки источников
  вынесены в сервис платформы `compose/service/ransom_incident.go` для REST,
  инструментов чата/MCP и syslog-сканера.
- **Инциденты, сигнатуры и состояние** хранятся как compose-модули в
  пространстве `backup` (`ransom_incidents`, `ransom_rules`, `ransom_state`),
  расширяются поля `sources` и `snapshots` (полная схема и ограничения — в
  `data-model.md`). Это единый источник истины для агента (пишет через
  compose REST) и платформы (пишет через `DefaultRecord`).
- **RBAC и подтверждения**: mutating-действия в UI идут через штатный блок
  `RuleChain` (`POST /compose/pageblock/trigger` под JWT пользователя) —
  либо `http` узлы на hand-written REST с явной серверной проверкой RBAC
  (ошибки `pkg/errors` с реальными HTTP 400/401/403/404/500, которые
  `httpExecutor` превращает в ошибку узла), либо remote узлы backup-агента,
  который использует `token` вызывающего для compose-записей. В `RuleChain`
  блок добавляется опциональное поле `confirm` (`window.confirm`, идиома
  проекта). В чате/MCP mutating-инструменты помечаются `Mutating: true`.
- **Событие автоматизации `wfevent` `ransom:incident`** (`onCreate` и
  `onEscalated`, с обязательным `run-as` через существующий
  `wfevent.RequireRunAs()`): эмитится централизованно слушателем `eventbus`
  на `compose:record` (`afterCreate`/`afterUpdate` модуля `ransom_incidents`)
  в `compose/service/ransom_trigger.go` — поэтому событие срабатывает при
  создании/эскалации и backup-агентом, и платформой. Этот же слушатель
  поддерживает инвариант блокировки/разблокировки `sources` при закрытии
  последнего активного инцидента на любом пути изменения статуса.

## Technical Context

**Language/Version**: Go 1.25 (`pnp-backup`, `go.mod` `go 1.25.0`) и Go 1.26
(платформа `lowcode/server`, в GoLand toolchain `go1.26.5`), JavaScript ES2022
(Node 24, `.mjs` провижининг и тесты), Vue 3 (`<script setup>`) + TypeScript
(`client3/lib/js` тип `rule-chain.ts`, `RuleChainBase.vue`).

**Primary Dependencies**:
- `pnp-backup`: существующие зависимости `github.com/madnikulin50/pnp-agent-sdk`
  (v1.0.0), `github.com/minio/minio-go/v7`, `github.com/hirochachacha/go-smb2` —
  **новых внешних зависимостей не добавляется** (SHA-256 и энтропия — `crypto/sha256`
  и готовая `entropy()` в `agent/scan.go`, JSON — `encoding/json`).
- Платформа `lowcode/server`: стандартный `regexp` (RE2) вместо regex в SQL,
  существующие `compose/service`, `anomaly/service`, `pkg/wfevent`,
  `pkg/eventbus`, `pkg/auth`, `pkg/api`, `pkg/errors` — **новых зависимостей
  нет**. UI: существующие page-блоки (`Metric`, `RecordList`, `Record`,
  `RuleChain`) + поле `confirm` в `RuleChainBase.vue` (нативный
  `window.confirm`).

**Storage**: основная БД PostgreSQL `test14` (через сервисный слой compose,
без новых таблиц ядра и без правок `upgrade_fixes.go`/`rdbms.gen.go`);
события syslog — существующий ClickHouse `syslog.syslog_events` через DAL;
baseline-манифесты источников — объекты `ransom-baseline/<sourceID>.json` в
`Storage` (MinIO `backup-minio` бакет `backups-test14`); WORM-копии — бакет
`vault-test14` с object lock на том же `backup-minio`.

**Testing**:
- Go unit/интеграционные тесты: `go test` в `/home/maxim/work/pnp/pnp-backup`
  (`agent/ransom_*_test.go`, правки существующих тестов при необходимости) и
  в `lowcode/server` (`compose/service/ransom_*_test.go`,
  `compose/rest/ransom_test.go`, `anomaly/service/ransom_syslog_test.go`,
  `pkg/wfevent/wfevent_test.go`, `automation/rest/eventTypes_test.go`).
- `client3/lib/js`: `yarn build:dev` и `yarn test`.
- UI сборка: `cd client3/web/compose && yarn build`.
- Живой E2E на `test14`: скрипт `/home/maxim/work/pnp/pnp-backup/tests/e2e_ransom.mjs`
  (Node 24 `.mjs`, реальные вызовы REST агента, платформы, Kafka, MinIO и
  файлов песочницы) по сценариям `quickstart.md` этапы A–E.

**Target Platform**: Linux (Ubuntu 26.04 хост + Docker контейнеры `test14`);
сервер платформы запускается в GoLand на хосте (`:3333`, API в корне без
`/api`), backup-агент — контейнером `pnp-backup:test14` в сети `test14_default`
с пробросом `127.0.0.1:18087:8087`, публикацией `/api` и монтированием
песочницы `/ransom-sandbox`.

**Project Type**: мультикомпонентная интеграция — внешний Go-агент бэкапов +
серверный плагин/сканер платформы + провижининг compose-модулей/страниц/цепочек
через `.mjs` + точечное расширение Vue page-блока.

**Performance Goals**:
- Проверка канареек: ≤ 2 с на источник (чтение и хеш ~8 мелких файлов);
  фоновый интервал по умолчанию 60 с (на `test14` задаём `30s` через env).
- Сканирование источника (`ransom-check` перед бэкапом/по кнопке): синхронный
  ответ ≤ 60 с (жёсткий дедлайн), обход ≤ 50 000 файлов с флагом `truncated`,
  бюджет чтения для энтропии ≤ 16 МБ суммарно и ≤ 64 КБ на файл.
- Сканер syslog ransomware: цикл ≤ 10 с на окно (батчи до 5000 строк через
  `DefaultRecord.Find` с лимитом и курсором/повтором окна); периодичность 60 с,
  обнаружение разовых сигнатур ≤ 2 минут от записи в ClickHouse.
- Обновление виджетов дашборда `ransom-protection` ≤ 10 с (`refreshRate: 5`),
  отклик страницы без деградации дашборда `syslog-analysis`.

**Constraints**:
- Платформенный RBAC проверяется на сервере во всех точках (REST, инструменты,
  compose `DefaultRecord`); снятие защитных блокировок — только оператором
  с подтверждением и правом `record.update` на `ransom_incidents`.
- Секреты не коммитятся и не попадают в доказательства инцидентов/логи;
  пароль MinIO берётся из локального gitignored `.env` (`MINIO_ROOT_PASSWORD`).
- Канарейки не попадают в архив снапшотов и в дельта-статистику; удаляются
  при `canary-reset` только пути из прошлого реестра.
- В `lowcode` не трогаются незакоммиченные правки параллельных задач
  (`006`/`007`/`008`/`010`, `docker-conf/*` чужие строки, `server/pkg/aiagent`,
  `scripts/*`, `docs/agents`). В `pnp-backup` коммиты не делаются без запроса.
- `AGENTS.md` в `lowcode` обновляется разделом про ransomware (принцип VIII),
  аккуратно дописывая в конец текущего содержимого без перезаписи чужих правок.

**Scale/Scope**:
- 2 git-репозитория: `/home/maxim/work/pnp/pnp-backup` (агент + провижининг +
  E2E) и `/home/maxim/work/lowcode` (платформа `server/` + тип/блок `RuleChain`
  в `client3/` + locale ru/en + `AGENTS.md`).
- 3 новых compose-модуля + расширение 2 существующих (`sources`, `snapshots`);
  10 сидированных сигнатур syslog; 4 операции агента/сервиса защиты (3 новых
  sync `Call` + `clean-point`); 2 hand-written POST REST + 1 GET; 2 события
  `wfevent`; 6 семантических инструментов чата/MCP; 2 новые страницы и расширение
  карточки источника; ~8 новых rule chains; E2E на `test14`.

## Constitution Check

*GATE: проверяется перед Phase 0 и повторно после Phase 1.*

| Принцип | Проверка по конституции | Статус и как выполняется в плане |
|---|---|---|
| **I. Язык артефактов — русский** | Все spec-kit артефакты (`spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/*`, `quickstart.md`, чек-листы) на русском; идентификаторы/ключи i18n — на английском | ✅ PASS. Все документы фичи написаны на русском; имена модулей/полей/ключей/файлов — на английском |
| **II. Зелёные сборки и тесты (NON-NEGOTIABLE)** | `go test`/`go build` в `server/` и `pnp-backup`; `yarn build:dev` + `yarn test` в `lib/js` при правке `rule-chain.ts`; `yarn build` в `web/compose` при правке Vue; несвязанные красные тесты явно сообщаются | ✅ PASS. В `quickstart.md` §2 и плане задач явно предусмотрены прогоны всех затронутых пакетов и сборок до финала; известные чужие падения (`TestAggregator*`/`TestStepAggregate*` в `pkg/dal` и др.) явно фиксируются как несвязанные и не чинятся под видом фичи |
| **III. Codegen-дисциплина** | Новые codegen-ресурсы через `make codegen`; `rdbms.gen.go` — вручную; не запускать `codegen-legacy` без проверки `git status`; ручные методы API-клиентов сохраняются | ✅ PASS (не применимо к ресурсам ядра + соблюдено для клиентов). Мы не создаём codegen-ресурсов ядра: хранение через compose-модули провижининга (см. R1 `research.md` — отказ от `make codegen` обоснован минимизацией пересечений с параллельными сессиями и совместимостью с доменной моделью `backup`). `codegen-legacy` НЕ запускается вообще. Если доработаем `lib/js` — только ручное поле `confirm` в `rule-chain.ts`, клиент не регенерируется. Если добавляем методы в `api-clients` — только вне сгенерированных блоков (в нашем плане вызовы REST идут через `$ComposeAPI.api().request` в существующем `RuleChainBase` — правок `api-clients` не требуется вовсе!) |
| **IV. Секреты только через `pkg/secrets`** | Секреты только через `pkg/secrets`/`Secret`; открытый текст и токены не в БД/логах/ревизиях/MCP; `.env` и ключи не коммитятся; fallback в plaintext запрещён | ✅ PASS. Новых хранимых секретов фича не вводит (пароль MinIO в `docker-compose.yml` передаётся из `${MINIO_ROOT_PASSWORD}` в `.env` — не хардкодится; `.env` в `.gitignore`). В `RansomIncident.evidence` пишется санитизатор токенов/паролей/DSN (см. `data-model.md`). Существующая защита DAL DSN (`pkg/secrets/dal_connection.go`) не меняется |
| **V. Коммиты по CONTRIBUTING.md** | Subject ≤ 50 символов, imperative, без точки, тело через пустую строку с переносом 72 | ✅ PASS. План коммитов не инициируется автоматически (только по явному запросу пользователя), при запросе сообщение оформляется строго по принципу V и без чужих файлов |
| **VI. UI-конвенции Vue 3** | Только `<script setup>` + Composition API + Bootstrap 5 (без `<b-*>` и миксинов); события через `window`; i18n ru+en синхронно в `locale/{ru,en}/` и `server/pkg/locale/src` | ✅ PASS. Новых Vue-страниц не создаётся: дашборд собирается из существующих проверенных page-блоков (`Metric`, `RecordList`, `Record`, `RuleChain`) провижинингом. Правка `RuleChainBase.vue` (`<script setup>`) использует нативный `window.confirm` (идиома `PtoActionsBase.vue`/`RecordRevisionsBase.vue`). Новые ключи для конфигуратора `confirm` добавляются в `locale/{ru,en}/corteza-webapp-compose/block.yaml` и сразу копируются в `server/pkg/locale/src/{ru,en}/...`. Для `RuleChainBase.vue` встроенные fallback-строки используют существующий хелпер `locFallback` |
| **VII. Контроль прав и подтверждений** | Права RBAC не расширяются молча; новые операции/правила явны и документированы; mutating-инструменты чата/MCP/агентов — только с подтверждением; серверная проверка прав обязательна | ✅ PASS. RBAC задан явными правилами в `contracts/provisioning-and-ui.md` §2 (роли `admin` и `ransom-operator` через `PATCH /system/permissions/{roleID}/rules`, без новых системных `access_control.gen.go` правок — используются существующие compose права `record.update`/`CanUpdateRecord` и `module.update` на `ransom_rules`). Серверная проверка RBAC на обоих hand-written POST эндпоинтах (`CanUpdateRecord` + `CanUpdateRecordValueOnModuleField` / `CanUpdateModule`) и в compose сервисе. Все mutating инструменты (`ransom_incident_acknowledge`, `ransom_incident_resolve`, `ransom_scan_syslog`) имеют `Mutating: true`. Все кнопки смены статуса и сброса канареек имеют `confirm`. `restore` никогда не запускается автоматически |
| **VIII. `AGENTS.md` — мастер-источник конвенций** | При изменении поведения, задокументированного в `AGENTS.md`, он обновляется в том же изменении | ✅ PASS. Предусмотрена задача на добавление раздела «Ransomware-защита в связке backup и syslog (specs/009-ransomware-detection)» в `AGENTS.md` (новые модули `backup` и их назначение, sync-операции агента, REST/события `wfevent`, инструменты чата/MCP, опция `confirm` у `RuleChain` блока, особенности стенда `test14` и внешних репо) — путём добавления в конец без перезаписи соседних секций |

**Нарушений, требующих обоснования в Complexity Tracking, нет.** Проверка
повторно выполнена после Phase 1 (см. конец документа).

## Project Structure

### Documentation (this feature)

```text
specs/009-ransomware-detection/
├── spec.md                          # Спецификация (сделана)
├── plan.md                          # Этот файл (Phase 0–1 выход /skill:speckit-plan)
├── research.md                      # Phase 0: решения, обоснования и альтернативы
├── data-model.md                    # Phase 1: сущности, поля, ограничения, статус-модели
├── quickstart.md                    # Phase 1: инструкция проверки на test14
├── contracts/
│   ├── agent-ransom-ops.md          # Phase 1: контракт sync-операций агента и перехватов
│   ├── platform-api-and-events.md   # Phase 1: REST платформы, wfevent, инструменты чата/MCP
│   └── provisioning-and-ui.md       # Phase 1: провижининг, RBAC, страницы, стенд test14
├── checklists/
│   └── requirements.md              # Чек-лист качества спецификации (сделан)
└── tasks.md                         # Будет создан на шаге /skill:speckit-tasks
```

### Source Code

```text
# Внешний репозиторий backup-агента: /home/maxim/work/pnp/pnp-backup/
├── agent/
│   ├── types.go                     # + JobRequest (IncidentID, Comment, OverrideRansomLock, Action),
│   │                                #   JobStatus.RansomStatus, Source.ransom-поля, Policy/ Snapshot.RansomStatus
│   ├── corteza.go                   # парсинг новых полей sourceFrom/LoadSnapshot, CreatedAt в composeRecord
│   ├── ransomware_types.go          # типы CanaryEntry, RansomEvidence, RansomCheckReport, пороги/списки default
│   ├── ransomware_canary.go         # размещение/проверка/пересоздание канареек, exactPathsWalker, SMB/fs файловый доступ
│   ├── ransomware_scan.go           # дельта по baseline из Storage, расширения/записки, выборочная энтропия, вердикт
│   ├── ransomware_incident.go       # upsert дедуплицированного инцидента, блокировка источника, cooldown, статус
│   ├── ransomware_protect.go        # CleanPoint-фильтр, legal hold/копия чистого снапшота в сейф, повтор warnings
│   ├── ransomware_loop.go           # фоновый цикл проверки канареек и дожима мер защиты (StartRansomLoop)
│   ├── agent.go                     # перехваты в DuePolicies, StartPrune/runPrune, runBackup/recordSnapshot, walker exclude
│   ├── legal.go                     # перехват StartDestroy/runDestroy; scanTarGz-метрики при необходимости
│   ├── vault.go                     # CleanPoint исключения, runVault отказ от suspicious/infected, вынос vaultCopy, SetLegalHold
│   ├── backend.go                   # + case-ы в Call и jobRequestFrom для новых sync-операций
│   ├── descriptors.go               # + sdk.Desc: backup/ransom-check, backup/ransom-canary-reset, backup/ransom-protect
│   └── ransomware_*_test.go         # unit-тесты канареек, дельты/энтропии, блокировок, clean-point, дедупликации
├── main.go                          # регистрация svc.Sync("ransom-check"/"ransom-canary-reset"/"ransom-protect"),
│                                    #   алиасы POST, запуск go ag.StartRansomLoop(ctx), BACKUP_RANSOM_CHECK_INTERVAL env
├── compose/
│   ├── fields.mjs                   # новые поля sources/snapshots + ransomIncidentFields/ransomRuleFields/ransomStateFields
│   ├── helpers.mjs                  # mintToken через AGENT_SHARED_SECRET → /agents/enroll; SYSTEM_API; RBAC helper;
│   │                                #   refreshRate в recordList; глубокий merge config.dal; withBlockIDs в ensurePage
│   ├── apply.mjs                    # + ensureModule 3 новых модулей, сидирование правил/state, grantRansomPermissions,
│   │                                #   вызов buildRansomPages/buildRansomChains, BACKUP_AGENT_URL в agents
│   ├── ransomware-pages.mjs         # страницы ransom-protection, карточка инцидента, расширение страницы source
│   ├── ransomware-chains.mjs        # buildRansomChains (http и remote узлы для всех кнопок)
│   └── pages.mjs                    # подключение блоков ransomware в страницу/карточку source и список страниц
└── tests/
    └── e2e_ransom.mjs               # сквозной E2E этапов A–E на test14

# Монорепозиторий платформы: /home/maxim/work/lowcode/
├── server/
│   ├── pkg/
│   │   └── wfevent/
│   │       ├── wfevent.go           # + ResourceRansomIncident, PropIncident, 2 Def в Definitions()
│   │       └── wfevent_test.go      # обновление ожидаемых количеств и тесты новых Def
│   ├── compose/
│   │   ├── service/
│   │   │   ├── ransomware_types.go      # общие константы severity/status/signalSource, структуры входа/статистики
│   │   │   ├── ransom_incident.go       # сервисная логика: UpsertIncident, SetIncidentStatus, syncSourceRansomLock,
│   │   │   │                          #   RBAC-хелперы, санитизатор секретов в evidence, merge detectors/evidence
│   │   │   ├── ransom_incident_test.go  # unit-тесты дедупликации, переходов статусов, cooldown, разблокировки источника
│   │   │   ├── ransom_trigger.go        # StartRansomRecordTriggers: слушатель compose:record afterCreate/afterUpdate
│   │   │   │                          #   (эмиссия wfevent OnCreate/OnEscalated + синхронизация lock источника)
│   │   │   ├── ransom_trigger_test.go   # unit-тесты доставки wfevent и не-эмиссии на мелких апдейтах
│   │   │   ├── chat_ransom.go           # 6 инструментов чата (ransom_incidents_list/get, ransom_sources_status,
│   │   │   │                          #   ransom_incident_acknowledge/resolve [Mutating], ransom_scan_syslog [Mutating])
│   │   │   └── chat_tools.go (или файл  # подключение ransom-инструментов в реестр чата — точный файл смотрим по
│   │   │       регистрации chat_vault)  #   образцу подключения chat_vault.go при реализации
│   │   ├── mcp/
│   │   │   ├── bridge.go              # + service.StartRansomRecordTriggers() рядом с StartRiskRecordTriggers()
│   │   │   └── handlers/
│   │   │       ├── ransom.go          # initRansom() + 6 MCP-инструментов (те же имена и контракты)
│   │   │       └── index.go           # + initRansom(ctx, s)
│   │   └── rest/
│   │       ├── ransom.go              # hand-written REST: incident-status, scan-syslog (+ проверка RBAC и api.Send(err))
│   │       ├── ransom_test.go         # httptest: 200, 400 переходы, 403 RBAC, 200 scan-syslog
│   │       └── router.go              # + MountRansomRoutes(r) в защищённой группе
│   ├── anomaly/
│   │   └── service/
│   │       ├── ransomware_syslog.go       # WatchRansomSyslog, ScanRansomSyslog: RE2 сигнатуры из ransom_rules,
│   │       │                              #   чтение окна syslog_events через DefaultRecord.Find, brute-force окно,
│   │       │                              #   водяной знак в ransom_state, вызов composeService UpsertIncident
│   │       ├── ransomware_syslog_test.go  # unit-тесты матчинга, порогов brute-force, водяного знака, пропуска при отсутствии модулей
│   │       └── service.go                # инициализация/запуск тикера ransomware syslog сканера в Watch
│   └── automation/rest/
│       └── eventTypes_test.go         # тест присутствия ransom:incident onCreate/onEscalated в customEventTypeDefinitions
├── client3/
│   └── lib/js/src/compose/types/page-block/
│       └── rule-chain.ts              # + опция confirm: string (defaults + applyOptions)
│   # compose webapp:
│   # client3/web/compose/src/components/PageBlocks/
│   #   ├── RuleChainBase.vue           # + проверка options.confirm (window.confirm) перед запуском
│   #   └── RuleChainConfigurator.vue   # + поле ввода confirm с i18n-ключами
├── locale/
│   ├── ru/corteza-webapp-compose/block.yaml   # + ключи ruleChain.confirm*
│   └── en/corteza-webapp-compose/block.yaml   # + ключи ruleChain.confirm* (en)
└── docker-conf/test14/
    ├── docker-compose.yml           # + сервис backup-agent (image pnp-backup:test14, 127.0.0.1:18087:8087,
    │                                #   host.docker.internal, песочница /ransom-sandbox) — поверх существующего файла
    └── .env.example                 # + подсказки MINIO_ROOT_PASSWORD / BACKUP_NAMESPACE_ID (без секретов)
```

*(Локальные копии для встроенного locale FS в `server/pkg/locale/src/{ru,en}/...`
обновляются синхронно с `locale/{ru,en}/...` в той же задаче — принцип VI.)*

**Structure Decision**: выбрана мультирепозиторная структура с минимальным
числом точек изменения. Все данные предметной области хранятся в compose-модулях
пространства `backup` (`ransom_incidents`, `ransom_rules`, `ransom_state` и
расширенные `sources`/`snapshots`), а не в новых таблицах ядра — поэтому:
- backup-агент и платформа пишут в одну модель через штатный сервисный слой compose;
- права и валидация берутся из готового `DefaultRecord` и `DefaultAccessControl`;
- UI дашборда собирается штатными блоками без создания новых Vue-компонентов;
- общие генерируемые файлы (`rdbms.gen.go`, `models.gen.go`, `access_control.gen.go`)
и `codegen-legacy` не трогаются, что безопасно при работе параллельных сессий.

### Порядок реализации по пользовательским историям (для плана и задач)

1. **Фундамент (общие типы и контракты)**:
   - `lowcode`: константы и модель сервисного слоя `compose/service/ransom_incident.go`
     (upsert, SetIncidentStatus, syncSourceRansomLock, RBAC-проверки, санитизация
     доказательств), типы `wfevent` и слушатель `ransom_trigger.go`.
   - `pnp-backup`: поля `fields.mjs`/`types.go`/`corteza.go` и `helpers.mjs`
     (`mintToken` через `AGENT_SHARED_SECRET`, `SYSTEM_API`, RBAC helper).
2. **US1 (P1) — Канарейки и защита копий**: в `pnp-backup`
   `ransom_canary.go`, `ransom_incident.go`, `ransom_protect.go`,
   `ransom_loop.go`, перехваты `prune`/`destroy`/`due`/`CleanPoint`/`runVault`,
   `descriptors.go`/`backend.go`/`main.go` + unit-тесты.
   - *Независимая проверка*: unit-тесты агента + живой прогон этапа B на
     `test14` (после развёртывания `backup` через `apply.mjs` и запуска
     `backup-agent`) — уже даёт самостоятельную защиту копий без syslog.
3. **US2 (P2) — Дельта, расширения, записки, энтропия**: в `pnp-backup`
   `ransom_scan.go` + baseline в `Storage` + пре-бэкап проверка в `runBackup` и
   `ransom_status` в `recordSnapshot` + проверка архивов/тестов — независимо
   проверяется `ransom-check` и `clean-point` без включения канареек.
4. **US3 (P3) — Syslog детекция и корреляция**: в `lowcode`
   `anomaly/service/ransom_syslog.go` + `service.go` + hand-written REST
   `compose/rest/ransom.go` (`scan-syslog` и `incident-status`) + `router.go` +
   `wfevent` Definitions + unit/httptest-тесты.
   - *Независимая проверка*: `POST .../ransom/scan-syslog` на записи из Kafka/
     ClickHouse и чтение инцидента в `ransom_incidents`; проверка
     `/automation/event-types/` и `RequireRunAs`.
5. **US4 (P4) — UI, права, инструменты, стенд и E2E**:
   - `RuleChain` `confirm` (`rule-chain.ts`, `RuleChainBase.vue`,
     `RuleChainConfigurator.vue`, locale ru/en + `server/pkg/locale/src`),
     `chat_ransom.go` + `mcp/handlers/ransom.go` + регистрация (`chat_tools`/
     `handlers/index.go`).
   - `pnp-backup/compose` страницы/цепочки/RBAC и `docker-conf/test14`
     `backup-agent` сервис + `.env.example`.
   - Сборки (`lib/js` build+test, `compose` build, Go build+тесты), подъём
     на `test14` и прогон `tests/e2e_ransom.mjs` целиком (этапы A–E) + ручная
     визуальная проверка страницы в браузере (если доступна сессия — либо
     проверка API layout и инструкция пользователю).
6. **Завершение**: обновление `AGENTS.md` (раздел о ransomware-защите), явный
   отчёт о результатах всех тестов (включая несвязанные известные красные тесты),
   коммиты НЕ выполнять без явного запроса пользователя.

## Complexity Tracking

Нарушений принципов конституции, требующих обоснования, не выявлено.
Решения упростить хранение (compose-модули вместо таблиц ядра) и UI (штатные
page-блоки `RuleChain`/`RecordList`/`Metric` вместо новых Vue-компонентов)
уменьшают сложность и кодовую базу, а не увеличивают её.

## Повторная проверка Constitution Check после Phase 1

Проверены `research.md`, `data-model.md`, все три файла в `contracts/` и
`quickstart.md`:
- Все поля и переходы согласованы между `data-model.md` и контрактами (единые
  значения enum `status`, `severity`, `signal_source`, `ransom_status`).
- В `contracts/platform-api-and-events.md` закреплены точные HTTP-коды ошибок
  (`errors.InvalidData` → 400, `errors.Unauthenticated` → 403) и запрет
  передачи `api.OK()` вместе с ошибкой — `httpExecutor` корректно валит цепочку
  при ошибках RBAC (принцип VII).
- В `contracts/provisioning-and-ui.md` инвариант разблокировки источника при
  закрытии последнего активного инцидента дополнительно закреплён за слушателем
  `afterUpdate` в `ransom_trigger.go` (совпадает с `platform-api-and-events.md`
  и кодом `compose/service`), поэтому все пути смены статуса (REST, чат/MCP,
  `record/update`) консистентны. При реализации `SetIncidentStatus` и слушатель
  `syncSourceRansomLock` должны быть идемпотентными и не вызывать лишних
  повторных `Update` (проверять `prev != next` перед записью в `sources`, чтобы
  не было петли `afterUpdate` — слушатель пишет в `sources`, а не в
  `ransom_incidents`, поэтому петли нет вообще, но защита от лишних записей
  источника сохраняется).
- Подтверждение mutating действий в UI (`confirm`) и `Mutating: true` в
  инструментах, серверный RBAC, отсутствие секретов в открытом виде и
  неизменность `syslog-analysis` полностью соответствуют принципам I–VIII.

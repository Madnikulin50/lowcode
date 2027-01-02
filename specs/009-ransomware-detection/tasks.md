---
description: "Task list: распознавание ransomware в связке backup и syslog (009)"
---

# Tasks: Распознавание активности вирусов-шифровальщиков в связке с backup

**Input**: Design documents from `/specs/009-ransomware-detection/`
(plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md)

**Prerequisites**: plan.md ✅, spec.md ✅, research.md ✅, data-model.md ✅, contracts/ ✅

**Tests**: Включены — конституция (принцип II) требует зелёные тесты перед завершением;
unit-тесты являются приёмочным механизмом историй (см. quickstart.md §2).

**Organization**: Задачи сгруппированы по user story для независимой реализации и проверки.

**Пути — два репозитория**:
- `pnp-backup:` = `/home/maxim/work/pnp/pnp-backup/` (внешний репозиторий backup-агента)
- `lowcode:` = `/home/maxim/work/lowcode/` (платформа)

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Можно выполнять параллельно (разные файлы, нет зависимостей)
- **[Story]**: Принадлежность к user story (US1..US4 из spec.md)
- В описании задач указаны точные пути и, для полей с ограничениями, явные ссылки `data-model.md` + `Entity.field`

---

## Phase 1: Setup (Общая инфраструктура)

**Purpose**: Подготовка полей, типов и констант, общих для обоих репозиториев

- [X] T001 [P] Расширить `pnp-backup:compose/fields.mjs`: добавить поля источника `ransom_enabled`, `canary_enabled`, `syslog_hostname`, `ransom_status`, `ransom_incident`, `ransom_canaries`, `ransom_canary_state`, `ransom_last_check`, `ransom_last_verdict`, `ransom_lock_at`, `ransom_delta_pct`, `ransom_entropy_threshold`, `ransom_ext_list`, `ransom_note_masks` (типы/enum/default/диапазоны — строго по `data-model.md` §4 `Source.ransomEnabled`…`Source.ransomNoteMasks`) и поля снапшота `ransom_status`, `ransom_checked_at`, `ransom_scan_summary`, `vault_legal_hold` (по `data-model.md` §5 `Snapshot.ransomStatus`…`Snapshot.vaultLegalHold`); селекты через существующий хелпер `selectOptions`
- [X] T002 [P] Доработать `pnp-backup:compose/helpers.mjs`: `mintToken` — первый приоритет `AGENT_SHARED_SECRET` → `POST <AUTH_API>/agents/enroll` (образец в `pnp-syslog/compose/helpers.mjs`), затем старые варианты; добавить `sysBase` (env `SYSTEM_API` или замена суффикса `/compose`→`/system`); в `recordList` пробросить `refreshRate` (`extra.refreshRate ?? 5`); проверить, что `ensurePage` передаёт блоки через `withBlockIDs` и `layoutBlocks` с теми же `blockID` (урок из specs/004)
- [X] T003 [P] Добавить в `lowcode:server/pkg/wfevent/wfevent.go` константы `ResourceRansomIncident`, `PropIncident` и два `Def` (`onCreate`, `onEscalated`) в `Definitions()` со constraints `incident.incidentID/severity/status/signalSource/sourceID/hostname` (по `contracts/platform-api-and-events.md` §2); обновить `wfevent_test.go` (ожидания 4→6, наличие новых def)
- [X] T004 [P] Создать `lowcode:server/compose/service/ransomware_types.go`: ранги severity, наборы активных/терминальных статусов, enum `signalSource`, структуры `RansomEvidence`, входных параметров и статистики (по `data-model.md` §1–2), константы лимитов (20 примеров на категорию, 64 КБ поля канареек и т.п.)

---

## Phase 2: Foundational (Блокирующие предпосылки)

**Purpose**: Общие сервисные функции инцидентов и слушатель записей — без них не работает ни одна история

**⚠️ CRITICAL**: Ни одна user story не начинается, пока не завершена эта фаза

- [X] T005 Добавить в `pnp-backup:agent/types.go` поля `JobRequest` (`IncidentID`, `Status`, `Comment`, `OverrideRansomLock`, `Action`), `JobStatus.RansomStatus`/`RansomSummary`, поля `Source` (все `ransom_*`/`canary_*`/`syslog_hostname`/`SyslogHostname`), `Snapshot.RansomStatus`/`RansomCheckedAt`/`RansomScanSummary`/`VaultLegalHold`; в `pnp-backup:agent/corteza.go` распарсить новые поля в `sourceFrom`/`LoadSnapshot` и добавить `CreatedAt` в `composeRecord`
- [X] T006 Создать `pnp-backup:agent/ransomware_types.go`: `CanaryEntry`, `RansomCheckReport`, дефолтные списки расширений/масок записок/сжатых расширений, пороги, `SeverityRank`, функции вердикта (по `data-model.md` §1 «Правила серьёзности» и §6 инвариантам)
- [X] T007 Создать `lowcode:server/compose/service/ransom_incident.go`: `RansomIncidentService` с `UpsertIncident` (дедупликация активных по `source`/`hostname`, слияние `detectors`, эскалация severity/confidence, cooldown по `RansomIncident.cooldownUntil`, заполнение `cleanSnapshot` по `RansomIncident.cleanSnapshot`), `SetIncidentStatus` (таблица переходов из `data-model.md` §1, `RansomIncident.history` append, `RansomIncident.resolvedAt`/`resolvedBy`), `SyncSourceRansomLock` (инвариант `Source.ransomStatus`/`Source.ransomIncident`); RBAC-проверки через `DefaultAccessControl.CanUpdateRecord`/`CanUpdateRecordValueOnModuleField`; санитизатор секретов в `RansomIncident.evidence`
- [X] T008 Создать `lowcode:server/compose/service/ransom_trigger.go` со `StartRansomRecordTriggers()` (подписка `eventbus.For("compose:record")` On `afterCreate,afterUpdate` по образцу `risk_trigger.go`): эмиссия `wfevent` `OnCreate`/`OnEscalated` (только при росте ранга severity или переходе в `correlated`) и синхронизация блокировки источника при терминальном статусе; зарегистрировать вызов в `lowcode:server/compose/mcp/bridge.go` рядом с `StartRiskRecordTriggers()`
- [X] T009 [P] Создать `lowcode:server/compose/service/ransom_incident_test.go` (дедупликация, переходы статусов, cooldown, разблокировка источника, санитизация evidence) и `lowcode:server/compose/service/ransom_trigger_test.go` (доставка OnCreate/OnEscalated, отсутствие эмиссии на апдейтах `last_signal_at`) — sqlite in-memory по образцу `system/service` тестов
- [X] T010 [P] Создать `pnp-backup:agent/ransomware_types_test.go` (вердикты, ранги, лимиты примеров, разбор `unreadable` vs `missing` на уровне типов) и unit-тесты парсинга новых полей `sourceFrom`/`LoadSnapshot` в `pnp-backup:agent/corteza_test.go`

**Checkpoint**: Фундамент готов — типы/константы/сервис инцидентов/sлушатель событий существуют и покрыты тестами; можно начинать истории

---

## Phase 3: User Story 1 — Канарейки и автоматическая защита резервных копий (Priority: P1) 🎯 MVP

**Goal**: Канарейки на fs/smb обнаруживают шифрование, инцидент создаётся, деструктив `prune`/`destroy`/расписание блокируются, чистая копия защищается legal hold, закрытие оператором всё снимает (spec US1, FR-001..FR-005, FR-011..FR-016)

**Independent Test**: Чистый бэкап + снапшот в сейф → модификация канарейки → инцидент critical, источник blocked, `prune`/`destroy`/`due` отклонены/пропущены, `clean-point` возвращает снапшот до атаки, legal hold на копии в сейфе → канарейки пересозданы + инцидент закрыт → блокировки сняты (quickstart.md этап B)

### Implementation for User Story 1

- [X] T011 [P] [US1] Создать `pnp-backup:agent/ransomware_canary.go`: `EnsureCanaries` (реестр в `Source.ransomCanaries` по схеме `data-model.md` §4 `CanaryEntry`, имена без glob-метасимволов, содержимое с UUID, лимит ≤ 64), `CheckCanaries` с исходами `ok`/`modified`/`missing`/`unreadable` (ENOENT от доступного корня = missing, прочие ошибки = unreadable) и поддержкой SMB read-only (попытка записи → `readonly`), `RecreateCanaries` (удаляет только пути прошлого реестра), обёртку `exactPathsWalker` для исключения канареек из обхода
- [X] T012 [P] [US1] Создать `pnp-backup:agent/ransomware_incident.go`: `UpsertIncident` агента (та же дедупликация/эскалация/cooldown, что и платформенный T007 — правила в `contracts/agent-ransom-ops.md` §3; запись через `cz` с токеном вызывающего), обновление `Source.ransomStatus`/`Source.ransomIncident`/`Source.ransomLockAt` (инвариант из `data-model.md` §6)
- [X] T013 [US1] Создать `pnp-backup:agent/ransomware_protect.go`: фильтр `CleanPoint` (исключить `Snapshot.ransomStatus` `suspicious`/`infected`, снапшоты после `RansomIncident.firstSignalAt`; приоритет `RansomIncident.cleanSnapshot`), отказ `runVault` копировать подозрительные/инфицированные снапшоты, вынос копирования в переиспользуемый `vaultCopy`, `ProtectCleanPoint` (legal hold через `VaultStore.SetLegalHold` или защищённая копия + `Snapshot.vaultLegalHold`), накопление `RansomIncident.protectionWarnings` с повтором
- [X] T014 [US1] Внедрить перехваты в `pnp-backup:agent/agent.go` и `pnp-backup:agent/legal.go`: блокировки в `StartPrune`/`runPrune` (явный sourceID/policyID → ошибка; глобальный prune → пропуск locked с подсчётом), `StartDestroy`/`runDestroy`, фильтр заблокированных источников в `DuePolicies` (по `Source.ransomStatus == 'blocked'`), параметр `OverrideRansomLock` (только с токеном, имеющим update на sources); проверки дублируются внутри run-функций (defense in depth)
- [X] T015 [US1] Подключить проверку к бэкапу: в `pnp-backup:agent/agent.go` `runBackup` перед `backupSource` — быстрая проверка канареек (полный скан US2); вердикт канареек в `recordSnapshot` (поля `Snapshot.ransomStatus`/`Snapshot.ransomCheckedAt`/`Snapshot.ransomScanSummary` по `data-model.md` §5), при инциденте `high`/`critical` — блокировка источника
- [X] T016 [US1] Создать `pnp-backup:agent/ransomware_loop.go` (`StartRansomLoop`: фоновая проверка канареек включённых источников, интервал env `BACKUP_RANSOM_CHECK_INTERVAL` default 60s, дожим `protectionWarnings`) и подключить в `pnp-backup:main.go` (запуск рядом со `StartScheduler`)
- [X] T017 [US1] Регистрация операций: в `pnp-backup:agent/backend.go` — case-ы `ransom-check`/`ransom-canary-reset`/`ransom-protect` в `Call` и поля в `jobRequestFrom`; в `pnp-backup:agent/descriptors.go` — `sdk.Desc` типов `backup/ransom-check`, `backup/ransom-canary-reset`, `backup/ransom-protect` (поля по `contracts/agent-ransom-ops.md` §2/§5); в `pnp-backup:main.go` — `svc.Sync(...)` для трёх операций и читаемые алиасы `svc.Alias`
- [X] T018 [US1] Провижининг модулей инцидентов: в `pnp-backup:compose/apply.mjs` и `pnp-backup:compose/fields.mjs` — `ensureModule` для `ransom_incidents` (все поля по `data-model.md` §1: `RansomIncident.name`…`RansomIncident.history`, enum select-ов, `recordRel` на `sources`/`snapshots`, DateTime с `onlyDate:false`) и `ransom_state` (`RansomState.name`/`RansomState.valueJson` по `data-model.md` §3, НЕ `records.readOnly` на уровне модуля — только скрытие кнопок в UI), сидирование singleton `syslog-scanner`; обновление `url` существующей записи `agents` на `BACKUP_AGENT_URL`
- [X] T019 [P] [US1] Создать `pnp-backup:agent/ransomware_canary_test.go`, `ransomware_incident_test.go`, `ransomware_protect_test.go` и расширить `agent_test.go`/`legal` тесты: сценарии ok/modified/missing/unreadable/readonly, исключение канареек из walker, дедупликация/cooldown, отказ prune (явный+глобальный+skip locked), отказ destroy, фильтр due, CleanPoint-исключения, отказ vault-копии подозрительных, legal hold и warnings-retry

**Checkpoint**: US1 работает автономно — связка «канарейка → инцидент → защита копий → снятие оператором» проверяется без syslog-слоя

---

## Phase 4: User Story 2 — Обнаружение массового шифрования по дельте, расширениям, запискам и энтропии (Priority: P2)

**Goal**: Детекторы дельты/расширений/записок/энтропии ловят шифрование без канареек; снапшоты получают `ransom_status`, baseline обновляется при чистых бэкапах (spec US2, FR-006..FR-010)

**Independent Test**: 200 файлов + чистый снапшот → 60 файлов перезаписаны случайными байтами и переименованы в `.locked` + `HOW_TO_DECRYPT.txt` → `ransom-check` даёт `infected`/`suspicious` по дельте+расширениям+энтропии, снапшот помечен, в `clean-point` не попадает; легитимные 2–5 % изменений не дают ложных high/critical (quickstart.md этапы A/B)

### Implementation for User Story 2

- [X] T020 [US2] Создать `pnp-backup:agent/ransomware_scan.go`: обход источника через `FileWalker` (fs/smb) с исключением канареек, подсчёт дельты от baseline (changed/added/removed, `changedPct` с абсолютным минимумом файлов — пороги `Source.ransomDeltaPct`), поиск новых файлов по спискам `Source.ransomExtList` (+дефолты) и маскам записок `Source.ransomNoteMasks`, выборочная энтропия (исключение сжатых расширений, ≤64 КБ/файл, бюджет 16 МБ, дедлайн; порог `Source.ransomEntropyThreshold`) с лимитами обхода (50 000 файлов, `truncated`) — итоговый вердикт по правилам `data-model.md` §1
- [X] T021 [US2] Реализовать baseline-манифест в `pnp-backup:agent/ransomware_scan.go` (+файл `ransomware_baseline.go` при необходимости): загрузка `{path→{size,mtimeUnix,sha256≤1МБ}}` из `Storage` по ключу `ransom-baseline/<sourceID>.json` (`Storage.Get`), атомарная перезапись при вердикте `clean` (`Storage.Put`), fallback-перечень файлов последнего чистого `archive` снапшота (поток tar, по образцу `hashTarGz` в `legal.go`) или `restic ls`/`kopia ls`
- [X] T022 [US2] Интегрировать полный скан в бэкап: в `pnp-backup:agent/agent.go` `runBackup` — `ScanSourceForRansom` перед `backupSource` для источников с `Source.ransomEnabled` (дедлайн 60 с), вердикт в `recordSnapshot`; при чистом вердикте — обновление baseline; метрики дельты/расширений/записок/энтропии в `Snapshot.ransomScanSummary`; ручной запуск — через `ransom-check` (уже синхронная операция US1)
- [X] T023 [P] [US2] Создать `pnp-backup:agent/ransomware_scan_test.go` и `ransomware_baseline_test.go`: дельта-метрики и защита от шума на малых деревьях (<20 файлов), маски записок/расширения, энтропийный порог и исключения сжатых типов, `truncated`/лимиты, round-trip baseline в Storage (mem-реализация), fallback из tar, вердикты `clean`/`suspicious`/`infected` по таблице

**Checkpoint**: US2 работает автономно — `ransom-check` и пре-бэкап пометка ловят эмуляцию шифрования без срабатывания канареек

---

## Phase 5: User Story 3 — Раннее обнаружение по syslog и корреляция сигналов (Priority: P3)

**Goal**: Платформенный сканер по потоку syslog находит препарирование (vssadmin/wbadmin/bcdedit/av/brute-force/записки), дедуплицирует инциденты, коррелирует с backup-сигналами и публикует `wfevent ransom:incident` (spec US3, FR-017..FR-021)

**Independent Test**: Публикация тестовых сообщений от `ransom-test-host` в топик `syslog.events` → записи в ClickHouse → `POST /namespace/{ns}/ransom/scan-syslog` создаёт/обновляет инцидент с кодами сигнатур в `detectors`, повторное сканирование не плодит дубли, `/automation/event-types/` содержит `ransom:incident`, workflow без `run-as` отклоняется (quickstart.md этап C)

### Implementation for User Story 3

- [X] T024 [US3] Создать `lowcode:server/anomaly/service/ransom_syslog.go`: `WatchRansomSyslog(ctx, interval)` (тикер 60 s, recover+лог как в `window_scanner.go`) и `ScanRansomSyslog(ctx, namespaceID, opts)`: загрузка включённых `RansomRule` через `DefaultRecord.Find` (по `handle` модуля `ransom_rules`), компиляция `regexp.Compile("(?i)"+RansomRule.pattern)` (битый regex → skip+warn), выборка окна syslog из `syslog_events` (namespace из `RansomState`/`syslog-analysis`) через `DefaultRecord.Find` с `Query=windowFilter`, пороговый подсчёт `(code,hostname)` по `RansomRule.threshold`/`RansomRule.windowSec`, водяной знак в `RansomState.valueJson`, вызов `composeService` `UpsertIncident` — всё под `auth.ServiceUser()`; пропуск с `Skipped=true` при отсутствии модулей (без ошибок на стендах без backup)
- [X] T025 [US3] Подключить сканер к жизненному циклу: в `lowcode:server/anomaly/service/service.go` — инициализация указателя сканера в `Initialize`/`Watch` рядом с `WatchWindows` (отдельная переменная `DefaultRansomScanner`, чтобы nil-сканер не ломал существующие `ScanWindows`)
- [X] T026 [US3] Создать `lowcode:server/compose/rest/ransom.go` (`MountRansomRoutes(r)` в `lowcode:server/compose/rest/router.go` в защищённой группе): `POST /namespace/{namespaceID}/ransom/incident-status` (валидация переходов по `data-model.md` §1, RBAC `CanUpdateRecord`+`CanUpdateRecordValueOnModuleField` под `ctx` вызывающего, `DefaultRecord.Update`, затем `SetIncidentStatus`-побочки под `ServiceUser`; ошибки `errors.InvalidData`→400/`errors.Unauthenticated`→403, только `api.Send(w,r,err)` без `api.OK()`) и `POST /namespace/{namespaceID}/ransom/scan-syslog` (RBAC `CanUpdateModule` на `ransom_rules`, опц. `windowSec`, вызов сканера; ответ `RansomScanStats`)
- [X] T027 [US3] Провижининг сигнатур: в `pnp-backup:compose/fields.mjs` — `ransomRuleFields` (все поля по `data-model.md` §2 `RansomRule.name`…`RansomRule.enabled`); в `pnp-backup:compose/apply.mjs` — `ensureModule ransom_rules` + идемпотентное сидирование ≥10 сигнатур по списку `data-model.md` §2 (создавать только отсутствующие `code`, не затирать правки админа)
- [X] T028 [P] [US3] Создать `lowcode:server/anomaly/service/ransom_syslog_test.go` (RE2-матчинг категорий, порог brute-force 20/300с, водяной знак, skipped при отсутствии модулей, слияние в `correlated`), `lowcode:server/compose/rest/ransom_test.go` (httptest: 200 успех, 400 невалидный переход, 403 без права, 403 scan-syslog для роли без `module.update`) и обновить `lowcode:server/automation/rest/eventTypes_test.go` (присутствие `ransom:incident` onCreate/onEscalated)

**Checkpoint**: US3 работает автономно — syslog-сигналы создают/усиливают инциденты, дедупликация и `wfevent` подтверждены тестами

---

## Phase 6: User Story 4 — Дашборд, права, инструменты и стенд test14 (Priority: P4)

**Goal**: Наблюдаемость и управление: страница «Защита от шифровальщиков» с KPI/кнопками (confirm), RBAC роли, инструменты чата/MCP, сервис `backup-agent` в test14 (spec US4, FR-022..FR-026)

**Independent Test**: Пользователь без права закрытия получает 403 на смену статуса, `ransom-operator` закрывает инцидент; страница `ransom-protection` рендерится с KPI/кнопками; дашборд `syslog-analysis` продолжает работать; из карточки инцидента 3 клика до ручного восстановления (quickstart.md этапы D/E)

### Implementation for User Story 4

- [X] T029 [P] [US4] Добавить опцию `confirm` в `lowcode:client3/lib/js/src/compose/types/page-block/rule-chain.ts` (interface/defaults/applyOptions) и проверку `window.confirm(options.confirm)` в `lowcode:client3/web/compose/src/components/PageBlocks/RuleChainBase.vue` перед запуском; поле в `RuleChainConfigurator.vue` с ключами i18n `ruleChain.confirmLabel/confirmPlaceholder` в `lowcode:locale/{ru,en}/corteza-webapp-compose/block.yaml` + синхронная копия в `lowcode:server/pkg/locale/src/{ru,en}/...`
- [X] T030 [P] [US4] Создать `lowcode:server/compose/service/chat_ransom.go` — 6 инструментов (`ransom_incidents_list`, `ransom_incident_get`, `ransom_sources_status` — read; `ransom_incident_acknowledge`, `ransom_incident_resolve`, `ransom_scan_syslog` — `Mutating: true`), реализующих вызовы сервиса T007/T024 под `ctx` пользователя; подключить в реестр чат-инструментов по образцу подключения `chat_vault.go` (файл регистрации уточнить при чтении `chat_tools.go`/`chat.go`)
- [X] T031 [P] [US4] Создать `lowcode:server/compose/mcp/handlers/ransom.go` (`initRansom` + те же 6 инструментов через `s.AddTool`) и вызов `initRansom(ctx, s)` в `lowcode:server/compose/mcp/handlers/index.go`
- [X] T032 [US4] Создать `pnp-backup:compose/ransomware-pages.mjs`: страница `ransom-protection` (4 Metric KPI по `ransom_incidents`/`sources` с `refreshRate:5`, `h>=12`; RecordList активных инцидентов `h>=24` со ссылкой `clean_snapshot`; RecordList состояния источников; кнопка сканирования syslog), карточка инцидента (`Record` с `readOnlyFields` на служебных полях + 5 кнопок `RuleChain` с `confirm`), расширение страницы `source` (поля защиты + `readOnlyFields` на `ransom_status`/`ransom_incident`/`ransom_canaries`/… + 2 кнопки); подключить в `pnp-backup:compose/pages.mjs` (блоки строго через `withBlockIDs`/`layoutBlocks` — specs/004)
- [X] T033 [US4] Создать `pnp-backup:compose/ransomware-chains.mjs` (`buildRansomChains`): 8 цепочек по `contracts/provisioning-and-ui.md` §3 — `ransom-check-source`, `ransom-canary-reset` (confirm), `ransom-protect-incident`, 4 цепочки смены статуса через `http` узлы на `${platformBase}/namespace/<ns>/ransom/incident-status` с `Authorization: Bearer {{authToken}}` и `body` `{"incidentID":"{{incidentID}}","status":"..."}` (все — с `confirm`), `ransom-scan-syslog-chain`; подключить в `pnp-backup:compose/apply.mjs`
- [X] T034 [US4] RBAC в `pnp-backup:compose`: функция `grantRansomPermissions` (по образцу `pnp-invest/compose/helpers.mjs:845` — `PATCH <SYSTEM_API>/permissions/<roleID>/rules`): роль `ransom-operator` (создать при отсутствии) — read на namespace/pages/modules `sources`,`snapshots`,`ransom_incidents`,`ransom_rules` + `record.update`/`record.value.update` только на `ransom_incidents`; явные allow-правила для `admin`; вызов в `apply.mjs` (матрица — `contracts/provisioning-and-ui.md` §2)
- [X] T035 [US4] Стенд: добавить сервис `backup-agent` в `lowcode:docker-conf/test14/docker-compose.yml` (по `contracts/provisioning-and-ui.md` §4 — image `pnp-backup:test14`, `127.0.0.1:18087:8087`, `host.docker.internal:host-gateway`, volume `./data/ransom-sandbox:/ransom-sandbox`, env бакетов `backups-test14`/`vault-test14`, секреты только из `.env`) и подсказки `MINIO_ROOT_PASSWORD`/`BACKUP_NAMESPACE_ID` в `lowcode:docker-conf/test14/.env.example` (без секретов)
- [X] T036 [US4] Сборки: `cd lowcode/client3/lib/js && yarn build:dev && yarn test`; `cd lowcode/client3/web/compose && yarn build`; `cd lowcode/server && go build ./...`; `cd pnp-backup && go test ./... && make build-linux && docker build -t pnp-backup:test14 .` — всё зелёное

**Checkpoint**: US4 завершена — дашборд, права и инструменты работают; обе кодовые базы собираются

---

## Phase 7: Polish & Cross-Cutting Concerns

**Purpose**: Сквозная проверка, документация, отчётность

- [X] T037 [P] Создать `pnp-backup:tests/e2e_ransom.mjs` — сквозной E2E этапов A–E по `quickstart.md` (sandbox 200 файлов → чистый бэкап+сейф → атака канарейки/дельты → защита → syslog-инъекция в Kafka `syslog.events` от `ransom-test-host` → дедупликация → RBAC 403/200 → закрытие оператором → возврат `clean-point`/`due`; только каталог sandbox, никаких реальных файлов)
- [X] T038 [P] Дописать раздел «Ransomware-защита в связке backup и syslog (specs/009-ransomware-detection)» в конец `lowcode:AGENTS.md` (модули `ransom_*`, sync-операции агента, REST/`wfevent`, инструменты, опция `confirm`, особенности стенда test14 и внешних репо) — только добавление, без перезаписи чужих секций
- [ ] T039 Живая проверка на test14: перезапуск GoLand (новый код сервера — действие пользователя), `docker compose up -d backup-agent`, прогон `apply.mjs` с env из `quickstart.md` §3, запуск `node pnp-backup:tests/e2e_ransom.mjs`, контрольная проверка дашборда `syslog-analysis`
- [ ] T040 Итоговый отчёт: `git status` в обоих репозиториях (нет codegen-/build-мусора, секретов), перечисление несвязанных известных красных тестов (`pkg/dal` `TestAggregator*`/`TestStepAggregate*` и др.) явным текстом; коммиты НЕ выполнять без явного запроса пользователя

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: Независима — стартует сразу
- **Foundational (Phase 2)**: Зависит от Setup — БЛОКИРУЕТ все истории
- **User Stories (Phase 3–6)**: Все зависят от Foundational; далее — в приоритете P1→P4 (US1 является MVP)
- **Polish (Phase 7)**: Зависит от всех историй

### User Story Dependencies

- **US1 (P1)**: После Foundational; не зависит от других историй — **MVP**
- **US2 (P2)**: После Foundational; строится на полях/перехватах US1 (источник, снапшот, инцидент), но проверяется независимо (дельта-детектор без канареек)
- **US3 (P3)**: После Foundational; использует сервис инцидентов (T007) и модули (T018/T027), но тестируется независимо (syslog-инъекция)
- **US4 (P4)**: Зависит от US1–US3 (страницы/инструменты/цепочки ссылаются на операции всех слоёв)

### Within Each User Story

- Модели/типы → сервисы → точки интеграции → тесты; история закрывается checkpoint'ом

### Parallel Opportunities

- Phase 1: T001–T004 полностью параллельны (разные файлы/репозитории)
- Phase 2: T009–T010 параллельны с T005–T008 (тесты ↔ реализация в разных файлах; реализация T005→T007 последовательна)
- US1: T011∥T012 (канарейки ∥ инцидент-агент), затем T013–T017 последовательно, T018∥T019 после них
- US2: T023 после T020–T022
- US3: T024–T027 последовательны, T028 параллельно с T027 (разные файлы)
- US4: T029∥T030∥T031 (три независимых направления lowcode), затем T032–T036; T037∥T038 в Polish

---

## Parallel Example: User Story 1

```bash
# Параллельно после Foundational:
Задача: "Создать pnp-backup:agent/ransomware_canary.go (канарейки/walker)"
Задача: "Создать pnp-backup:agent/ransomware_incident.go (дедуп/блокировки)"
Задача: "Создать lowcode:server/compose/service/ransom_incident_test.go"

# Затем последовательно:
Задача: "Создать pnp-backup:agent/ransomware_protect.go (CleanPoint/legal hold)"
Задача: "Перехваты prune/destroy/due в agent.go и legal.go"
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Phase 1 (Setup) → Phase 2 (Foundational)
2. Phase 3 (US1) — канарейки + защита бэкапов уже дают самостоятельную ценность
3. **STOP and VALIDATE**: unit-тесты + ручной прогон quickstart.md этап B
4. Далее по желанию: US2 (дельта/энтропия) → US3 (syslog) → US4 (UI/стенд)

### Incremental Delivery

Каждая история добавляет ценность, не ломая предыдущие: US1 защищает копии без
syslog; US2 закрывает обход канареек; US3 даёт раннее предупреждение; US4 делает
всё наблюдаемым и управляемым.

### Parallel Team Strategy

- Разработчик A: lowcode-фундамент (T003/T004/T007–T009) + US3 (T024–T028)
- Разработчик B: pnp-backup (T001/T002/T005/T006 + US1/US2 + провижининг T032–T034)
- Разработчик C: UI/инструменты (T029–T031) + стенд/сборки (T035–T036)
- Завершение вместе: Polish (T037–T040)

---

## Notes

- [P] = разные файлы, нет зависимостей; [Story] — трассировка на spec.md
- Каждая история независимо завершается и тестируется (checkpoint)
- Тесты пишутся вместе с реализацией и должны быть зелёными до завершения (конституция II)
- Коммиты — только по явному запросу пользователя; `.specify/feature.json` не перезаписывать (параллельная сессия `011-c4-threat-modeling`)
- Проверка constrained-полей: все поля `Source.*`/`Snapshot.*` цитируются в T001, `RansomIncident.*`/`RansomState.*` — в T018, `RansomRule.*` — в T027 (явные ссылки `data-model.md` + `Entity.field`)

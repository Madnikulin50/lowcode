# Tasks: Прием данных от Kafka в модули

**Input**: дизайн-документы из `/specs/002-kafka-ingest/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md,
contracts/kafka-ingest-config.md, contracts/kafka-ingest-processing.md,
quickstart.md

**Tests**: включены — quickstart.md §1 определяет юнит-тесты как основную
валидацию, принцип II конституции требует зелёные тесты для нового кода.

**Organization**: задачи сгруппированы по пользовательским историям (US1
прямой прием P1, US2 обработка rule chain P2, US3 обработка workflow P3).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: параллелizable (другой файл, нет зависимостей от незавершённых задач)
- **[Story]**: US1/US2/US3 — привязка к истории из spec.md
- Пути — от корня репозитория

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: схема конфига и тестовый харнесс

- [x] T001 Расширить `ModuleConfigConnector` в
  `server/compose/types/module_connector.go` полями приема:
  `KafkaEnabled`, `KafkaRuleChainID`, `KafkaWorkflowRef`,
  `KafkaRunAsUserID`, `KafkaMaxAttempts`, `KafkaDLQ` (json-теги и
  правила — data-model.md «Конфиг приема»: `ModuleConfigConnector.kafkaEnabled`,
  `ModuleConfigConnector.kafkaRuleChainID`, `ModuleConfigConnector.kafkaWorkflowRef`,
  `ModuleConfigConnector.kafkaRunAsUserID`, `ModuleConfigConnector.kafkaMaxAttempts`,
  `ModuleConfigConnector.kafkaDLQ`)
- [x] T002 Создать `server/compose/service/kafka_ingest_test.go`:
  фейковый `kafkaReader` (очередь сообщений, счетчик коммитов), харнесс
  записи на sqlite in-memory по образцу
  `server/compose/service/record_duplicate_test.go` (`makeTestRecordService`,
  `id.Init`, `rbac.SetGlobal`), модуль-приемник с полями temperature/device

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: ядро consumer-менеджера и валидация — блокирует все истории

**⚠️ CRITICAL**: до завершения этой фазы работа над историями не начинается

- [x] T003 Тесты валидации конфига в
  `server/compose/service/kafka_ingest_test.go` (падают до реализации):
  включенный прием без brokers/topic — ошибка; без маппинга и без
  обработки — ошибка; chain+workflow одновременно — ошибка;
  `KafkaMaxAttempts` < 1 — ошибка (правила — data-model.md «Валидация»)
- [x] T004 Реализовать `validateModuleConnectorConfig(ctx, m)` в
  `server/compose/service/module.go` и вызвать в `Create` (до
  `store.CreateComposeModule`) и в `handleUpdate` (рядом с
  `validateModuleDedupRules`): правила из data-model.md «Валидация»,
  включая мягкую проверку существования chain (`DefaultRuleEngine`) и
  workflow (по ref) и пользователя run-as
- [x] T005 Создать каркас сервиса `kafkaIngest` в
  `server/compose/service/kafka_ingest.go`: менеджер подписок
  `map[moduleID]*subscription` с mutex; интерфейс читателя
  (`FetchMessage/CommitMessages/Close`) + фабрика поверх
  `segmentio/kafka-go` (SASL-креды из `SecretRefs` через
  `resolveConnectorSecrets`); `ReconcileAll(ctx)`,
  `ReconcileModule(ctx, m)`, `Stop(moduleID)`; статус и счетчики по
  data-model.md «Подписка» (`Подписка.state`, `Подписка.counters`)
- [x] T006 Реализовать цикл сообщения в
  `server/compose/service/kafka_ingest.go`: последовательный
  `FetchMessage` → `process` → `CommitMessages`; backoff 1с/2с/4с (cap
  30с) на ошибках чтения; состояние `error` с текстом последней ошибки
- [x] T007 Реализовать run-as identity helper в
  `server/compose/service/kafka_ingest.go`: контекст
  `auth.ServiceUser()` → `system/service.DefaultUser.FindByAny(ctx,
  userID)` → `auth.SetIdentityToContext` (паттерн
  automation/service/workflow.go:728-744); кэш identity на подписку;
  `KafkaRunAsUserID` пустой → пользователь, сохранивший модуль
- [x] T008 Реализовать retry/DLQ в
  `server/compose/service/kafka_ingest.go`: попытки ≤
  `ModuleConfigConnector.kafkaMaxAttempts` (data-model.md) с backoff;
  ленивое создание DLQ-модуля `kafka_dlq` (поля — data-model.md
  «DLQ-модуль») под ServiceUser; DLQ-запись по
  contracts/kafka-ingest-processing.md §4; ошибка записи DLQ → offset не
  коммитится
- [x] T009 Подключить жизненный цикл: вызов
  `DefaultKafkaIngest.ReconcileModule` после коммита в
  `server/compose/service/module.go` (`Create` ~строка 424, `updater`
  ~строка 650) и `DefaultKafkaIngest.ReconcileAll(ctx)` в
  `server/compose/service/service.go` `Activate` после
  `ReloadDALModels`
- [x] T010 Прогнать тесты T003 до зелёного:
  `cd server && go test ./compose/service/ -run 'KafkaIngest' -v`

**Checkpoint**: ядро готово — истории могут идти параллельно

---

## Phase 3: User Story 1 — Прямой прием сообщений в модуль (P1) 🎯 MVP

**Goal**: пользователь включает прием с маппингом — сообщения становятся
записями; статус виден в настройках (FR-001, FR-003, FR-004, FR-005,
FR-010, FR-011)

**Independent Test**: quickstart.md §2 — сообщение из kcat появляется
записью; выключение останавливает прием; рестарт сервера возобновляет

### Tests for User Story 1

- [x] T011 [US1] Тесты прямой записи в
  `server/compose/service/kafka_ingest_test.go` (падают до реализации):
  фейковый reader отдает JSON-сообщение → запись создана со значениями по
  маппингу (`ModuleConfigConnector.fieldMapping` + same-name fallback,
  data-model.md «Запись-приём»); коммит после успеха; счетчики
  received/written; невалидный JSON → retry → DLQ-запись с конвертом
  (data-model.md «Конверт сообщения») после N попыток; run-as identity на
  записи

### Implementation for User Story 1

- [x] T012 [US1] Реализовать `processDirect` в
  `server/compose/service/kafka_ingest.go`: parse `value` как JSON →
  переиспользование `mapToRecordSet` (service/connector.go:478) →
  `record.Create` от run-as контекста (T007); невалидный JSON/ошибка
  валидации → ошибка обработки в retry-цикл (T008)
- [x] T013 [P] [US1] Реализовать `testKafka` в
  `server/compose/service/connector.go` (диспатч `Test`, сейчас
  «not implemented»): dial брокеров + metadata-запрос топика; секреты
  через `resolveConnectorSecrets`; понятные ошибки по
  contracts/kafka-ingest-config.md
- [x] T014 [P] [US1] Создать `server/compose/rest/kafka_ingest.go`:
  `GET /namespace/{ns}/module/{id}/kafka-ingest/status` по
  contracts/kafka-ingest-config.md (state/lastError/counters); маршрут в
  `server/compose/rest/router.go`; проверка доступа к модулю
- [x] T015 [P] [US1] Обновить
  `client3/web/compose/src/components/Admin/Module/ConnectorSettings.vue`:
  в kafka-секции убрать алерт «not implemented», добавить переключатель
  приема, поля chain/workflow (текстовый ввод с подсказкой), run-as,
  attempts, DLQ, кнопку/блок статуса (опрос T014); ключи i18n
  `connector.kafka.ingest.*` в `locale/ru/corteza-webapp-compose/module.yaml`
  и `locale/en/corteza-webapp-compose/module.yaml`
- [x] T016 [US1] Прогон: `cd server && go test ./compose/service/ -run
  'KafkaIngest|Connector' -v` зелёный; сборка webapp compose зелёная

**Checkpoint**: US1 работает end-to-end — MVP готов к демо

---

## Phase 4: User Story 2 — Обработка через rule chain (P2)

**Goal**: сообщение проходит выбранную цепочку до записи; результат — из
финальных переменных цепочки; `__skip` — осознанное отклонение (FR-006)

**Independent Test**: quickstart.md §3 — цепочка обогащает/фильтрует;
валидное сообщение записано, отфильтрованное — skipped, битое — DLQ

### Tests for User Story 2

- [x] T017 [US2] Тесты chain-обработки в
  `server/compose/service/kafka_ingest_test.go` (падают до реализации):
  реальный rulesgo engine с простой цепочкой-трансформером; входные
  переменные envelope (`topic/key/value/partition/offset/json` —
  contracts/kafka-ingest-processing.md §2); запись из
  `ChainResult.Output`; `__skip` → счетчик skipped + коммит; ошибка узла →
  retry; engine не подключен → ошибка обработки (не коммит)

### Implementation for User Story 2

- [x] T018 [US2] Реализовать `processViaChain` в
  `server/compose/service/kafka_ingest.go`: сборка input-переменных,
  `service.DefaultRuleEngine.RunWithLog(ctx, KafkaRuleChainID, input,
  "kafka-ingest")`, маппинг выходных переменных на поля модуля
  (строковое приведение по kind), обработка `__skip`, ошибки — в
  retry-цикл (T008)

**Checkpoint**: US2 работает независимо; US1 не сломан

---

## Phase 5: User Story 3 — Обработка через workflow (P3)

**Goal**: сообщение запускает workflow; запись — из выходных переменных
по завершении (FR-007)

**Independent Test**: quickstart.md §4 — запись появляется после
завершения workflow; ошибка workflow — retry/DLQ

### Tests for User Story 3

- [x] T019 [US3] Тесты workflow-обработки в
  `server/compose/service/kafka_ingest_test.go` (падают до реализации):
  подмена exec-функции (инжектируемая переменная менеджера, по умолчанию
  `automationService.ExecWorkflowByRef`); вход — envelope + `__source` +
  `__moduleID`; запись из `WorkflowRunResult.Results`;
  `__skip` → skipped; ошибка/таймаут workflow → retry

### Implementation for User Story 3

- [x] T020 [US3] Реализовать `processViaWorkflow` в
  `server/compose/service/kafka_ingest.go`: `ExecWorkflowByRef(ctx,
  KafkaWorkflowRef, input, async=false)`, маппинг Results на поля,
  `__skip`, ошибки — в retry-цикл (T008); выбор ветки обработки в
  `process` по приоритету chain → workflow → direct

**Checkpoint**: все три истории независимо функциональны

---

## Phase 6: Polish & Cross-Cutting Concerns

- [x] T021 Обновить `AGENTS.md` (перечитать файл перед правкой — менялся):
  новый сервис `kafkaIngest` (consumer-пул, reconcile-хуки, DLQ
  `kafka_dlq`, статус-эндпоинт), поля `ModuleConfigConnector`, контракт
  обработки chain/workflow (`__skip`), заметка про текстовый ввод
  chain/workflow в UI v1
- [x] T022 Полная регрессия: `cd server && go build ./... && go test
  ./compose/...` зелёные (кроме известного предсуществующего
  `Test_sanitizer_Run`); сборка webapp compose зелёная
- [x] T023 Ручные сценарии quickstart.md §2–§5 при доступном окружении
  (redpanda + kcat); результаты — в отчёт
- [x] T024 Финальный коммит фичи (imperative, subject ≤ 50, тело — что и
  почему; конституция V), включая `specs/002-kafka-ingest/`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: без зависимостей
- **Foundational (Phase 2)**: после Setup — БЛОКИРУЕТ все истории
- **US1 (Phase 3)**: после Foundational
- **US2 (Phase 4), US3 (Phase 5)**: после Foundational; от US1 не зависят
  (общий файл kafka_ingest.go — последовательно с US1-задачами в нём)
- **Polish (Phase 6)**: после всех историй

### User Story Dependencies

- **US1 (P1)**: только Foundational (прямая запись — ветка `processDirect`
  общего цикла)
- **US2 (P2)**: только Foundational; использует тот же retry/DLQ/статус
- **US3 (P3)**: только Foundational; симметрична US2

### Parallel Opportunities

```text
После T010 (Foundational):
  Поток A (kafka_ingest.go):   T011 → T012   (затем US2: T017 → T018, US3: T019 → T020)
  Поток B (REST):              T014 [P]
  Поток C (connector test):    T013 [P]
  Поток D (UI + locale):       T015 [P]
Потоки B/C/D параллельны потоку A (разные файлы).
US2 и US3 последовательны относительно US1 (общий kafka_ingest.go).
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 + Phase 2 → ядро (валидация, менеджер, цикл, retry/DLQ,
   жизненный цикл)
2. Phase 3 (US1) → прямой прием + статус + UI
3. **STOP and VALIDATE**: quickstart.md §2 — MVP готов к демо

### Incremental Delivery

1. Setup + Foundational → ядро
2. + US1 (прямой прием) → MVP
3. + US2 (chain) → обработка цепочками
4. + US3 (workflow) → полный контур обработки
5. Polish → AGENTS.md, регрессия, коммит

---

## Notes

- [P] = другой файл, нет зависимостей от незавершённых задач
- Метка [USx] связывает задачу с историей из spec.md
- Тесты пишутся до реализации и падают (в Go — не компилируются) до неё
- Kafka в тестах не поднимается: читатель за интерфейсом, фейк в T002
- Коммит — после финальной регрессии (T024)

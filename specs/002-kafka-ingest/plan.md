# План реализации: Прием данных от Kafka в модули

**Ветка**: `002-kafka-ingest` (git-ветка не создавалась — git-хук не
установлен; работа идёт в текущей ветке `2026.10.x`) | **Дата**: 2026-11-29 |
**Спека**: [spec.md](spec.md)

**Ввод**: спецификация фичи из `specs/002-kafka-ingest/spec.md`

## Резюме

Managed Kafka consumer на модуль. Конфиг приема — расширение
`ModuleConfigConnector` (режим ingest: вкл/выкл, rule chain, workflow, run-as
пользователь, число попыток, DLQ). Новый сервис `kafkaIngest`
(`server/compose/service/kafka_ingest.go`) на `segmentio/kafka-go`
(уже в vendor) ведёт consumer-пул: reconcile при старте сервера и при
сохранении/удалении модуля; каждое сообщение → опциональная обработка
(chain через `DefaultRuleEngine.RunWithLog`, workflow через
`automationService.ExecWorkflowByRef`) → маппинг → `record.Create` от имени
run-as пользователя; offset коммитится только после успеха; после N попыток
сообщение падает в лениво создаваемый DLQ-модуль (`kafka_dlq`) и коммитится.
Статус/счетчики в памяти + REST-endpoint; проверка соединения — в
существующем `POST /connector/test`.

## Технический контекст

**Язык/версия**: Go (по `server/go.mod`), vendor-режим

**Основные зависимости**: `github.com/segmentio/kafka-go v0.4.51` (уже в
vendor); `rulesgo.EngineWithPersistence` (`service.DefaultRuleEngine`);
`automation/service.ExecWorkflowByRef`; существующий коннекторный стек
(`ModuleConfigConnector`, `connectorSvc`, `mapToRecordSet`); новых
зависимостей нет

**Хранилище**: существующие таблицы (конфиг — в строке модуля, DLQ —
записи auto-provisioned compose-модуля); отдельных миграций нет

**Тестирование**: `go test` (sqlite in-memory; reader Kafka за интерфейсом
для фейков; реальный `rulesgo` engine для цепочек обработки)

**Целевая платформа**: Linux-сервер (long-running consumer'ы в процессе
сервера)

**Производительность**: последовательная обработка на consumer (партиции
топика дают параллелизм); цель — запись ≤ 5 с p95 (SC-002) без обработки

**Ограничения**: consumer-пул в памяти одного инстанса сервера (не HA-группа);
при рестарте — повторное чтение с последнего закоммиченного offset
(at-least-once, дубли возможны — см. спеку); секреты только через Vault

**Масштаб**: десятки модулей-приемников на инстанс; сообщения — JSON ≤ 1 МБ

## Constitution Check

*ГЕЙТ: должен пройти до Phase 0. Перепроверен после Phase 1.*

| Принцип | Статус | Как обеспечено |
|---------|--------|----------------|
| I. Артефакты на русском | ✅ | Все артефакты фичи на русском |
| II. Зелёные тесты/сборки | ✅ | Новый код покрыт `go test` (compose/service); webapp-сборка зелёная после правок ConnectorSettings |
| III. Codegen-дисциплина | ✅ | Новых ресурсов/таблиц нет: конфиг — в существующей строке модуля, DLQ — compose-модуль; codegen не запускается |
| IV. Секреты через pkg/secrets/Vault | ✅ | Креды Kafka — через `SecretRefs` (существующий `resolveConnectorSecrets`); в логах/статусе — только маски/ошибки без значений |
| V. Коммиты по CONTRIBUTING.md | ✅ | Финальный коммит: imperative, subject ≤ 50 |
| VI. UI-конвенции | ✅ | ConnectorSettings.vue — `<script setup>`, i18n ru+en (`connector.kafka.ingest.*`) |
| VII. RBAC и подтверждения | ✅ | Запись — от run-as пользователя с реальными ролями через сервисный слой (права проверяются как при обычном create); управление приемом — существующий флоу сохранения модуля |
| VIII. AGENTS.md мастер | ✅ | В tasks — обновление AGENTS.md (kafka-инжест в разделах chat/коннекторов нет затронутых мест — правится секция коннекторов/модулей) |

Нарушений нет — Complexity Tracking не требуется.

## Структура проекта

### Документация (эта фича)

```text
specs/002-kafka-ingest/
├── plan.md              # этот файл
├── research.md          # Phase 0: решения и факты платформы
├── data-model.md        # Phase 1: сущности и правила
├── quickstart.md        # Phase 1: сценарии проверки
├── contracts/           # Phase 1
│   ├── kafka-ingest-config.md      # конфиг приема + валидация + статус-эндпоинт
│   └── kafka-ingest-processing.md  # конверт, контракты chain/workflow, DLQ
└── tasks.md             # Phase 2 (/skill:speckit-tasks)
```

### Исходный код (корень репозитория)

```text
server/compose/
├── service/
│   ├── kafka_ingest.go             # НОВЫЙ: сервис kafkaIngest (consumer-пул, reconcile,
│   │                               #   цикл сообщения, retry/backoff, DLQ, статус)
│   ├── kafka_ingest_test.go        # НОВЫЙ: тесты (фейковый reader, sqlite, реальный engine)
│   ├── module.go                   # validateModuleConnectorConfig в Create/handleUpdate;
│   │                               # reconcile-после-коммита (Create ~424, updater ~650)
│   ├── service.go                  # Activate(): reconcile всех приемников
│   └── connector.go                # testKafka (dial + metadata) в Test-диспатче
├── types/module_connector.go       # +KafkaEnabled/KafkaRuleChainID/KafkaWorkflowRef/
│                                   #  KafkaRunAsUserID/KafkaMaxAttempts/KafkaDLQ
├── rest/
│   ├── kafka_ingest.go             # НОВЫЙ: GET .../module/{id}/kafka-ingest/status
│   └── router.go                   # маршрут статуса
client3/web/compose/src/components/Admin/Module/
└── ConnectorSettings.vue           # kafka-секция: вкл, chain/workflow, run-as, attempts, DLQ
locale/{ru,en}/corteza-webapp-compose/module.yaml   # connector.kafka.ingest.* ключи
```

**Решение по структуре**: весь серверный код фичи — в существующих пакетах
compose; новый сервис — отдельным файлом по идиоме (`record_duplicate.go`,
`etl.go`). Webapp — точечное расширение существующего компонента.

## Complexity Tracking

> Заполняется только при нарушениях Constitution Check — нарушений нет.

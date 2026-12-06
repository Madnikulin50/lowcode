# Data Model: Прием данных от Kafka

Дата: 2026-11-29. Новых таблиц нет: конфиг — в существующем конфиге модуля,
DLQ — записи auto-provisioned compose-модуля, статус — в памяти процесса.

## Сущность: конфиг приема (`types.ModuleConfigConnector`, расширение)

Поля добавляются к существующей структуре (server/compose/types/
module_connector.go). Существующие kafka-поля (`kafkaBrokers`,
`kafkaTopic`, `kafkaGroup`) переиспользуются без изменений.

| Поле | Тип (JSON) | Правило | Требование |
|------|-----------|---------|------------|
| `kafkaEnabled` | bool | включение приема (push-режим) | FR-001, FR-004 |
| `kafkaBrokers` | string | список брокеров через запятую | обязателен при `kafkaEnabled` |
| `kafkaTopic` | string | топик | обязателен при `kafkaEnabled` |
| `kafkaGroup` | string | consumer group; пусто → `lowcode-ingest-<moduleID>` | по умолчанию |
| `kafkaRuleChainID` | string | ID rule chain для обработки перед записью | опционально (FR-006) |
| `kafkaWorkflowRef` | string | handle или ID workflow для обработки | опционально (FR-007) |
| `kafkaRunAsUserID` | string (uint64) | пользователь, от имени которого пишутся записи; обязателен при включении (UI подставляет включившего прием по умолчанию) | FR-005 |
| `kafkaMaxAttempts` | int | попыток обработки до DLQ (≥ 1) | по умолчанию 3 (FR-009) |
| `kafkaDLQ` | bool | писать в DLQ после исчерпания попыток | по умолчанию true (FR-009) |
| `secretRefs["kafkaPassword"]` (и `kafkaSasl*`) | string | ссылки на Vault-секреты | FR-002; только secretRefs |

Валидация (`validateModuleConnectorConfig`, service/module.go):

- `kafkaEnabled` → обязательны `kafkaBrokers`, `kafkaTopic`; либо
  `fieldMapping` (прямая запись), либо `kafkaRuleChainID`, либо
  `kafkaWorkflowRef` (FR-003);
- не более одного из `kafkaRuleChainID` / `kafkaWorkflowRef`;
- `kafkaMaxAttempts` ≥ 1; `kafkaRunAsUserID` — существующий активный
  пользователь (проверка мягкая — при сохранении);
- `kafkaRuleChainID` резолвится в `DefaultRuleEngine`, `kafkaWorkflowRef` —
  через workflow-lookup; отсутствие — ошибка сохранения с текстом.

## Сущность: конверт сообщения (вход обработки и DLQ)

| Поле | Источник | Назначение |
|------|----------|------------|
| `topic` | Kafka message | переменная/поле DLQ |
| `key` | Kafka message | переменная/поле DLQ |
| `value` | Kafka message (строка, JSON) | маппинг полей / обработка |
| `partition` | Kafka message | наблюдаемость / DLQ |
| `offset` | Kafka message | дедупликация пользователем / DLQ |

## Сущность: подписка (runtime, в памяти менеджера)

| Атрибут | Правило |
|---------|---------|
| ключ | moduleID (одна подписка на модуль; повторный reconcile — replace) |
| состояние | `stopped` → `running` ⇄ `error` (текст ошибки) → `stopped` |
| счетчики | `received`, `written`, `skipped`, `failed`, `dlq` |
| последняя ошибка | текст (без значений секретов) |

Переходы: reconcile на включённом модуле без подписки → старт; на
выключенном/удалённом → остановка; ошибка чтения брокера → `error` с
backoff-ретраями (подписка жива); сохранение модуля → restart подписки.

## Сущность: DLQ-модуль и запись (per namespace)

Модуль `kafka_dlq` (handle) создаётся лениво при первом DLQ-событии:
обычный compose-модуль (не readOnly; записи только через сервис приема и
вручную администратором).

Поля DLQ-модуля: `topic` (String), `key` (String), `value` (Text),
`partition` (Number), `offset` (Number), `error` (Text), `source_module`
(String, handle модуля-приемника), `created_at` (DateTime, системное).

Запись DLQ создаётся от ServiceUser-контекста с полным конвертом и текстом
ошибки последней попытки; неуспех записи в DLQ = offset не коммитится.

## Сущность: запись-приём

Запись в модуле-приемнике создаётся через `record.Create` от run-as
identity (паттерн workflow.go:728-744): права, валидация значений,
ревизии, bumpRecordCache, actionlog — как при ручном создании (FR-005).
Значения: по `fieldMapping` из распарсенного JSON `value` (same-name
fallback — переиспользование `mapToRecordSet`), либо из выходных
переменных chain/workflow (contracts/kafka-ingest-processing.md).

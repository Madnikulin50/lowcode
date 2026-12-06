# Контракт: конфиг приема Kafka и статус

Дата: 2026-11-29. Конфиг хранится в `ModuleConfigConnector` модуля
(переиспользует существующие `kafkaBrokers/kafkaTopic/kafkaGroup`).

## Конфиг приема (фрагмент конфига модуля)

```json
{
  "type": "kafka",
  "kafkaEnabled": true,
  "kafkaBrokers": "kafka1:9092,kafka2:9092",
  "kafkaTopic": "sensor-events",
  "kafkaGroup": "lowcode-sensors",
  "kafkaRuleChainID": "transform-sensors",
  "kafkaWorkflowRef": "",
  "kafkaRunAsUserID": "123456789",
  "kafkaMaxAttempts": 3,
  "kafkaDLQ": true,
  "fieldMapping": [
    { "field": "temperature", "source": "temp" },
    { "field": "device", "source": "device_id" }
  ],
  "secretRefs": { "kafkaPassword": "vault-item-handle" }
}
```

Правила: `kafkaRuleChainID` и `kafkaWorkflowRef` — взаимоисключающие;
включённый прием требует `fieldMapping` **или** один из них; `group`
пустой → `lowcode-ingest-<moduleID>`; `kafkaMaxAttempts` ≥ 1
(по умолчанию 3); `kafkaDLQ` по умолчанию true.

## Секреты (FR-002)

Ключи `secretRefs`: `kafkaPassword` (SASL/PLAINTEXT password), опционально
`kafkaSaslUsername` (или username inline, если не секрет). Значения
разрешаются через существующий `resolveConnectorSecrets` на старте
подписки; в статусе/логах/ошибках — никогда.

## Валидация при сохранении модуля

| Правило | Ошибка (RU, формулировка для UI) |
|---------|----------------------------------|
| включён приём без brokers/topic | «Укажите брокеров и топик Kafka» |
| нет ни маппинга, ни обработки | «Задайте маппинг полей или выберите цепочку/процесс обработки» |
| указаны и цепочка, и workflow | «Обработка задаётся либо цепочкой, либо процессом — не обоими» |
| цепочка не найдена | «Цепочка обработки с таким ID не найдена» |
| workflow не найден | «Процесс с таким именем/ID не найден» |
| пользователь run-as не найден | «Пользователь для записи не найден» |

## Проверка соединения (существующий `POST /api/compose/connector/test`)

Тело — фрагмент конфига (`{"type":"kafka","kafkaBrokers":"...","secretRefs":{...}}`).
Успех — `{"ok": true}`; проверка = dial брокеров + metadata-запрос
(топик). Ошибка — понятный текст (сеть/аутентификация/топик не найден).
Секреты разрешаются; значения не возвращаются.

## Статус приема (`GET /api/compose/namespace/{ns}/module/{id}/kafka-ingest/status`)

Ответ:

```json
{
  "enabled": true,
  "state": "running",
  "lastError": "",
  "counters": { "received": 120, "written": 118, "skipped": 1, "failed": 0, "dlq": 1 }
}
```

- `state`: `stopped` | `running` | `error` (при `error` — `lastError`);
- счётчики с момента старта текущего процесса сервера;
- ошибка доступа к модулю — стандартный 40x/403 compose API.

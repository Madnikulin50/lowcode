# Контракт: интеграция и провижининг платформы

**Исполняется**: `agents/syslog/compose/apply.mjs` + точечные доработки сервера.

## 1. System API: DAL-подключение ClickHouse

**Endpoint**: `POST {SYSTEM_API}/dal/connections/` (обновление — `PUT {SYSTEM_API}/dal/connections/{connectionID}`).

```json
{
  "handle": "syslog-clickhouse",
  "type": "corteza::system:dal-connection",
  "meta": { "name": "Syslog ClickHouse", "ownership": "syslog-analysis" },
  "config": {
    "dal": {
      "type": "corteza::dal:connection:dsn",
      "params": {
        "dsn": "clickhouse://default:${CLICKHOUSE_PASSWORD}@clickhouse:9000/syslog?dial_timeout=5s&read_timeout=30s"
      },
      "modelIdent": "syslog_events",
      "modelIdentCheck": []
    },
    "privacy": { "sensitivityLevelID": "0" }
  }
}
```

**Постусловие**: в ответе `GET` подключение не содержит непустого `issues`; smoke-запрос `SELECT 1` успешен. Пароль подставляется из env и не сохраняется в `applied.json`.

**Хранение пароля DSN (принцип IV, серверная доработка)**:
- `server/pkg/secrets/dal_connection.go`: `DalConnectionAAD(id)` = `"corteza:dal-connection:<id>"`, `EncryptDalConnectionDSN(id, dsn)` / `DecryptDalConnectionDSN(id, dsn)` — шифруется **только компонент пароля** в `net/url` (`enc1.<keyIdx>.<nonce>.<ct>`); DSN без пароля возвращается как есть; при непустом пароле и отсутствии `SECRET_FIELD_KEY` возвращается ошибка (fallback в plaintext запрещён).
- `server/system/service/dal_connection.go`: `Create` шифрует пароль после `nextID()` перед `store.CreateDalConnection`, а в `dalConnectionReplace` передаёт расшифрованную копию; `Update` при совпадающем DSN с маской `secrets.Mask` или пустым паролем сохраняет старый пароль (keep-old), иначе шифрует новый; чтение для DAL-runtime расшифровывает пароль. Легаси-строки с открытым паролем читаются как есть и перешифровываются при обновлении/стартовой миграции.
- `server/system/rest/dal_connection.go` (`makePayload`): пароль в `config.dal.params.dsn` всегда заменяется на `secrets.Mask` в ответах List/Read/Create/Update.

## 2. Серверная регистрация драйвера (обязательный фикс)

В `server/app/store.go` добавляется blank-import:
`_ "github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/clickhouse"`

## 3. ClickHouse DDL (явный шаг стенда)

Выполняется после создания схемы DAL (или создаёт таблицу до неё в точном соответствии с DAL-моделью):

```sql
CREATE DATABASE IF NOT EXISTS syslog;
CREATE TABLE IF NOT EXISTS syslog.syslog_events (
  id UInt64,
  created_at DateTime64(3, 'UTC') DEFAULT now64(3),
  timestamp DateTime64(3, 'UTC'),
  hostname String,
  severity UInt8,
  severityLabel String,
  facility String,
  process String,
  pid UInt32,
  message String,
  messageTemplate String,
  cursor String,
  raw String
) ENGINE = MergeTree
PARTITION BY toYYYYMM(timestamp)
ORDER BY (timestamp, hostname, process, id)
TTL timestamp + INTERVAL 30 DAY;
```
Идемпотентность TTL при повторном apply: `ALTER TABLE syslog.syslog_events MODIFY TTL timestamp + INTERVAL ${CLICKHOUSE_TTL_DAYS:-30} DAY;`

DDL выполняется через `docker exec <clickhouse-container> clickhouse-client` (без публикации портов ClickHouse на хост). Текстовые колонки — только `String` (DAL `AttributeToColumn` не использует `LowCardinality`, иначе `ColumnFits` инициирует ложные `ALTER`). Чтобы DAL принял `UInt8`/`UInt32` для полей `Number` (по умолчанию `Float64`), в `server/store/adapters/rdbms/drivers/clickhouse/dialect.go` (`ColumnFits`) добавляются соответствия `uint8 → float64/uint64` и `uint32 → float64/uint64`.

## 4. Compose API: модуль `syslog_events`

**Endpoint**: `POST {COMPOSE_API}/namespace/{nsID}/module/`

```json
{
  "handle": "syslog_events",
  "name": "Syslog Events",
  "config": {
    "records": { "readOnly": true },
    "dal": {
      "connectionID": "<id>",
      "ident": "syslog_events",
      "systemFieldEncoding": {
        "ownedBy": { "omit": true }, "createdBy": { "omit": true },
        "updatedAt": { "omit": true }, "updatedBy": { "omit": true },
        "deletedAt": { "omit": true }, "deletedBy": { "omit": true },
        "revision": { "omit": true }
      }
    },
    "connector": {
      "type": "kafka",
      "kafkaEnabled": true,
      "kafkaBrokers": "kafka:9092",
      "kafkaTopic": "syslog.events",
      "kafkaGroup": "lowcode-syslog-analysis",
      "kafkaRunAsUserID": "<adminUserID>",
      "kafkaMaxAttempts": 3,
      "kafkaDLQ": true,
      "fieldMapping": [
        { "field": "timestamp", "source": "timestamp" },
        { "field": "hostname", "source": "hostname" },
        { "field": "severity", "source": "severity" },
        { "field": "severityLabel", "source": "severityLabel" },
        { "field": "facility", "source": "facility" },
        { "field": "process", "source": "process" },
        { "field": "pid", "source": "pid" },
        { "field": "message", "source": "message" },
        { "field": "messageTemplate", "source": "messageTemplate" },
        { "field": "cursor", "source": "cursor" },
        { "field": "raw", "source": "raw" }
      ]
    }
  },
  "fields": [ "…все поля из data-model.md с config.dal.encodingStrategy.plain.ident = <имя поля>…" ]
}
```

**Статус приема**: `GET {COMPOSE_API}/namespace/{nsID}/module/{moduleID}/kafka-ingest/status` → `{ "enabled": true, "state": "running", "counters": {...} }`.

## 5. Расширение `GET .../record/report` (TOP-N)

Текущие параметры (`metrics`, `dimensions`, `filter`) дополняются необязательными:
- `limit` (`uint`, 1..1000, по умолчанию 0 = без лимита) — ограничивает число групп агрегации;
- `sort` (строка: `count` | `count DESC` | `count ASC` | `<metricAlias> DESC`, по умолчанию — сортировка по dimension, как сейчас).

Пример для топ-10 шаблонов ошибок:
```
GET /compose/namespace/{ns}/module/{mod}/record/report?dimensions=messageTemplate&filter=severity <= 3 AND timestamp >= DATE_SUB(NOW(), INTERVAL 1 HOUR)&limit=10&sort=count DESC
```
(фильтр — выражение DAL QL, а не сырой SQL ClickHouse; вычитание интервала — `DATE_SUB(NOW(), INTERVAL 1 HOUR)`, см. `compose/types/chart/util.ts`)

Совместимость: без новых параметров SQL и ответ не меняются. Параметры валидируются по белому списку имён метрик/dimension (защита от SQL-инъекции через `sort`).

## 6. Anomaly API: оконные правила и находки

**Создание правила**: `POST {API}/namespace/{nsID}/anomaly/rule/`
```json
{
  "moduleID": "<moduleID>",
  "field": "count",
  "detector": "error_spike",
  "threshold": 3,
  "enabled": true,
  "params": "{\"windowSec\":60,\"minSamples\":20,\"minCount\":10,\"minAbsDelta\":15}"
}
```
Допустимые `detector` (новые): `frequency_spike`, `error_spike`, `new_pattern`, `noisy_process`. Для них `field` = `count` (или `messageTemplate` у `new_pattern`). Сервер валидирует модуль, поле, детектор и `params` (`windowSec >= 10`, `threshold > 0`).

**Запуск**: оконный runner выполняется раз в минуту автоматически вместе с сервисом `server/anomaly` (отдельный цикл от 5-минутного поточечного сканера). Ручной запуск для тестов: `POST {API}/namespace/{nsID}/anomaly/scan-window` — добавляется **вручную** в `server/anomaly/rest/router.go` + обработчик в `server/anomaly/rest/` (без правки `rest.yaml` и запуска `codegen-legacy`; RBAC: `CanSearchRecordsOnModule`, возвращает `{ "windowsProcessed": N, "findingsUpserted": M }`).

**Список находок**: `GET {API}/namespace/{nsID}/anomaly/?moduleID={moduleID}` — возвращает находки с полем `subjectKey` (колонка `subject_key` в `anomaly_findings`) и расширенным `explanation` (`kind`, `subjectKey`, `windowStart`, `windowEnd`, `currentValue`, `baselineValue`, `sampleRecordIDs`, `sourceFilter`), см. `data-model.md` §6.

**События workflow**: при создании/переоткрытии эмитится `anomaly:finding` (`onCreate`/`onReopen`) с прежним конвертом `{finding, rule}` — обратная совместимость сохранена.

## 7. Проверка идемпотентности `apply.mjs`

Повторный запуск `apply.mjs` не создаёт дублей namespace, подключения, модуля, графиков, страниц и правил (поиск по `handle`/`slug`; у правил — по `(moduleID, detector, field)`). Пароли и DSN с паролем в git и `applied.json` не попадают.

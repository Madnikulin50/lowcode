# Модель данных (Phase 1): Агент сбора syslog и аналитика в реальном времени

**Фича**: `004-syslog-analysis` | **Дата**: 2026-12-15

## 1. Событие syslog (`SyslogEvent`)

Логическая единица потока: рождается в Rust-агенте, передаётся в Kafka-топике
`syslog.events` и сохраняется как запись compose-модуля `syslog_events` в
ClickHouse.

| Поле | Тип в модуле | Колонка ClickHouse (`plain`) | Источник journald | Правила валидации |
|---|---|---|---|---|
| `id` | системный ID | `UInt64` PK | генерируется платформой (`record.Create`) | > 0, уникален |
| `timestamp` | `DateTime` | `DateTime64(3, 'UTC')` | `__REALTIME_TIMESTAMP` (мкс epoch) | UTC, обязательное |
| `hostname` | `String` | `String` | `_HOSTNAME` (fallback — hostname агента) | непустое, ≤ 255 |
| `severity` | `Number` | `UInt8` | `PRIORITY` (0..7) | 0..7; 0=emerg … 3=err … 7=debug |
| `severityLabel` | `String` | `String` | маппинг 0→`emerg`, 3→`err`, … | вычисляется агентом |
| `facility` | `String` | `String` | `SYSLOG_FACILITY` (0→`kern`, 1→`user`, …) | непустое; при отсутствии — `unknown` |
| `process` | `String` | `String` | `SYSLOG_IDENTIFIER` или `_COMM` | ≤ 255; при отсутствии — `unknown` |
| `pid` | `Number` | `UInt32` | `_PID` | ≥ 0 |
| `message` | `Text` | `String` | `MESSAGE` (UTF-8; нестроковое — JSON) | обрезается до 32 КБ с пометкой `…[truncated]` |
| `messageTemplate` | `Text` | `String` | нормализованный `message` | ≤ 1 КБ; правила — `contracts/syslog-event.md`; `Text`, чтобы `RunXSS` не вырезал плейсхолдеры `<NUM>`/`<IP>` как HTML-теги |
| `cursor` | `Text` | `String` | `__CURSOR` | непустое для journald; ключ дедупликации |
| `raw` | `Text` | `String` | исходная JSON-строка journalctl / строка файла | обрезается до 64 КБ |

**Совместимость типов с DAL**: текстовые колонки создаются только как `String`
(без `LowCardinality(...)`): DAL `AttributeToColumn` для `TypeText` ожидает
`String`, а обёртка `LowCardinality` не проходит `ColumnFits` и вызывает ложные
`ALTER TABLE`. Для целочисленных `UInt8`/`UInt32` в `drivers/clickhouse/dialect.go`
(`ColumnFits`) добавляется совместимость с `Float64`/`UInt64`, которую DAL по
умолчанию назначает полям типа `Number`.

**Системные колонки DAL**: чтобы не усложнять таблицу ClickHouse, у системных
полей модуля (`ownedBy`, `createdBy`, `updatedBy`, `updatedAt`, `deletedAt`,
`deletedBy`, `revision`) в `module.config.dal.systemFieldEncoding` выставляется
`omit: true`, кроме `id` (`UInt64`) и `createdAt` (`DateTime64(3, 'UTC')` — для
совместимости DAL-фильтров). Записи append-only, модуль `records.readOnly: true`
(создание возможно только через сервис kafka-ingest от `runAsUser`, update/delete
из UI запрещены — MergeTree не рассчитан на частые мутации).

**Индекс сортировки и TTL (явный DDL стенда)**:
- `ENGINE = MergeTree`
- `PARTITION BY toYYYYMM(timestamp)`
- `ORDER BY (timestamp, hostname, process, id)` — покрывает окна дашборда и
  оконные агрегации аномалий
- `TTL timestamp + INTERVAL 30 DAY` (настраивается `CLICKHOUSE_TTL_DAYS`)

## 2. Состояние агента (`AgentState`)

Хранится в `/data/state.json` внутри named volume `syslog-agent-state`
(атомарная запись: `state.json.tmp` → `fsync` → `rename`).

| Поле | Тип | Описание |
|---|---|---|
| `version` | `u32` | Версия формата (1) |
| `source` | `string` | `journald` или `file` |
| `cursor` | `string?` | Последний курсор journald, **подтверждённый ACK Kafka** |
| `filePosition` | `object?` | `{device, inode, offset}` — только для fallback-режима |
| `publishedTotal` | `u64` | Всего подтверждено брокером за жизнь state-файла |
| `updatedAt` | `string` | RFC3339 UTC последней записи |

При первом запуске `cursor == null` → агент запускает `journalctl -f -n 0`
(без выгрузки истории) и сохраняет первый подтверждённый курсор.

## 3. Подключение DAL (`DALConnection` в System API)

- `handle`: `syslog-clickhouse`
- `type`: `corteza::system:dal-connection`
- `config.dal.type`: `corteza::dal:connection:dsn`
- `config.dal.params.dsn`: `clickhouse://<user>:<pass>@clickhouse:9000/<db>?dial_timeout=5s&read_timeout=30s` (учётные данные из env стенда, в git не попадают).
  **Хранение секрета**: при `Create`/`Update` DAL-подключения пароль внутри DSN
  шифруется через `pkg/secrets` (`enc1.<keyIdx>.<nonce>.<ct>`, AAD
  `corteza:dal-connection:<id>`); расшифровывается только для DAL-runtime.
  В REST-ответах (`system/rest/dal_connection.go` `makePayload`) пароль заменяется
  на `secrets.Mask`; при `Update` маска или пустой пароль при неизменном DSN
  сохраняет старое значение (keep-old). Без `SECRET_FIELD_KEY` сохранение DSN
  с паролем отклоняется (принцип IV).
- `config.dal.modelIdent`: `syslog_events`

## 4. Модуль `syslog_events` (Compose)

- `namespace`: `syslog-analysis`
- `config.dal`: `{ connectionID, ident: "syslog_events", systemFieldEncoding: {...} }`
- `config.connector`: `{ type: "kafka", kafkaEnabled: true, kafkaBrokers: "kafka:9092", kafkaTopic: "syslog.events", kafkaGroup: "lowcode-syslog-analysis", kafkaRunAsUserID, kafkaMaxAttempts: 3, kafkaDLQ: true, fieldMapping: [...] }`
- `config.records.readOnly`: `true` (блокирует `Update`/`Undelete`/`Delete` в сервисном слое `server/compose/service/record.go:1940,2559,2828`; `DefaultRecord.Create` эту проверку не выполняет, поэтому kafka-ingest продолжает писать — фиксируется unit-тестом).

## 5. Оконные правила и baseline аномалий

Расширяется существующая модель `server/anomaly` (без новых таблиц и ресурсов
codegen): правило `AnomalyRule` получает новые значения `detector`,
`AnomalyBaseline` — ключ по субъекту, а `AnomalyFinding` — колонку `subjectKey`
для дедупликации оконных находок.

### `AnomalyRule` (существующая таблица)

| Поле | Значение для syslog |
|---|---|
| `moduleID` | ID модуля `syslog_events` |
| `field` | `count` (для `frequency_spike`, `error_spike`, `noisy_process`) или `messageTemplate` (для `new_pattern`) |
| `detector` | `frequency_spike` \| `error_spike` \| `new_pattern` \| `noisy_process` |
| `threshold` | Множитель σ для статистических детекторов (по умолчанию 3.0) или множитель роста |
| `params` | JSON-строка: `{"windowSec":60,"minSamples":20,"minCount":10,"minAbsDelta":15,"maxSubjects":50}` |
| `enabled` | `true` (обязательно явно — при пропуске REST ставит `false`) |

Валидация в `rest/rule.go`: проверка существования модуля/поля, известного
детектора и диапазона `threshold`/`params` (сейчас отсутствует — добавляется).

### `AnomalyBaseline` (оконный режим)

Существующая таблица хранит одну строку на `ruleID`. Для оконных правил ключ
состояния расширяется до `(ruleID, subjectKey)`:

- `global` — весь поток (`frequency_spike`);
- `severity:error` — события `severity <= 3` (`error_spike`);
- `process:<name>` — топ процессов по событиям в окне (`noisy_process`);
- `templates` — множество известных хешей `messageTemplate` (`new_pattern`).

Поля `state` (JSON):
```json
{
  "subjectKey": "process:sshd",
  "watermark": "2026-12-15T12:00:00Z",
  "count": 42,
  "mean": 3.2,
  "m2": 18.4,
  "ewma": 2.9,
  "knownTemplates": {"sha256:...": "2026-12-15T11:59:00Z"}
}
```
Совместимость со старым сканером: старые точечные правила продолжают работать
как прежде; оконный runner обрабатывает только правила с новыми детекторами.

## 6. Находка аномалии (`AnomalyFinding`)

Существующие поля: `findingID`, `ruleID`, `moduleID`, `recordID` (для оконной
находки — последнее событие окна, representative), `score`, `severity`
(`low|medium|high`), `status` (`new|acknowledged|resolved|false_positive`),
`explanation`.

Новое поле: **`AnomalyFinding.subjectKey`** (`json:"subjectKey,omitempty"`,
колонка `subject_key`, `dal=text:255`, default `""`). У точечных находок
старого сканера пустое (`""`), у оконных — `global`, `severity:error`,
`process:<name>`, `templates`. Индекс `idx_rule_subject (rel_rule, subject_key)`
объявляется в `server/codegen/def/anomaly.go`; колонка добавляется миграцией
`fix_2026_12_15_extendAnomalyFindingsForWindowSubject` через `addColumn` в
`server/store/adapters/rdbms/upgrade_fixes.go`; ручная секция `anomaly` в
`server/store/adapters/rdbms/rdbms.gen.go` дополняется полем и lookup-методом.

Расширенная структура `explanation` (JSON) для оконных находок:
```json
{
  "kind": "error_spike",
  "subjectKey": "severity:error",
  "detector": "error_spike",
  "threshold": 3,
  "windowStart": "2026-12-15T12:01:00Z",
  "windowEnd": "2026-12-15T12:02:00Z",
  "currentValue": 200,
  "baselineValue": 2.5,
  "score": 12.4,
  "sampleRecordIDs": ["10241", "10242", "10243"],
  "sourceFilter": "timestamp >= '2026-12-15T12:01:00Z' AND timestamp < '2026-12-15T12:02:00Z' AND severity <= 3"
}
```

**Dedup/upsert**: для оконных находок (`subjectKey != ""`) активная находка
ищется по `(ruleID, subjectKey)` со `status IN ('new','acknowledged')` через
индекс `idx_rule_subject`. Повторное срабатывание в новом окне обновляет
существующую строку, переводит `status → new` и эмитит
`anomaly:finding/onReopen`; если аномалия не повторяется 3 окна подряд —
`status → resolved` автоматически. Точечные находки (`subjectKey == ""`)
продолжают дедуплицироваться по прежнему ключу `(ruleID, recordID)`.

## 7. Дашборд и страницы пространства `syslog-analysis`

- **Страница «Обзор» (`overview`)**:
  - Фильтры (page variables): `timeRange` (`5m|1h|24h`, по умолчанию `1h`), `severity` (`all|err|warning|info`).
  - Метрики (`Metric`, `refreshRate: 5`): событий за окно, ошибок (`severity <= 3`), критических (`severity <= 2`), активных процессов.
  - Графики (`Chart`, `refreshRate: 5`):
    - линия `DATE_FORMAT(timestamp, '%Y-%m-%d %H:%i:%s')` / `toStartOfMinute(timestamp)` → `count(ID)` (динамика);
    - doughnut по `severityLabel`;
    - bar по `facility`;
    - bar по `hostname`;
    - bar top-10 `process`;
    - таблица/bar top-10 `messageTemplate` по `severity <= 3` (с `limit=10&sort=count DESC` — новый параметр record-report).
  - Лента (`RecordList`, `refreshRate: 5`): последние 50 событий, сортировка `timestamp DESC`, подсветка строк `severity <= 3`.
- **Страница «Аномалии» (`anomalies`)**:
  - Блок `Anomaly` (`refreshRate: 5`) по модулю `syslog_events` + график динамики находок по `createdAt`;
  - переход «Показать события» ведёт на список `syslog_events` с предзаполненным `sourceFilter`.
- **Страница «События» (`events`)**:
  - `RecordList` всех полей с поиском и фильтрами, `Record` — карточка события (read-only).

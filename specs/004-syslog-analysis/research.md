# Исследование (Phase 0): Агент сбора syslog и аналитика в реальном времени

**Фича**: `004-syslog-analysis` | **Дата**: 2026-12-15

Все неизвестные из Technical Context закрыты исследованием кода платформы и
экосистемы Rust. Найдено **три скрытых блокера**, которые не видны на уровне
спецификации: незарегистрированный ClickHouse-драйвер, отсутствие TTL/TOP-N в
автоматическом DDL/Chart API и непригодность штатного `server/anomaly` для
оконного анализа больших потоков.

---

## R1. ClickHouse как DAL-хранилище модуля `syslog_events`

**Decision**:
1. Зарегистрировать ClickHouse-драйвер blank-import'ом в `server/app/store.go`.
2. Использовать native-протокол `clickhouse://user:pass@clickhouse:9000/syslog?...` (порт **9000**, не HTTP 8123).
3. Поля модуля создавать с `config.dal.encodingStrategy.plain` — реальными колонками, а не в общем JSON `values`.
4. Схему таблицы (ORDER BY, партиции, TTL 30 дней) создавать явным идемпотентным DDL-шагом стенда, а не полагаться на авто-DDL.

**Rationale (подтверждено кодом)**:
- Драйвер реализован (`server/store/adapters/rdbms/drivers/clickhouse/`: `connect.go:19`, `dal.go:13`), но в `server/app/store.go:3-9` импортированы только MSSQL/MySQL/Postgres/SQLite. Без blank-import подключение падает с `unknown store type`.
- `NewConfig` (`connect.go:58-87`) принимает только DSN со схемой `clickhouse://`, которая в `clickhouse-go` означает native-протокол (порт 9000).
- Подключение создаётся через System API `POST /dal/connections/` (`type: "corteza::system:dal-connection"`, `config.dal.type: "corteza::dal:connection:dsn"`, `params.dsn`). При ошибке соединения API может вернуть 200, но записать `Issue` — провижининг обязан проверять `issues` и делать smoke-запрос.
- Авто-DDL (`data_definer.go:41-115`) создаёт `MergeTree ORDER BY (id)` без TTL и без возможности передать `clickhouse:engine`/`partition_by` через REST модуля (`ModuleToModel` в `server/compose/service/module.go:1384-1389` заполняет `Refs` только метаданными модуля).
- Без `encodingStrategy.plain` поля попадают в JSON-колонку `values`, что убивает производительность фильтров и `GROUP BY`.

**Alternatives considered**:
- HTTP-интерфейс ClickHouse `:8123` — требует доработки `NewConfig`, для native-протокола выгод нет.
- Расширение `ModuleConfigDAL` параметрами engine/order/ttl — полезно платформе в перспективе, но избыточно для MVP; явный DDL в провижининге проще и прозрачнее.
- Хранение полей в JSON `values` — проще маппинг, но аналитика идёт по `JSONExtract` и не масштабируется до 10 млн строк.

---

## R2. Дашборд реального времени поверх DAL

**Decision**:
1. Использовать штатные Compose-блоки `Chart`, `Metric`, `RecordList` с `options.refreshRate: 5` и `showRefresh: true` — **без изменений Vue-кода**.
2. Общие фильтры дашборда (окно времени, severity) передавать через page variables в `filter` каждого блока.
3. Для блоков «Топ ошибок / шаблонов» добавить в `GET .../record/report` необязательные параметры `limit` и `sort` (сортировка по `count DESC` до лимита), т.к. сейчас отчёт сортирует только по dimension и не ограничивает число групп.

**Rationale (подтверждено кодом)**:
- Автообновление уже встроено: `usePageBlockBase.js:22-24, 83-88` запускает `setInterval` при `refreshRate >= 5`; поддержано в Chart (`ChartBase.vue:283-286`), Metric (`MetricBase.vue:428-434`), RecordList (`RecordListBase.vue:922-924`) и в общем `Configurator.vue:255-281` (i18n ru/en уже есть).
- Графики и метрики вызывают `recordReport` → `Record.Report` → DAL pipeline `Datasource → Aggregate` (`server/compose/service/record.go:3395-3418`). RDBMS-оптимизатор переносит агрегацию в SQL ClickHouse (`COUNT`, `GROUP BY`, `WHERE`, `formatDateTime` через `DATE_FORMAT` — `drivers/clickhouse/ql.go:183-190`).
- Кэш отчётов (5 минут) сбрасывается при каждом `record.Create` (`record.go:2103-2105`), поэтому polling видит свежие данные.
- `recordReportToAggPipelineStep` (`record.go:3293-3393`) всегда добавляет `count(ID)` и сортирует по `dimension_i`, но не умеет `ORDER BY count DESC LIMIT N`. Для `GROUP BY messageTemplate` без лимита кардинальность неограничена — это риск для SC-003 (≤ 3 с на 10 млн строк).

**Alternatives considered**:
- Добавлять собственный таймер во Vue — дублирует готовый механизм.
- Считать топы на клиенте из полной выборки — переносит тысячи групп в браузер, не решает проблему.
- Отдельный сервис аналитики мимо DAL — теряет RBAC и штатные блоки.

---

## R3. Аналитика аномалий: почему штатного сканера мало и как строить оконный анализ

**Decision**:
1. **Переиспользовать** модели `AnomalyRule`/`AnomalyFinding` (основная БД), REST `/namespace/{ns}/anomaly/...`, блок `Anomaly`, события `anomaly:finding` (`onCreate`/`onReopen`) и шаблон `anomaly-explain`.
2. **Добавить в `server/anomaly` инкрементальный оконный runner** (наряду с существующим поточечным сканером, не ломая его):
   - Детекторы: `frequency_spike`, `error_spike`, `new_pattern`, `noisy_process`.
   - Запуск раз в минуту (настраивается), чтение только **новых окон** по watermark (`lastScannedAt`), агрегаты `COUNT(*) GROUP BY ...` через DAL/ClickHouse.
   - Baseline по субъекту (`global`, `severity`, `hostname`, `process`) в `AnomalyBaseline` (ключ `(ruleID, subjectKey)`), алгоритм — Welford/EWMA поверх поминутных счётчиков (порог в σ или кратный рост, минимум наблюдений и абсолютный минимум событий против ложных срабатываний на тишине).
   - `new_pattern`: шаблоны текущего окна, отсутствующие в истории до окна (по нормализованному полю `messageTemplate`).
   - Upsert находки по `(ruleID, subjectKey)`: повторное срабатывание обновляет `score`, `explanation` (текущее/базовое значение, окно, `sampleRecordIDs`, `sourceFilter`) и переводит в `new` (`onReopen`), а не плодит находку на каждое событие.
3. Нормализацию шаблона (`messageTemplate`) выполнять **в агенте** детерминированной функцией (маскирование чисел, PID, UUID/hex, IP) — шаблон сразу доступен и для топов ошибок на дашборде, и для детектора.

**Rationale (подтверждено кодом)**:
- Штатный `scanner.go:106-145` каждые 5 минут делает **полный SELECT без фильтра и лимита** (`RecordFilter{}`), пропускает каждую запись через `Detect`+`UpdateBaseline` с записью в БД на каждую строку (`scanner.go:162-183`). На 10 млн строк это O(N) чтение каждые 5 минут и N+1 запросов к основной БД.
- `LastScannedAt` — только индикатор, watermark не используется (`scanner.go:112-116` TODO).
- Существующие детекторы (`zscore`, `ewma`, `cusum`, `range`, `mad`, `rare_category`, `new_category`) работают с **одним значением одной записи**, а не с частотой событий за окно. `new_category` не нормализует числа и после 500 значений перестаёт запоминать новые, вечно считая их аномалиями (`detector.go:502-522`).
- Dedup находок — `(ruleID, recordID)` (`scanner.go:234`): всплеск из 200 ошибок создал бы сотню находок вместо одной. Для оконных находок `recordID` оставляем как representative event (первое/последнее событие окна), а выборку источников кладём в `explanation`.

**Alternatives considered**:
- Настроить существующие правила на поля `pid`/`severity` — не даёт всплесков частоты, дублирует baseline на каждом тике и кладёт основную БД нагрузкой N+1.
- Детекция внутри Rust-агента — baseline оказался бы локальным для одной машины, а не платформенным; агент перестал бы быть тонким сборщиком.
- Отдельный compose-модуль находок (как в DSPM) — дублирует Anomaly Center и теряет готовые `anomaly:finding` workflow-события.

---

## R4. Rust-агент: Kafka, журнал, контейнер

**Decision**:
1. **Kafka**: `rdkafka 0.40` (`FutureProducer`, `cmake-build`, `libz-static`; без `ssl`/`gssapi` для PLAINTEXT стенда), `acks=all`, `enable.idempotence=true`, `retries=2147483647`, `delivery.timeout.ms=120000`, внешний цикл retry с backoff 1s→30s.
2. **Журнал**: дочерний процесс `journalctl --follow --no-pager --quiet --output=json --all` (`--lines=0` при первом старте, `--after-cursor=<cursor>` при рестарте); респавн при обрыве. Fallback — tail `/var/log/syslog` через `notify 9`.
3. **Порядок подтверждения**: `чтение события → send().await (delivery report) → атомарная запись курсора (tmp → fsync → rename)`. Курсор никогда не опережает ACK Kafka. Graceful shutdown по SIGTERM: `producer.flush(timeout)`.
4. **Контейнер**: builder `rust:1-bookworm` (build-essential, cmake, pkg-config) → runtime `ubuntu:26.04` с пакетом `systemd` (на хосте Ubuntu 26.04 / systemd 259 — совпадение версий reader'а журнала). Монтирования: `/var/log:/var/log:ro`, `/run/log/journal:/run/log/journal:ro`, `/etc/machine-id:/etc/machine-id:ro`, named volume `/data`.
5. **Crate'ы**: `tokio 1`, `serde 1`, `serde_json 1`, `clap 4` (`derive`, `env`), `tracing 0.1` + `tracing-subscriber 0.3`, `axum 0.8` (`/healthz`, `/status`), `jiff 1` (вместо `chrono`, помеченного unmaintained в RUSTSEC-2026-0543), `anyhow 1`, `notify 9` (только fallback).

**Rationale**:
- `FutureProducer::send()` завершается delivery report'ом — естественная точка для продвижения курсора.
- `journalctl` официально поддерживает курсоры, ротацию и объединение `/var/log/journal` + `/run/log/journal`; `--all` не обрезает поля >4 КБ. Не использовать `--cursor-file` (нет гарантии «после ACK Kafka»).
- `ubuntu:26.04` в runtime исключает риск «старый libsystemd не читает журнал нового формата».
- Полностью статический musl/distroless не даёт выигрыша, т.к. в контейнере всё равно нужен совместимый `journalctl`.

**Alternatives considered**:
- `rskafka 0.6` — pure Rust, но без идемпотентного producer (`producer_id=-1`), релиз март 2025.
- `kafka 0.10` — заброшен (релиз 2023, совместимость до Kafka 3.1).
- FFI `systemd 0.10` / `sdjournal 0.1` — усложняют сборку или молоды для бинарного формата journald; `sd-journal` 2021 года и AGPL.

---

## R5. Стенд `test14`: сеть, порты, образы, секреты

**Decision**:
1. Новый каталог `docker-conf/test14/` (`.gitignore` для `.env` и `data/`, `.env.example` в git — в отличие от test13, где `.env` случайно закоммичен).
2. Сервисы в общей docker-сети `test14`: `server`, `kafka` (single-node KRaft), `kafka-init` (создание топика), `clickhouse`, `syslog-agent`.
3. Порт `9000` на хосте занят `backup-minio`, `28088` — test13, `3333` — GoLand-сервер. Поэтому **Kafka и ClickHouse не публикуются на хост** (только внутренняя сеть compose; для отладки ClickHouse HTTP можно пробросить на `18123`). `HTTP_PORT` сервера — `28089`.
4. Быстрая сборка сервера: `cd server && make build` → патч-образ `FROM madnikulin50/pnp-lowcode:2026.09.20` + `COPY lowcode-server /pnp/lowcode-server--linux-amd64` (~2 с вместо полного `make ddebug`).
5. Аутентификация провижининга: `TOKEN` (или минтинг из живой сессии, как в `agents/backup/compose/helpers.mjs`), DAL API — через System API base URL.

**Rationale**:
- Локально нет образов Kafka/ClickHouse — потребуется `docker pull` при первом запуске (`apache/kafka` и `clickhouse/clickhouse-server`).
- Single-node KRaft не требует ZooKeeper.

**Alternatives considered**:
- Публикация 9000/9092 на хост — конфликт с `backup-minio` (9000) и лишняя поверхность атаки; агент и сервер находятся в одной сети.

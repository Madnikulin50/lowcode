---
description: "Список задач реализации фичи 004-syslog-analysis"
---

# Задачи: Агент сбора syslog и аналитика в реальном времени

**Вход**: Дизайн-документы `/specs/004-syslog-analysis/` (`plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/`, `specs/004-syslog-analysis/quickstart.md`)

**Конституция**: `.specify/memory/constitution.md` — перед каждым коммитом зелёные затронутые тесты (принцип II), секреты/`.env` не коммитятся, DSN с паролем хранится только зашифрованным через `pkg/secrets` (принцип IV), новых codegen-ресурсов нет (принцип III), коммиты по CONTRIBUTING.md (принцип V).

**Тесты**: включены задачи unit/integration-тестов — требуются конституцией (принцип II) и зафиксированы в `plan.md`/`specs/004-syslog-analysis/quickstart.md`. Сначала пишется тест (падает), затем реализация.

**Организация**: задачи сгруппированы по пользовательским историям US1 (P1, MVP) → US2 (P2) → US3 (P3) для независимой реализации и проверки. Правки после `speckit-analyze` (2026-12-15): добавлены шифрование DSN (T008–T009), колонка `subjectKey` (T036), совместимость типов ClickHouse (T003, T025), hand-written `scan-window` (T038), серия 1000 событий (T023, T043).

## Формат: `[ID] [P?] [Story] Описание с путем к файлу`

- **[P]**: можно выполнять параллельно (разные файлы, нет зависимости от незавершённых задач)
- **[Story]**: метка истории `[US1]`/`[US2]`/`[US3]` только в фазах пользовательских историй
- В описаниях указаны точные пути файлов и явные ссылки `data-model.md` `Entity.field` на канонические ограничения полей

---

## Phase 1: Setup (инициализация проекта и стенда)

**Цель**: подготовить каркас Rust-crate, стенд test14 и драйвер ClickHouse.

- [X] T001 Создать каталог `docker-conf/test14/` с `.gitignore` (исключает `.env`, `data/`, `*.local`), `.env.example` (без секретов: `VERSION=2026.09.20`, `LOCAL=host-gateway`, `HTTP_PORT=28089`, `DB_DSN`, `DB_USER`, `DB_PASSWORD`, `DB_NAME=test14`, `SECRET_FIELD_KEY`, `CLICKHOUSE_PASSWORD`, `CLICKHOUSE_TTL_DAYS=30`, `AUTH_JWT_SECRET`, `AGENT_SHARED_SECRET`, `SYSLOG_KAFKA_BROKERS=kafka:9092`, `SYSLOG_KAFKA_TOPIC=syslog.events`) и пустым `data/.gitkeep` (FR-010; принцип IV — в отличие от test13, `.env` не коммитится)
- [X] T002 [P] Инициализировать Rust-crate `agents/syslog/Cargo.toml` (package `syslog-agent`, edition 2021, rust-version 1.89+) с зависимостями из `plan.md`: `rdkafka 0.40` (`default-features=false`, `tokio`, `cmake-build`, `libz-static`), `tokio 1` (`macros`, `rt-multi-thread`, `signal`, `process`, `io-util`, `time`, `sync`, `net`), `serde 1` (`derive`), `serde_json 1`, `clap 4` (`derive`, `env`), `axum 0.8` (`http1`, `tokio`, `json`), `jiff 1`, `tracing 0.1`, `tracing-subscriber 0.3` (`env-filter`, `fmt`), `anyhow 1`, `notify 9`; создать `agents/syslog/src/main.rs` с точкой входа и `agents/syslog/.gitignore` (`/target`)
- [X] T003 [P] Подготовить ClickHouse DAL-драйвер: (1) зарегистрировать blank-import'ом `_ "github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/clickhouse"` в `server/app/store.go`; (2) в `server/store/adapters/rdbms/drivers/clickhouse/dialect.go` (`ColumnFits`, стр. 253) добавить совместимость `uint8 → float64/uint64` и `uint32 → float64/uint64`, чтобы DDL с `UInt8`/`UInt32` не вызывал ложные `ALTER` для полей `Number` (по умолчанию `Float64`); добавить unit-тесты `server/app/store_test.go` (схема `clickhouse` в реестре) и `server/store/adapters/rdbms/drivers/clickhouse/dialect_test.go` (`ColumnFits` для `UInt8`/`UInt32`/`String`/`DateTime64(3)`) (блокеры FR-006 из `research.md` R1 и анализа U1)

---

## Phase 2: Foundational (блокирующие предпосылки для всех историй)

**Цель**: инфраструктура стенда, сборка серверного образа, шифрование DSN и идемпотентный провижининг ClickHouse.

**⚠️ КРИТИЧНО**: пользовательские истории не начинаются до завершения этой фазы.

- [X] T004 Создать базовый `docker-conf/test14/docker-compose.yml` по образцу `docker-conf/test13/docker-compose.yml`: сеть `test14`, сервис `server` (образ `madnikulin50/pnp-lowcode:${VERSION}`, `env_file: [.env]`, `ports: ["${HTTP_PORT}:80"]`, `extra_hosts: ["host.docker.internal:${LOCAL}"]`, volume `./data/server:/data`) и сервис `clickhouse` (`clickhouse/clickhouse-server:25.8`, env `CLICKHOUSE_DB=syslog`, `CLICKHOUSE_USER=default`, `CLICKHOUSE_PASSWORD=${CLICKHOUSE_PASSWORD}`, `CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1`, volume `clickhouse-data:/var/lib/clickhouse`, healthcheck `clickhouse-client --query "SELECT 1"`; **порты 9000/8123 на хост не публикуются** — 9000 занят `backup-minio`, DDL выполняется через `docker exec`) (FR-010)
- [X] T005 [P] Написать скрипт быстрой сборки патч-образа сервера `docker-conf/test14/build-server-image.sh`: `(cd server && make build)` → временный Dockerfile `FROM madnikulin50/pnp-lowcode:2026.09.20` + `COPY lowcode-server /pnp/lowcode-server--linux-amd64` → `docker build -t madnikulin50/pnp-lowcode:${VERSION} .` (паттерн из AGENTS.md)
- [X] T006 [P] Реализовать общие хелперы провижининга `agents/syslog/compose/helpers.mjs` на базе `agents/backup/compose/helpers.mjs`: получение токена (`TOKEN` или refresh из `COMPOSE_DSN`), `apiFactory` с Bearer и таймаутом, `composeApi` и `systemApi`, `ensureDalConnection` (`GET/POST /dal/connections/`, `PUT /dal/connections/{id}`, проверка пустого `issues` в ответе!), `ensureNamespace`, `ensureModule` (полная замена `config.dal`/`config.connector`), `ensureChart`, `ensurePage` с primary layout. Канонические поля из `data-model.md`: `DALConnection.handle` = `"syslog-clickhouse"`, `DALConnection.type` = `"corteza::system:dal-connection"`, `DALConnection.config.dal.type` = `"corteza::dal:connection:dsn"`, `DALConnection.config.dal.params.dsn` = `clickhouse://default:<pass>@clickhouse:9000/syslog?dial_timeout=5s&read_timeout=30s` (native 9000, пароль из env, сервер шифрует его в БД; при повторном apply не затирать сохранённый пароль маской из `GET`), `DALConnection.config.dal.modelIdent` = `"syslog_events"` (FR-011)
- [X] T007 Реализовать идемпотентный DDL-модуль `agents/syslog/compose/clickhouse-ddl.mjs` (вызов `docker exec <ch-container> clickhouse-client --multiquery`): создание БД `syslog` и таблицы `syslog.syslog_events` со строгим соответствием `data-model.md` §1 — `SyslogEvent.id` (`UInt64`, PK > 0, генерируется платформой), `created_at` (`DateTime64(3, 'UTC') DEFAULT now64(3)`), `SyslogEvent.timestamp` (`DateTime64(3, 'UTC')`, NOT NULL), `SyslogEvent.hostname` (`String`), `SyslogEvent.severity` (`UInt8`, 0..7), `SyslogEvent.severityLabel` (`String` — **не** `LowCardinality`), `SyslogEvent.facility` (`String`), `SyslogEvent.process` (`String`), `SyslogEvent.pid` (`UInt32`, ≥ 0), `SyslogEvent.message` (`String`), `SyslogEvent.messageTemplate` (`String`), `SyslogEvent.cursor` (`String`), `SyslogEvent.raw` (`String`); `ENGINE = MergeTree PARTITION BY toYYYYMM(timestamp) ORDER BY (timestamp, hostname, process, id)` и идемпотентный `ALTER TABLE syslog.syslog_events MODIFY TTL timestamp + INTERVAL ${CLICKHOUSE_TTL_DAYS:-30} DAY` (FR-006; анализ U1)
- [X] T008 [P] Написать unit-тесты шифрования DSN в `server/pkg/secrets/dal_connection_test.go` и `server/system/service/dal_connection_test.go`: round-trip шифрования пароля внутри `data-model.md` `DALConnection.config.dal.params.dsn` (AAD `corteza:dal-connection:<id>`, чужой ID не расшифровывает); DSN без пароля не меняется; при непустом пароле без `SECRET_FIELD_KEY` (`SetKeysForTest(nil)`) `Create`/`Update` падает с ошибкой, plaintext в БД не пишется; в REST `makePayload` пароль замаскирован `secrets.Mask`; `Update` с маской или пустым паролем сохраняет старый пароль (keep-old), а `dalConnectionReplace` получает расшифрованный DSN; легаси-открытый пароль читается и перешифровывается миграцией (принцип IV; анализ C1, вариант B)
- [X] T009 Реализовать шифрование пароля DSN (принцип IV, анализ C1 вариант B): создать `server/pkg/secrets/dal_connection.go` (`DalConnectionAAD(id)` = `corteza:dal-connection:<id>`, `EncryptDalConnectionDSN(id, dsn)` / `DecryptDalConnectionDSN(id, dsn)` через `net/url` и `encryptWithAAD`/`decryptWithAAD` — отдельный файл, чтобы не конфликтовать с правками `secrets.go` параллельной сессии); подключить в `server/system/service/dal_connection.go` (`Create` шифрует `data-model.md` `DALConnection.config.dal.params.dsn` после `nextID()` перед `store.CreateDalConnection`, в `dalConnectionReplace` передаёт расшифрованную копию; `Update` — keep-old при маске/пустом пароле; чтение для DAL-runtime расшифровывает); маскировать пароль в `server/system/rest/dal_connection.go` (`makePayload`); добавить миграцию `fix_2026_12_15_encryptDalConnectionDSNs` в `server/store/adapters/rdbms/upgrade_fixes.go` для перешифровки существующих открытых DSN (FR-006, FR-011)

**Checkpoint**: `docker compose up -d server clickhouse` поднимает платформу test14 с рабочим и защищённым подключением ClickHouse.

---

## Phase 3: User Story 1 — Сбор и доставка syslog в хранилище (Priority: P1) 🎯 MVP

**Цель**: сквозной живой поток «журнал хоста → Rust-агент → Kafka → kafka-ingest → ClickHouse».

**Независимая проверка**: `logger "test message"` появляется записью в `syslog_events` ≤ 10 с; штатный рестарт агента во время записи 20 событий не теряет и не дублирует их; остановка Kafka переводит агента в `degraded`, после запуска поток восстанавливается (`specs/004-syslog-analysis/quickstart.md` §4.1–4.3).

### Тесты User Story 1 (написать первыми, убедиться в падении)

- [X] T010 [P] [US1] Написать unit-тесты парсера и нормализации в `agents/syslog/src/parser.rs` (`#[cfg(test)]`): мкс epoch `__REALTIME_TIMESTAMP` → RFC3339 UTC для `data-model.md` `SyslogEvent.timestamp`; приём `PRIORITY`/`SYSLOG_FACILITY`/`_PID` строками и числами; диапазон `SyslogEvent.severity` (0..7) и маппинг `SyslogEvent.severityLabel` (`emerg|alert|crit|err|warning|notice|info|debug`); непустой `SyslogEvent.facility` (default `"unknown"`), `SyslogEvent.process` (≤ 255, default `"unknown"`), непустой `SyslogEvent.hostname` (≤ 255, fallback на hostname агента), `SyslogEvent.pid` (≥ 0, default 0); обрезка `SyslogEvent.message` до 32768 байт с суффиксом `…[truncated]` по границе UTF-8; `SyslogEvent.raw` ≤ 65536 байт; нормализация `SyslogEvent.messageTemplate` (≤ 1024 байт: UUID→`<UUID>`, IPv4→`<IP>`, hex≥12→`<HEX>`, пути→`<PATH>`, числа→`<NUM>`, схлопывание пробелов) по `contracts/syslog-event.md`; бинарный `MESSAGE` (массив байт) → lossy UTF-8
- [X] T011 [P] [US1] Написать unit-тесты состояния в `agents/syslog/src/state.rs`: поля `data-model.md` `AgentState.version` (всегда 1), `AgentState.source` (`"journald"` или `"file"`), `AgentState.cursor` (`None` при первом запуске, не меняется при ошибке отправки), `AgentState.filePosition` (`{device, inode, offset}` для файлового режима), `AgentState.publishedTotal` (u64), `AgentState.updatedAt` (RFC3339 UTC); атомарная запись `tmp → fsync → rename`, восстановление после повреждённого `.tmp` и отказ старта при невалидном основном JSON
- [X] T012 [P] [US1] Добавить в `server/compose/service/kafka_ingest_test.go` тест прямого маппинга JSON-сообщения `contracts/syslog-event.md` через `mapToRecordSet` + `DefaultRecord.Create` в модуль `syslog_events` с `plain`-колонками и `config.records.readOnly=true` (подтверждает, что `readOnly` блокирует Update/Delete, но не `Create`), число `severity`, строка RFC3339 `timestamp`, кириллица в `message`

### Реализация User Story 1

- [X] T013 [US1] Реализовать `agents/syslog/src/config.rs` (clap `Parser` с `env`, все параметры `contracts/agent-api.md`: `SYSLOG_KAFKA_BROKERS`, `SYSLOG_KAFKA_TOPIC`, `SYSLOG_SOURCE` = `auto|journald|file`, `SYSLOG_FILE_PATH`, `SYSLOG_STATE_PATH`, `SYSLOG_LISTEN_ADDR`, `SYSLOG_HOSTNAME`, `SYSLOG_QUEUE_SIZE`, `SYSLOG_MAX_MESSAGE_BYTES`; код возврата 1 при невалидной конфигурации) и модель `SyslogEvent` в `agents/syslog/src/event.rs` (serde-поля точно по `contracts/syslog-event.md`)
- [X] T014 [US1] Реализовать чтение journald в `agents/syslog/src/journal.rs`: запуск `journalctl --follow --no-pager --quiet --output=json --all --output-fields=MESSAGE,_HOSTNAME,PRIORITY,SYSLOG_FACILITY,SYSLOG_IDENTIFIER,_COMM,_PID` с `--lines=0` при пустом `data-model.md` `AgentState.cursor` и `--after-cursor=<cursor>` при рестарте; заполнение `data-model.md` `SyslogEvent.cursor` из `__CURSOR` (непустое); респавн процесса при обрыве с backoff 1s→30s; корректное завершение child-процесса при shutdown (FR-001, FR-002)
- [X] T015 [P] [US1] Реализовать файловый fallback в `agents/syslog/src/file_tail.rs` на `notify 9`: отслеживание `(device, inode, offset)` через ротацию rename и `copytruncate`, дочитывание старого inode до EOF, буфер неполной последней строки, разбор RFC3164/RFC5424 через `jiff`; для нераспознанной строки — `SyslogEvent.severity = 6`, `SyslogEvent.facility = "file"` (FR-001)
- [X] T016 [US1] Реализовать Kafka-продюсер в `agents/syslog/src/producer.rs`: `rdkafka::producer::FutureProducer` (`acks=all`, `enable.idempotence=true`, `retries=2147483647`, `max.in.flight.requests.per.connection=5`, `delivery.timeout.ms=120000`, `request.timeout.ms=30000`, `linger.ms=5`, `compression.type=lz4`), key сообщения = `SyslogEvent.hostname`; чтение из bounded-канала (`SYSLOG_QUEUE_SIZE`), внешний цикл retry того же события с backoff 1s→30s и jitter; продвижение курсора только после успешного delivery report; `flush(Duration::from_secs(10))` при shutdown (FR-002, FR-003)
- [X] T017 [US1] Реализовать хранилище курсора `agents/syslog/src/state.rs` по спецификации `data-model.md` §2: поля `AgentState.version` (всегда 1), `AgentState.source` (`journald|file`), `AgentState.cursor` (обновляется только после ACK Kafka), `AgentState.filePosition` (`{device, inode, offset}` для файлового fallback), `AgentState.publishedTotal` (u64), `AgentState.updatedAt` (RFC3339 UTC); атомарный `save` (`state.json.tmp` → `fsync` → `rename`) после каждого подтверждённого события, `load` при старте (FR-003; анализ E1)
- [X] T018 [US1] Реализовать HTTP-сервер статуса `agents/syslog/src/status.rs` на `axum 0.8`: `GET /healthz` (200 `ok` / 503 `error` при фатальном сбое) и `GET /status` (JSON со `state` = `starting|running|degraded|error|stopped`, `source`, `hostname`, `topic`, `brokers`, `cursor`, `counters{read,published,parseErrors,publishErrors,retries}`, `lagEvents`, `lastError`, `lastPublishedAt`, `uptimeSeconds`) строго по `contracts/agent-api.md`, без секретов в ответе (FR-004)
- [X] T019 [US1] Собрать пайплайн в `agents/syslog/src/main.rs`: `journald (auto→file fallback) → bounded channel → producer → state.save`, инициализация `tracing-subscriber` (`RUST_LOG`), обработка `SIGTERM`/`SIGINT` (stop read → drain/flush → save → exit 0), выбор `auto` = journald, если доступен `journalctl`, иначе file (FR-001…FR-004)
- [X] T020 [US1] Создать multi-stage `agents/syslog/Dockerfile`: builder `rust:1-bookworm` (`apt-get install build-essential cmake pkg-config`, `cargo build --locked --release`, `strip`) → runtime `ubuntu:26.04` (`apt-get install --no-install-recommends systemd` — совпадение с systemd 259 хоста), `COPY` бинарника в `/usr/local/bin/syslog-agent`, `VOLUME ["/data"]`, `ENTRYPOINT ["/usr/local/bin/syslog-agent"]`; зафиксировать `agents/syslog/Cargo.lock`
- [X] T021 [US1] Добавить в `docker-conf/test14/docker-compose.yml` сервисы `kafka` (`apache/kafka:4.0.0` в single-node KRaft: `KAFKA_NODE_ID=1`, `KAFKA_PROCESS_ROLES=broker,controller`, `KAFKA_LISTENERS=PLAINTEXT://0.0.0.0:9092,CONTROLLER://0.0.0.0:9093`, `KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://kafka:9092`, `KAFKA_CONTROLLER_QUORUM_VOTERS=1@kafka:9093`, `KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1`, volume `kafka-data`, без публикации 9092 на хост), `kafka-init` (одноразовое создание топика `syslog.events` с 3 партициями и RF=1, `restart: "no"`) и `syslog-agent` (`build: ../../agents/syslog`, `env_file: [.env]`, `SYSLOG_KAFKA_BROKERS=kafka:9092`, read-only монтирования `/var/log:/var/log:ro`, `/run/log/journal:/run/log/journal:ro`, `/etc/machine-id:/etc/machine-id:ro`, volume `syslog-agent-state:/data`, `cap_drop: [ALL]`, `security_opt: [no-new-privileges:true]`, порт `127.0.0.1:18091:8091`, `depends_on` healthy kafka/clickhouse) (FR-010)
- [X] T022 [US1] Реализовать `agents/syslog/compose/apply.mjs`: вызов T006/T007/T009 (DAL-подключение + DDL) → `ensureNamespace("syslog-analysis")` → `ensureModule("syslog_events")` по `contracts/platform-provisioning.md` §4: `config.records.readOnly=true` (append-only), `config.dal` (`connectionID`, `ident="syslog_events"`, `systemFieldEncoding` с `omit:true` для `ownedBy/createdBy/updatedAt/updatedBy/deletedAt/deletedBy/revision`, у каждого поля `config.dal.encodingStrategy.plain.ident = <имя колонки>`), `config.connector` (`type="kafka"`, `kafkaEnabled=true`, `kafkaBrokers="kafka:9092"`, `kafkaTopic="syslog.events"`, `kafkaGroup="lowcode-syslog-analysis"`, `kafkaRunAsUserID` из env/ID владельца токена, `kafkaMaxAttempts=3`, `kafkaDLQ=true`, `fieldMapping` всех 11 полей `SyslogEvent.*` из `data-model.md` §1); проверить, что DAL не формирует pending schema alterations по таблице (анализ U1); создать минимальную страницу `events` (RecordList) и проверить `GET .../module/{id}/kafka-ingest/status` → `state == "running"` (FR-005, FR-006)
- [X] T023 [US1] Написать и прогнать E2E-проверку MVP `agents/syslog/tests/e2e_ingest.mjs` на test14 по `specs/004-syslog-analysis/quickstart.md` §2–§4.3: `logger -p user.err "smoke test"` виден ≤ 10 с; `stop syslog-agent` + 20 событий + `start` → все 20 доставлены без дублей; `stop kafka` → `/healthz` = 503, `cursor` заморожен → `start kafka` → восстановление без потерь (полная серия 1000 событий со всеми рестартами — T043)

**Checkpoint**: MVP (US1) полностью работает и проверяется независимо от дашборда и аномалий.

---

## Phase 4: User Story 2 — Дашборд реального времени в syslog-analysis (Priority: P2)

**Цель**: страница «Обзор» с автообновлением ≤ 10 с, общими фильтрами, TOP-N блоками и лентой событий.

**Независимая проверка**: серия `logger` разных severity меняет метрики/графики/ленту без перезагрузки страницы; фильтры окна/severity применяются ко всем блокам; TOP-10 шаблонов ошибок ограничен SQL `LIMIT 10` (`specs/004-syslog-analysis/quickstart.md` §4.1, §4.5).

### Тесты User Story 2

- [X] T024 [P] [US2] Написать unit-тесты в `server/compose/service/record_report_test.go` для `limit`/`sort` в record-report: `limit=0` (по умолчанию) не меняет SQL/результат (обратная совместимость), `limit=10&sort=count DESC` формирует `ORDER BY "count" DESC LIMIT 10`, сортировка по dimension сохраняется без `sort`, неизвестное имя метрики в `sort` и `limit < 0` / `limit > 1000` отклоняются ошибкой валидации (защита от SQL-инъекции)
- [X] T025 [P] [US2] Написать интеграционный тест `server/store/adapters/rdbms/drivers/clickhouse/report_test.go` (под тегом `integration`, запуск на test14): сверка DDL из T007 с DAL-моделью (`ColumnFits` → 0 pending alterations, включая `UInt8`/`UInt32`), фильтр `severity <= 3 AND timestamp >= ...`, `GROUP BY formatDateTime(...)` и `GROUP BY messageTemplate ORDER BY count DESC LIMIT 10`

### Реализация User Story 2

- [X] T026 [US2] Добавить поля `Limit uint` и `Sort string` в структуру `RecordReport` в `server/compose/rest/request/record.go` (аккуратно, без запуска полного `codegen-legacy`) и пробросить их в вызов `Record.Report` в `server/compose/rest/record.go` по `contracts/platform-provisioning.md` §5 (FR-007)
- [X] T027 [US2] Реализовать `limit`/`sort` в `recordReportToAggPipelineStep` и `recordReportToDalPipeline` в `server/compose/service/record.go`: валидация `sort` по белому списку (`count` или alias из `metrics` + `ASC|DESC`), построение `ORDER BY count DESC` до применения `Limit` в DAL-пайплайне (совместимо с RDBMS-оптимизатором ClickHouse), лимит 1..1000 (FR-007, SC-003)
- [X] T028 [US2] Пробросить TOP-N параметры из UI (анализ I1): `ChartBase.vue` (`client3/web/compose/src/components/PageBlocks/ChartBase.vue:336-358`, функция `reporter`) сейчас передаёт в `recordReport` только параметры оси/метрик — добавить опции `reportLimit`/`reportSort` в `client3/lib/js/src/compose/types/page-block/chart.ts` и `metric.ts`, передавать их в `recordReport`/`recordReportCancellable` в `ChartBase.vue` и `MetricBase.vue` (Vue 3 `<script setup>`, без `<b-*>`); пересобрать `client3/lib/js` и `client3/lib/vue` (`yarn build:dev && yarn test`) (FR-007)
- [X] T029 [US2] Реализовать `agents/syslog/compose/dashboard.mjs` с блоками по `data-model.md` §7: 4 Metric-блока (всего событий, ошибок `severity <= 3`, критических `severity <= 2`, активных процессов), линия динамики `DATE_FORMAT(timestamp, '%Y-%m-%d %H:%i')` → `count(ID)`, doughnut по `SyslogEvent.severityLabel`, bar по `SyslogEvent.facility`, bar по `SyslogEvent.hostname`, bar top-10 `SyslogEvent.process`, таблица/bar top-10 `SyslogEvent.messageTemplate` (`filter: severity <= 3`, `reportLimit: 10`, `reportSort: "count DESC"`); у всех блоков `options.refreshRate = 5` и `options.showRefresh = true` (FR-007)
- [X] T030 [US2] Реализовать страницы `agents/syslog/compose/pages.mjs` и подключить в `apply.mjs`: `overview` (page variables `timeRange`=`1h` и `severity`=`all`, подставляемые в `filter` каждого блока через `${variables...}`; пустые состояния без ошибок), `events` (RecordList всех полей `SyslogEvent.*`, сортировка `timestamp DESC`, лимит 50, `refreshRate: 5`, условная подсветка `severity <= 3`), `anomalies` (заглушка-страница для US3) (FR-007, FR-011)
- [X] T031 [US2] Написать и прогнать E2E-проверку US2 `agents/syslog/tests/e2e_dashboard.mjs` на test14 по `specs/004-syslog-analysis/quickstart.md` §4.1 и §4.5: автообновление всех блоков страницы `overview` ≤ 10 с, совместная работа фильтров `timeRange`+`severity`, TOP-10 содержит ≤ 10 строк с `ORDER BY count DESC LIMIT 10` в логе ClickHouse, пустой поток не вызывает ошибок рендера

**Checkpoint**: US1 + US2 работают вместе — живой дашборд доступен в пространстве `syslog-analysis`.

---

## Phase 5: User Story 3 — Аналитика аномалий (Priority: P3)

**Цель**: оконные детекторы `frequency_spike`, `error_spike`, `new_pattern`, `noisy_process` с инкрементальным watermark, upsert находок и UI.

**Независимая проверка**: серия `logger -p user.err "burst test $i"` (×50) после накопления baseline создаёт **одну** находку `error_spike` с `currentValue`/`baselineValue`/`sourceFilter` ≤ 60 с; повторный прогон того же окна не меняет baseline и не плодит дубли; повторный всплеск переоткрывает находку (`specs/004-syslog-analysis/quickstart.md` §4.4).

### Тесты User Story 3

- [X] T032 [P] [US3] Написать unit-тесты детекторов `server/anomaly/service/window_detector_test.go`: рост ×10 от базовой линии превышает `threshold` (3σ), тишина/малый `minCount`/`minAbsDelta` не даёт ложных срабатываний при `minSamples`, изоляция baseline по субъектам (`process:sshd` не влияет на `process:cron`), `new_pattern` срабатывает только на шаблон, отсутствующий до окна, автозакрытие находки после 3 окон без аномалии (FR-008)
- [X] T033 [P] [US3] Написать unit/integration-тесты `server/anomaly/service/window_scanner_test.go`: watermark `data-model.md` `AnomalyBaseline.state.watermark` двигается только после успешной записи baseline/находок; повторный прогон того же окна идемпотентен; upsert по `(ruleID, subjectKey)` обновляет `AnomalyFinding.explanation` и переводит `status` в `new` (`onReopen`), не создавая дубль; legacy `scanModule` игнорирует оконные детекторы и продолжает дедуплицировать по `(ruleID, recordID)` при пустом `subjectKey` (FR-008, FR-009)
- [X] T034 [P] [US3] Написать REST-тесты `server/anomaly/rest/rule_test.go` (или расширить существующий): отказ при неизвестном `detector`, `threshold <= 0`, `windowSec < 10`, несуществующем `moduleID`/`field`; `enabled` по умолчанию `false`, явное `enabled: true` сохраняется; hand-written `POST .../anomaly/scan-window` требует `CanSearchRecordsOnModule` (403 без права) (FR-008)

### Реализация User Story 3

- [X] T035 [US3] Реализовать `server/anomaly/service/window_detector.go`: новые `data-model.md` `AnomalyRule.detector` (`frequency_spike|error_spike|new_pattern|noisy_process`), `AnomalyRule.field` (`count` для spike/noisy, `messageTemplate` для new_pattern), `AnomalyRule.moduleID` (ID `syslog_events`), `AnomalyRule.threshold` (float64 > 0, default 3.0 — σ-множитель), `AnomalyRule.enabled` (обязательное `true`), `AnomalyRule.params` (JSON-строка `{"windowSec":60,"minSamples":20,"minCount":10,"minAbsDelta":15,"maxSubjects":50}`, `windowSec >= 10`); состояние `data-model.md` `AnomalyBaseline.subjectKey` (`"global"`, `"severity:error"`, `"process:<name>"`, `"templates"`) и `AnomalyBaseline.state` (`watermark`, `count`, `mean`, `m2` Welford, `ewma`, `knownTemplates` map hash→firstSeen) по `data-model.md` §5 (FR-008)
- [X] T036 [US3] Добавить колонку `data-model.md` `AnomalyFinding.subjectKey` и реализовать upsert оконных находок (анализ I2): (1) поле `SubjectKey string` (`json:"subjectKey,omitempty" schema:"col=subject_key,dal=text:255,sortable"`) в `server/anomaly/types/finding.go` и индекс `idx_rule_subject (rel_rule, subject_key)` в `server/codegen/def/anomaly.go` + `server/anomaly/model/models.gen.go` (таргетированный `make codegen` для anomaly, проверить `git status`); (2) миграция `fix_2026_12_15_extendAnomalyFindingsForWindowSubject` через `addColumn` в `server/store/adapters/rdbms/upgrade_fixes.go` (образец — `fix_2026_11_03_extendComposePageForPrompt`); (3) ручная секция `anomaly` в `server/store/adapters/rdbms/rdbms.gen.go`: `SubjectKey` в `auxAnomalyFinding` encode/decode/scan, insert/update-запросы и `LookupActiveAnomalyFindingByRuleAndSubject(ctx, ruleID, subjectKey)` (`status IN ('new','acknowledged')`); (4) в `server/anomaly/service/window_scanner.go` заполнять `AnomalyFinding.subjectKey`, `AnomalyFinding.recordID` (последнее событие окна), `AnomalyFinding.severity` (`low|medium|high` по кратности превышения), `AnomalyFinding.status` (`new|acknowledged|resolved|false_positive`), `AnomalyFinding.explanation` (`kind`, `subjectKey`, `detector`, `threshold`, `windowStart`, `windowEnd`, `currentValue`, `baselineValue`, `score`, `sampleRecordIDs`, `sourceFilter`); эмит `anomaly:finding` `onCreate`/`onReopen` (FR-009)
- [X] T037 [US3] Реализовать `server/anomaly/service/window_scanner.go` и подключить в `server/anomaly/service/service.go` (отдельный `time.NewTicker(time.Minute)` рядом с 5-минутным): контекст `auth.ServiceUser()`, выборка включённых оконных правил, DAL-агрегации `COUNT(ID) GROUP BY ...` по модулю за `[watermark, now - windowSec)` (total, `severity <= 3`, top-N `process`), anti-join `messageTemplate` текущего окна против истории до окна для `new_pattern`, сохранение baseline один раз за окно, `lastScannedAt` после успеха; в `scanner.go` пропускать правила с оконными детекторами (FR-008)
- [X] T038 [US3] Добавить валидацию оконных правил в `server/anomaly/rest/rule.go` (модуль/поле/детектор/threshold/params, сообщения об ошибках RU) и endpoint ручного запуска `POST /namespace/{namespaceID}/anomaly/scan-window` **вручную** в `server/anomaly/rest/router.go` + `server/anomaly/rest/window_scan.go` (без правки `server/anomaly/rest.yaml` и без `codegen-legacy` — анализ U2; проверка `CanSearchRecordsOnModule`, возвращает `{windowsProcessed, findingsUpserted}`) по `contracts/platform-provisioning.md` §6 (FR-008)
- [X] T039 [US3] Добавить hand-written метод `scanWindow` в `client3/lib/js/src/api-clients/anomaly.ts`, отобразить `subjectKey`/окно/`currentValue` vs `baselineValue` и ссылку «Показать события» (`sourceFilter` → список `syslog_events`) в `client3/web/compose/src/views/Admin/Anomaly/Index.vue` и `client3/web/compose/src/components/PageBlocks/AnomalyBase.vue` (Vue 3 `<script setup>`, Bootstrap 5, i18n ru+en в `locale/{ru,en}/corteza-webapp-compose/anomaly.yaml`); выполнить `yarn build:dev` в `client3/lib/js` и `client3/lib/vue` (FR-009; принципы VI, VIII)
- [X] T040 [US3] Добавить в `agents/syslog/compose/apply.mjs` идемпотентное создание 4 правил (`error_spike`, `frequency_spike`, `new_pattern`, `noisy_process` с `enabled: true` и `params` по умолчанию из `data-model.md` §5, поиск дублей по `(moduleID, detector, field)`) и наполнение страницы `anomalies`: блок `Anomaly` (`refreshRate: 5`, `showRefresh: true`) по модулю `SyslogEvent` + график динамики находок по `createdAt` (FR-009, FR-011)
- [X] T041 [US3] Написать и прогнать E2E-проверку US3 `agents/syslog/tests/e2e_anomalies.mjs` на test14 по `specs/004-syslog-analysis/quickstart.md` §4.4: накопление baseline → всплеск 50 ошибок → одна находка `error_spike` + находка `new_pattern` для `burst test <NUM>`; повторный `scan-window` без дублей; переход по `sourceFilter` открывает события-источники

**Checkpoint**: все три истории (US1, US2, US3) работают end-to-end на стенде test14.

---

## Phase 6: Polish & Cross-Cutting Concerns

**Цель**: документация, нагрузочная и durability-проверка, аудит секретов и полный зелёный гейт.

- [X] T042 [P] Обновить `AGENTS.md`: раздел про Rust-агент `agents/syslog` (`rdkafka`, `journalctl`, курсор после ACK), стенд `docker-conf/test14`, подводные камни ClickHouse DAL (обязательный blank-import в `server/app/store.go`, только native `:9000`, `String` вместо `LowCardinality`, `ColumnFits` для `UInt8`/`UInt32`, TTL через явный DDL), шифрование DSN DAL-подключений в `pkg/secrets/dal_connection.go` и оконный runner в `server/anomaly` (принцип VIII)
- [X] T043 [P] Написать нагрузочный и durability-скрипты `agents/syslog/tests/load.sh` и `agents/syslog/tests/e2e_durability.mjs`: (1) генерация 100 событий/с в течение 5 минут через `logger`, замер задержки до появления в `record/list` и `record/report` (p95 ≤ 10 с — SC-001), отклик `record/report` с `limit=10` ≤ 3 с (SC-003), контроль RSS агента; (2) контрольная серия **1000 событий** по 250 на каждый сценарий — рестарт `syslog-agent`, рестарт `server`, остановка/запуск `kafka`, остановка/запуск `clickhouse` — проверка `delivered == 1000` без молчаливых потерь (SC-002; анализ E2)
- [X] T044 Провести аудит секретов по `docker-conf/test14/.gitignore` и `specs/004-syslog-analysis/quickstart.md` §4.6: `git status --ignored` и `git ls-files docker-conf/test14 agents/syslog` — `.env`, `data/`, пароли DSN и токены отсутствуют в индексе git; в `system_dal_connections.config` пароль DSN хранится как `enc1.…` (не plaintext), REST отдаёт только маску, `/status` и логи агента не содержат учётных данных (принцип IV, FR-010)
- [X] T045 Выполнить полный quality gate и `specs/004-syslog-analysis/quickstart.md` SC-001…SC-005: `cd agents/syslog && cargo test && cargo clippy -- -D warnings`; `cd server && go test ./...`; `cd client3/lib/js && yarn build:dev && yarn test`; сборка затронутых webapp (`client3/web/compose`) после правок UI; развёртывание test14 «с нуля» (`build-server-image.sh` → `docker compose up -d` → `apply.mjs`) ≤ 10 минут

---

## Dependencies & Execution Order

### Зависимости фаз

- **Phase 1 (Setup)**: без зависимостей — старт немедленно (T001, T002, T003 параллельно).
- **Phase 2 (Foundational)**: зависит от Phase 1 — **блокирует** все пользовательские истории (T006, T007, T009 нужны для T022).
- **Phase 3 (US1, P1 — MVP)**: зависит от Phase 2; не зависит от US2/US3.
- **Phase 4 (US2, P2)**: зависит от Phase 2; для живой проверки на реальных данных использует конвейер US1 (T023), но код report-API (T024, T026, T027) и проброс UI (T028) можно писать параллельно с US1.
- **Phase 5 (US3, P3)**: зависит от Phase 2; для E2E-проверки использует события US1 и страницу `anomalies` из US2 (T030).
- **Phase 6 (Polish)**: после завершения целевых историй.

### Граф пользовательских историй

```text
Setup (T001–T003)
   └─> Foundational (T004–T009)
         ├─> US1 (P1, MVP): T010–T023  ──> даёт поток событий
         ├─> US2 (P2): T024–T031       ──> использует US1 для E2E, код независим
         └─> US3 (P3): T032–T041       ──> использует US1 (данные) + US2 (страница)
                      └─> Polish (T042–T045)
```

### Параллельные возможности

- **Phase 1**: T001 (test14), T002 (Rust crate), T003 (Go ClickHouse driver) — три разных дерева файлов.
- **Phase 2**: T005 (скрипт сборки), T006 (helpers.mjs), T008 (тесты шифрования DSN) параллельно; T007 после согласования схемы с T006; T009 после T008.
- **US1**: тесты T010/T011/T012 параллельно; T015 (file_tail.rs) параллельно с T014 (journal.rs); T020 (Dockerfile) параллельно с T016–T018.
- **US2**: T024 (Go unit) + T025 (CH integration) параллельно; T029/T030 (провижининг) параллельно с T026–T028 (серверный report API и UI).
- **US3**: тесты T032/T033/T034 параллельно; T039 (UI) параллельно с T036/T037 (модель и scanner).

---

## Parallel Example: User Story 1

```bash
# Параллельно: тесты парсера, состояния и маппинга kafka-ingest
Task: "T010 [P] [US1] Unit-тесты парсера и messageTemplate в agents/syslog/src/parser.rs"
Task: "T011 [P] [US1] Unit-тесты атомарного state.json в agents/syslog/src/state.rs"
Task: "T012 [P] [US1] Тест маппинга SyslogEvent в server/compose/service/kafka_ingest_test.go"

# Параллельно: файловый fallback и Dockerfile
Task: "T015 [P] [US1] Fallback tail /var/log/syslog в agents/syslog/src/file_tail.rs"
Task: "T020 [US1] Multi-stage Dockerfile rust → ubuntu:26.04 в agents/syslog/Dockerfile"
```

---

## Implementation Strategy

### MVP First (только User Story 1)

1. Завершить Phase 1: Setup (T001–T003).
2. Завершить Phase 2: Foundational (T004–T009) — блокер для всего.
3. Завершить Phase 3: User Story 1 (T010–T023).
4. **СТОП и ПРОВЕРКА**: `specs/004-syslog-analysis/quickstart.md` §4.1–4.3 — события текут в ClickHouse, рестарты без потерь. Уже можно демонстрировать живой список событий.

### Инкрементальная поставка

1. Setup + Foundational → готов стенд test14, ClickHouse DAL и шифрование DSN.
2. + US1 → MVP: надёжный сбор syslog в ClickHouse.
3. + US2 → реальное время: дашборд «Обзор» с TOP-N и фильтрами.
4. + US3 → аналитика аномалий с upsert находок и workflow-событиями.
5. Polish → нагрузочный и 1000-событийный durability-тест, аудит секретов, зелёный `go test ./...` и `cargo test`.

---

## Notes

- `[P]` — разные файлы и отсутствие зависимости от незавершённых задач.
- Не запускать полный `make codegen-legacy`: поля `Limit`/`Sort` в `RecordReport` и endpoint `scan-window` добавляются вручную (принцип III); для `AnomalyFinding.subjectKey` допускается только таргетированная генерация anomaly с обязательной проверкой `git status`.
- При работе в общем дереве с параллельной сессией `005-ollama-pool` все speckit-скрипты запускать с `SPECIFY_FEATURE_DIRECTORY=specs/004-syslog-analysis SPECIFY_FEATURE_NO_PERSIST=1`; новый код шифрования DSN класть в отдельный файл `server/pkg/secrets/dal_connection.go`, чтобы не пересекаться с правками `secrets.go` соседней фичи.
- Коммитить логическими блоками (conventional commits, subject ≤ 50 символов, см. CONTRIBUTING.md), не включая чужие изменения `005-ollama-pool`.

# План реализации: Агент сбора syslog и аналитика в реальном времени

**Ветка**: `2026.10.x` (работа в общем дереве; `.specify/feature.json` занят
параллельной фичей `005-ollama-pool` — скрипты запускаются с явным
`SPECIFY_FEATURE_DIRECTORY=specs/004-syslog-analysis SPECIFY_FEATURE_NO_PERSIST=1`)
| **Дата**: 2026-12-15 | **Спека**: [spec.md](spec.md)

**Вход**: Спецификация фичи `/specs/004-syslog-analysis/spec.md`

## Резюме

Сквозной тестовый стенд `test14`: Rust-агент (`rdkafka` + `journalctl`) читает
системный журнал хоста с сохранением курсора после ACK Kafka и публикует
структурированные JSON-события (включая нормализованный `messageTemplate`) в
single-node Kafka (KRaft). Платформа принимает события штатным kafka-ingest'ом
(specs/002-kafka-ingest) в модуль `syslog_events` пространства `syslog-analysis`,
хранящий данные в ClickHouse через DAL-подключение. В пространстве разворачиваются
дашборд реального времени (штатный `options.refreshRate: 5` у Chart/Metric/
RecordList — без правок Vue) и вкладка аномалий.

Исследование (Phase 0) выявило три необходимых точечных доработки платформы:
(1) регистрация ClickHouse DAL-драйвера в `server/app/store.go`; (2) параметры
`limit`/`sort` в `record/report` для TOP-N без полного перебора групп; (3) новый
инкрементальный **оконный** runner в `server/anomaly` (всплеск частоты/ошибок,
новый шаблон, шумный процесс) поверх watermark и агрегатов ClickHouse — штатный
поточечный сканер для 10 млн событий непригоден.

## Технический контекст

**Язык/версия**: Rust (edition 2021, toolchain stable через Docker-образ сборки;
локальный rustup без default toolchain), Go 1.26 (`server/go.mod`), Node 24
(провижининг `.mjs`).

**Основные зависимости** (выбор обоснован в `research.md`):
- Rust-агент (`agents/syslog`): `rdkafka 0.40` (`cmake-build`, `libz-static`,
  `tokio`, идемпотентный `FutureProducer`), `tokio 1`, `serde 1`,
  `serde_json 1`, `clap 4` (`derive`, `env`), `axum 0.8` (`/healthz`, `/status`),
  `jiff 1` (вместо `chrono` — RUSTSEC-2026-0543), `tracing 0.1`,
  `anyhow 1`, `notify 9` (fallback tail `/var/log/syslog`).
  Чтение журнала — `journalctl --follow -o json --all` в runtime-образе
  `ubuntu:26.04` (на хосте systemd 259).
- Сервер (точечные доработки): регистрация `clickhouse` в `app/store.go` +
  совместимость типов в `ColumnFits`; шифрование DSN DAL-подключений через
  `pkg/secrets`; `limit`/`sort` в `record/report`; оконный runner в
  `server/anomaly` (+ колонка `subject_key` в `anomaly_findings`).
- UI: штатные блоки compose + **точечные правки Vue**: проброс
  `reportLimit`/`reportSort` в `ChartBase.vue`/`chart.ts` (TOP-N) и отображение
  окна/`subjectKey`/ссылки `sourceFilter` в `AnomalyBase.vue` и
  `Admin/Anomaly/Index.vue` (+ i18n ru/en).

**Хранилище**:
- ClickHouse (контейнер стенда): таблица событий модуля `syslog_events`, TTL 30 дней.
- PostgreSQL `test14`: основная БД платформы (метаданные, модули, страницы, находки аномалий).
- Локальный state-файл агента: курсор journald + счетчики.

**Тестирование**: `cargo test` (unit + интеграционные с mock Kafka / фикстурами
журнала), `go test ./...` в `server/` (регрессия), end-to-end проверка через
quickstart.md на стенде test14.

**Целевая платформа**: Linux x86_64 (хост Ubuntu 26.04), Docker / Docker Compose.

**Тип проекта**: агент (daemon/service) + провижининг платформы (compose + DAL + dashboards).

**Целевые показатели**: событие видно на дашборде ≤ 10 с (p95); поток 100 соб/с,
10 млн записей, отклик блоков ≤ 3 с; детекция всплеска ×10 ≤ 5 мин.

**Ограничения**: минимальный контейнер агента (`ubuntu:26.04` + `journalctl`);
0 потерь при перезапусках; секреты только через Vault/`pkg/secrets` и `.env`
(не в git; DSN DAL-подключения шифруется в БД).

**Масштаб/объем**: 1 Rust-crate (`agents/syslog`), `docker-conf/test14`,
провижининг `agents/syslog/compose/`; правки сервера/UI — только если Phase 0
покажет пробелы в существующих механизмах (агрегации ClickHouse, автообновление блоков).

## Проверка конституции

*Гейт: должен пройти до Phase 0; перепроверяется после Phase 1.*

| Принцип | Оценка | Комментарий |
|---------|--------|-------------|
| I. Русский язык артефактов | ✅ | Все документы `specs/004-syslog-analysis/*` на русском |
| II. Зелёные сборки и тесты | ✅ | Гейт в tasks/quickstart: `cargo test`, `go test ./...` (server), проверка E2E |
| III. Codegen-дисциплина | ✅ | Новых ресурсов нет; в существующий `anomaly_finding` добавляется колонка `subject_key` (def + `upgrade_fixes.go` + ручная секция `rdbms.gen.go`) |
| IV. Секреты только через pkg/secrets | ✅ | Пароль ClickHouse в DSN DAL-подключения шифруется через `pkg/secrets` (AAD `corteza:dal-connection:<id>`), наружу маска; `.env` не коммитится |
| V. Коммиты по CONTRIBUTING.md | ✅ | Conventional/imperative, ≤50 символов |
| VI. UI-конвенции Vue 3 | ✅ | Точечные правки `ChartBase.vue`/`AnomalyBase.vue`/Anomaly Center — `<script setup>` + Bootstrap 5 + i18n ru/en |
| VII. RBAC и подтверждения | ✅ | Агент не мутирует платформу; провижининг от админа стенда |
| VIII. AGENTS.md как мастер | ✅ | По итогам реализации добавить раздел про syslog/test14 |

Нарушений нет — Complexity Tracking не требуется.

## Структура проекта

### Документация (эта фича)

```text
specs/004-syslog-analysis/
├── plan.md              # Этот файл (/skill:speckit-plan)
├── research.md          # Phase 0 (/skill:speckit-plan)
├── data-model.md        # Phase 1 (/skill:speckit-plan)
├── quickstart.md        # Phase 1 (/skill:speckit-plan)
├── contracts/           # Phase 1 (/skill:speckit-plan)
└── tasks.md             # Phase 2 (/skill:speckit-tasks)
```

### Исходный код (корень репозитория)

```text
agents/syslog/                   # Новый Rust-агент
├── Cargo.toml
├── Dockerfile                   # Multi-stage rust → ubuntu:26.04 (systemd / journalctl)
├── src/
│   ├── main.rs                  # CLI, конфигурация, запуск пайплайна
│   ├── config.rs                # Env/CLI параметры
│   ├── journal.rs               # Чтение journald / /var/log/syslog + курсор
│   ├── parser.rs                # Разбор syslog → SyslogEvent
│   ├── producer.rs              # Публикация в Kafka с retry/backoff
│   ├── state.rs                 # Персистентность курсора (atomic write)
│   └── status.rs                # HTTP /healthz и /status
└── tests/                       # Unit/integration тесты (фикстуры журнала)

agents/syslog/compose/           # Провижининг пространства syslog-analysis
├── apply.mjs                    # Точка входа: connection → DDL → модуль → прием → страницы → правила
├── helpers.mjs                  # Auth, compose/system API, идемпотентные ensure*
├── clickhouse-ddl.mjs           # Явный DDL таблицы, ORDER BY, партиции, TTL
├── dashboard.mjs                # Метрики и графики (refreshRate: 5, TOP-N)
└── pages.mjs                    # Страницы overview / events / anomalies

docker-conf/test14/              # Новый стенд test14
├── docker-compose.yml           # server + kafka + clickhouse + syslog-agent
├── .env.example                 # Шаблон env без секретов
└── data/

# Точечные доработки существующего сервера и UI (без новых codegen-ресурсов):
server/app/store.go                              # blank-import clickhouse DAL-драйвера
server/store/adapters/rdbms/drivers/clickhouse/dialect.go  # ColumnFits: uint8/uint32 ↔ float64/uint64
server/pkg/secrets/dal_connection.go             # шифрование/расшифровка пароля DSN (AAD по ID подключения)
server/system/service/dal_connection.go          # encrypt на create/update, decrypt для DAL runtime, keep-old
server/system/rest/dal_connection.go              # маскирование пароля DSN в makePayload
server/compose/rest/request/record.go            # + Limit, Sort в RecordReport
server/compose/rest/record.go                    # проброс Limit/Sort
server/compose/service/record.go                 # ORDER BY count DESC + LIMIT в report pipeline
server/anomaly/types/finding.go                  # + SubjectKey (col=subject_key)
server/codegen/def/anomaly.go                    # индекс idx_rule_subject (rel_rule, subject_key)
server/store/adapters/rdbms/upgrade_fixes.go     # миграция колонки subject_key
server/store/adapters/rdbms/rdbms.gen.go         # ручная секция anomaly: SubjectKey + lookup по (ruleID, subjectKey)
server/anomaly/service/window_scanner.go         # новый оконный runner (watermark, CH-агрегаты)
server/anomaly/service/window_detector.go        # frequency/error spike, new_pattern, noisy_process
server/anomaly/service/service.go                # запуск оконного тикера (1 мин) рядом с 5-минутным
server/anomaly/service/scanner.go                # пропуск оконных детекторов в старом сканере
server/anomaly/rest/rule.go                      # валидация детекторов/порогов/params
server/anomaly/rest/router.go                    # hand-written POST .../anomaly/scan-window (без rest.yaml)
client3/web/compose/src/components/PageBlocks/ChartBase.vue  # проброс reportLimit/reportSort
client3/web/compose/src/components/PageBlocks/AnomalyBase.vue # окно/subject/ссылка sourceFilter
client3/web/compose/src/views/Admin/Anomaly/     # отображение окна/subject/ссылки sourceFilter
```

**Решение по структуре**: новый самостоятельный Rust-crate `agents/syslog`
(без включения в Go workspace) + провижининг `agents/syslog/compose/` + стенд
`docker-conf/test14`. Автообновление дашборда использует встроенный
`refreshRate >= 5`; во Vue вносятся только две точечные доработки (TOP-N
параметры отчета и детализация оконных находок).

## Пост-проектная проверка конституции (после Phase 1)

| Принцип | Оценка | Комментарий |
|---------|--------|-------------|
| I. Русский язык артефактов | ✅ | spec/plan/research/data-model/contracts/quickstart на русском |
| II. Зелёные сборки и тесты | ✅ | В quickstart и tasks включены `cargo test`, `go test ./...`, Vite-сборка при правке admin-вкладки |
| III. Codegen-дисциплина | ✅ | Расширяется существующий ресурс `anomaly:finding` полем `subjectKey` (`make codegen` только для anomaly + миграция `upgrade_fixes.go` + ручная секция `rdbms.gen.go`); `rest.yaml` не трогаем |
| IV. Секреты только через pkg/secrets | ✅ | `docker-conf/test14/.gitignore` исключает `.env`; пароль DSN в `system_dal_connections` хранится только в `enc1.…` через `pkg/secrets`, в REST — маска |
| V. Коммиты по CONTRIBUTING.md | ✅ | Учитывается при реализации |
| VI. UI-конвенции Vue 3 | ✅ | Точечные правки `ChartBase.vue`/`AnomalyBase.vue`/Anomaly Center — `<script setup>` + Bootstrap 5 + i18n ru/en; `lib/js`/`lib/vue` пересобираются |
| VII. RBAC и подтверждения | ✅ | Ручной `POST .../anomaly/scan-window` проверяет `CanSearchRecordsOnModule`; агент не мутирует платформу |
| VIII. AGENTS.md как мастер | ✅ | В tasks включено обновление AGENTS.md (раздел syslog-агента и test14) |

Нарушений нет — Complexity Tracking не требуется.

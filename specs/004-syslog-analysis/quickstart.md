# Руководство проверки (Quickstart): стенд `test14` и пространство `syslog-analysis`

**Фича**: `004-syslog-analysis` | **Цель**: end-to-end проверка цепочки «журнал → Kafka → ClickHouse → дашборд + аномалии»

## 1. Предварительные требования

- Docker + Docker Compose, доступ к интернету для первого `docker pull` (`apache/kafka`, `clickhouse/clickhouse-server`, `rust`, `ubuntu:26.04`).
- Свободный порт `28089` (UI/API платформы test14); диагностический порт агента `18091` (опционально).
- Собранный бинарник сервера с фиксами фичи:
  ```bash
  cd server && make build
  # Патч-образ поверх базового (см. AGENTS.md): Dockerfile FROM madnikulin50/pnp-lowcode:2026.09.20
  # + COPY lowcode-server /pnp/lowcode-server--linux-amd64
  ```
- Unit-тесты перед запуском:
  ```bash
  cd agents/syslog && cargo test
  cd server && go test ./compose/... ./anomaly/... ./system/... ./pkg/secrets/... ./store/adapters/rdbms/drivers/clickhouse/...
  ```

## 2. Развёртывание стенда

```bash
cd docker-conf/test14
cp .env.example .env
# Задать в .env: DB_PASSWORD, SECRET_FIELD_KEY (openssl rand -base64 32),
# CLICKHOUSE_PASSWORD, AUTH_JWT_SECRET, AGENT_SHARED_SECRET
docker compose up -d
```

Ожидаемое состояние: `server`, `kafka`, `clickhouse`, `syslog-agent` — `Up (healthy)`; `kafka-init` — `Exited (0)`.

Проверка статуса агента:
```bash
curl -s http://localhost:18091/healthz   # ok
curl -s http://localhost:18091/status    # {"state":"running","source":"journald",...}
```

## 3. Провижининг пространства `syslog-analysis`

```bash
# TOKEN — живой JWT администратора test14 (или AGENT_SHARED_SECRET / mint-token)
TOKEN=<jwt> node agents/syslog/compose/apply.mjs
```

Ожидаемый вывод: созданы DAL-подключение `syslog-clickhouse` (без `issues`), namespace `syslog-analysis`, модуль `syslog_events` (ClickHouse, TTL 30 дней), 4 оконных правила аномалий; статус kafka-ingest — `state: "running"`. Повторный запуск завершается без ошибок и без дублей.

## 4. Сценарии проверки

### 4.1. Доставка события ≤ 10 секунд (История 1, SC-001)

```bash
logger -p user.err "syslog-analysis smoke test $(date +%s)"
```

1. В течение 10 секунд откройте `http://localhost:28089/compose/syslog-analysis/page/events/` (или найдите запись через API `record/list` с фильтром `message LIKE '%smoke test%'`).
2. Проверьте поля: `severity = 3`, `severityLabel = "err"`, `process` соответствует отправителю, `messageTemplate` содержит `<NUM>` вместо timestamp, `hostname` совпадает с хостом.
3. На странице «Обзор» счетчик ошибок и лента обновились автоматически (≤ 5–10 с без перезагрузки страницы).

### 4.2. Переживание рестартов без потерь (SC-002)

Быстрая проверка штатного рестарта агента:
```bash
docker compose -f docker-conf/test14/docker-compose.yml stop syslog-agent
for i in $(seq 1 20); do logger "during-agent-downtime $i"; done
docker compose -f docker-conf/test14/docker-compose.yml start syslog-agent
```

Полная контрольная серия **1000 событий** (`agents/syslog/tests/e2e_durability.mjs`): по 250 событий на каждый сценарий — (1) рестарт `syslog-agent`, (2) рестарт `server`, (3) остановка/запуск `kafka`, (4) остановка/запуск `clickhouse`.

Ожидаемо: все 1000 событий доставлены (`written` вырос на 1000, 0 молчаливых потерь; допускаются только редкие дубли at-least-once при жёстком падении); штатный рестарт агента не создает дублей; `cursor` в `/status` продвинулся; после восстановления `kafka`/`clickhouse` прием сам возвращается в `running`.

### 4.3. Недоступность брокера (FR-003)

```bash
docker compose -f docker-conf/test14/docker-compose.yml stop kafka
logger "while-kafka-down"
curl -s http://localhost:18091/status   # state: degraded/error, publishErrors/retries растут, cursor НЕ двигается
docker compose -f docker-conf/test14/docker-compose.yml start kafka
```

Ожидаемо: после поднятия Kafka агент сам восстанавливается (`state: running`), событие `while-kafka-down` доставлено ровно один раз, счетчик приема `written` вырос.

### 4.4. Обнаружение всплеска ошибок (История 3, SC-004)

```bash
# Дождаться ≥ 20 минут работы (накопление minSamples=20) либо уменьшить minSamples в правиле для теста
for i in $(seq 1 50); do logger -p user.err "burst test $i"; done
# Принудительный прогон оконного анализатора (или ожидание ≤ 60 с)
curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  "http://localhost:28089/api/namespace/<nsID>/anomaly/scan-window"
```

Ожидаемо:
- В `GET /api/namespace/<nsID>/anomaly/?moduleID=<modID>` появилась ровно **одна** находка `error_spike` по субъекту `severity:error` с `currentValue >= 50`, `baselineValue`, `windowStart/End`, `sampleRecordIDs` и `sourceFilter`.
- Повторный `scan-window` по тому же окну не создает дубликат; новый всплеск в следующем окне обновляет/переоткрывает находку (`onReopen`).
- В UI на странице «Аномалии» находка видна, по ссылке `sourceFilter` открываются события `burst test <NUM>`.
- Шаблон `burst test <NUM>` одновременно виден в топе ошибок дашборда и в находке `new_pattern` (первое появление).

### 4.5. Производительность отчетов (SC-003)

- `GET .../record/report?dimensions=messageTemplate&filter=severity <= 3&limit=10&sort=count DESC` возвращает ≤ 10 строк, SQL содержит `ORDER BY count DESC LIMIT 10`.
- Без `limit` поведение отчета не изменилось (обратная совместимость).

### 4.6. Защита пароля DSN ClickHouse (конституция IV)

```bash
# В БД test14 пароль в DSN зашифрован:
docker exec <postgres-container> psql -U <db_user> -d test14 -c \
  "SELECT config->'dal'->'params'->>'dsn' FROM system_dal_connections WHERE handle='syslog-clickhouse';"
# REST API отдает только маску:
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:28089/api/dal/connections/ | grep syslog-clickhouse
```

Ожидаемо: в БД пароль начинается с `enc1.` (открытый `CLICKHOUSE_PASSWORD` отсутствует); в REST вместо пароля — `••••••••`; повторный `apply.mjs` с замаскированным/неизменным DSN сохраняет подключение рабочим (keep-old); без `SECRET_FIELD_KEY` создание DSN с паролем возвращает ошибку.

## 5. Остановка и очистка

```bash
cd docker-conf/test14
docker compose down            # сохраняет volumes (БД, CH, курсор агента)
docker compose down -v         # ПОЛНОЕ удаление данных стенда test14
```

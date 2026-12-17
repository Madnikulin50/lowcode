# Контракт: конфигурация и HTTP-интерфейс агента `syslog-agent`

**Бинарник**: `syslog-agent` (Rust, `agents/syslog`)

## Переменные окружения / CLI

Все параметры задаются env-переменными (clap `env`); флаги CLI имеют приоритет над env.

| Env | CLI | По умолчанию | Описание |
|---|---|---|---|
| `SYSLOG_KAFKA_BROKERS` | `--kafka-brokers` | `localhost:9092` (в test14: `kafka:9092`) | Список брокеров через запятую |
| `SYSLOG_KAFKA_TOPIC` | `--kafka-topic` | `syslog.events` | Топик назначения |
| `SYSLOG_SOURCE` | `--source` | `auto` | `auto` (journald → fallback file), `journald`, `file` |
| `SYSLOG_FILE_PATH` | `--file-path` | `/var/log/syslog` | Путь к файлу для fallback |
| `SYSLOG_STATE_PATH` | `--state-path` | `/data/state.json` | Файл курсора и счётчиков |
| `SYSLOG_LISTEN_ADDR` | `--listen` | `:8091` | Адрес HTTP-сервера статуса |
| `SYSLOG_HOSTNAME` | `--hostname` | системный hostname | Переопределение hostname в событиях |
| `SYSLOG_QUEUE_SIZE` | `--queue-size` | `1000` | Ёмкость bounded-канала между reader и producer |
| `SYSLOG_MAX_MESSAGE_BYTES` | `--max-message-bytes` | `32768` | Лимит поля `message` |
| `RUST_LOG` | — | `info` | Уровень логирования tracing |

## `GET /healthz`

- **200 OK**, `text/plain`: `ok` — цикл чтения жив, нет фатальной ошибки конфигурации.
- **503 Service Unavailable**, `text/plain`: `error` — агент в состоянии `error` (брокер недоступен дольше `delivery.timeout.ms` подряд) или задача чтения завершилась аварийно.

## `GET /status`

**200 OK**, `application/json`:
```json
{
  "state": "running",
  "source": "journald",
  "hostname": "maxim-pc",
  "topic": "syslog.events",
  "brokers": "kafka:9092",
  "cursor": "s=9f8c…;i=12a;…",
  "counters": {
    "read": 15420,
    "published": 15418,
    "parseErrors": 0,
    "publishErrors": 2,
    "retries": 2
  },
  "lagEvents": 2,
  "lastError": null,
  "lastPublishedAt": "2026-12-15T12:34:56.790Z",
  "uptimeSeconds": 3600
}
```

Значения `state`: `starting` | `running` | `degraded` (читает, но есть ошибки публикации/retry) | `error` | `stopped`.
Секреты (пароли SASL при будущем включении) в `/status` и логах не выводятся.

## Сигналы

- `SIGTERM` / `SIGINT`: прекращает чтение, дожидается доставки уже прочитанных событий (`flush` до 10 с), сохраняет курсор последнего подтверждённого события и завершается с кодом 0. Неподтверждённые события не записываются в курсор.

## Коды возврата

- `0` — штатная остановка по сигналу.
- `1` — фатальная ошибка конфигурации (невалидный `SYSLOG_SOURCE`, недоступен state-каталог на запись при старте).

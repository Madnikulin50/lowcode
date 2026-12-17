# Контракт: событие syslog в Kafka (`syslog.events`)

**Версия**: 1 | **Продюсер**: `agents/syslog` | **Потребитель**: kafka-ingest модуля `syslog_events`

## Топик и ключи

- **Топик**: `syslog.events` (env `SYSLOG_KAFKA_TOPIC`), 3 партиции, RF=1 на стенде test14.
- **Key сообщения**: `hostname` (строка UTF-8) — все события одного хоста идут в одну партицию упорядоченно.
- **Value**: JSON-объект UTF-8, одна строка без перевода строки в конце.
- **Гарантии**: at-least-once; идемпотентный producer исключает дубли retry внутри сессии, редкие дубли возможны только при падении между ACK Kafka и записью курсора (поле `cursor` позволяет дедуплицировать).

## Схема JSON value

| Поле | JSON-тип | Обязательное | Пример | Описание |
|---|---|---|---|---|
| `timestamp` | string | да | `"2026-12-15T12:34:56.789Z"` | RFC3339 UTC с миллисекундами |
| `hostname` | string | да | `"maxim-pc"` | Имя хоста (`_HOSTNAME`, fallback — hostname ОС) |
| `severity` | integer | да | `3` | PRIORITY 0..7 |
| `severityLabel` | string | да | `"err"` | `emerg`, `alert`, `crit`, `err`, `warning`, `notice`, `info`, `debug` |
| `facility` | string | да | `"daemon"` | `SYSLOG_FACILITY` → имя (`kern`, `user`, `mail`, `daemon`, `auth`, …); при неизвестном числовом коде — `f<N>` |
| `process` | string | да | `"sshd"` | `SYSLOG_IDENTIFIER`, fallback `_COMM`, иначе `"unknown"` |
| `pid` | integer | да | `4210` | `_PID`, иначе `0` |
| `message` | string | да | `"Failed password for root from 10.0.0.5 port 51234 ssh2"` | Текст события, ≤ 32768 байт |
| `messageTemplate` | string | да | `"Failed password for root from <IP> port <NUM> ssh2"` | Нормализованный шаблон, ≤ 1024 байт |
| `cursor` | string | да | `"s=9f…;i=12a;…"` | Курсор journald (`__CURSOR`) или `<inode>:<offset>` для файла |
| `raw` | string | да | `"{\"__CURSOR\":…}"` | Исходная строка/JSON, ≤ 65536 байт |

Пример сообщения:
```json
{"timestamp":"2026-12-15T12:34:56.789Z","hostname":"maxim-pc","severity":3,"severityLabel":"err","facility":"auth","process":"sshd","pid":4210,"message":"Failed password for root from 10.0.0.5 port 51234 ssh2","messageTemplate":"Failed password for root from <IP> port <NUM> ssh2","cursor":"s=abc;i=42","raw":"{\"__CURSOR\":\"s=abc;i=42\"}"}
```

## Правила нормализации `messageTemplate`

Применяются последовательно к `message` (регистронезависимо для hex/IP, без изменения регистра текста):

1. Обрезка до 1024 байт до нормализации (по границе UTF-8 символа).
2. UUID/GUID (`[0-9a-fA-F]{8}-…-{12}`) → `<UUID>`.
3. IPv4 (`\b\d{1,3}(\.\d{1,3}){3}\b`) → `<IP>`.
4. Длинные hex-строки (`\b0x[0-9a-fA-F]+\b` или `\b[0-9a-fA-F]{12,}\b`) → `<HEX>`.
5. Пути к файлам (`(?:/[\w.\-]+){2,}`) → `<PATH>`.
6. Все целые/вещественные числа (`\b\d+(?:\.\d+)?\b`) → `<NUM>`.
7. Схлопывание повторяющихся пробелов в один, обрезка краёв.

## Правила разбора journald

- Числовые поля (`PRIORITY`, `SYSLOG_FACILITY`, `_PID`) в `journalctl -o json` приходят **строками** — парсер принимает и строку, и число.
- `__REALTIME_TIMESTAMP` — строка с микросекундами Unix epoch; переводится в RFC3339 UTC. При отсутствии/невалидности используется текущее время агента, событие не отбрасывается.
- `MESSAGE` может быть массивом байт (бинарные данные) — декодируется lossy UTF-8.
- Нераспознанная строка файлового fallback не роняет поток: `message = строка`, `severity = 6` (`info`), `facility = "file"`.

## Обратная совместимость

Новые поля могут добавляться только опциональными; удаление/переименование полей или смена типов требует `syslog.events.v2`. Потребитель игнорирует неизвестные поля.

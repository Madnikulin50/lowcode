# Quickstart: проверка приема данных из Kafka

Дата: 2026-11-29. Сценарии end-to-end. Ссылки: конфиг и статус —
[contracts/kafka-ingest-config.md](contracts/kafka-ingest-config.md),
обработка и DLQ —
[contracts/kafka-ingest-processing.md](contracts/kafka-ingest-processing.md).

## Пререквизиты

- Kafka, доступный серверу: локально — `docker run -d --name kafka -p
  9092:9092 redpandadata/redpanda:latest redpanda start --kafka-addr
  0.0.0.0:9092 --advertise-kafka-addr localhost:9092` (или существующий
  кластер). Producer для проверки — `kcat` (`kcat -b localhost:9092 -t
  sensor-events -P`).
- Собранный и запущенный сервер (`server/`), пользователь с правами
  администратора в тестовом namespace.
- Для обработки цепочкой — созданная rule chain (редактор цепочек правил).

## 1. Юнит-тесты (основная проверка)

```bash
cd server && go test ./compose/service/ -run 'KafkaIngest|Connector' -v
```

Ожидается: зелёные тесты — валидация конфига; reconcile
старт/стоп/replace; цикл сообщения на фейковом reader: прямая запись по
маппингу; chain-обработка (реальный rulesgo engine, трансформация
envelope); отклонение через `__skip`; retry → DLQ после N попыток; коммит
только после успеха; статус/счётчики.

Регрессия: `go test ./compose/... ` — зелёный (известное исключение:
`Test_sanitizer_Run` в values — предсуществующее).

## 2. Прямой прием (ручная проверка, История 1)

1. Создать модуль «События датчиков»: поля `temperature` (Number),
   `device` (String), `event_at` (DateTime).
2. В настройках модуля → Connector: тип Kafka, заполнить brokers/topic,
   `fieldMapping` (`temp → temperature`, `device_id → device`),
   включить приём, сохранить. Нажать «Проверить соединение» — успех.
3. `echo '{"temp": 21.5, "device_id": "d-1", "event_at": "2026-11-29T10:00:00Z"}' | kcat -b localhost:9092 -t sensor-events -P`
4. Открыть список записей модуля — запись с temperature=21.5, device=d-1.
5. Статус (`GET .../kafka-ingest/status`): state=running, counters
   received=1, written=1.

## 3. Обработка цепочкой (История 2)

1. Создать цепочку: вход envelope → узел, выставляющий `temperature` из
   `json.temp`, `device` = `json.device_id` + суффикс, `__skip`, если
   `json.temp` отсутствует.
2. В настройках приема указать ID цепочки (маппинг можно оставить пустым),
   сохранить.
3. Опубликовать три сообщения: валидное, без `temp`, с невалидным JSON.
4. Ожидается: валидное — запись; без temp — skipped (счётчик), без
   записи; невалидный JSON — ошибка, после 3 попыток запись в модуле
   `kafka_dlq` с текстом ошибки и конвертом.

## 4. Workflow-обработка (История 3)

1. Создать workflow (handle `ingest-sensors`) с шагом-скриптом,
   выставляющим выходные переменные `temperature`, `device` из входного
   `json`.
2. В настройках приема указать workflow: `ingest-sensors`, сохранить.
3. Опубликовать сообщение — запись появляется после завершения workflow.

## 5. Живучесть (SC-005)

1. При работающем приеме перезапустить сервер.
2. Опубликовать сообщение — оно обрабатывается без ручных действий;
   статус показывает running (счётчики сброшены — ожидаемо).

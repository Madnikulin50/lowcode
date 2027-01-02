# Руководство проверки (Quickstart): ransomware-защита на test14

**Фича**: `009-ransomware-detection` | Стенд: **test14**

Сценарий проверяет связку syslog + backup на безопасном каталоге-песочнице,
не затрагивая реальные файлы пользователя. Детали полей и параметров см. в
`data-model.md` и `contracts/` (здесь они не дублируются кодом).

## 1. Предусловия стенда

1. Запущены контейнеры:
   - `test14-kafka-1`, `test14-clickhouse-1` (проект `docker-conf/test14`);
   - `test14-syslog-agent-1` (`madnikulin50/pnp-syslog:1.0.0`) — продолжает
     слать реальный syslog машины в `syslog.events`;
   - `backup-minio` (на хосте, порт `9000`, консоль `9001`).
2. В GoLand запущен сервер конфигурации `test14` на `:3333`
   (`HTTP_BASE_URL=/`, `HTTP_WEBAPP_ENABLED=false` — API доступен в корне
   `http://127.0.0.1:3333/compose/...` без префикса `/api`), с рабочим каталогом
   `bin/` (симлинк `bin/.env -> ../docker-conf/test14/.env` даёт
   `SECRET_FIELD_KEY` и `AGENT_SHARED_SECRET`). Vite dev-сервер слушает `:8081`.
3. В `docker-conf/test14/.env` заполнены (секреты не коммитятся):
   `SECRET_FIELD_KEY`, `AGENT_SHARED_SECRET`, `CLICKHOUSE_PASSWORD`,
   `MINIO_ROOT_PASSWORD` (пароль `backup-minio`, по умолчанию стенда `minioadmin` —
   значение задаётся только в локальном `.env`).
4. Существующий дашборд `syslog-analysis` отвечает данными до начала проверки
   (контрольная точка сравнения после внедрения).

## 2. Проверки на уровне пакетов (до подъёма стенда)

- **Backup-агент** (репозиторий `/home/maxim/work/pnp/pnp-backup`):
  - `go test ./...` — все unit-тесты (канарейки `ok`/`modified`/`missing`/
    `unreadable`, исключение канареек из обхода, дельта/энтропия/расширения/
    записки, блокировки `prune`/`destroy`/`due`/`clean-point`/`vault`,
    дедупликация/cooldown) зелёные.
- **Платформа** (`/home/maxim/work/lowcode/server`):
  - `go build ./...` (после генерации docs или в реальном рабочем дереве);
  - `go test ./compose/service/ -run 'TestRansom|TestKafkaIngest|TestPagesRAG'`;
  - `go test ./anomaly/... ./pkg/wfevent/... ./automation/rest/...` — включая
    новые тесты детектора syslog, слушателя `wfevent`, RBAC хендлера смены
    статуса, сигнатур RE2 и проверку `run-as` для `ransom:incident`;
  - `go test ./pkg/dal/ -run 'TestUnavailableConnection'` — регрессия защиты
    от паник DAL (в `pkg/dal` известные несвязанные падения `TestAggregator*`/
    `TestStepAggregate*` не являются блокером этой фичи, но о них сообщается).
- **Клиент и UI**:
  - `cd client3/lib/js && yarn build:dev && yarn test` (новое поле `confirm`
    в `rule-chain.ts` + существующие тесты зелёные);
  - `cd client3/web/compose && yarn build` — сборка Vite зелёная.

## 3. Сборка и подъём backup-агента и пространства на test14

1. Собрать образ агента:
   - `cd /home/maxim/work/pnp/pnp-backup`
   - `make build-linux` (кладёт `bin/backup-agent`)
   - `docker build -t pnp-backup:test14 .`
2. В `docker-conf/test14/docker-compose.yml` добавлен сервис `backup-agent`
   (см. `contracts/provisioning-and-ui.md` §4): порт хоста `127.0.0.1:18087:8087`,
   `extra_hosts: host.docker.internal:host-gateway`, сеть проекта `test14`,
   каталог-хост `./data/ransom-sandbox` смонтирован как `/ransom-sandbox` (rw),
   MinIO `host.docker.internal:9000`, бакеты `backups-test14` и `vault-test14`
   (бакет сейфа создаётся агентом с object lock).
3. Поднять **только новый сервис** (не пересоздавая kafka/clickhouse/syslog-agent):
   - `cd docker-conf/test14`
   - `set -a; . ./.env; set +a`
   - `docker compose up -d backup-agent` (сервис `server` в compose **не**
     запускаем — платформа работает в GoLand!).
4. Проверить готовность агента:
   - `curl -s http://127.0.0.1:18087/health` → `status: ok`;
   - `curl -s http://127.0.0.1:18087/api/meta` содержит типы узлов
     `backup/ransom-check`, `backup/ransom-canary-reset`, `backup/ransom-protect`;
   - в логах агента `docker logs test14-backup-agent-1` видно `vault ok` для
     бакета `vault-test14` (или создание бакета с object lock).

5. Выполнить провижининг пространства `backup` против GoLand:
   - `set -a; . docker-conf/test14/.env; set +a`
   - `COMPOSE_API=http://127.0.0.1:3333/compose AUTH_API=http://127.0.0.1:3333 SYSTEM_API=http://127.0.0.1:3333/system BACKUP_AGENT_URL=http://127.0.0.1:18087/api PLATFORM_INTERNAL_URL=http://127.0.0.1:3333 MINIO_ENDPOINT=host.docker.internal:9000 MINIO_BUCKET=backups-test14 VAULT_BUCKET=vault-test14 node /home/maxim/work/pnp/pnp-backup/compose/apply.mjs`
   - Ожидаемый вывод: создано пространство `backup` и модули (включая
     `ransom_incidents`, `ransom_rules`, `ransom_state`), страницы
     `ransom-protection`, карточки инцидента и правила, сидированы ≥ 10
     сигнатур `ransom_rules` и стандартные цепочки, выданы права ролям.
   - Сохранить ID из `applied.json` (записывается скриптом в
     `pnp-backup/compose/applied.json` — либо читать ID модулей через API):
     `namespaceID`, `modules.ransom_incidents`, `modules.sources`,
     `modules.snapshots`, `modules.policies`, `modules.jobs`.

## 4. Сквозной сценарий (`pnp-backup/tests/e2e_ransom.mjs`)

Скрипт запускается с теми же env (`COMPOSE_API`, `TOKEN` либо
`AGENT_SHARED_SECRET` + `AUTH_API`, `AGENT_BASE=http://127.0.0.1:18087`,
`SANDBOX_HOST_DIR=/home/maxim/work/lowcode/docker-conf/test14/data/ransom-sandbox`,
`KAFKA_CONTAINER=test14-kafka-1`). Скрипт работает только внутри каталога
`SANDBOX_HOST_DIR` и с тестовым источником `ransom-e2e-sandbox`.

### Этап A — Чистая база и отправка чистой копии в сейф

1. Скрипт очищает и заполняет `SANDBOX_HOST_DIR` 200 обычными текстовыми
   файлами (`doc_0000.txt` … `doc_0199.txt`, осмысленный текстовый контент).
2. Создаёт запись `sources` (`type = 'fs'`, `path = '/ransom-sandbox'`,
   `ransom_enabled = '1'`, `canary_enabled = '1'`,
   `syslog_hostname = 'ransom-test-host'`, `enabled = '1'`) и `policies`
   (`cron = '* * * * *'`, `retention_days = '14'`, `engine = 'archive'`,
   `vault = '1'`, `vault_legal_hold = '0'`, `enabled = '1'`).
3. Размещает канарейки через `POST /api/call/ransom-check` (первый вызов
   размещает их и проверяет — `verdict = 'clean'`, `canaryState = 'ok'`,
   `canariesChecked >= 4`).
4. Запускает бэкап (`backup/run` с `sourceID`/`policyID`) и ждёт снапшота
   `snapshots` (`restorable = '1'`, `ransom_status = 'clean'`).
   Запускает `backup/vault` на этом снапшоте и ждёт `vault_key` (копия в
   `vault-test14` на MinIO).
5. Проверяет: `clean-point` (`POST /api/call/clean-point` или `POST /api/jobs`
   `{"operation":"clean-point"}`) возвращает `snapshotID` этого чистого снапшота;
   `due` (`{"operation":"due"}`) включает `policyID` в список (т.к. cron
   `* * * * *` и нет активного running job — убедиться, что предыдущий job
   не остался `running` в `jobs`: перед вызовом `due` скрипт либо проверяет
   через реальный ответ `due`, либо ждёт завершения callback/poll; если
   `jobs` запись созданная напрямую осталась `running`, скрипт помечает её
   `completed` штатным `record/update` перед проверкой `due`).
6. Проверяет низкий шум: меняет содержимое 5 файлов из 200 (2,5 % < 30 %),
   запускает `ransom-check` → `verdict = 'clean'` (или без `high`/`critical`),
   0 активных инцидентов по источнику. Обновляет чистый baseline при следующем
   чистом бэкапе или в этом тесте перед атакой восстанавливает файлы к
   базовой линии (скрипт пересоздаёт 200 исходных файлов перед этапом B,
   чтобы дельта была точной).

### Этап B — Канарейки, защита снапшотов и авто-защита копий (US1 + US2)

1. Эмуляция атаки в `SANDBOX_HOST_DIR`:
   - перезаписывает одну канарейку из поля `ransom_canaries` случайными байтами;
   - переименовывает вторую канарейку в `<name>.locked`;
   - перезаписывает 60 из 200 исходных файлов случайными байтами с переименованием
     в `<name>.txt.locked` (30 % изменений + расширение `.locked` + высокая
     энтропия) и кладёт `HOW_TO_DECRYPT.txt` в корень песочницы.
2. Вызывает `ransom-check` → ожидается `verdict = 'infected'`, `canaryState`
   `modified`/`missing`, `incidentID` не пуст, `severity = 'critical'`,
   `signalSource` инцидента `canary` (или `correlated` после syslog), `blocked = true`.
3. Проверяет инцидент и источник через REST платформы:
   - `sources.ransom_status == 'blocked'`, `ransom_incident` равен ID инцидента;
   - в инциденте заполнены `first_signal_at`, `clean_snapshot` (указывает на
     снапшот из этапа A, а не на снапшот после атаки), `detectors` содержит
     `canary` и признаки дельты/расширений/энтропии, `evidence` не пуст и
     не содержит токенов.
4. Проверяет блокировки деструктива и расписания:
   - `POST <AGENT_BASE>/api/jobs` `{"operation":"prune","sourceID":"<srcID>","token":"<jwt>"}`
     возвращает HTTP 400 (или ошибку запуска с `locked` в тексте) — ни один
     снапшот не удалён (`restorable` всех прежних снапшотов не изменился);
   - `POST <AGENT_BASE>/api/jobs` `{"operation":"prune","token":"<jwt>"}`
     (глобальный prune без sourceID) — снапшоты нашего источника НЕ удалены
     (`skipped` учтён);
   - `prune` с `policyID` нашей политики — тоже отклонён;
   - `destroy` (`operation: 'destroy'`, `snapshotID` = ID снапшота этапа A,
     `basis` = `'test'`) — отклонён ошибкой блокировки, `restorable` снапшота
     остался `'1'`, объект в MinIO на месте;
   - `due` (`operation: 'due'`) **не содержит** `policyID` нашей политики.
5. Проверяет защиту чистой копии и изоляцию снапшотов:
   - После меры защиты (`ransom-protect` или автоматической) у `clean_snapshot`
     поле `vault_legal_hold == '1'` (а на MinIO бакете `vault-test14` объект
     защищён legal hold — проверяется по полю и/или `mc` stat при наличии).
   - Запускает вручную `backup/run` при активном инциденте (эмуляция
     попытки перекрыть копии или проверки пометки) — созданный снапшот
     получает `ransom_status` `infected` или `suspicious` (не `clean`).
   - `clean-point` по-прежнему возвращает `snapshotID` снапшота этапа A
     (до атаки), а не новый «грязный» снапшот.
   - Попытка `backup/vault` на «грязный» снапшот отказывается копировать
     его в сейф.

### Этап C — Syslog-детекция, корреляция и дедупликация (US3)

1. Через `docker exec -i test14-kafka-1 /opt/kafka/bin/kafka-console-producer.sh
   --bootstrap-server kafka:9092 --topic syslog.events` скрипт публикует
   серию JSON-сообщений с `hostname = 'ransom-test-host'` и `timestamp` в
   текущую минуту (UTC ISO 8601 `...Z`):
   - 25 сообщений `Failed password for invalid user admin from 203.0.113.10 port 51234 ssh2`
     (`process: 'sshd'`, `severity: 4`, `severityLabel: 'warning'`);
   - `vssadmin.exe delete shadows /all /quiet` (`process: 'vssadmin.exe'`);
   - `wbadmin delete catalog` (`process: 'wbadmin.exe'`);
   - `bcdedit /set {default} recoveryenabled No` (`process: 'bcdedit.exe'`).
   Поля JSON соответствуют формату `pnp-syslog` (`timestamp`, `hostname`,
   `severity`, `severityLabel`, `facility`, `process`, `pid`, `message`,
   `messageTemplate`, `cursor` (уникальный тестовый), `raw`).
2. Ждёт появления этих строк в модуле `syslog_events` (опрос `record/list` с
   `query="hostname = 'ransom-test-host'"` до появления ≥ 25 строк, таймаут
   60 с — проверяет, что kafka-ingest жив и работает штатно).
3. Вызывает `POST http://127.0.0.1:3333/namespace/<nsID>/ransom/scan-syslog`
   с Bearer `TOKEN` и телом `{"windowSec": 900}`:
   - получает `incidentsCreated`/`incidentsUpdated` и непустой `watermark`;
   - у нашего инцидента (тот же активный инцидент источника, связанного через
     `syslog_hostname = 'ransom-test-host'`, либо отдельный активный инцидент
     для `host:ransom-test-host`, который при слиянии с нашим стал
     `correlated`) `signal_source == 'correlated'`, в `detectors` присутствуют
     коды `shadow_delete_vssadmin`, `backup_wipe_wbadmin`, `recovery_disable_bcdedit`,
     `brute_force_auth_fail`, а в `evidence.syslog` есть образцы сообщений.
4. Дедупликация:
   - Повторный `POST .../scan-syslog` с `{"windowSec": 900}` → `incidentsCreated == 0`;
   - В модуле `ransom_incidents` не более одной записи со статусом
     `new`/`acknowledged`/`contained` для нашего `source`/`hostname`.
5. Сигнатуры `wfevent`:
   - `GET http://127.0.0.1:3333/automation/event-types/` (путь проверен по
     `automation/rest/handlers/eventTypes.go:52` — `/automation/event-types/`) содержит `resourceType = "ransom:incident"`
     с типами `onCreate` и `onEscalated` и constraints `incident.severity` и др.
   - Создание тестового workflow с триггером `ransom:incident`/`onCreate` без
     `run-as` отклоняется валидацией `run-as` (или workflow с заданным
     `runAs` сохраняется успешно — проверяет правило `RequireRunAs`).
   - Unit-тест `ransom_trigger_test.go` дополнительно подтверждает доставку
     `OnCreate` при создании записи `ransom_incidents` и `OnEscalated` при
     повышении `severity` (`high → critical`) и НЕ-эмиссию `OnEscalated` при
     простом обновлении `last_signal_at`.

### Этап D — RBAC и отображение на дашборде (US4)

1. Пользователь без прав (`record.update` на `ransom_incidents` не выдан;
   создаётся временный пользователь с ролью `authenticated` без явных грантов
   на `ransom_incidents` — проверка через `POST .../ransom/incident-status`):
   - получает **HTTP 403** (и `incident.status` не изменился, `sources.ransom_status`
     остался `blocked`).
2. Пользователь с ролью `ransom-operator` (выданы права из контракта):
   - `POST .../ransom/incident-status` с `{"status": "acknowledged"}` → HTTP
     200, статус `acknowledged`, блокировка источника сохранена
     (`sourceUnlocked: false`);
   - попытка изменить `ransom_rules` (напр. выключить сигнатуру через
     `record/update`) — отказ RBAC (HTTP 403 / `error` в ответе, значение в БД
     не изменилось);
   - попытка `POST .../ransom/scan-syslog` от `ransom-operator` — отказ 403
     (нет права `module.update` на `ransom_rules`).
3. UI/провижининг:
   - `GET /compose/namespace/<nsID>/page/` находит страницу `ransom-protection`,
     у неё `primary` layout содержит все `blockID` и `xywh` высот `h >= 12` у
     Metric и `h >= 20` у RecordList;
   - у `RuleChain` блоков на карточке инцидента для закрытия/ложной тревоги в
     `options` задан непустой `confirm`;
   - (вручную в браузере `http://localhost:8081/ns/backup/pages/<pageID>`
     после входа пользователем: KPI, кнопки и списки видны, нажатие «Ложная
     тревога» вызывает системный диалог подтверждения браузера).

### Этап E — Закрытие инцидента оператором и возврат к штатной работе

1. Восстанавливает песочницу: восстанавливает исходные 200 файлов из копии
   (скрипт хранит содержимое в памяти/temp до атаки или пересоздаёт эталон),
   затем вызывает `ransom-canary-reset` (`POST /api/call/ransom-canary-reset`
   `{"sourceID": ...}`) → новые канарейки размещены, `canary-check` даёт `ok`.
2. Вызывает `POST .../ransom/incident-status` с
   `{"incidentID": ..., "status": "resolved", "comment": "E2E test cleanup"}`:
   - HTTP 200, `sourceUnlocked == true`;
   - в записи инцидента `status == 'resolved'`, заполнены `resolved_at`,
     `resolved_by`, `cooldown_until` (в будущем, ~now+10 мин), `history`
     содержит запись о переходе с комментарием;
   - `source.ransom_status == 'protected'`, `source.ransom_incident` пуст.
3. Повторная попытка перевести уже закрытый инцидент в `acknowledged` → HTTP 400.
4. Проверяет снятие блокировок:
   - `clean-point` снова возвращает снапшот этапа A;
   - `prune` для источника больше НЕ возвращает ошибку `locked` (можно вызвать
     с `retentionDays` большим, чтобы ничего реально не удалялось — проверяется
     отсутствие lock-ошибки, а не удаление данных);
   - `due` снова включает `policyID` политики (при `cron = '* * * * *'` и
     не-`running` job).
5. Подавление слабого шума в `cooldown_until`: изменяет 5 % файлов и запускает
   слабую дельта-проверку — повторный активный инцидент `medium` не создаётся
   в окне cooldown; затем возвращает содержимое файлов к baseline.
6. Финальная проверка регрессии `syslog-analysis`: запрос `record/report` по
   модулю `syslog_events` (`metrics=COUNT(*) AS count` или стандартный
   `metrics=`/`dimensions=`) возвращает `count > 0` без ошибок; блоки страницы
   `syslog-analysis` `overview` читаются без ошибок.

## 5. Очистка после тестов (по желанию оператора)

- Тестовый инцидент закрыт в этапе E; sandbox-каталог можно очистить вручную
  (`docker-conf/test14/data/ransom-sandbox` — служебный каталог стенда).
- Тестовые правила в `ransom_rules` не создаются скриптом (используются
  штатные сидированные сигнатуры). Тестовые записи `sources`/`policies`/
  `ransom-e2e-sandbox` можно оставить как демонстрацию на стенде `test14` или
  удалить штатно (при отсутствии активного инцидента).
- Существующие сервисы `test14` (kafka, clickhouse, syslog-agent, GoLand
  сервер) перезапускаются/останавливаются только при необходимости подхватить
  новый Go-бинарник сервера в GoLand — ручной рестарт GoLand выполняется
  пользователем.

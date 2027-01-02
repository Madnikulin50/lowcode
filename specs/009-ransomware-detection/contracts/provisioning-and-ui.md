# Контракт провижининга, RBAC, страниц и стенда test14

**Фича**: `009-ransomware-detection`

## 1. Провижининг `pnp-backup/compose/apply.mjs`

Репозиторий `/home/maxim/work/pnp/pnp-backup`, каталог `compose/`.

### Переменные окружения для стенда test14 (GoLand `:3333`)

| Переменная | Значение для `test14` | Назначение |
|---|---|---|
| `COMPOSE_API` | `http://127.0.0.1:3333/compose` | Явный базовый путь compose API сервера GoLand (без `/api` перед `/compose`, см. `detectBase` в `helpers.mjs`) |
| `AUTH_API` | `http://127.0.0.1:3333` | Origin для `mintToken` (`/agents/enroll` / oauth) |
| `SYSTEM_API` | `http://127.0.0.1:3333/system` | База для RBAC-правил `PATCH <SYSTEM_API>/permissions/<roleID>/rules` (в `helpers.mjs` определить `sysBase = process.env.SYSTEM_API || base.replace(/\/compose$/, '/system')`) |
| `AGENT_SHARED_SECRET` | из `docker-conf/test14/.env` | `mintToken` первым шагом делает `POST <AUTH_API>/agents/enroll` с заголовком `X-Agent-Secret` → `access_token` (новый способ в `mintToken` `pnp-backup`, перед старыми вариантами с БД `test10`) |
| `TOKEN` | (опц.) явный JWT | Перекрывает автоматический `mintToken` |
| `BACKUP_AGENT_URL` | `http://127.0.0.1:18087/api` | URL агента **для сервера платформы** (rule chain `component_exec` добавит `/jobs`) и `agents` записи `local-agent` |
| `PLATFORM_INTERNAL_URL` | `http://127.0.0.1:3333` | Base URL платформы для `http` узлов цепочек на сервере (подставляется в конфиг `http` узлов, чтобы URL в цепочке был абсолютным `http://127.0.0.1:3333/namespace/<nsID>/ransom/...`) |
| `MINIO_ENDPOINT` | `host.docker.internal:9000` | Endpoint в сидируемой записи `destinations` (одинаковый с env агента — для `vault.SameEndpoint` серверной копии в сейф) |
| `MINIO_BUCKET` | `backups-test14` | Рабочий бакет снапшотов `test14` |
| `VAULT_BUCKET` | `vault-test14` | WORM-бакет сейфа `test14` (создаётся агентом с object lock) |

Важные доработки `helpers.mjs` `pnp-backup` для надёжности на стенде:
- `ensureModule` глубоко мержит `config` (включая `config.dal`), чтобы не
  сбрасывать `dal`/`records` настройки; `mergeFields` сохраняет `options` и
  `config` поля для новых типов (см. также уроки `004`: `config.dal` мержить
  отдельно).
- `ensurePage` уже использует `withBlockIDs`/`layoutBlocks` (проверено в
  `helpers.mjs:381-390` и `ensurePage` — убедиться, что `def.blocks` передаются
  через `withBlockIDs` как в `004`, а `layoutBlocks` получает массив с теми же
  `blockID`!).
- `parentPages` передаёт `blocks: rec.blocks` и не трогает `layout` — безопасно.

### Модули и сидирование

- Существующие 14 модулей обновляются через `ensureModule` (поля `sources` и
  `snapshots` расширяются новыми полями из `fields.mjs` по таблицам
  `data-model.md` §4–5; остальные 12 модулей не меняются).
- Новые модули: `ransom_incidents`, `ransom_rules`, `ransom_state`
  (`readOnly` в конфиге: у `ransom_incidents` — `false`, у `ransom_rules` —
  `false`, у `ransom_state` — `true` с переопределением `config.records.readOnly = true`
  как у `jobs`, но платформа пишет `ransom_state` через сервис `Update`? —
  **Внимание**: `config.records.readOnly = true` блокирует Update в сервисном
  слое! Значит для `ransom_state` ставим `readOnly: false` и просто прячем
  кнопки редактирования в UI (`readOnly: true` на Record-блоке страницы,
  без блокировки на уровне модуля — то же решение, что описано в `AGENTS.md`
  про `readOnly` модуля!). То же для `jobs` не меняем.
- **Сидирование `ransom_rules`**: создаются только те `code` из списка
  `data-model.md` §2, которых ещё нет среди существующих записей
  (`GET .../module/<ransom_rules>/record/?limit=200` → сравнение по `code`).
  Повторный `apply.mjs` НЕ затирает изменения/отключения сделанные администратором.
- **Сидирование `ransom_state`**: одна запись `name = 'syslog-scanner'`
  с `value_json = '{"watermark":""}'` создаётся, если её ещё нет.
- Запись `agents` (`local-agent`): при сидировании `seedIfEmpty` обновляем
  `url` существующей записи агента на `BACKUP_AGENT_URL` (иначе агент в
  `agents` останется со старым `localhost:8087` при повторном прогоне) и ставим
  `status` по факту (`Heartbeat` агента сам обновит `last_seen`/`status`).

## 2. Роли и RBAC (`grantRansomPermissions`)

Реализация в `pnp-backup/compose` (новая функция в `helpers.mjs` или
`ransom-rbac.mjs`), вызывается в `apply.mjs` после создания модулей.

Системный API base: `<origin>/system` (определяется из `COMPOSE_API` путём
замены суффикса `/compose` на `/system`, либо `process.env.SYSTEM_API`).

| Роль (ищется по `handle` или создаётся через `POST <SYSTEM_API>/role/`) | Права (`PATCH <SYSTEM_API>/permissions/<roleID>/rules`, `access: 'allow'`) |
|---|---|
| Существующие админ-роли (`admin`, `super-admin`) | Полный CRUD на `ransom_incidents`, `ransom_rules`, `ransom_state` и чтение/обновление полей `sources`/`snapshots` (у super-admin уже всё есть — правила идемпотентно закрепляются для `admin` при наличии). Дополнительно `module.update` на `ransom_rules` для ручного сканирования (`CanUpdateModule`). |
| `ransom-operator` (создаётся при отсутствии, handle `ransom-operator`, `name: 'Оператор защиты от шифровальщиков'`, `type: 'custom'`) | На namespace `backup`: `read`, `pages.search`, `modules.search`, `charts.search`; на модули `sources`, `snapshots`, `ransom_incidents`, `ransom_rules`: `read` (модуль), `records.search`, `record.read` (`corteza::compose:record/<ns>/<mod>` `read`), `corteza::compose:module-field/<ns>/<mod>/*` `record.value.read`; на `ransom_incidents` **дополнительно**: `recordResource` `update` + `fieldResource` `record.value.update` (это право даёт `DefaultAccessControl.CanUpdateRecord` и `CanUpdateRecordValueOnModuleField` на поле `status`!). **НЕ выдаётся** `update` на `sources` и **НЕ выдаётся** `update` на `ransom_rules` (соответственно `ransom-operator` не может править сигнатуры и не может сам закрыть инцидент в обход REST, минуя проверку RBAC — точнее: может `DefaultRecord.Update` напрямую через `record/update` REST? Да, с правом `record.update` он может обновить `status` через стандартный REST, но снятие блокировки `sources` без сервисного хука не произойдёт! Чтобы любое изменение статуса инцидента — даже через стандартный compose `record.Update` — консистентно разблокировало источник, добавляем в `StartRansomRecordTriggers` ветку **afterUpdate**: если `status` изменился и стал терминальным (`resolved`/`false_positive`), и активных других инцидентов у источника нет → слушатель синхронизирует `Source.ransom_status` на `'protected'` под `ServiceUser`! Тогда инвариант держится на ВСЕХ путях изменения статуса, включая прямой REST compose и `crud` узлы!) |

Дополнение к §1.1 REST контракта и `research.md` R3/R6 — это важное уточнение,
зафиксированное здесь: **инвариант «закрытие последнего активного инцидента
разблокирует источник» закрепляется в общем слушателе `afterUpdate` модуля
`ransom_incidents`** (`StartRansomRecordTriggers` в `compose/service/ransom_trigger.go`).
Тогда любой путь закрытия инцидента (наш REST, чат/MCP `SetIncidentStatus`,
стандартный REST `record/update`, `crud` узел цепочки с правом `update`) даёт
одинаковый результат без обходов. Права `record.value.update` на поле `status`
для `ransom-operator` позволяют ему закрыть инцидент, но не править `sources`.

## 3. Страницы и цепочки в пространстве `backup`

### Страница «Защита от шифровальщиков» (`handle: 'ransom-protection'`, `moduleID` не задаётся / `'0'`)

Все блоки с числовыми `blockID` (`'1'..'N'`) и `layoutBlocks` с теми же ID;
`refreshRate: 5` на Metric и RecordList; высоты по правилам платформы
(1 строка = 10 px, Metric `h >= 12`, RecordList `h >= 24`, кнопки `h >= 10`):

- Строка KPI (`h = 12`): 4 Metric-блока по `w = 12` (`x = 0, 12, 24, 36`, `y = 0`):
  1. «Активные инциденты» (`moduleID` = `ransom_incidents`, filter
     `"status != 'resolved' AND status != 'false_positive'"`).
  2. «Критические и высокие» (filter
     `"(status != 'resolved' AND status != 'false_positive') AND (severity = 'critical' OR severity = 'high')"`, красный цвет).
  3. «Заблокированные источники» (`moduleID` = `sources`, filter `"ransom_status = 'blocked'"`).
  4. «Источники под защитой» (`moduleID` = `sources`, filter `"ransom_enabled = '1'"`, зелёный).
- Строка кнопок (`y = 12`, `h = 10`, ширины суммарно 48):
  - «Сканировать syslog сейчас» (`RuleChain` → `ransom-scan-syslog-chain`,
    `confirm` не нужен — read-safe сканирование, но mutating по природе
    записей инцидентов — оставляем без confirm, т.к. создаёт защитные
    находки и не снимает защиту), `variant: 'outline-primary'`, `icon: 'search'`.
  - Кнопка перехода к списку сигнатур — обычная страница списка `ransom_rules`
    в навигации пространства (handle `ransom-rules-list`, `moduleID` =
    `ransom_rules`, `RecordList`).
- Список активных инцидентов (`y = 22`, `h = 24`, `w = 48`):
  `RecordList` по `ransom_incidents`, prefilter
  `"status != 'resolved' AND status != 'false_positive'"`, `presort: 'createdAt DESC'`,
  `fields`: `name`, `severity`, `status`, `signal_source`, `source`,
  `hostname`, `confidence`, `last_signal_at`, `clean_snapshot`.
  (Все `RecordList` `refreshRate: 5` — как в `helpers.mjs` `recordList` по
  умолчанию или явно передать `refreshRate: 5` в `extra.more`? В `recordList`
  хелпере `pnp-backup` поле `refreshRate` передаётся через `extra.more` —
  проверить/добавить `refreshRate: extra.refreshRate ?? 5` в `recordList`!)
- Состояние источников (`y = 46`, `h = 24`, `w = 48`):
  `RecordList` по `sources`, поля `name`, `type`, `ransom_enabled`,
  `ransom_status`, `ransom_canary_state`, `ransom_last_check`, `enabled`.

### Страница записи инцидента (`handle: 'ransom-incident'`, `moduleID` = `ransom_incidents`)

- `Record` блок (`[0, 0, 48, 26]`): поля `name`, `severity`, `status`,
  `confidence`, `signal_source`, `source`, `hostname`, `first_signal_at`,
  `last_signal_at`, `clean_snapshot`, `protection_warnings` (с `readOnlyFields`
  на служебные поля, `fieldRoles` для бейджей severity/status, `density: 'compact'`).
- Кнопки управления (`RuleChain` блоки или один набор на карточке — `RuleChain`
  блоки отображают по одной кнопке каждый; размещаем 5 кнопок в ряд
  `y = 26`, `h = 10`, `w = 9..10` с `context: { incidentID: '{{recordID}}' }`):
  1. «Подтвердить инцидент» (`ransom-incident-ack-chain` → `http` POST `.../ransom/incident-status` с `status: 'acknowledged'`, `Authorization: Bearer {{authToken}}`, `body` с `incidentID: '{{incidentID}}'`; `confirm` не обязателен, т.к. усиливает/подтверждает тревогу — оставляем `confirm` для всех статус-переходов единообразно: «Подтвердить перевод инцидента в статус ...?»).
  2. «В работу (contained)» (`contained`, `confirm`).
  3. «Закрыть инцидент» (`resolved`, `variant: 'success'`, `confirm`).
  4. «Ложная тревога» (`false_positive`, `variant: 'warning'`, `confirm`).
  5. «Защитить чистую копию в сейфе» (`backup/ransom-protect` remote узел, `incidentID: '{{incidentID}}'`, без снятия блокировок).
- Блок доказательств и истории (`y = 36`, `h = 24`):
  `Record` блок с полями `detectors`, `evidence`, `protection`,
  `protection_warnings`, `dirty_snapshot_ids`, `history` (`readOnly: true`,
  `xywh` высотой достаточной для просмотра JSON — `evidence` отображается в
  textarea/Text viewer).
- Кнопка «Перейти к восстановлению» (переход на существующую страницу/форму
  восстановления `restores` или `clean-point` — реализуем кнопкой
  `RuleChain` «Показать чистую точку» либо `Record` ссылкой на `clean_snapshot`
  с `enableRecordPageNavigation` — существующее поле `clean_snapshot` типа
  `Record` кликабельно открывает карточку снапшота, где есть штатная кнопка
  восстановления! Это нулевой кастомный код UI). В `quickstart.md` описан
  путь из 3 кликов.

### Карточка источника (`source` страница)

- В существующий `Record` блок полей источника добавить отображаемые поля
  `ransom_enabled`, `canary_enabled`, `syslog_hostname`, `ransom_delta_pct`,
  `ransom_entropy_threshold` (редактируемые настройки защиты) и в
  `readOnlyFields` добавить `ransom_status`, `ransom_incident`,
  `ransom_canary_state`, `ransom_canaries`, `ransom_last_check`,
  `ransom_last_verdict`, `ransom_lock_at`.
- Добавить на страницу источника `RuleChain` кнопки (`context: { sourceID: '{{recordID}}' }`):
  - «Проверить источник сейчас» (`ransom-check-source-chain` → remote узел
    `backup/ransom-check` с `sourceID: '{{sourceID}}'`, `url` = `BACKUP_AGENT_URL`).
  - «Пересоздать канарейки» (`ransom-canary-reset-chain` → remote узел
    `backup/ransom-canary-reset`, `confirm` обязателен: «Пересоздать файлы-канарейки на источнике? Старые файлы канареек будут заменены.»).

### Цепочки правил (`buildRansomChains` в новом `compose/ransom-chains.mjs`)

Все цепочки `namespaceID: ns` (строка ID пространства `backup`):

1. `ransom-check-source` — узел `run` типа `'backup/ransom-check'`,
   `config: { url: BACKUP_AGENT_URL, sourceID: '{{sourceID}}' }`.
2. `ransom-canary-reset` — узел `run` типа `'backup/ransom-canary-reset'`,
   `config: { url: BACKUP_AGENT_URL, sourceID: '{{sourceID}}' }`.
3. `ransom-protect-incident` — узел `run` типа `'backup/ransom-protect'`,
   `config: { url: BACKUP_AGENT_URL, incidentID: '{{incidentID}}' }`.
4. `ransom-incident-ack` / `ransom-incident-contained` / `ransom-incident-resolved` / `ransom-incident-false-positive`:
   по одному узлу `type: 'http'`:
   ```js
   {
     url: `${platformBase}/namespace/${ns}/ransom/incident-status`,
     method: 'POST',
     headers: { 'Content-Type': 'application/json', Authorization: 'Bearer {{authToken}}' },
     body: JSON.stringify({ incidentID: '{{incidentID}}', status: 'resolved' }), // подставляется в конфиг строкой с {{incidentID}}
     timeout: 60,
   }
   ```
   Проверено по коду `server/pkg/rulesgo/nodes.go:295-299`: `httpExecutor`
   при `resp.StatusCode >= 400` возвращает `fmt.Errorf("HTTP %d: ...")` —
   узел цепочки падает с ошибкой, `pageblock/trigger` возвращает
   `success: false`, `RuleChainBase` показывает ошибку и НЕ рассылает
   `refetch-records`. Поэтому важно, чтобы наш REST `ransom.go` при ошибках
   отдавал `api.Send(w, r, errors.Unauthenticated(...))` (HTTP 403) /
   `errors.InvalidData(...)` (HTTP 400) без `api.OK()` в аргументах — см.
   контракт `platform-api-and-events.md` §1.
5. `ransom-scan-syslog-chain`: один `http` узел на
   `${platformBase}/namespace/${ns}/ransom/scan-syslog` с `POST`, `headers`
   `Authorization: Bearer {{authToken}}`, `timeout: 120`.

### Опция `confirm` в `RuleChain` page-блоке (`lowcode`)

- `client3/lib/js/src/compose/types/page-block/rule-chain.ts`:
  добавить `confirm: string` в `interface Options`, в `defaults` (`confirm: ''`)
  и в `applyOptions` (`Apply(this.options, o, String, 'chainID', 'label', 'variant', 'size', 'icon', 'confirm')`).
- `client3/web/compose/src/components/PageBlocks/RuleChainBase.vue`:
  в `runChain()` сразу после проверки `chainID` (до `running.value = true`):
  ```js
  const confirmText = String(props.block.options?.confirm || '').trim()
  if (confirmText && !window.confirm(confirmText)) return
  ```
  И добавить `confirm` в конфигуратор `RuleChain` (`RuleChainConfigurator.vue`
  — поле «Подтверждение перед запуском» с ключами i18n `ruleChain.confirmLabel`
  и `ruleChain.confirmPlaceholder` в `locale/{ru,en}/corteza-webapp-compose/block.yaml`
  + синхронизация в `server/pkg/locale/src/`), чтобы опция редактировалась и в
  редакторе страниц. После правки `client3/lib/js` пересобрать `lib/js`
  (`yarn build:dev`), чтобы `lib/vue`/Vite видели обновлённый dist.

## 4. Стенд `test14` — сервис `backup-agent` в `docker-conf/test14/docker-compose.yml`

Добавляется сервис (сохраняя существующие сервисы и чужие правки файла):

```yaml
  backup-agent:
    image: pnp-backup:test14
    restart: always
    extra_hosts:
      - "host.docker.internal:host-gateway"
    env_file: [ .env ]
    environment:
      MINIO_ENDPOINT: host.docker.internal:9000
      MINIO_ACCESS_KEY: minioadmin
      MINIO_SECRET_KEY: ${MINIO_ROOT_PASSWORD:-minioadmin}
      MINIO_BUCKET: backups-test14
      VAULT_BUCKET: vault-test14
      VAULT_MODE: compliance
      VAULT_RETENTION_DAYS: "14"
      BACKUP_RANSOM_CHECK_INTERVAL: "30s"
    command:
      - --listen=:8087
      - --public-url=http://127.0.0.1:18087/api
      - --api=http://host.docker.internal:3333
      - --namespace=0
      - --minio-endpoint=host.docker.internal:9000
      - --minio-access=minioadmin
      - --minio-secret=minioadmin
      - --minio-bucket=backups-test14
      - --vault-bucket=vault-test14
      - --vault-retention-days=14
    ports:
      - "127.0.0.1:18087:8087"
    volumes:
      - ./data/ransom-sandbox:/ransom-sandbox
```

Уточнения по флагам `main.go` `pnp-backup`:
- Флаг `namespace` принимает `uint64` (`flag.Uint64`) — если `0`, агент
  использует `ResolveNamespace` по slug `backup` в `corteza.go` (`ResolveNamespace`
  смотрит slug `backup`); надёжнее передавать реальный `namespaceID` через
  `BACKUP_NAMESPACE_ID` из провижининга после первого `apply.mjs` (порядок в
  `quickstart.md`: 1) собрать образ агента и поднять без запуска или с `namespace=0`
  — проверить `ResolveNamespace` в `corteza.go:293` на поведение при `NamespaceID == 0`;
  2) выполнить `apply.mjs` с `COMPOSE_API`; 3) перезапустить `backup-agent` с
  `BACKUP_NAMESPACE_ID` из `applied.json` (`--namespace=${BACKUP_NAMESPACE_ID}`)
  или проверить, что `ResolveNamespace` сам находит slug `backup` при `0`).
- `MINIO_SECRET_KEY` в `docker-compose.yml` пишем литерально `minioadmin` для
  локального `backup-minio`? Секреты в git не коммитим (принцип IV — `docker-compose.yml`
  коммитится!): пароль MinIO НЕ хардкодим в `docker-compose.yml` — берём из
  `${MINIO_ROOT_PASSWORD:-}` (пользователь добавляет `MINIO_ROOT_PASSWORD`
  в gitignored `.env` `docker-conf/test14/.env`; для локального `backup-minio`
  стандартный пароль записывается только в локальный `.env`, а в `.env.example`
  указывается пустой placeholder). То же про `--minio-secret` в `command` —
  использовать env-переменные `MINIO_SECRET_KEY` (которые `main.go` читает
  через `env("MINIO_SECRET_KEY", ...)`), а не выписывать секрет в `command`.
- Проверить `main.go` `pnp-backup`: `VAULT_BUCKET`, `VAULT_RETENTION_DAYS`
  читаются из `vault-bucket`/`vault-retention-days` флагов (по умолчанию env
  `VAULT_BUCKET` читается через `env("VAULT_BUCKET", "vault")` — флаг
  `vault-bucket` default `env("VAULT_BUCKET", "vault")` — да, в `main.go:36`
  `flag.String("vault-bucket", env("VAULT_BUCKET", "vault"), ...)`!). Значит
  достаточно `environment` секции без повторения в `command` (кроме `--api`
  и `--public-url` — тоже вынести в env? `main.go` читает `--public-url` через
  флаг default `"http://localhost:8087"`, `--api` default `"http://localhost:3333"` —
  флаги не привязаны к env в `main.go`, поэтому `--api` и `--public-url`
  указываются в `command`, они не секретные!). Проверить при реализации
  `namespace` флаг — можно передавать `--namespace` из переменной
  `${BACKUP_NAMESPACE_ID:-0}` в `command` (это просто число, не секрет).

Сборка образа агента на стенде:
```bash
cd /home/maxim/work/pnp/pnp-backup
go test ./...
make build-linux   # собирает bin/backup-agent (CGO_ENABLED=0)
docker build -t pnp-backup:test14 .
```
(В `go.mod` `pnp-backup` зависит от `github.com/madnikulin50/pnp-agent-sdk v1.0.0`;
SDK локально лежит в `../pnp-agent-sdk` — если наши правки не требуют изменений
SDK, скачивание модулей стандартное из Go module cache.)

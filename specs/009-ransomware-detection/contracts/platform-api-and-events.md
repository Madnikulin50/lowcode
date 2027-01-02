# Контракт платформенного API и событий автоматизации (ransomware)

**Фича**: `009-ransomware-detection` | Репозиторий: `/home/maxim/work/lowcode`

## 1. Hand-written REST endpoints

Реализация — `server/compose/rest/ransom.go`, монтирование
`MountRansomRoutes(r)` в `server/compose/rest/router.go` внутри группы с
`r.Use(auth.HttpTokenValidator("api"))` (там же, где `MountKafkaIngestRoutes`).

- Базовый путь на GoLand `test14` (`HTTP_BASE_URL=/`): `http://127.0.0.1:3333/namespace/{namespaceID}/ransom/...`.
- Базовый путь на Docker-сервере с `ApiBaseUrl=/api`: `<host>/api/namespace/{namespaceID}/ransom/...`.
- `{namespaceID}` в пути — ID пространства `backup` (где живут модули
  `ransom_incidents`, `ransom_rules`, `sources`). Все ответы отправляются
  через `api.Send(w, r, payload)`; ошибки — СТРОГО `api.Send(w, r, err)`
  (никогда не передавать пару `api.OK(), err`, как делает ошибочный хендлер
  `DalSchemaAlteration.Apply`, из-за которого ошибка маскируется под HTTP 200!).
  Конструкторы ошибок `pkg/errors` и их HTTP-статусы (проверены по
  `server/pkg/errors/kind.go:55-115` и `pkg/api/response.go`):
  - `errors.InvalidData(...)` → HTTP **400**;
  - `errors.Unauthorized(...)` → HTTP **401**;
  - `errors.Unauthenticated(...)` → HTTP **403** (в Corteza
    `KindUnauthenticated` маппится в `http.StatusForbidden` — используем
    именно его для RBAC-отказа!);
  - `errors.NotFound(...)` → HTTP **404**;
  - `errors.Internal(...)` → HTTP **500**.
  Поскольку `rulesgo` `httpExecutor` (`nodes.go:296`) возвращает ошибку узла
  при `resp.StatusCode >= 400`, цепочки кнопок на `http`-узлах на эти REST
  честно падают (`success: false` в `pageblock/trigger`) при отказе RBAC или
  неверном переходе статуса.
- Поиск модулей по handle в пространстве `{namespaceID}`: через
  `store.LookupComposeModuleByNamespaceIDHandle(ctx, DefaultStore, nsID, handle)`
  или `DefaultModule` сервис. Если модуль `ransom_incidents` не найден — ошибка
  `ransom modules are not provisioned in namespace <id>` (без паники).

### 1.1 `POST /namespace/{namespaceID}/ransom/incident-status`

Назначение: смена статуса инцидента оператором и снятие блокировок источника.

Запрос (JSON):
```json
{
  "incidentID": "527...",
  "status": "acknowledged | contained | resolved | false_positive",
  "comment": "Ложная тревога после теста (optional, ≤ 1000 символов)"
}
```

Проверки и порядок исполнения:
1. `namespaceID` и `incidentID` валидные числа > 0; `status` в списке допустимых
   целевых статусов (`acknowledged`, `contained`, `resolved`, `false_positive`;
   пустой статус — ошибка 400 `invalid status`).
2. Загрузка инцидента через `DefaultRecord.FindByID(ctx, namespaceID, incidentModuleID, incidentID)`
   под идентичностью вызывающего (`ctx` с JWT). Если не найден или нет права
   чтения — ошибка, никаких изменений.
3. Проверка RBAC: `DefaultAccessControl.CanUpdateRecord(ctx, incident)` и
   `DefaultAccessControl.CanUpdateRecordValueOnModuleField(ctx, statusField)`
   (поле `status` модуля `ransom_incidents`). При `false` — ошибка отказа в
   доступе (HTTP error через `api.Send` / `errors.NotAllowed` — как в
   существующих compose REST контроллерах, `errors.NotAllowed` / 403 без
   утечки содержимого чужих инцидентов). Дополнительно `DefaultRecord.Update`
   ниже тоже выполняет штатную проверку прав под `ctx` вызывающего.
4. Валидация перехода по таблице `data-model.md` §1 (запрет переходов из
   терминальных `resolved`/`false_positive` и переходов «в самого себя» как
   no-op допускается с возвратом текущей записи без дубля в `history`).
5. Обновление записи инцидента через `DefaultRecord.Update` под `ctx`
   вызывающего: поля `status`, `resolved_at`, `resolved_by`, `cooldown_until`,
   `history` (append JSON). После успешного `DefaultRecord.Update` —
   снятие блокировки источника при закрытии выполняется сервисной функцией в
   `compose/service/ransom_incident.go` (`SetIncidentStatus` / post-hook)
   под `auth.ServiceUser()`:
   - ищет все остальные активные инциденты этого `Source`
     (`source = <id> AND (status='new' OR status='acknowledged' OR status='contained')`);
   - если активных не осталось и инцидент перешёл в `resolved`/`false_positive`:
     обновляет запись `sources`: `ransom_status = 'protected'`,
     `ransom_incident = ''` (при этом `ransom_canaries` НЕ перезаписываются
     старыми хешами — если канарейки были изменены реальной атакой, перед
     закрытием оператор должен выполнить «Пересоздать канарейки», иначе после
     разблокировки следующая проверка сразу создаст новый инцидент! В quickstart
     этот порядок задокументирован).
6. Ответ: `api.Send(w, r, map[string]any{ "incident": <запись инцидента в формате REST record payload>, "status": "<новый>", "sourceID": "<id или 0>", "sourceUnlocked": true|false })`.

### 1.2 `POST /namespace/{namespaceID}/ransom/scan-syslog`

Назначение: ручной запуск внеочередного сканирования syslog на сигнатуры
ransomware (кнопка на дашборде, тесты, инструмент чата).

Запрос (JSON, все поля опциональны):
```json
{
  "syslogNamespaceID": "527150548090159105",
  "windowSec": 600
}
```
- `syslogNamespaceID` (опц.) — пространство с модулем `syslog_events`
  (по умолчанию берётся из `ransom_state` настройки `syslogNamespaceSlug`
  или ищется по slug `syslog-analysis`).
- `windowSec` (опц., 30..86400) — при задании вручную сканирует окно
  `[now - windowSec, now]` и сдвигает водяной знак на `now`; при отсутствии
  сканирует от сохранённого водяного знака до `now`.

Проверка RBAC: `DefaultAccessControl.CanUpdateModule(ctx, ransomRulesModule)`
(право управления сигнатурами `ransom_rules` — выдаётся только администратору
и доверенным ИБ-админам; `canManageRules` по аналогии со `scan-window`).
При отсутствии прав — отказ, сканирование не запускается.

Выполнение: синхронный вызов `anomalyService.DefaultScanner.ScanRansomSyslog(ctx, namespaceID, opts)` (или отдельной переменной `DefaultRansomScanner` — чтобы не зависеть от nil `DefaultScanner` в тестах, выделим отдельный сервис/сканер с экспортируемым указателем и инициализацией в `anomaly/service/service.go` `Initialize`).

Ответ HTTP 200 (`api.Send`):
```json
{
  "rowsRead": 412,
  "matched": 6,
  "incidentsCreated": 1,
  "incidentsUpdated": 1,
  "watermark": "2026-12-19T12:00:00Z",
  "skipped": false
}
```

## 2. Событие workflow `ransom:incident` (`pkg/wfevent`)

### Регистрация в редакторе и run-as

В `server/pkg/wfevent/wfevent.go`:
- Константы:
  - `ResourceRansomIncident = "ransom:incident"`
  - `PropIncident = "incident"`
  (константу `PropSource` НЕ вводим — единый prop `incident` достаточен).
- `Definitions()` дополняется двумя элементами (список растёт с 4 до 6):
  - `{ResourceType: "ransom:incident", EventType: "onCreate", Properties: [{Name:"incident", Type:"Any"}], Constraints: [...]}`.
  - `{ResourceType: "ransom:incident", EventType: "onEscalated", ... то же ...}`.
- `Constraints` (формат `<prop>.<field>`, значения строковые после `fmt.Sprintf`):
  `incident.incidentID`, `incident.severity`, `incident.status`,
  `incident.signalSource`, `incident.sourceID`, `incident.hostname`.
  Именно эти шесть строк идут в массив `Constraints` обоих `Def`.
- `RequireRunAs()` автоматически включает оба новых `Def` (они берутся из
  `Definitions()`) → `automation/service/trigger.go:705` уже добавляет
  `wfevent.RequireRunAs()` к списку обязательных `run-as` событий. Отдельных
  правок в `trigger.go` не нужно.
- `automation/rest/eventTypes.go` уже отдаёт `wfevent.Definitions()` через
  `customEventTypeDefinitions()` — правка `eventTypes.go` не нужна; обновить
  `automation/rest/eventTypes_test.go` и `pkg/wfevent/wfevent_test.go`
  (ожидаемые количества `4 → 6`, наличие `ransom:incident` с `onCreate`/`onEscalated`).

### Поля объекта `incident` в payload события

```json
{
  "incidentID": "527...",
  "namespaceID": "<nsID backup>",
  "moduleID": "<moduleID ransom_incidents>",
  "severity": "high|critical|medium|low",
  "status": "new",
  "signalSource": "canary|syslog|delta|entropy|correlated|backup_tamper",
  "confidence": 98,
  "sourceID": "<id источника или \"0\">",
  "hostname": "...",
  "cleanSnapshotID": "<id или \"0\">",
  "detectors": "canary,shadow_delete_vssadmin",
  "summary": "..."
}
```
Все скалярные значения строками или числами (для `Match` сравнение идёт через
`fmt.Sprintf("%v", v)` — строки безопаснее для снежинок ID: `incidentID`,
`namespaceID`, `moduleID`, `sourceID`, `cleanSnapshotID` — строки).

### Эмиссия события (единая точка для всех писателей)

Файл `server/compose/service/ransom_trigger.go`:
- `StartRansomRecordTriggers()` (с `sync.Once`) регистрирует на `eventbus`:
  `eventbus.For("compose:record")`, `eventbus.On("afterCreate", "afterUpdate")`,
  `eventbus.Weight(100)` (образец `risk_trigger.go:24-35`).
- Обработчик проверяет `ev.(composeRecordEvent)` (тип из `rulechain_trigger.go`),
  `mod.Handle == "ransom_incidents"` (при необходимости проверка slug namespace
  `backup` через `ns.Slug` — достаточно `mod.Handle == "ransom_incidents"`, т.к.
  handle уникален в нашей фиче и провижинится только в `backup`).
- `afterCreate` → эмитит `wfevent.OnCreate` (`props = {"incident": fieldsFromRecord(rec)}`).
- `afterUpdate` → сравнивает `old := re.OldRecord()` и `rec`:
  - ранг `severity` вырос (`old` пуст → считаем `low`); ИЛИ
  - `signal_source` не был `correlated`, стал `correlated`.
  Тогда эмитит `wfevent.OnEscalated`. Иначе `wfevent` не шлёт (чтобы
  периодические `last_signal_at`/`evidence` апдейты не спамили workflow).
- Дополнительно в `afterUpdate` (и отдельной проверкой инварианта): если
  `status` инцидента изменился на терминальный (`resolved` или `false_positive`)
  ИЛИ `ransom_status` записи `sources` рассинхронизирован — обработчик
  вызывает сервисную функцию синхронизации блокировки источника под
  `auth.ServiceUser()` (`syncSourceRansomLock`): если у `Source` больше нет
  активных инцидентов (`new`/`acknowledged`/`contained`), ставит
  `sources.ransom_status = 'protected'`, `ransom_incident = ''` (не трогая
  `ransom_canaries`); если есть активный `high`/`critical` — гарантирует
  `ransom_status = 'blocked'` и `ransom_incident` на самый свежий активный.
  Это защищает инвариант на всех путях (наш REST, `SetIncidentStatus` из
  чата/MCP, стандартный `record/update` REST и `crud` узлы цепочек).
- Эмиссия через `wfevent.Emit` (неблокирующая, `ctx` от события; внутри `Emit`
  уже подставляется `auth.ServiceUserOrNil()` если контекст без идентичности).
- Вызов `service.StartRansomRecordTriggers()` добавляется в
  `server/compose/mcp/bridge.go` (`initBridge`) сразу после
  `service.StartRiskRecordTriggers()` (строка ~193). `initBridge` вызывается
  из `mcp.InitMcp` → `api/server/server.go:76` при каждом старте сервера.

## 3. Инструменты чата и MCP

Семантические инструменты реализуются в `server/compose/service/chat_ransom.go`
и `server/compose/mcp/handlers/ransom.go` (по образцу `chat_vault.go` и
`mcp/handlers/vault.go`):

| Имя инструмента | Где | Параметры | Mutating? | Что делает / RBAC |
|---|---|---|---|---|
| `ransom_incidents_list` | chat (`ransomToolkit` в assistant toolkit или chat tools), MCP | `namespaceID` (опц., по умолч. ищется ns `backup`), `status`, `severity`, `limit` (default 20) | нет | Список инцидентов и краткая сводка по статусам; проверка чтения через `DefaultRecord.Find` под `ctx` пользователя |
| `ransom_incident_get` | chat + MCP | `incidentID` (обяз.), `namespaceID` (опц.) | нет | Полный инцидент (доказательства, история, меры защиты, чистая точка); `DefaultRecord.FindByID` под `ctx` пользователя |
| `ransom_sources_status` | chat + MCP | `namespaceID` (опц.) | нет | Источники `sources` с полями `ransom_status`, `ransom_canary_state`, `ransom_last_check`, активный инцидент, чистая точка (`clean-point` фильтр по записям, без вызова сети) |
| `ransom_incident_acknowledge` | chat + MCP | `incidentID` (обяз.), `namespaceID` (опц.), `comment` (опц.) | **да** (`Mutating: true`) | Вызывает тот же `RansomIncidentService.SetIncidentStatus` под `ctx` пользователя, что и REST `incident-status` (`acknowledged`) |
| `ransom_incident_resolve` | chat + MCP | `incidentID` (обяз.), `namespaceID` (опц.), `comment` (опц.), `falsePositive` (`boolean` опц., default false) | **да** (`Mutating: true`) | `SetIncidentStatus` (`resolved` или `false_positive`), снятие блокировки при отсутствии других активных инцидентов |
| `ransom_scan_syslog` | chat + MCP | `namespaceID` (опц.), `windowSec` (опц.) | **да** (`Mutating: true`) | Запуск `ScanRansomSyslog` (та же проверка права `CanUpdateModule` на `ransom_rules`) |

Регистрация:
- Chat: хендлеры добавляются в общий реестр чат-инструментов (как
  `chat_vault.go` — смотрим, как `vault_*` подключены в `chat_tools.go` или
  `chat.go`; если `vault_*` живут в отдельном toolkit `vault` — добавляем
  инструменты в этот toolkit или в `AllChatToolDefs()` согласно фактическому
  коду, проверяется при чтении `chat_vault.go`). Все mutating-определения
  получают `Mutating: true` (конституция VII, `aiagent.NeedsConfirmFromToolDefs`).
- MCP: `initRansom()` + хендлеры в `mcp/handlers/ransom.go`, вызов
  `initRansom(ctx, s)` в `mcp/handlers/index.go` (`s.AddTool(mcp.NewTool(...), handler)`).
  Все ответы инструментов — JSON-текст с маской секретов (секретов в полях
  инцидента нет, но санитизатор токенов из `evidence` применяется на записи).

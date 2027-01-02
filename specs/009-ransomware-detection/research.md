# Исследование (Phase 0): распознавание ransomware в связке backup и syslog

**Фича**: `009-ransomware-detection` | **Дата**: 2026-12-19

Все решения ниже проверены чтением актуального кода `/home/maxim/work/lowcode`
(платформа) и `/home/maxim/work/pnp/pnp-backup` (внешний репозиторий backup-агента).
Нерешённых `NEEDS CLARIFICATION` не осталось: три ключевые развилки (два слоя
детекции, «Защита бэкапов + инцидент» без авто-restore, единый стенд `test14`)
уже закрыты выбором пользователя на этапе спецификации.

## R1. Где хранить инциденты, сигнатуры и состояние сканеров

- **Decision**: Хранить как обычные compose-модули в пространстве `backup`
  (PostgreSQL `test14`), созданные провижинингом `pnp-backup/compose/apply.mjs`:
  `ransom_incidents` (инциденты), `ransom_rules` (сигнатуры syslog) и
  `ransom_state` (служебное ключ-значение состояние сканеров, одна строка
  `key = 'syslog-scanner'`). Расширить поля существующих compose-модулей
  `sources` и `snapshots`.
- **Rationale**:
  - Так уже устроен весь backup-домен (`sources`, `policies`, `jobs`,
    `snapshots`, `audit_findings`, `audit_scopes`, `destruction_acts` — все
    compose-модули, см. `pnp-backup/compose/apply.mjs:99-116`).
  - Оба писателя уже умеют писать compose-записи без доработки SDK:
    backup-агент через `agent/corteza.go` (`ListRecords`, `CreateValues`,
    `UpdateValues` с токеном вызывающего), платформенный сканер — через
    `composeService.DefaultRecord` (`Find`, `Create`, `Update`) с контекстом
    `auth.ServiceUser()` (образец — `server/anomaly/service/window_scanner.go`).
  - Серверный RBAC compose проверяется штатным сервисным слоем
    (`DefaultRecord.Update` проверяет права идентичности из `ctx`), плюс
    работают стандартные страницы Record/RecordList, Record-блоки с
    `readOnlyFields`, `fieldConditions` и динамические per-module
    чат/MCP-инструменты. Не требуется трогать `codegen` ядра, миграции БД и
    вручную расширять общий `rdbms.gen.go`, где идут параллельные сессии.
- **Alternatives considered**:
  - Отдельный codegen-ресурс платформы (`system`/`anomaly` таблица +
    `make codegen` + ручные Store-методы + миграции `upgrade_fixes.go`).
    Отклонён: больше затрагивает общие генерируемые файлы (`rdbms.gen.go`,
    `interfaces.gen.go`, `codegen/def/*`), требует дублировать RBAC-обвязку и
    не даёт бесплатных страниц/полей compose, хотя поведение идентично.
  - Хранить инциденты только в `anomaly_findings`. Отклонён: у инцидента
    ransomware свой жизненный цикл (`contained`, `false_positive`), поля
    блокировок/истории/legal hold/канареек и связи с `sources`/`snapshots`,
    а `anomaly_findings` уже обслуживается существующими сканерами аномалий и
    вставкой через `store` (минуя RBAC compose).

## R2. Архитектура детекторов backup-агента (`pnp-backup`)

- **Decision**: Реализация в `agent` пакете `/home/maxim/work/pnp/pnp-backup`
  новыми файлами `ransom_types.go`, `ransom_canary.go`, `ransom_scan.go`,
  `ransom_incident.go`, `ransom_protect.go` и точечными перехватами в
  существующих `agent.go`, `legal.go`, `vault.go`, `backend.go`, `types.go`,
  `corteza.go`, `descriptors.go`, `main.go`:
  - **Канарейки**: хеши и пути канареек хранятся в JSON-поле `sources.ransom_canaries`
    (переживает пересоздание контейнера агента; реестр не зависит от локального
    `/data`), плюс кэш в памяти агента. На источнике создаются файлы-приманки
    (часть с безопасными случайными именами `.canary-<hex>.txt`, часть с
    правдоподобными bait-именами без glob-метасимволов `*?[` вроде
    `budget_2026.csv`, `passwords_backup.txt` — для SMB смена расширения не
    нужна, используем `.txt`/`.csv`/`.md` имена, которые шифровальщики берут
    в первую очередь). Содержимое — реалистичный текст/CSV с уникальным UUID
    (~4 КБ), контроль — SHA-256.
  - **Исключение канареек из снапшотов**: точный `exactPathsWalker`
    (обёртка над `FileWalker` с `map[string]bool` очищенных rel-путей канареек,
    без использования `path.Match` glob) ставится перед `newExcludeWalker`
    в `backupSource` — канарейки никогда не попадают в архив и не портят
    дельту. Тот же `Set` путей исключается в дельта-сканере.
  - **Различение исходов проверки**: `Stat`/`ReadFile` ошибка разбирается по
    виду: `os.IsNotExist(err)` (ENOENT от успешно смонтированного источника)
    → `missing`; прочитано и SHA-256 не совпал → `modified`; иная ошибка
    (таймаут/соединение/отказ прав ввода-вывода при доступе к шаре) →
    `unreadable` (не инцидент high/critical). Для SMB: `go-smb2` `Share.Stat`
    / `Open` — проверка по `os.IsNotExist`/коду статуса; перед записью
    пробуем тестовую запись/удаление в `.canary` или перехватываем отказ
    доступа на создание канарейки → статус `readonly` (канарейки выключены
    для источника, проверка дельты продолжает работать).
  - **Базовая линия дельты**: JSON-манифест `{path → {size, mtimeUnix, sha256?}}`
    собирается `FileWalker` при каждом чистом бэкапе источника (после
    прохождения проверки с вердиктом `clean`) и складывается в `Storage`
    (`a.store` или стор назначения) по ключу `ransom-baseline/<sourceID>.json`
    (`Storage.Put`/`Storage.Get` уже есть во всех реализациях — см.
    `agent/storage.go:33-35`). Хеш SHA-256 считается только для файлов
    ≤ 1 МБ (быстрый путь сравнения по `(size, mtime)` для больших, дельта по
    изменённым — выборочная энтропия). Fallback при отсутствии JSON-манифеста:
    перечень файлов последнего чистого `archive` снапшота из `tar.gz`
    (`hashTarGz`-подобный поток) или `restic ls`/`kopia ls` (`legal.go:326-360`).
  - **Энтропия**: считается функцией `entropy` (`agent/scan.go:230`, уже
    реализована) по байтам файлов **источника** (до сжатия/шифрования
    репозитория `restic`/`kopia`), а также дополнительно для `archive`-снапшотов
    при их сканировании в потоке распакованных записей `scanTarGz` (расширение
    `scanTarGz` сбора метрик записок/расширений/энтропии — см. R4).
    Исключаются известные сжатые расширения (`.zip`, `.gz`, `.bz2`, `.xz`,
    `.7z`, `.rar`, `.jpg`, `.jpeg`, `.png`, `.mp4`, `.mp3`, `.pdf`, `.docx`,
    `.xlsx`, `.pptx`? — `.docx`/`.xlsx` сами zip: в список сжатых по умолчанию
    включаем `.zip`, `.gz`, `.7z`, `.rar`, медиа и архивные офисные форматы,
    чтобы не получать 8 бит/байт на каждом `.docx`; для офисных документов
    сравнение идёт с базовой энтропией или по сигналу расширений/изменений).
  - **Точки перехвата в существующем коде**:
    - `DuePolicies` (`agent.go:220`): пропускает политики, у которых
      `sources.ransom_status == 'blocked'` (или есть активный блокирующий
      инцидент). Это останавливает авторасписание `backup-run-due` на стороне
      `backup/due`, даже если cron цепочки продолжает срабатывать.
    - `StartPrune` (`agent.go:401`) и `runPrune` (`agent.go:853`):
      проверка блокировки до запуска (явный `sourceID`/`policyID` → ошибка
      с номером инцидента) и внутри цикла по снапшотам (при prune без
      фильтра источника защищённые источники пропускаются и считаются в
      `skippedLocked`). Параметр `JobRequest.OverrideRansomLock bool`
      допускается только с правом администратора (проверка RBAC на стороне
      платформы/токена вызывающего).
    - `StartDestroy`/`runDestroy` (`legal.go:220,256`): загружает `snap` и
      `src`, проверяет блокировку источника снапшота → отказ с ошибкой
      блокировки (исключая явный admin override).
    - Пре-бэкап проверка: в `runBackup` (`agent.go:496`) перед
      `backupSource` для источников `fs`/`smb` с `ransom_enabled = '1'` —
      вызов `ScanSourceForRansom` (лимиты: макс. файлов обхода 50 000 с
      флагом `truncated`, общий дедлайн 60 с, бюджет энтропии 16 МБ).
      Результат вердикта передаётся в `recordSnapshot` (через поле
      `st.RansomStatus`/`st.RansomSummary` или параметр) и записывается в
      поля снапшота `ransom_status`, `ransom_checked_at`, `ransom_scan_summary`;
      чистый вердикт также сохраняет новый baseline-манифест. При инциденте
      `high`/`critical` обновляет `sources.ransom_status = 'blocked'`, при
      `medium`/`suspicious` — `'suspicious'`.
    - `CleanPoint` (`vault.go:294`): исключает `scan_status = infected` (как
      сейчас), `ransom_status IN ('suspicious','infected')`, а для источника
      с активным инцидентом — снапшоты, созданные не ранее `first_signal_at`
      (точнее: если у инцидента заполнен `clean_snapshot` и он `restorable`
      и не `suspicious`/`infected`, возвращает именно его; иначе ищет новейший
      снапшот до `first_signal_at` без `ransom_status` заражения).
    - `runVault` (`vault.go`): перед копированием в сейф отклоняет снапшоты
      с `ransom_status IN ('suspicious','infected')` (`st.Message` с
      причиной, без копии в сейф). После успешной копии чистого снапшота в
      сейф ставит `SetLegalHold`, если `pol.VaultLegalHold` или источник
      имеет активный инцидент. Автоматическая защита при инциденте
      (`ProtectCleanPoint`): находит `clean_snapshot` → если `vault_key`
      уже есть, ставит `a.vault.SetLegalHold(ctx, snap.VaultKey, true)`
      (`vault_store.go:183`) и обновляет `snapshots.vault_legal_hold = '1'`;
      если копии в сейфе ещё нет — запускает защищённое копирование этого
      чистого снапшота (вынос логики копирования из `runVault` в
      переиспользуемую `vaultCopy` без изменения поведения существующего
      `runVault`) + `SetLegalHold`. Ошибки сейфа пишутся в
      `incident.protection_warnings` и повторяются на следующих циклах.
  - **Фоновый цикл канареек**: `StartRansomLoop(ctx)` запускается из
    `main.go` рядом со `StartScheduler` (интервал env
    `BACKUP_RANSOM_CHECK_INTERVAL`, default `60s`, `0` = выключен).
    Раз в цикл обходит включённые источники `ransom_enabled = '1'` и
    проверяет канарейки (дешёвая операция — только хеши ~8 мелких файлов).
    Повторно пробует отложенные `protection_warnings` по активным инцидентам.

- **Rationale**: единый `FileWalker` уже покрывает `fs` и `smb`; реестр
  канареек в записи `sources` не теряется при redeploy контейнера; точки
  перехвата в `agent.go`/`vault.go`/`legal.go` закрывают и UI-запуск, и cron
  цепочку `backup-run-due`, и прямой вызов API агента в обход UI.
- **Alternatives considered**:
  - Хранить реестр канареек только в локальном файле `/data`: хрупко при
    пересоздании контейнера без volume. Отклонено (или оставлено только
    как кэш).
  - Считать дельту строго по `restic diff` / `kopia diff` снапшотов: не
    покрывает `archive` и `smb` без предварительного снапшота, зависит от
    форматов CLI. Унифицированный манифест через `FileWalker` проще и
    одинаково работает для всех движков.

## R3. Проверка прав RBAC и подтверждение mutating-действий

- **Decision**:
  - Все кнопки на страницах `backup` делаются штатным page-блоком **`RuleChain`**
    (`ruleChain` хелпер уже есть в `pnp-backup/compose/helpers.mjs:269`).
    `RuleChainBase.vue` вызывает `POST /compose/pageblock/trigger` (защищён
    `auth.HttpTokenValidator("api")`, см. `compose/rest/router.go:36-38`) и
    после успешного выполнения рассылает `refetch-records` — эти события уже
    слушают `RecordListBase`, `ChartBase` и `MetricBase`, поэтому дашборд и
    таблицы обновляются сами.
  - `pageblock/trigger` кладёт в `bag` `authToken` пользователя
    (`pageblock_trigger.go:132-135`). Этот токен:
    - передаётся `composeCRUD` в `DefaultRecord.Create/Update` — сервисный
      слой compose проверяет RBAC кликнувшего пользователя
      (`rules_crud.go:34-70`, `handlers/ctrl.go:25-28` — идентичность из
      JWT context сохраняется);
    - передаётся `component_exec.go` в поле `token` тела запроса к агенту
      (`component_exec.go:116`) — агент обязан использовать **токен
      вызывающего** (`cz := a.Corteza(jr)` с `jr.Token` →
      `cz.WithToken(jr.Token)`) для всех записей в `ransom_incidents` и
      снятия блокировок в `sources`. Тогда снять инцидент или разблокировать
      источник через агента с чужим/слабым токеном невозможно физически:
      запись вернёт ошибку прав compose API, агент вернёт HTTP 500
      (`http.go:82`), узел цепочки упадёт с ошибкой (`component_exec.go:159`),
      UI покажет ошибку и не обновит ложно состояние.
  - Для ручного override `prune`/`destroy` на заблокированном источнике —
    отдельное поле `overrideRansomLock` (по умолчанию выключено, никогда не
    ставится в обычных кнопках; в цепочке override перед вызовом агента стоит
    `crud` read/update проверка права на `sources` или вызов с правом
    `ransom-incident.manage` через платформенный REST-хендлер — см. контракты).
    В v1 в UI кнопок override `prune`/`destroy` НЕ выводим (меньше путей
    ошибиться); override поддерживается только явным API/агентским вызовом с
    правом администратора и подтверждением.
  - **Подтверждение в UI**: добавляем опциональную строковую опцию `confirm`
    в тип `PageBlockRuleChain` (`client3/lib/js/src/compose/types/page-block/rule-chain.ts`)
    и проверку в `RuleChainBase.vue` перед запуском: если `options.confirm`
    задан и `window.confirm(options.confirm)` вернул `false` — запрос не
    уходит. `window.confirm` — уже принятая идиома в `PageBlocks`
    (`PtoActionsBase.vue:87`, `RecordRevisionsBase.vue:182`). На все кнопки
    смены статуса/закрытия/пересоздания канареек ставится `confirm` с текстом
    на русском/английском через выбор по текущей локали в `apply.mjs` или
    ключ i18n `block.ruleChain.confirmRansom*` (добавляем ключи в
    `locale/{ru,en}/corteza-webapp-compose/block.yaml` и копию в
    `server/pkg/locale/src/`). Само поле `confirm` также можно задать
    шаблоном `{{$t(...)}}` — проще: локализованный текст выставляет
    `apply.mjs` по `LOCALE_LANGUAGES`/`ru` по умолчанию, плюс в
    `RuleChainBase.vue` fallback через `locFallback` для стандартного
    текста подтверждения, если передан `confirm: "true"`.
  - **RBAC на модулях и ролях**: в `pnp-backup/compose` при провижининге
    добавляем `grantRansomPermissions` по образцу
    `pnp-invest/compose/helpers.mjs:845` (`PATCH /system/permissions/{roleID}/rules`):
    - роли `admin`/`super-admin` (и владельцу пространства): полный доступ на
      модули `ransom_incidents`, `ransom_rules`, `ransom_state` и чтение/
      обновление расширенных полей `sources`/`snapshots` (compose выдаёт
      админам сам, но правила закрепляем явно и идемпотентно);
    - выделенная роль оператора ИБ (handle `ransom-operator` или поиск
      существующей роли по slug) — явные правила: чтение namespace/pages/
      modules/records полей; `update` на `ransom_incidents` (смена статуса);
      НЕ `update` на `ransom_rules` (сигнатуры правит только админ) и
      ограниченное обновление `sources` только на сервисные поля защиты?
      Compose RBAC не умеет field-level RBAC на `UpdateValues` (поля
      проверяются по `record.value.update` на field resource — проверим при
      плане!). Решение: проверять в агенте отдельную операцию права на
      уровне REST платформы (см. ниже) ИЛИ разделить права на уровне
      `record` `update` модуля `sources`. Чтобы не давать оператору общее
      право `update` записей `sources`, вводим **платформенный REST-эндпоинт
      управления инцидентом** `POST /namespace/{nsID}/ransom/incident-status`
      в `server/anomaly/rest/ransom_scan.go`, который проверяет явную
      RBAC-операцию `ransom-incident.update` (resource
      `corteza::compose:module/<ransomIncidentsModuleID>` или системный
      component resource) под `auth` вызывающего и выполняет смену статуса +
      снятие блокировки в `sources` от сервисной идентичности. Кнопки смены
      статуса делаем цепочками с `http` узлом (`Authorization: Bearer {{authToken}}`)
      на этот платформенный REST — единая серверная проверка RBAC, не
      зависящая от широкого права update на `sources`!

- **Rationale**: разделение операций «статус инцидента» (платформенный REST с
  явной проверкой `canManageRansomIncidents`) и «проверка источника»
  (remote узел backup-агента с токеном вызывающего) даёт точные права без
  необходимости выдавать оператору право редактировать произвольные поля
  источников бэкапа. Серверная проверка прав есть в обеих точках.
- **Alternatives considered**:
  - Полагаться только на `crud` update в `sources` через токен пользователя:
    требовало бы выдавать роли оператора общий `update` на модуль `sources`
    (риск редактирования путей/политик источника). Отклонено для кнопок
    смены статуса; для ручного «Проверить источник сейчас» (не снимает
    блокировку, только перепроверяет и дописывает метки защиты) достаточно
    права чтения источника + серверного вызова агента под сервисным токеном
    через REST-хендлер с проверкой права запуска проверки.

## R4. Детектор syslog на стороне платформы и единое событие `wfevent`

- **Decision**:
  - **Сканер syslog ransomware**: новый файл
    `server/anomaly/service/ransom_syslog.go` (пакет `service`, рядом с
    `window_scanner.go` — использует `scanner` struct, `svc.record` и
    `svc.store`, хелперы `qlQuote`, `qlTime`, `windowFilter`).
    - Функции `WatchRansomSyslog(ctx, interval)` (тикер default 60 с, запуск в
      `anomaly/service/service.go` `Watch` рядом с `WatchWindows`) и
      `ScanRansomSyslog(ctx, namespaceID uint64) (RansomScanStats, error)`.
    - В начале ищет модуль `ransom_rules` и `ransom_incidents` в целевом
      пространстве (для стенда — пространство `backup`, ищется по slug
      `backup` через `DefaultNamespace`/`store.LookupComposeNamespaceBySlug`;
      если модули или `syslog_events` ещё не провижинированы — возвращает
      `Stats{Skipped: true}` и лог Debug, сервер и другие аномалии не
      страдают).
    - Читает включённые `ransom_rules` через `svc.record.Find` (с
      `auth.ServiceUser()` в `ctx`), компилирует `regexp.Compile("(?i)" + pattern)`
      (RE2 уже в стандартной библиотеке Go, обратное слэш-экранирование).
      Битый regex в пользовательском правиле не роняет сканирование — правило
      пропускается с warning в лог.
    - Источник строк: модуль `syslog_events` в пространстве `syslog-analysis`
      (или пространство, заданное в `ransom_state.state_json.syslogNamespaceSlug`
      — по умолчанию `syslog-analysis`, настраивается без правки кода!).
      Запрос через `svc.record.Find` (`composeTypes.RecordFilter` с
      `Query: windowFilter("timestamp", from, to)`, `Limit` батча 5000,
      `Sort: timestamp ASC`) — переиспользуем проверенный путь DAL, который
      работает на ClickHouse независимо от SQL-диалекта регулярных выражений.
      Пороговые правила (`threshold > 1`, напр. brute-force `threshold = 20`
      за `window_sec = 300`) считают число совпадений по `(code, hostname)` в
      окне; разовые сигнатуры (`threshold <= 1`) берут до 5 примеров сообщений
      на правило/хост за цикл.
    - **Водяной знак** хранится в записи `ransom_state` (`key = 'syslog-scanner'`,
      JSON в `value_json`: `{ "watermark": "<RFC3339>", "state": ... }`).
      Сдвигается на `to` (текущий `now.Truncate(10s)` или `now` минус лаг
      5 с) только после успешной обработки окна; при рестарте продолжает с
      сохранённого `watermark` (первый запуск: окно последних 10 минут, не
      выгружает всю историю).
    - **Куда пишет находки/инциденты**: платформенный сканер обновляет
      compose-записи `ransom_incidents` и `sources` через
      `composeService.DefaultRecord.Create/Update` от `auth.ServiceUser()`
      (те же правила дедупликации/эскалации/блокировки источника, что и
      backup-агент — правила продублированы компактной чистой функцией в
      `ransom_syslog.go` для полей инцидента: поиск активного по `source` или
      `hostname`, слияние `detectors`, эскалация `severity`/`confidence`,
      обновление `signal_source = 'correlated'` при смешанных сигналах).
      Блокировку `sources` и защиту копий при связанном источнике платформа
      помечает в `sources.ransom_status = 'blocked'`; сам `legal hold` в сейфе
      выполняет backup-агент (у него есть `VaultStore` и ключи MinIO), а
      платформенный сканер дополнительно инициирует агентский `ransom-protect`
      вызов (HTTP POST к URL агента из `agents` записи или `BACKUP_AGENT_URL`
      — иначе защита сейфа при чисто syslog-инциденте по хосту без файлового
      сигнала может не запуститься!). Альтернатива проще и надёжнее: у
      backup-агента фоновый цикл `StartRansomLoop` раз в 30–60 с сам видит
      активные инциденты в `ransom_incidents` (созданные платформой по
      syslog) и доводит для них защиту (legal hold на чистую копию, пауза
      источника, пометка подозрительных снапшотов). Это снимает с платформы
      обязанность ходить HTTP в агент: **платформа пишет/обновляет инцидент
      в compose, backup-агент по своему тику применяет физическую защиту в
      сейфе и проверяет источники, а `prune`/`destroy`/`clean-point`
      мгновенно уважают статус инцидента из БД**. Для мгновенной защиты при
      кнопочном сканировании платформа дополнительно может синхронно дёрнуть
      агент, но корректность и `clean-point` не зависят от доступности HTTP
      агента в момент детекта.
  - **Событие `wfevent` `ransom:incident` — единая точка эмиссии**:
    - В `server/pkg/wfevent/wfevent.go` добавляем константы
      `ResourceRansomIncident = "ransom:incident"`, `PropIncident = "incident"`,
      `PropSource = "source"`, добавляем 2 `Def` в `Definitions()`:
      `{ResourceRansomIncident, OnCreate, ...}` и
      `{ResourceRansomIncident, OnEscalated, ...}` (попадают в
      `customEventTypeDefinitions()` редактора workflow и в
      `RequireRunAs()` — правка только `wfevent.go`; тесты `wfevent_test.go`
      обновить с `4` на `6`).
    - Чтобы событие срабатывало **независимо от того, кто создал/обновил
      инцидент** (backup-агент через compose REST `CreateValues`/`UpdateValues`
      или платформенный сканер через `DefaultRecord`), подписываемся на
      `eventbus` compose-записей по проверенному образцу `risk_trigger.go`:
      новый `server/compose/service/ransom_trigger.go` с
      `StartRansomRecordTriggers()` (`sync.Once`, `eventbus.Service().Register(...,
      eventbus.For("compose:record"), eventbus.On("afterCreate", "afterUpdate"))`).
      Обработчик проверяет `mod.Handle == "ransom_incidents"` (и namespace slug
      `backup`), достаёт `rec := re.Record()`, `old := re.OldRecord()`
      (`composeRecordEvent` уже объявлен в `rulechain_trigger.go` с
      `OldRecord()`!):
      - `afterCreate` → `wfevent.Emit(ctx, New(ResourceRansomIncident, OnCreate, props))`;
      - `afterUpdate` → эмитит `OnEscalated` только если вырос ранг
        `severity` (`low < medium < high < critical`) по сравнению с
        `old.Values.Get("severity", 0)`, ИЛИ `signal_source` изменился на
        `"correlated"`, ИЛИ `confidence` выросла более чем на 20 пунктов.
        (Защита от зацикливания: слушатель только публикует `wfevent` и НЕ
        перезаписывает инцидент.)
    - Регистрация `service.StartRansomRecordTriggers()` в
      `server/compose/mcp/bridge.go` (`initBridge`) рядом с
      `StartRiskRecordTriggers()` — `InitMcp` вызывается всегда при старте API
      (`server/pkg/api/server/server.go:76`), поэтому подписка активна и в
      GoLand `:3333`, и в Docker-сервере без включения MCP STDIO/SSE.

- **Rationale**: `wfevent` + `eventbus` слушатель на `compose:record` — это
  ровно проверенный механизм `risk_trigger.go`/`risk_events.go` (`run-as`
  валидируется существующим `automation/service/trigger.go:705`, переменные
  приходят в workflow через `EncodeVars`). Слушатель на записях гарантирует,
  что `onCreate`/`onEscalated` приходят и от агента, и от платформы, без
  двойной эмиссии. Подтверждение RBAC для ручного сканирования —
  `canManageRules(ctx, nsID, moduleID)` (как в `anomaly/rest/window_scan.go:39`).

- **Alternatives considered**:
  - Эмитить `wfevent` прямо из кода сканера и дублировать из агента (агент
    не может эмитить Go `wfevent` — он отдельный процесс; пришлось бы делать
    HTTP callback). Слушатель на `compose:record` решает это без callback.
  - Матчить регулярки прямо в SQL ClickHouse через DAL QL: DAL QL не
    гарантирует поддержку всех regex-функций ClickHouse и проигрывает при
    переносе модуля на другой стор. Выборка окна по времени через `Find` +
    RE2 в Go надёжнее (окно 60 с и лимит 5000–10000 строк ограничивают объём).

## R5. Стенд `test14` и инфраструктурная схема

- **Decision**:
  - **Не менять работающее**: `test14-syslog-agent-1` (образ
    `madnikulin50/pnp-syslog:1.0.0`), `test14-kafka-1`, `test14-clickhouse-1`
    и пространство `syslog-analysis` остаются как есть. Правки параллельных
    сессий в `docker-conf/test14/docker-compose.yml` (образ `pnp-syslog` из
    Docker Hub) сохраняются.
  - **MinIO**: используем уже работающий контейнер `backup-minio` (порт
    `9000`, `minioadmin`/`minioadmin` — суперпользователь для тестового
    стенда, в `.env` только через env-переменные, `.env` gitignored). Для
    `test14` используем **выделенные бакеты** `MINIO_BUCKET=backups-test14` и
    `VAULT_BUCKET=vault-test14`, чтобы не смешивать снапшоты с `test10`
    (`backups`). Новый бакет `vault-test14` создаётся `VaultStore.Ensure()`
    с `ObjectLocking: true` автоматически при старте агента.
  - **Backup-агент**: запускаем контейнером в сети `test14_default` (добавляем
    сервис `backup-agent` в `docker-conf/test14/docker-compose.yml` с
    `build: /home/maxim/work/pnp/pnp-backup`? Compose `build.context` с
    относительным путём `../../pnp-backup` вне проекта возможен, но надёжнее
    собрать локальный образ `pnp-backup:test14` заранее через `make build-linux
    && make docker-build` (в `pnp-backup/Dockerfile` копируется
    `bin/backup-agent`) и указать `image: pnp-backup:test14` — тогда compose
    не пересобирает чужой контекст). Публикуем порт `127.0.0.1:18087:8087`
    на хост (порт `8087` на хосте тоже свободен, но `18087` консистентен со
    стилем `19000`/`19092`/`18091` стенда test14). В `apply.mjs` параметр
    `BACKUP_AGENT_URL=http://127.0.0.1:18087/api` (именно URL **для сервера**
    платформы, т.к. rule chain `component_exec` и `pageblock` ходят с сервера
    на хостовый адрес!). Проверим, что сервер в GoLand ходит на
    `127.0.0.1:18087` — да, это хостовой loopback с самого хоста.
  - **Связь агента с платформой и MinIO**: в контейнере `backup-agent` —
    `extra_hosts: ["host.docker.internal:host-gateway"]`, флаг `--api`
    `http://host.docker.internal:3333` (API GoLand в корне, `Corteza.Discover`
    сам перебирает origin-кандидаты включая `/api`, проверено
    `agent/corteza.go:99-126`, но передаём origin без `/api` — Discover
    находит `/compose`), `--namespace <nsID backup>` или `0` с
    `ResolveNamespace` по slug `backup` (лучше передать явный
    `BACKUP_NAMESPACE_ID` из `applied.json` или slug `backup`), MinIO
    `host.docker.internal:9000` (так как `backup-minio` публикует `9000` на
    `0.0.0.0` хоста, `host-gateway` до него достучится из любой сети).
    `AGENT_SHARED_SECRET` из `.env` `test14` позволяет `sdk.SelfToken`
    самостоятельно получить токен через `/agents/enroll` без ручного входа.
  - **Песочница источника**: хостовой каталог
    `docker-conf/test14/data/ransom-sandbox` монтируется в контейнер агента
    как `/ransom-sandbox` (rw). В записи `sources` указывается `path =
    /ransom-sandbox` — агент работает с `/ransom-sandbox`, а E2E-скрипт на
    хосте читает и «шифрует» `docker-conf/test14/data/ransom-sandbox`
    (одна и та же папка). Канарейки внутри неё реально изменяются тестом.
  - **Провижининг backup в `test14`**:
    `pnp-backup/compose/helpers.mjs` `detectBase` уже проверяет кандидата
    `http://127.0.0.1:3333/compose` первым — подходит для GoLand
    `HTTP_BASE_URL=/` без `/api` (если задать `COMPOSE_API=http://127.0.0.1:3333/compose`
    явно — стопроцентно детерминировано). Токен для `apply.mjs`: передаём
    `TOKEN` (можно получить через `POST /agents/enroll` с
    `AGENT_SHARED_SECRET` из `test14/.env`, как делает `pnp-syslog` хелпер —
    добавим в `pnp-backup/compose/helpers.mjs` `mintToken` первым приоритетом
    `AGENT_SHARED_SECRET` + `/agents/enroll` по `AUTH_API` — безопасно и не
    требует UI-логина!). `BACKUP_AGENT_URL=http://127.0.0.1:18087/api`,
    `MINIO_ENDPOINT` для записи `destinations` = `host.docker.internal:9000`
    (чтобы и контейнер агента, и любой другой клиент достигали MinIO — для
    `SameEndpoint` сравнения с `a.cfg.Minio` сравниваем нормализованный
    endpoint или передаём одинаковый `host.docker.internal:9000` и в env
    агента, и в `destinations` → `vault.SameEndpoint` вернёт true и сработает
    серверная `CopyObject`!). Это важная деталь: `MINIO_ENDPOINT` в env
    агента И в записи `destinations` должны быть одинаковой строкой
    `host.docker.internal:9000`, чтобы `vault.SameEndpoint(snapStore.Config())`
    сработал и копия в сейф шла серверным `CopyObject` без потоковой перекачки.
  - **RBAC для роли оператора ИБ**: при провижининге создаём/находим роль
    `ransom-operator` (через `POST /system/role/` + `PATCH /system/permissions/{roleID}/rules`
    по образцу `pnp-invest/compose/helpers.mjs`) с правами чтения пространства
    `backup`, страниц, модулей `sources`, `snapshots`, `ransom_incidents`,
    `ransom_rules` и БЕЗ права `update` на `ransom_incidents`/`sources` —
    изменение статуса идёт только через платформенный REST
    `POST /namespace/{nsID}/anomaly/ransom/incident-status` (или отдельный
    hand-written `POST /namespace/{nsID}/ransom/incident-status`), который
    проверяет выделенное право RBAC (добавленное в `system` `access_control.go`
    как операция `ransom-incident.manage` на resource `corteza::compose:module`
    конкретного `ransom_incidents` модуля или на `component` — проще: проверка
    права `update` на `ransom_incidents` модуль через `DefaultAccessControl`?
    Для platform module record RBAC проверка прав на модуль:
    `composeService.DefaultAccessControl.CanUpdateModule(ctx, m)` — проверим
    существующий access controller в `compose/service` при реализации).
    Чтобы не плодить новые codegen RBAC-правила в `system/service/access_control.gen.go`
    (где параллельные сессии), используем **существующее** право compose RBAC:
    `CanUpdateRecord` на модуль `ransom_incidents` (стандартные операции
    compose `record.update` на `recordResource`), которое выдаётся роли
    `ransom-operator` через `PATCH /system/permissions/{roleID}/rules`
    (`{ resource: 'corteza::compose:module/<ns>/<mod>', operation: 'record.create', ... }`
    и `recordResource` `update` — уже поддерживаются `permissions` API без
    изменений Go RBAC-кода!). Платформенный REST-хендлер вызывает проверку
    права пользователя через `composeService.DefaultRecord` RBAC (например,
    проверка `CanUpdateRecord` или `DefaultModule`/`AccessControl` — как это
    делает `record.go` `Update`), либо сам выполняет `DefaultRecord.Update`
    под токеном/идентичностью вызывающего, а внутреннее снятие блокировки
    `sources` делает после успешного `DefaultRecord.Update` инцидента! Это
    элегантное решение: **право на закрытие/разблокировку источника =
    право `record.update` на запись `ransom_incidents`**. Если пользователь
    прошёл проверку права на инцидент, серверная функция разблокирует
    источник под `auth.ServiceUser()`. Никаких изменений в `access_control.gen.go`
    не требуется вообще!

- **Rationale**: минимальное вторжение в общие RBAC/кодоген файлы при полном
  соблюдении принципа VII (серверная проверка RBAC в каждой точке, явные
  правила в провижининге, подтверждения на mutating).

## R6. Инструменты чата, MCP и агентский каталог

- **Decision**:
  - Новые compose-модули `ransom_incidents` и `ransom_rules` автоматически
    получают динамические per-module инструменты (`module_ransom_incidents_records`,
    `module_ransom_incidents_create_record`, `module_ransom_incidents_update_record`
    в чате и MCP, см. `AGENTS.md` Chat/MCP conventions) — уже существуют без
    кода. Однако `module_*_update_record` требует права `update` на модуль у
    пользователя (и `Mutating: true` у них уже есть? Проверим `chat.go`
    `getTools()` — динамические `create/update/delete` в `AGENTS.md`
    помечаются как mutating по `Mutating` флагу в `getTools()`).
  - Добавляем также **семантические инструменты** в платформе (по образцу
    `chat_vault.go` + `mcp/handlers/vault.go` и регистрации в `handlers/index.go`
    + `chat_tools.go` / toolkit):
    - read (без подтверждения): `ransom_incidents_list` (фильтры status/severity/source),
      `ransom_incident_get` (полный инцидент с доказательствами и чистой точкой),
      `ransom_sources_status` (источники и статусы защиты/канареек);
    - mutating (`Mutating: true` → подтверждение «да» в чате/агенте):
      `ransom_incident_acknowledge`, `ransom_incident_resolve` (с
      `falsePositive` bool или отдельный `ransom_incident_false_positive`),
      `ransom_incident_note` (не обязательно — хватит 4 mutating: ack,
      resolve, false_positive и `ransom_source_check` запуск проверки
      источника/сканирования syslog).
    - Реализация хендлеров вызывает общие сервисные функции смены статуса
      инцидента из `server/compose/service/ransom_incident.go` (или
      `anomaly/service`? Лучше `compose/service` — чтобы избежать цикла
      импортов `compose/service` ↔ `anomaly/service`: проверим!
      `anomaly/service` импортирует `composeService`, значит `compose/service`
      НЕ может импортировать `anomaly/service`! Общие функции смены статуса
      инцидента и эмиссии должны лежать в `compose/service` (`ransom_incident.go`),
      а `anomaly/service` (`ransom_syslog.go`) вызывает их из `compose/service`.
      И `compose/rest` может вызывать `anomaly/rest`? REST пакеты не импортируют
      друг друга — `compose/rest` вызывает `compose/service`, а
      `anomaly/rest` вызывает `anomaly/service` и `compose/service`. Все
      нужные сигнатуры без циклов!
      - `compose/service/ransom_incident.go`: `RansomIncidentService`
        (`SetIncidentStatus(ctx, nsID, incidentID, status, comment string)`,
        `UpsertRansomIncident(ctx, in RansomIncidentInput)`, `ListRansom...`) —
        используется платформенным сканером, чатом/MCP инструментами и
        hand-written REST (монтируем REST для смены статуса и сканирования
        syslog в `compose/rest/ransom.go` с `MountRansomRoutes(r)` в
        `compose/rest/router.go` — тогда URL `POST /compose/namespace/{ns}/ransom/incident-status`
        и `POST /compose/namespace/{ns}/ransom/scan-syslog`? Если
        `scan-syslog` в `compose/rest`, он может вызвать `anomalyService`?
        `compose/rest` УЖЕ импортирует `anomaly/service`? Проверим: если нет
        — чтобы избежать цикла (`anomaly/service` импортирует `compose/service`,
        а `compose/rest` импортирует `compose/service`, `compose/rest` может
        импортировать `anomaly/service` без цикла, т.к. `anomaly/service` не
        импортирует `compose/rest`). Ещё проще: повесить ОБА hand-written
        REST-хендлера в `compose/rest/ransom.go` — `compose/rest` импортирует
        и `compose/service`, и `anomaly/service` (цикла нет, `anomaly/rest`
        не трогаем, `anomaly/service` импортирует `compose/service` — а
        `compose/service` не импортирует `anomaly/service`!).
      - Проверим точные импорты при плане — вынесем проверку в `research.md`
        как верифицированный факт. (`anomaly/service` импортирует
        `composeService` — факт из `window_scanner.go:14`; `compose/rest` не
        импортируется никем из `service` — значит `compose/rest` может
        импортировать `anomaly/service` и `compose/service` свободно.)

- **Rationale**: размещение общей логики инцидентов в `compose/service/ransom_incident.go`
  исключает циклы импортов и даёт единую серверную реализацию RBAC, истории
  статусов, разблокировки источников, дедупликации и чтения для REST, чата и
  MCP. Backup-агент в `pnp-backup` реализует ту же логику на Go в своём
  репозитории (своя кодовая база, общаются через те же поля compose-записей).

## Итоговая проверка отсутствия неизвестных

- Языки/версии: Go 1.25 (backup-агент; `go.mod` `go 1.25.0`), Go toolchain
  платформы (`go 1.26.5` в GoLand — см. лог сборки), Vue 3 `<script setup>` +
  Bootstrap 5 (для `RuleChainBase.vue`), Node 24 для `.mjs` провижининга.
- Порты: GoLand `:3333` (API в корне, без `/api`), Vite `:8081`, Kafka host
  `127.0.0.1:19092` (внутри сети `kafka:9092`), ClickHouse host `127.0.0.1:19000`
  (внутри `clickhouse:9000`), MinIO host `9000` (`backup-minio`), backup-агент
  контейнер `8087` → host `127.0.0.1:18087` (порты `8087` и `18087` сейчас
  свободны — проверено `ss -ltn`). ClamAV — опционально (сейчас порт `3310`
  свободен, но `ransom` проверки от ClamAV не зависят; при желании можно не
  поднимать ClamAV, тогда `scan_status = unknown`, что не мешает
  `clean-point` при `ransom_status = clean`).

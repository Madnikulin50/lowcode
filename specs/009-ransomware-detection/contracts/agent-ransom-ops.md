# Контракт операций backup-агента (ransomware)

**Фича**: `009-ransomware-detection` | Репозиторий: `/home/maxim/work/pnp/pnp-backup`

## 1. Транспорт HTTP и формат вызова

Backup-агент использует `sdk.Service` (`pnp-agent-sdk`). Синхронные операции
регистрируются в `main.go` через `svc.Sync("<op>")` и доступны по обоим путям:

- `POST /api/jobs` с JSON-телом `{"operation": "<op>", ...параметры}` — именно
  этот путь вызывает платформенный remote-узел цепочки (`component_exec.go`
  формирует `url = <node.config.url или chain url> + "/jobs"`, поэтому в
  узлах `config.url` должен быть базовый URL агента **с `/api`** на конце:
  `http://127.0.0.1:18087/api`).
- `POST /api/call/<op>` с JSON-телом параметров (прямой синхронный вызов для
  скриптов и тестов). Также добавляем читаемые алиасы (`svc.Alias`) для
  ручного запуска: `POST /api/ransom-check` (`ransom-check`) и т.д. при
  необходимости — основной контракт ниже зафиксирован на `/api/call/<op>` и
  `/api/jobs` с `"operation"`.

Параметры в `sdk.StartRequest` читаются через `req.Param("<key>")` (плоские
строки/числа из JSON body) или `jobRequestFrom(req)` для стандартных полей.
Для новых параметров (`findingID`/`incidentID`, `status`, `comment`,
`overrideRansomLock`, `canaryReset`) в `JobRequest` (`agent/types.go`) и
`jobRequestFrom` (`agent/backend.go`) добавляются поля с JSON-тегами
`incidentID`, `status`, `comment`, `overrideRansomLock`, `action`.

Ответы:
- Успех: HTTP 200, JSON объекта результата операции (как возвращает
  `Call` в `backend.go`).
- Ошибка (включая блокировку ransom lock и отказ RBAC при записи в Corteza
  токеном вызывающего): HTTP 500 (из `startJobHTTPOp` для sync-операций и
  `callHTTP`) с телом `{"error": "<текст причины>"}`. Платформенный remote-узел
  считает HTTP ≥ 400 ошибкой узла — цепочка падает, `RuleChainBase` показывает
  ошибку и НЕ рассылает `refetch-records` как успех.

**Правило токена**: для операций, изменяющих записи `ransom_incidents` или
`ransom_*` статусные поля `sources`/`snapshots` по запросу извне (кнопки,
пользовательские вызовы), агент создаёт `cz = a.Corteza(jr)` так, чтобы при
непустом `jr.Token` использовался **именно `jr.Token` (токен вызывающего)**,
а не статический токен агента (`a.Corteza` уже использует `req.Token` первым —
см. `agent.go:70`; убедиться, что `UpdateValues`/`CreateValues` вызываются на
этом `cz` с `req.Token`, передаваемом вызывающим). Тогда серверный RBAC
compose проверяет права вызывающего. Только фоновый внутренний цикл агента
(`StartRansomLoop`) использует `a.cfg.Token` (сервисный токен самого агента).

## 2. Синхронные операции `Call` (регистрируются в `svc.Sync`)

### 2.1 `ransom-check` — проверить источник на признаки ransomware

Параметры:
- `sourceID` (string, обязателен) — ID записи `sources`.
- `token` (string) — Bearer токен вызывающего (из цепочки `{{authToken}}`).

Поведение:
1. Загружает `Source` по `sourceID` через `cz` (пользовательский токен при наличии).
2. Для `type = 'fs'`: при `canary_enabled` и отсутствии реестра в
   `sources.ransom_canaries` сначала размещает канарейки (`EnsureCanaries`).
   Проверяет канарейки (`ok`/`modified`/`missing`/`unreadable` по каждой) и
   выполняет `ScanSourceForRansom` (дельта, расширения, записки, энтропия с
   учётом лимитов и порогов источника).
   Для `type = 'smb'`: пробует запись канареек; при отказе записи ставит
   `ransom_canary_state = 'readonly'` и выполняет только дельту/расширения/
   записки/энтропию. Для остальных `type` — возвращает ошибку
   `ransom-check supports only fs and smb sources`.
3. Итоговый вердикт `verdict` в `clean`/`suspicious`/`infected` определяется по
   `data-model.md` §1. Если инцидент создан (вердикт `suspicious` с инцидентом
   или `infected`, либо сработали явные сигналы высокой уверенности) — вызывается
   внутренний `upsertIncident` с правилами дедупликации (см. §3), при
   `severity IN ('high','critical')` источнику ставится
   `ransom_status = 'blocked'`, `ransom_incident = <id>`, `ransom_lock_at = now`;
   при `medium` без блокировки — `ransom_status = 'suspicious'` (не понижая
   существующий `'blocked'`!).
4. При `verdict = 'clean'` и отсутствии активного инцидента: обновляет
   baseline-манифест в `Storage` (`ransom-baseline/<sourceID>.json`),
   ставит `sources.ransom_status = 'protected'` (не снимая блокировку, если
   есть другой активный инцидент!), `ransom_canary_state` по результату.
   Запускается `ProtectCleanPoint` для активных инцидентов high/critical.
5. Обновляет поля `sources`: `ransom_canaries` (если менялись), `ransom_last_check`,
   `ransom_canary_state`, `ransom_last_verdict`.

Ответ HTTP 200 (JSON):
```json
{
  "verdict": "clean|suspicious|infected",
  "sourceID": "123",
  "canaryState": "ok|modified|missing|unreadable|readonly|disabled",
  "canariesChecked": 8,
  "canariesFailed": ["budget_2026.csv"],
  "delta": { "totalFiles": 200, "changed": 60, "added": 8, "removed": 55, "changedPct": 30.0, "thresholdPct": 30 },
  "extensions": { "count": 57, "samples": [".locked"] },
  "notes": { "count": 8, "samples": ["HOW_TO_DECRYPT.txt"] },
  "entropy": { "sampled": 40, "highEntropy": 32, "highRatio": 0.8, "mean": 7.91 },
  "incidentID": "456",
  "severity": "critical",
  "blocked": true,
  "truncated": false,
  "durationMs": 120
}
```

### 2.2 `ransom-canary-reset` — пересоздать канарейки источника (оператор)

Параметры: `sourceID` (обязат.), `token`.
Поведение:
- Разрешено только источникам `fs`/`smb` (для `readonly` SMB — ошибка).
- Помечает старые канарейки к удалению только те, что записаны в старом реестре
  `ransom_canaries` (удаляет их файлы, игнорируя `ENOENT`, не трогая прочие файлы).
- Создаёт новый набор канареек (число `BACKUP_CANARY_COUNT` или default `8`),
  записывает новый реестр в `sources.ransom_canaries`.
- НЕ снимает активный инцидент и НЕ снимает блокировку автоматически
  (снятие блокировки — только через `ransom-incident-status` оператором!).

Ответ: `{ "sourceID": "...", "canaries": 8, "replaced": 8 }`.

### 2.3 `ransom-protect` — повторить/дожать меры защиты чистой копии

Параметры: `incidentID` (обязат.) ИЛИ `sourceID`, `token`.
Поведение: вызывает `ProtectCleanPoint` (legal hold на существующей копии
`clean_snapshot` в сейфе через `SetLegalHold`, либо защищённая копия чистого
снапшота в сейф с retention и `SetLegalHold` + запись `vault_legal_hold = '1'`
и `vault_key`), обновляет `incident.protection` и очищает/заполняет
`protection_warnings`.

Ответ: `{ "incidentID": "...", "vaultLegalHold": true, "cleanSnapshotID": "...", "warnings": [] }`.

## 3. Общие правила дедупликации инцидента (агент и платформа)

Перед созданием новой записи `ransom_incidents`:
1. Ищет существующие активные записи модуля `ransom_incidents` запросом DAL
   (для `ListRecords` в агенте и `Find` в платформе):
   - если известен `sourceID` (`> 0`): активные с тем же `source` ИЛИ
     `hostname` (не пустым) этого источника;
   - иначе (только хост syslog): активные с `hostname = '<hostname>'` и
     пустым `source`.
   Активные статусы: `status IN ('new', 'acknowledged', 'contained')` (в DAL
   запросе перечисляются явно `(status = 'new' OR status = 'acknowledged' OR status = 'contained')`).
   При совпадении нескольких кандидатов выбирается запись с наибольшим
   `last_signal_at` (самая свежая), остальные не создаются и не трогаются.
2. Если найден активный инцидент:
   - `last_signal_at = now`; если `signal_source` инцидента отличается от
     категории нового сигнала (и не `correlated`) или инцидент был syslog, а
     пришёл файловый сигнал (или наоборот) → `signal_source = 'correlated'`.
   - Объединяет `detectors` без дублей, дополняет `evidence` (объединение
     массивов примеров с лимитом 20 на категорию и суммированием счётчиков за
     окно/сохранением максимума долей — дельта берёт максимум `changedPct`,
     энтропия максимум `highEntropyRatio`).
   - Повышает `severity` до максимума (ранги `low<medium<high<critical`) и
     `confidence` до максимума (не понижает при более слабом сигнале).
   - Если инцидент был создан только что или усилен — записывает историю
     (append `{at, by, from: '<severity>/<status>', to: '<newSeverity>/<status>', comment: '<signal summary>'}`).
3. Если активного инцидента нет:
   - Проверяет `cooldown_until` последнего закрытого инцидента по этому
     `Source`/`hostKey`: если `now < cooldown_until` И новый сигнал слабый
     (`severity` `low`/`medium` и источник сигнала `delta`/`entropy`/`brute_force`)
     — новый инцидент НЕ создаётся, возвращается пустой результат (подавлено
     cooldown). Канарейка, записи выкупа/расширения и `high`/`critical` сигналы
     пробивают `cooldown_until` всегда.
   - Ищет `clean_snapshot` (чистый снапшот до `now` согласно правилам §5) и
     заполняет `first_signal_at = now`, `last_signal_at = now`.
4. После записи инцидента обновляет `Source` (если `Source` привязан):
   - `severity` `high`/`critical` → `ransom_status = 'blocked'`,
     `ransom_incident = <incidentID>`, `ransom_lock_at = now`;
   - `severity` `medium`/`low` и текущий `ransom_status != 'blocked'` →
     `ransom_status = 'suspicious'`, `ransom_incident = <incidentID>`.

## 4. Изменения существующих операций backup-агента

- `clean-point` (`Call("clean-point")` → `Agent.CleanPoint`):
  - Пропускает снапшоты с `scan_status == 'infected'` (существующее),
    `ransom_status IN ('suspicious', 'infected')`, `restorable != '1'`.
  - Если у источника есть активный инцидент: сначала проверяет инцидентский
    `clean_snapshot` (по ID из записи инцидента: `restorable == '1'` и статусы
    позволяют) и возвращает его; иначе выбирает новейший снапшот с
    `UpdatedAt` (или `created_at` записи, передаваемой в структуре — агент
    использует время создания записи снапшота из поля `createdAt` записи
    compose, которое `composeRecord` уже содержит? Проверить в `corteza.go`:
    `composeRecord` имеет `UpdatedAt` и `CreatedAt` — для надёжности в
    сравнение используется `incident.first_signal_at` против `createdAt`
    записи снапшота; если `CreatedAt` пуст, fallback на `UpdatedAt`) строго
    раньше `first_signal_at`.
  - Формат ответа не ломается: сохраняет прежние ключи (`snapshotID`,
    `createdAt`, `sourceID`, `s3Key`, `sizeBytes`, `engine`, `resticID`,
    `scanStatus`, `vaultKey`, `vaultLockedUntil`) + добавляет `ransomStatus`
    и `incidentProtected` (bool). При отсутствии чистой точки — прежний
    `{ "message": "no clean restore point found" }` (HTTP 200).
- `prune` (`StartPrune` + `runPrune`):
  - При явном `sourceID` или `policyID`, относящемся к источнику с
    `ransom_status == 'blocked'` (или активным инцидентом `high`/`critical`),
    и `overrideRansomLock != true` — возвращает ошибку синхронно из
    `StartPrune` (HTTP 400 из `startJobHTTPOp` для не-sync StartJob, либо
    проверка в `runPrune` тоже дублируется) с текстом
    `source <id> is locked by active ransomware incident <incidentID>; prune rejected`.
  - При `runPrune` без фильтра `sourceID` (глобальный prune) — пропускает все
    снапшоты заблокированных источников, записывая в `st.Message`
    `pruned N objects; skipped M locked-source snapshot(s)`.
  - `overrideRansomLock == true` принимается агентом только если запрос
    прошёл с `token`, у которого есть право `update` на запись `sources`
    (агент проверяет чтением `sources` записи через `cz` токеном вызывающего —
    и дополнительно проверка на стороне платформы в вызывающем хендлере).
- `destroy` (`StartDestroy` / `runDestroy`):
  - Перед уничтожением загружает `Source` снапшота; если источник заблокирован
    и `overrideRansomLock != true` — ошибка `source <id> is locked by active
    ransomware incident; destroy rejected`, объект не удаляется,
    акт уничтожения не переводится в выполненный (пишется ошибка в
    `destroy`/`jobs` статус существующего механизма).
- `due` (`Agent.DuePolicies`):
  - Загружает активные/заблокированные `sources` (одним запросом
    `ransom_status = 'blocked'` или `ListRecords("sources", "ransom_status = 'blocked'")`)
    и исключает их `SourceID` из возвращаемого списка `due` (записи не
    создаются в `backup-run-due` цепочке для заблокированных источников).
- `vault` (`runVault` / `StartScan`):
  - `runVault` при `copyToVault == true` перед копированием в сейф проверяет
    `snap.RansomStatus` (поле `Snapshot.RansomStatus` добавляется в
    `agent/types.go` и парсится в `LoadSnapshot` из `ransom_status`) —
    если `suspicious` или `infected`, завершает джоб без копирования в сейф
    (`finish(StatusFailed, "ransom-locked: snapshot ransom_status=<...>, vault copy refused")`),
    НЕ удаляя существующую запись снапшота.
  - Копирование вынесено в переиспользуемый метод (для `ProtectCleanPoint`),
    поведение существующего `runVault` при отсутствии ransomware-флагов
    не меняется.

## 5. Описания в каталоге компонентов (`descriptors.go`)

Добавляются `sdk.Desc` (все `Category: sdk.CategoryAction`, `Execution: sdk.ExecRemote`,
`Async: false`, `Service: "backup"`):
- `Type: "backup/ransom-check"`, `Operation: "ransom-check"`, поля `sourceID` (req, tmpl).
- `Type: "backup/ransom-canary-reset"`, `Operation: "ransom-canary-reset"`, поля `sourceID` (req, tmpl).
- `Type: "backup/ransom-protect"`, `Operation: "ransom-protect"`, поля `incidentID` (tmpl), `sourceID` (tmpl).

(Смена статуса инцидента выполняется платформенным REST
`POST .../ransom/incident-status`, чтобы права RBAC и снятие блокировки
выполнялись в одном транзакционном/сервисном месте платформы.)
Платформа подхватывает новые типы узлов автоматически через живой каталог
`fetchLiveAgentNodeTypes` (`GET /meta` агента) — отдельной правки статической
палитры узлов не требуется, но для деградации при недоступном агенте можно
добавить их в `rulechain_agent_nodes.go` fallback (`backup` типы) как
опциональный шаг.

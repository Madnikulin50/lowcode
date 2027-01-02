# Модель данных (Phase 1): распознавание ransomware

**Фича**: `009-ransomware-detection` | **Дата**: 2026-12-19

Хранение ведётся в обычных compose-модулях пространства `backup`
(основная БД PostgreSQL `test14`). Канонические имена сущностей для ссылок из
`tasks.md` (`Entity.field`):

- `RansomIncident` → модуль `ransom_incidents` (поле `name` — заголовок записи);
- `RansomRule` → модуль `ransom_rules` (поле `name` — заголовок записи);
- `RansomState` → модуль `ransom_state` (поле `name` — ключ записи);
- `Source` → существующий модуль `sources` (новые поля с префиксом `ransom_*` / `canary_*` / `syslog_hostname`);
- `Snapshot` → существующий модуль `snapshots` (новые поля `ransom_*` и `vault_legal_hold`);
- `CanaryEntry` и `RansomCheckReport` — структуры JSON внутри полей
  (`RansomIncident.evidence`, `Source.ransom_canaries`, `RansomState.value_json`),
  схема зафиксирована ниже.

## 1. Сущность `RansomIncident` (модуль `ransom_incidents`)

Модуль создаётся провижинингом `pnp-backup/compose/apply.mjs`.
`config.records.readOnly = false` (агент и платформа обновляют записи через
сервисный слой с RBAC). Поле для заголовка записи (`labelField`): `name`.

| Каноническое поле | Имя поля в модуле | Тип compose | Обязат. | Ограничения / значения по умолчанию |
|---|---|---|---|---|
| `RansomIncident.name` | `name` | `String` | да | Не пусто; человекочитаемый заголовок, напр. `Ransomware: demo-fs (canary)`; ≤ 250 символов |
| `RansomIncident.severity` | `severity` | `Select` | да | Enum: `low`, `medium`, `high`, `critical`; default `high` |
| `RansomIncident.status` | `status` | `Select` | да | Enum: `new`, `acknowledged`, `contained`, `resolved`, `false_positive`; default `new` |
| `RansomIncident.confidence` | `confidence` | `Number` | да | Целое 0..100 (`precision: 0`, `min: 0`, `max: 100`); default `80` |
| `RansomIncident.signalSource` | `signal_source` | `Select` | да | Enum: `syslog`, `canary`, `delta`, `entropy`, `correlated`, `backup_tamper`; default `canary` |
| `RansomIncident.source` | `source` | `Record` → `sources` | нет | `labelField: 'name'`; ID источника бэкапа (пусто, если известен только хост syslog) |
| `RansomIncident.hostname` | `hostname` | `String` | нет | Имя хоста источника/атаки; ≤ 255 символов |
| `RansomIncident.hostKey` | `host_key` | `String` | да | Ключ субъекта: `source:<id>` либо `host:<lower(hostname)>`; не пусто; ≤ 300 символов |
| `RansomIncident.firstSignalAt` | `first_signal_at` | `DateTime` | да | `onlyDate: false`; время первого сигнала инцидента (RFC3339 UTC) |
| `RansomIncident.lastSignalAt` | `last_signal_at` | `DateTime` | да | `onlyDate: false`; время последнего подтверждённого сигнала |
| `RansomIncident.detectors` | `detectors` | `Text` | нет | CSV/JSON-список кодов сработавших детекторов и сигнатур (напр. `canary,ext_note,shadow_delete_vssadmin`); без дублей, ≤ 2000 символов |
| `RansomIncident.evidence` | `evidence` | `Text` | нет | JSON объекта `RansomEvidence` (см. ниже); общий размер ≤ 100 КБ; массивы примеров ограничены 20 элементами на категорию |
| `RansomIncident.cleanSnapshot` | `clean_snapshot` | `Record` → `snapshots` | нет | Последняя чистая точка восстановления до начала инцидента; пересчитывается при первом создании (не ухудшается при слиянии сигналов) |
| `RansomIncident.dirtySnapshotIds` | `dirty_snapshot_ids` | `Text` | нет | CSV ID подозрительных/заражённых снапшотов источника, связанных с инцидентом; ≤ 4000 символов |
| `RansomIncident.protection` | `protection` | `Text` | нет | JSON `{ schedulePaused, pruneBlocked, destroyBlocked, vaultLegalHold, vaultKey, updatedAt }` — фактически применённые меры |
| `RansomIncident.protectionWarnings` | `protection_warnings` | `Text` | нет | Текст/CSV последних незавершённых защитных мер или ошибок (напр. `vault legal hold failed: ...`); ≤ 4000 символов; очищается после успешной меры |
| `RansomIncident.cooldownUntil` | `cooldown_until` | `DateTime` | нет | `onlyDate: false`; до этого времени слабые сигналы дельты/энтропии не переоткрывают закрытый инцидент (канарейка и высокий сигнал пробивают всегда) |
| `RansomIncident.resolvedAt` | `resolved_at` | `DateTime` | нет | `onlyDate: false`; заполняется при переходе в `resolved`/`false_positive` |
| `RansomIncident.resolvedBy` | `resolved_by` | `String` | нет | ID или логин оператора, закрывшего инцидент; ≤ 255 символов |
| `RansomIncident.history` | `history` | `Text` | нет | JSON-массив записей `{ at, by, from, to, comment }` (макс. 100 последних записей); пополняется только append (без удаления старых записей серверной логикой) |

### Структура JSON `RansomIncident.evidence`

```json
{
  "canaries": [
    { "path": "budget_2026.csv", "result": "modified", "expectedSHA256": "...", "actualSHA256": "..." }
  ],
  "extensions": { "list": [".locked"], "count": 57, "samples": ["a.locked"] },
  "notes": { "masks": ["HOW_TO_DECRYPT*"], "count": 8, "samples": ["HOW_TO_DECRYPT.txt"] },
  "delta": { "totalFiles": 200, "changed": 60, "added": 8, "removed": 55, "changedPct": 30.0, "thresholdPct": 30, "truncated": false },
  "entropy": { "sampledFiles": 40, "highEntropyFiles": 32, "highEntropyRatio": 0.8, "meanEntropy": 7.91, "threshold": 7.5, "budgetExhausted": false },
  "backupTamper": { "errors": 0, "summary": "" },
  "syslog": [
    { "ruleCode": "shadow_delete_vssadmin", "ruleName": "...", "timestamp": "...", "hostname": "...", "count": 1, "message": "..." }
  ]
}
```

Правила заполнения и валидации `RansomEvidence`:
- Каждый массив (`canaries`, `extensions.samples`, `notes.samples`, `syslog`)
  обрезается до максимум **20** элементов (сортировка: канарейки `missing`/`modified`
  важнее; syslog — новые сверху).
- В текстах доказательств не должны попадать значения токенов/паролей/DSN с
  паролем (функция санитизации маскирует подстроки `enc1.`/`Bearer ` и
  пароли после `password=`/`token=`).
- Поля счётчиков и долей — неотрицательные числа; `confidence` итогового
  инцидента ограничивается диапазоном `[0, 100]`.

### Статусная модель `RansomIncident.status`

```text
   new ──► acknowledged ──► contained ──► resolved
    │             │              │
    ├─────────────┴──────────────┴──► false_positive

Любой переход обратно в активные статусы (`new`/`acknowledged`/`contained`)
из закрытых (`resolved`/`false_positive`) вручную НЕ разрешён (оператор
создаёт новую проверку, которая откроет новый инцидент после истечения
`cooldownUntil` или сразу — по канарейке).
```

- Активные статусы: `new`, `acknowledged`, `contained` (участвуют в дедупликации:
  максимум 1 активный инцидент на `Source` либо `hostKey` в рамках окна).
- Терминальные статусы: `resolved`, `false_positive`.
- Допустимые операторские переходы через REST/инструменты:
  - `new` → `acknowledged` (`acknowledge`), `contained`, `resolved`, `false_positive`;
  - `acknowledged` → `contained`, `resolved`, `false_positive`;
  - `contained` → `resolved`, `false_positive`;
  - из `resolved`/`false_positive` переходы запрещены с ошибкой валидации
    (`status transition <from> -> <to> is not allowed`).
- Побочные эффекты перехода (выполняются серверной функцией `SetIncidentStatus`):
  - При `resolved`/`false_positive`: записать `resolvedAt`, `resolvedBy`,
    `cooldownUntil = now + 10 мин` (настраиваемо), append в `history`.
    После этого проверить, есть ли у этого же `Source` **другие** активные
    инциденты (`status` в активных, ID ≠ закрытого). Если нет — снять
    блокировку `Source`: `ransom_status = 'protected'`, `ransom_incident = ''`.
    Защищённые копии в сейфе **не теряют** поставленный на них retention/legal hold
    (снятие legal hold не делается автоматически — только явным админ-действием,
    вне авто-сценария).
  - При `acknowledged`/`contained`: блокировка источника **сохраняется**
    (источник всё ещё в безопасной блокировке, пока инцидент не закрыт).

### Правила серьёзности и уверенности

Ранг `severity`: `low` (1) < `medium` (2) < `high` (3) < `critical` (4).

- **Канарейка `modified`/`missing`** → `critical`, `confidence = 98`, блокирует
  источник (`Source.ransom_status = 'blocked'`).
- **Корреляция** (совпадение сигналов из syslog и файлового слоя backup, или
  одновременно `delta` + `entropy` + `ext_note`) → минимум `high`, при участии
  канарейки — `critical`; `signal_source = 'correlated'`, `confidence` ≥ 95.
- **Расширения шифровальщиков / записки выкупа** (новых файлов ≥ 5, если список
  или записка явно ransomware, напр. `.locked`/`HOW_TO_DECRYPT*` — порог ≥ 3
  для явных сигнатур, ≥ 5 для общих): `high`, `confidence = 90`, блокирует
  источник.
- **Дельта ≥ 30 % и ≥ 20 файлов** без энтропии/записок/канареек → `medium`,
  `confidence = 55` (без блокировки `prune`, но `sources.ransom_status =
  'suspicious'` и инцидент виден на дашборде; `clean-point` для конкретных
  снапшотов с собственным `ransom_status = 'suspicious'` их исключает).
- **Высокая энтропия** (≥ 40 % выборки не-сжимаемых файлов ≥ 7,5 бит/байт) в
  одиночку → `high` при одновременном всплеске дельты (тогда `infected` на
  снапшоте и `high` инцидент), либо `medium` в одиночку.
- **Syslog разовые сигнатуры**:
  - `shadow_delete` (`vssadmin`/`wmic` удаление теней) и `backup_wipe`
    (`wbadmin delete`) → `high`, `confidence = 88`, у субъекта `host:<host>`;
    если связанный `Source` найден (через `Source.syslogHostname` или
    `agents.hostname`) — при `high`/`critical` инциденте `Source.ransom_status`
    ставится `'blocked'` (защита копий от того же субъекта).
  - `recovery_disable` (`bcdedit` recoveryenabled No / bootstatuspolicy
    ignoreallfailures) → `high`, `confidence = 85`.
  - `av_disable` (остановка/отключение защиты/Defender/backup служб) → `medium`
    в одиночку, `confidence = 60` (при накоплении 2+ разных категорий сигналов
    на одном хосте за окно подавления → повышается до `high`).
  - `brute_force` (≥ 20 ошибок входа за 300 с) → `low`/`medium`,
    `confidence = 40`, без самостоятельной блокировки `Source`.
  - `ransom_note` / `mass_file_op` в логах → `high`, `confidence = 80`.

## 2. Сущность `RansomRule` (модуль `ransom_rules`)

`config.records.readOnly = false`. Редактируется администратором (права
`record.update` выдаются только роли администратора). Сидирование по умолчанию —
только для отсутствующих `code` (повторный `apply.mjs` не затирает правки).

| Каноническое поле | Имя поля | Тип | Обязат. | Ограничения / default |
|---|---|---|---|---|
| `RansomRule.name` | `name` | `String` | да | Название сигнатуры (рус.), не пусто, ≤ 200 символов |
| `RansomRule.code` | `code` | `String` | да | Уникальный код (латиница snake_case, напр. `shadow_delete_vssadmin`); уникальность обеспечивается `apply.mjs` и проверкой в сервисе перед созданием |
| `RansomRule.category` | `category` | `Select` | да | Enum: `shadow_delete`, `backup_wipe`, `recovery_disable`, `av_disable`, `brute_force`, `ransom_note`, `mass_file_op`, `backup_tamper` |
| `RansomRule.pattern` | `pattern` | `Text` | да | RE2 regex (компилируется с префиксом `(?i)`); для пороговых `brute_force` паттерн совпадения неуспешного входа (напр. `failed password|authentication failure`); не пусто, ≤ 2000 символов |
| `RansomRule.matchField` | `match_field` | `Select` | да | Enum: `any`, `message`, `process`; default `any` (`any` проверяет конкатенацию `process + " " + message + " " + messageTemplate`) |
| `RansomRule.severity` | `severity` | `Select` | да | Enum `low`/`medium`/`high`/`critical`; default `high` |
| `RansomRule.confidence` | `confidence` | `Number` | да | 0..100 (`precision: 0`); default `85` |
| `RansomRule.threshold` | `threshold` | `Number` | да | Целое ≥ 1 (`precision: 0`); `1` — одиночное срабатывание; default `1` |
| `RansomRule.windowSec` | `window_sec` | `Number` | да | Целое 10..86400; default `300` (5 минут) |
| `RansomRule.enabled` | `enabled` | `Bool` | да | Default `true` (`'1'`) |

Сидируемые сигнатуры по умолчанию (не менее 10):
1. `shadow_delete_vssadmin` (`shadow_delete`, `vssadmin(\.exe)?\s+delete\s+shadows`, threshold 1, high, 90);
2. `shadow_delete_wmic` (`shadow_delete`, `wmic\s+shadowcopy\s+delete|shadowcopy\s+delete`, threshold 1, high, 88);
3. `backup_wipe_wbadmin` (`backup_wipe`, `wbadmin(\.exe)?\s+delete\s+(catalog|backup|systemstatebackup)`, threshold 1, high, 90);
4. `recovery_disable_bcdedit` (`recovery_disable`, `bcdedit(\.exe)?.*(recoveryenabled\s+(no|off)|bootstatuspolicy\s+ignoreallfailures)`, threshold 1, high, 85);
5. `av_disable_defender` (`av_disable`, `(disableRealtimeMonitoring|DisableRealtimeMonitoring|Set-MpPreference.*Disable|MsMpSvc.*(stop|terminated)|WinDefend.*(stop|terminated))`, threshold 1, medium, 70);
6. `av_disable_service_stop` (`av_disable`, `(Stopping|stopped|termination of).*(antivirus|security|backup|defender|clamd|backup-agent)`, threshold 2, medium, 55, windowSec 300);
7. `brute_force_auth_fail` (`brute_force`, `failed password|authentication failure|pam_unix\(sshd:auth\): authentication failure`, threshold 20, medium, 40, windowSec 300);
8. `ransom_note_log` (`ransom_note`, `HOW_TO_DECRYPT|DECRYPT_INSTRUCTIONS|YOUR_FILES_ARE_ENCRYPTED|README-FOR-DECRYPT`, threshold 1, high, 85);
9. `ransom_ext_log` (`ransom_note`, `\.(locked|encrypted|lockbit|conti|ransom)\b`, threshold 10, high, 80, windowSec 300);
10. `mass_file_op_log` (`mass_file_op`, `mass rename|bulk encrypt|files encrypted`, threshold 5, high, 75, windowSec 300).

## 3. Сущность `RansomState` (модуль `ransom_state`)

Служебные настройки/состояние сканеров; `readOnly: true` в UI (карточка
только чтение), пишется системой через сервисный слой.

| Каноническое поле | Имя поля | Тип | Обязат. | Ограничения / default |
|---|---|---|---|---|
| `RansomState.name` | `name` | `String` | да | Ключ записи (`syslog-scanner` — singleton для сканера syslog); уникально по логике провижининга/сервиса |
| `RansomState.valueJson` | `value_json` | `Text` | нет | JSON состояния; для `syslog-scanner`: `{ "watermark": "<RFC3339>", "lastRunAt": "<RFC3339>", "lastStats": { "rowsRead": n, "matched": n, "incidentsUpserted": n } }`, ≤ 64 КБ |

## 4. Расширение существующего `Source` (модуль `sources`)

Добавляются к существующим полям `sources` в `pnp-backup/compose/fields.mjs`.
Поля статуса/канареек — в `readOnlyFields` Record-блока источника в UI
(серверный сервис и агент пишут их штатно). Новые поля настроек
(`ransomEnabled`, `canaryEnabled`, пороги/списки и `syslogHostname`) — редактируемые.

| Каноническое поле | Имя поля | Тип | Обязат. | Ограничения / default |
|---|---|---|---|---|
| `Source.ransomEnabled` | `ransom_enabled` | `Bool` | нет | Default `false` (`'0'`): защита не вмешивается в существующие источники без явного включения |
| `Source.canaryEnabled` | `canary_enabled` | `Bool` | нет | Default `true` (`'1'`) — действует, когда `ransom_enabled` включён |
| `Source.syslogHostname` | `syslog_hostname` | `String` | нет | Явная привязка источника к `hostname` syslog для корреляции; пусто = искать по `agents.hostname` или `Source.host` |
| `Source.ransomStatus` | `ransom_status` | `Select` | да | Enum: `protected` («Защищён»), `suspicious` («Под подозрением»), `blocked` («Заблокирован»); default `protected` |
| `Source.ransomIncident` | `ransom_incident` | `Record` → `ransom_incidents` | нет | Ссылка на активный инцидент источника; пусто при отсутствии активного |
| `Source.ransomCanaries` | `ransom_canaries` | `Text` | нет | JSON-массив `CanaryEntry` (не более 64 канареек на источник); UI readOnly; ≤ 64 КБ |
| `Source.ransomCanaryState` | `ransom_canary_state` | `Select` | нет | Enum: `ok`, `modified`, `missing`, `unreadable`, `readonly`, `disabled`; default `ok` |
| `Source.ransomLastCheck` | `ransom_last_check` | `DateTime` | нет | `onlyDate: false`; время последней проверки |
| `Source.ransomLastVerdict` | `ransom_last_verdict` | `Text` | нет | Краткая текстовая/JSON сводка последней проверки (вердикт, дельта %, энтропия, найденные расширения); ≤ 16 КБ; UI readOnly |
| `Source.ransomLockAt` | `ransom_lock_at` | `DateTime` | нет | `onlyDate: false`; время последней постановки блокировки; UI readOnly |
| `Source.ransomDeltaPct` | `ransom_delta_pct` | `Number` | нет | Порог % изменений; 0 или пусто = default 30; диапазон валидации 5..100 |
| `Source.ransomEntropyThreshold` | `ransom_entropy_threshold` | `Number` | нет | Порог энтропии бит/байт; 0/пусто = default 7.5; диапазон 4.0..8.0 |
| `Source.ransomExtList` | `ransom_ext_list` | `Text` | нет | Дополнительные расширения через запятую/новую строку (с точкой или без — нормализуются к `.ext` lowercase); ≤ 2000 символов |
| `Source.ransomNoteMasks` | `ransom_note_masks` | `Text` | нет | Дополнительные glob-маски записок выкупа (по строкам); ≤ 2000 символов |

Структура `CanaryEntry` (элемент массива `Source.ransomCanaries`):
`{ path: string (rel, '/'-разделители, без ведущего слэша), sha256: string (64 hex), size: int64, createdAt: string (RFC3339), lastCheckAt: string (RFC3339), lastResult: 'ok'|'modified'|'missing'|'unreadable' }`.

## 5. Расширение существующего `Snapshot` (модуль `snapshots`)

| Каноническое поле | Имя поля | Тип | Обязат. | Ограничения / default |
|---|---|---|---|---|
| `Snapshot.ransomStatus` | `ransom_status` | `Select` | да | Enum: `unknown`, `clean`, `suspicious`, `infected`; default `unknown` |
| `Snapshot.ransomCheckedAt` | `ransom_checked_at` | `DateTime` | нет | `onlyDate: false`; время проверки на ransomware |
| `Snapshot.ransomScanSummary` | `ransom_scan_summary` | `Text` | нет | Сводка вердикта проверки снапшота (какие сигналы сработали); ≤ 16 КБ; UI readOnly |
| `Snapshot.vaultLegalHold` | `vault_legal_hold` | `Bool` | нет | Default `false` (`'0'`); `'1'` — на копии в сейфе выставлен legal hold; UI readOnly |

## 6. Связи и инварианты

- `Source 1 ── n Snapshot` (через `Snapshot.source`); `Source 1 ── 0..1 активный RansomIncident`
  (`Source.ransomIncident` + инвариант дедупликации по активным статусам).
- `Source 1 ── 0..n RansomIncident` (исторические закрытые инциденты источника).
- `RansomIncident 0..1 ──► Snapshot` (`cleanSnapshot` — рекомендованная чистая
  точка до атаки). `RansomIncident` может ссылаться на `Source` (опционально для
  чисто syslog-инцидентов без связанного источника).
- `Source.ransomStatus = 'blocked'` **тогда и только тогда**, когда у источника
  есть хотя бы один активный инцидент с `severity IN ('high', 'critical')`
  (либо `Source.ransomIncident` указывает на такой активный инцидент).
  Инвариант поддерживается обеими реализациями записи (агент и платформа) и
  перепроверяется при смене статуса и при фоновом цикле защиты агента (self-healing).
- Базовый манифест файлов источника (`RansomBaseline`) хранится не в записи
  compose, а объектом `ransom-baseline/<sourceID>.json` в рабочем `Storage`
  агента (`Put`/`Get`): `{ version: 1, snapshotID: "<id>", capturedAt: "<RFC3339>", files: { "<relPath>": { "size": n, "mtimeUnix": n, "sha256": "<hex, только для ≤1МБ>" } } }`.
  Обновляется атомарной перезаписью (`Put`) только для снапшотов с
  `ransom_status = 'clean'`.
- **Снапшоты по умолчанию** для источников с `ransom_enabled = '0'` получают
  `ransom_status = 'unknown'`; для источников с `ransom_enabled = '1'` и
  чистой пре-бэкап проверкой — `'clean'`; при вердикте `suspicious` — `'suspicious'`,
  при вердикте `infected` — `'infected'`. Правило `clean-point` (FR-011):
  кандидат отвергается, если `scan_status == 'infected'`, ИЛИ `ransom_status`
  в (`suspicious`, `infected`), ИЛИ у источника есть активный инцидент и
  `createdAt` снапшота ≥ `first_signal_at` этого инцидента.
- **Размер и форматы**: все поля `Text`, хранящие JSON, пишутся
  компактным JSON (`json.Marshal`, без Pretty), строки UTF-8 без NUL;
  при превышении лимита массивов (`> 20`) берутся первые 20 + поле счётчика
  `count` содержит полное число найденных элементов.

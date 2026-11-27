# Research: Дублирование записи модуля

Дата: 2026-11-27. Все неизвестные из Technical Context разрешены чтением кода.

## Решение 1: дублирование на сервисном слое через штатный Create

- **Decision**: новый метод `record.Duplicate` собирает копию и создаёт её
  через существующий `svc.Create` (`server/compose/service/record.go:2092`).
- **Rationale**: `Create` уже даёт RBAC-проверку создания, сброс системных
  атрибутов (`procCreate`: новый ID, Revision=1, CreatedBy, owner —
  record.go:2142-2153), валидацию значений с проверкой уникальности
  (`values/validator.go`, uniqueCheckerFn → ошибка `duplicateValue`),
  ревизию, actionlog, `invalidateModuleReportCache` и `bumpRecordCache`
  (record.go:2330). Дублирование получает всё это бесплатно и не может
  «забыть» ни один write-side эффект (FR-004, FR-005, FR-007, FR-008).
- **Alternatives considered**: копирование на уровне DAL/store (INSERT SELECT) —
  отклонено: обходит RBAC, валидацию, ревизии, события и кэш; шифрование
  Secret-полей пришлось бы дублировать вручную.

## Решение 2: подтверждение в чате через флаг Mutating, не по префиксу имени

- **Decision**: чат-инструмент `module_{handle}_duplicate_record` объявляется
  с `Mutating: true` (chat.go, `chat.ToolDef`).
- **Rationale**: механизм подтверждений сейчас флаговый:
  `aiagent.NeedsConfirmFromToolDefs(tools)` (chat.go:663) + ttlcache
  pending-вызовов + `aiagent.UserConfirmed` («да»). Заметка в AGENTS.md про
  префиксы `create_`/`delete_` устарела — имя инструмента ни с чем не
  совпадает и флага достаточно (FR-002).
- **Alternatives considered**: переименование в `create_record_copy` ради
  префикса — отклонено: ломает единообразие имён per-module инструментов.

## Решение 3: уникальные поля — превентивный суффикс + ограниченный retry

- **Decision**: для полей с `ModuleField.Unique == true` (types/module.go:136)
  к значению добавляется « (копия)» до Create; если валидация всё равно
  возвращает `duplicateValue` по этому полю — добавляется порядковый номер,
  не более 100 попыток, дальше — честная ошибка (FR-010).
- **Rationale**: проверка уникальности живёт в валидаторе и возвращается как
  `RecordValueErrorSet` (не как Go-ошибка) — её можно инспектировать и
  повторить; суффикс по спеке выбран пользователем.
- **Alternatives considered**: оставить поле пустым / отклонять дублирование —
  отклонены пользователем на этапе спеки.

## Решение 4: файловые поля — двухфазно (Create → копия вложений → Update)

- **Decision**: запись сначала создаётся без значений File-полей; затем для
  каждого вложения исходной записи: `attachment.OpenOriginal(att)` →
  `attachment.CreateRecordAttachment(ctx, ns, name, size, fh, modID,
  newRecordID, fieldName)` (attachment.go:296,433); новые ID проставляются в
  значения копии через `svc.Update`.
- **Rationale**: вложение жёстко привязано к recordID, а ID новой записи
  появляется только после Create — однофазно не выходит. Оба сервисных
  метода существуют и потоковые (io.ReadSeeker), файлы не грузятся в память
  целиком (FR-011).
- **Alternatives considered**: перепривязка существующих строк
  compose_attachment к новой записи — отклонено: нарушает владение файлами
  (удаление оригинала тянет файл из-под копии), противоречит спеке.
- **Частичный сбой копирования файла**: запись не откатывается; ошибка
  попадает в ответ как предупреждение со списком нескопированных файлов
  (пользователь может прикрепить вручную). Зафиксировано как осознанное
  упрощение.

## Решение 5: Secret-поля — копия в памяти, маска в ответах

- **Decision**: значения Secret-полей копируются как есть в памяти;
  перешифровка происходит автоматически на write-пути в
  `compose/dalutils` (`encryptRecordSecrets`). В ответах чата и MCP значения
  Secret-полей заменяются `secrets.Mask` (FR-006, SC-003).
- **Rationale**: сервисный слой по дизайну работает с plaintext в памяти;
  шифрование — граница DAL. Маскирование — обязанность поверхностей.
- **Найдено попутно (вне скоупа)**: существующие инструменты
  `module_create_record`/`module_update_record` в чате (chat.go:1181-1189)
  и MCP (`jsonResult(created)`) возвращают значения Secret-полей в открытом
  виде. В эту фичу не входит; зафиксировано как отдельный кандидат на баг-флоу
  (`/skill:speckit-bug-assess`).

## Решение 6: размещение кода — отдельный файл record_duplicate.go

- **Decision**: логика в `server/compose/service/record_duplicate.go`
  (метод `record.Duplicate` + хелпер маскирования), тесты в
  `record_duplicate_test.go`; регистрация инструментов — точечные правки
  `chat.go` (getTools + moduleDuplicateRecord) и
  `mcp/handlers/records.go` (initModuleRecords + makeDuplicateRecordHandler).
- **Rationale**: идиома кодовой базы — отдельный файл на фичу
  (`record_revisions.go`, `record_draft.go`); record.go (3,6 тыс. строк) не
  раздувается.
- **Alternatives considered**: правки внутри record.go — отклонено по идиоме.

## Решение 7: readOnly-модули и права

- **Decision**: модуль с `Config.Records.ReadOnly == true` отклоняется до
  чтения (FR-009); чтение исходной записи — через `FindByID` (сервисный
  слой проверяет доступ на чтение), создание — через `Create` (проверка
  создания). Отдельных новых RBAC-операций не вводится (конституция VII).
- **Rationale**: обе проверки уже встроены в используемые методы; дублирование
  не требует новых прав — оно композиция read+create.

## Уточнения по итогам implement (2026-11-28)

- **Retry уникальности ловит два канала**: помимо `duplicateValue` из
  валидатора (ref-поля Record/User/File) — также `store.ErrNotUnique` из
  constraint'а БД (DAL-индексы own-column полей); в этом случае поле из
  ошибки не видно, суффикс увеличивается у всех уникальных полей.
- **Сервисный uniqueChecker строковые поля не проверяет** (record.go:
  только record/user/file по `v.Ref`) — для String-полей без DAL-индекса
  коллизия « (копия)» не детектируется платформой; суффикс всё равно
  применяется по FR-010.
- **Ref-поля (Record/User) не суффиксируются** (`IsRef()`): суффикс к
  ссылке бессмыслен; их коллизия уникальности возвращается ошибкой
  валидации. `Ref` копируется в копию как есть (общая ссылка на цель).
- **Файловая фаза даёт вторую ревизию** (Create + Update): у копии без
  файлов — одна ревизия, с файлами — две; начальная ревизия создания
  присутствует в обоих случаях (FR-008).
- **Попутный фикс**: `defaultValidator.UniqueChecker` падал паникой при
  неинициализированном глобальном DAL (`dal.Service()` паникует) — добавлена
  проверка `dal.Initialized()` (record.go).
- **Готcha тестов**: ID в `ModuleFieldOptions` хранить строкой — JSON
  round-trip через float64 теряет точность uint64 (> 2^53).

# Tasks: Дублирование записи модуля (чат и MCP)

**Input**: дизайн-документы из `/specs/001-duplicate-record/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md,
contracts/duplicate-record-tools.md, quickstart.md

**Tests**: включены — quickstart.md §1 определяет юнит-тесты как основную
валидацию, принцип II конституции требует зелёные тесты для нового кода.

**Organization**: задачи сгруппированы по пользовательским историям (US1 чат
P1, US2 MCP P2, US3 консистентность P3) для независимой реализации и проверки.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: параллелizable (другой файл, нет зависимостей от незавершённых задач)
- **[Story]**: US1/US2/US3 — привязка к истории из spec.md
- Пути — от корня репозитория

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: каркас файлов фичи

- [x] T001 Создать `server/compose/service/record_duplicate.go` (пакет
  `service`; скелет метода `record.Duplicate(ctx, namespaceID, moduleID,
  recordID uint64) (*types.Record, []string, *types.RecordValueErrorSet,
  error)` по contracts/duplicate-record-tools.md §3) и
  `server/compose/service/record_duplicate_test.go` (харнесс sqlite
  in-memory по образцу `server/system/service/vault_test.go`: `id.Init` +
  `rbac.SetGlobal`, тестовый модуль с полями title unique / password Secret /
  doc File)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: сервисное ядро `record.Duplicate` — блокирует обе поверхности
(US1, US2)

**⚠️ CRITICAL**: до завершения этой фазы работа над историями не начинается

- [x] T002 Тесты ядра в `server/compose/service/record_duplicate_test.go`
  (падают до реализации): копия совпадает по пользовательским значениям
  (`Record.Values` — data-model.md); системные атрибуты новые (ID, владелец,
  даты); Secret-поле в копии расшифровывается в исходное значение
  (`ModuleField.Kind` = Secret — data-model.md); файл копирован: новый
  attachment ID, содержимое совпадает (`Attachment.RecordID` — data-model.md);
  сбой копирования одного файла → warning, запись создана
- [x] T003 Реализовать сборку копии в
  `server/compose/service/record_duplicate.go`: чтение исходной записи через
  `FindByID`, отказ для readOnly-модуля, перенос значений по правилам полей
  (`Record.Values`, `ModuleField.Kind` — data-model.md): Secret — как есть в
  памяти, File — пропуск (фаза T006), прочие — без изменений; создание через
  `svc.Create` (RBAC/валидация/ревизия/кэш — внутри Create)
- [x] T004 Реализовать правило уникальных полей в
  `server/compose/service/record_duplicate.go` (`ModuleField.Unique` —
  data-model.md): превентивный суффикс « (копия)» до Create; при
  `duplicateValue` из валидатора — « (копия N)», не более 100 попыток, затем
  ошибка
- [x] T005 Реализовать хелпер маскирования в
  `server/compose/service/record_duplicate.go` (`ModuleField.Kind` = Secret —
  data-model.md): возвращает копию записи, где значения Secret-полей заменены
  `secrets.Mask`; plaintext не логируется
- [x] T006 Реализовать фазу файлов в
  `server/compose/service/record_duplicate.go` (`Attachment.RecordID`,
  `ModuleField.Kind` = File — data-model.md): для каждого вложения исходной
  записи `OpenOriginal` → `CreateRecordAttachment` на новый recordID →
  обновить значения File-полей копии через `svc.Update`; ошибки отдельных
  файлов собираются в `warnings`, запись не откатывается
- [x] T007 Прогнать тесты T002 до зелёного:
  `cd server && go test ./compose/service/ -run Duplicate -v`

**Checkpoint**: ядро готово — поверхности (US1, US2) и тесты консистентности
(US3) могут идти параллельно

---

## Phase 3: User Story 1 — Дублирование через чат-ассистента (P1) 🎯 MVP

**Goal**: пользователь чата дублирует запись за ≤ 3 сообщений с
подтверждением «да» (FR-001, FR-002)

**Independent Test**: в чате попросить продублировать запись, подтвердить
«да» — копия видна в списке записей модуля (quickstart.md §3)

### Tests for User Story 1

- [x] T008 [US1] Тест chat-функции в
  `server/compose/service/record_duplicate_test.go` (падает до реализации):
  успех — текст содержит ID новой записи и маску вместо Secret-значения;
  warnings при нескопированном файле; понятные сообщения для «не найдено» и
  readOnly (формат — contracts/duplicate-record-tools.md §1)

### Implementation for User Story 1

- [x] T009 [US1] Зарегистрировать инструмент `module_%v_duplicate_record` в
  `chatService.getTools` (`server/compose/service/chat.go`, после
  `delete_record`): `Mutating: true`, параметр `recordID` (string,
  required), handler → `moduleDuplicateRecord`
- [x] T010 [US1] Реализовать `moduleDuplicateRecord` в
  `server/compose/service/chat.go` рядом с `moduleCreateRecord`: вызов
  `DefaultRecord.Duplicate`, формат успеха/ошибок/warnings по
  contracts/duplicate-record-tools.md §1, Secret-значения — через хелпер
  маскирования (T005)

**Checkpoint**: US1 работает независимо — MVP готов к демо

---

## Phase 4: User Story 2 — Дублирование через MCP (P2)

**Goal**: MCP-клиент дублирует запись тем же инструментом с идентичной
семантикой и проверками прав (FR-003)

**Independent Test**: вызов `module_<handle>_duplicate_record` по MCP с
валидным ID возвращает JSON копии с маской; без прав — отказ
(quickstart.md §2)

### Tests for User Story 2

- [x] T011 [P] [US2] Тест MCP-handler'а в новом
  `server/compose/mcp/handlers/records_duplicate_test.go` (падает до
  реализации): успех — JSON копии с маской Secret и `warnings`;
  несуществующий recordID — errorResult, запись не создана

### Implementation for User Story 2

- [x] T012 [US2] Зарегистрировать инструмент
  `module_<handle>_duplicate_record` в `initModuleRecords`
  (`server/compose/mcp/handlers/records.go`, после `delete_record`):
  параметры `namespaceID`, `recordID` (оба required), handler →
  `makeDuplicateRecordHandler(m.NamespaceID, m.ID)`
- [x] T013 [US2] Реализовать `makeDuplicateRecordHandler` в
  `server/compose/mcp/handlers/records.go`: `withAuth`, вызов
  `service.DefaultRecord.Duplicate`, успех — `jsonResult` маскированной
  копии (T005) + `warnings`, ошибки — `errorResult` по
  contracts/duplicate-record-tools.md §2

**Checkpoint**: US1 и US2 работают независимо с одинаковым результатом
(SC-005)

---

## Phase 5: User Story 3 — Консистентность платформы (P3)

**Goal**: дублирование — полноценная create-операция: кэш инвалидирован,
начальная ревизия, readOnly отклонён (FR-007, FR-008, FR-009)

**Independent Test**: после дублирования закэшированные чтения списка видят
копию; у копии есть начальная ревизия; readOnly-модуль отклонён
(quickstart.md §1)

### Tests for User Story 3

- [x] T014 [US3] Тест record cache в
  `server/compose/service/record_duplicate_test.go`: при включённом кэше
  повторный `Find` списка после `Duplicate` возвращает копию без ручной
  инвалидизации (generation bumped)
- [x] T015 [US3] Тест ревизий в
  `server/compose/service/record_duplicate_test.go`: на модуле с
  `RecordRevisions.Enabled` у копии есть начальная ревизия создания
- [x] T016 [US3] Тесты отказов в
  `server/compose/service/record_duplicate_test.go`: readOnly-модуль
  (FR-009) и отсутствие права создания (FR-005) — ошибка, запись не создана

**Примечание**: поведение обеспечивается ядром (T003 через `svc.Create`);
если тесты красные — чинить в `record_duplicate.go`, а не в тестах.

**Checkpoint**: все три истории независимо функциональны

---

## Phase 6: Polish & Cross-Cutting Concerns

- [x] T017 Обновить `AGENTS.md`: добавить `module_{handle}_duplicate_record`
  в списки динамических инструментов чата (`getTools`) и MCP
  (`initModuleRecords`); актуализировать раздел «Confirmation» — подтверждение
  управляется флагом `Mutating` (`aiagent.NeedsConfirmFromToolDefs`), а не
  префиксом имени
- [x] T018 Полная регрессия: `cd server && go build ./... && go test
  ./compose/...` зелёные; ручные сценарии quickstart.md §2–§4 (MCP, чат,
  файлы) при доступном окружении
- [x] T019 Финальный коммит фичи (imperative, subject ≤ 50, тело — что и
  почему; конституция V)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: без зависимостей
- **Foundational (Phase 2)**: после Setup — БЛОКИРУЕТ все истории
- **US1 (Phase 3), US2 (Phase 4), US3 (Phase 5)**: после Foundational; между
  собой независимы
- **Polish (Phase 6)**: после всех историй

### User Story Dependencies

- **US1 (P1)**: только Foundational; не зависит от US2/US3
- **US2 (P2)**: только Foundational (общее ядро); поверхность отдельная
- **US3 (P3)**: только Foundational; тесты проверяют поведение ядра

### Parallel Opportunities

После T007 три потока параллельны (разные файлы):

```text
Поток A (chat.go):            T009 → T010
Поток B (mcp/handlers):       T011 [P] ∥ T012 → T013
Поток C (тестовый файл):      T008 → T014 → T015 → T016
```

Внутри потоков задачи последовательны (один файл). T008 стартует после T007
и идёт до T014–T016 (общий тестовый файл).

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 + Phase 2 → ядро готово и покрыто тестами
2. Phase 3 (US1) → дублирование через чат работает end-to-end
3. **STOP and VALIDATE**: quickstart.md §3 (чат) — MVP готов к демо

### Incremental Delivery

1. Setup + Foundational → ядро
2. + US1 (чат) → MVP
3. + US2 (MCP) → вторая поверхность, тот же результат (SC-005)
4. + US3 (тесты консистентности) → гарантии платформы зафиксированы
5. Polish → AGENTS.md, регрессия, коммит

---

## Notes

- [P] = другой файл, нет зависимостей от незавершённых задач
- Метка [USx] связывает задачу с историей из spec.md
- Тесты пишутся до реализации и падают (в Go — не компилируются) до неё
- Коммит — после финальной регрессии (T019), промежуточные коммиты по
  усмотрению исполнителя

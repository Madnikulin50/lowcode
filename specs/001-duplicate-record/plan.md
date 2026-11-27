# План реализации: Дублирование записи модуля (чат и MCP)

**Ветка**: `001-duplicate-record` (git-ветка не создавалась — git-хук не
установлен; работа идёт в текущей ветке `2026.10.x`) | **Дата**: 2026-11-27 |
**Спека**: [spec.md](spec.md)

**Ввод**: спецификация фичи из `specs/001-duplicate-record/spec.md`

## Резюме

Добавить операцию дублирования compose-записи, доступную в compose-чате
(динамический инструмент `module_{handle}_duplicate_record` с подтверждением
«да») и как MCP-инструмент с тем же именем. Ядро — новый метод сервисного слоя
`record.Duplicate` в отдельном файле `server/compose/service/record_duplicate.go`:
читает исходную запись через существующий `FindByID`, собирает копию
пользовательских значений (суффикс « (копия)» для уникальных полей, Secret —
в памяти без раскрытия) и создаёт её штатным `Create` (RBAC, валидация,
ревизия, инвалидация кэша, actionlog — бесплатно). Файловые поля копируются
второй фазой: новые вложения через `CreateRecordAttachment` + `Update` записи.
Ответы обеих поверхностей маскируют Secret-поля (`secrets.Mask`).

## Технический контекст

**Язык/версия**: Go (версия по `server/go.mod`), vendor-режим

**Основные зависимости**: существующая платформа — `compose/service`
(record, attachment, module), `pkg/secrets`, `pkg/recordcache`,
`aiagent` (Mutating/NeedsConfirmFromToolDefs), `mcp-go`; новых зависимостей
нет

**Хранилище**: PostgreSQL/SQLite через store/DAL; вложения — objstore
(драйверы db/fs/minio), строки `compose_attachment`

**Тестирование**: `go test` (sqlite in-memory; `id.Init` + `rbac.SetGlobal`,
образец `server/system/service/vault_test.go`)

**Целевая платформа**: Linux-сервер

**Тип проекта**: web-service (монорепо: Go-бэкенд + Vue 3 webapp; UI не
затрагивается)

**Производительность**: разовая операция; цель < 1 с для записи без файлов,
для файлов — потоковое копирование без загрузки в память целиком

**Ограничения**: Secret-значения не покидают сервер в открытом виде (только
маска в ответах); RBAC проверяется на сервисном слое независимо от поверхности

**Масштаб**: единичные операции (не bulk); модули любого размера, поля всех
существующих kind'ов

## Constitution Check

*ГЕЙТ: должен пройти до Phase 0. Перепроверен после Phase 1.*

| Принцип | Статус | Как обеспечено |
|---------|--------|----------------|
| I. Артефакты на русском | ✅ | Все артефакты фичи на русском; идентификаторы/код — EN |
| II. Зелёные тесты/сборки | ✅ | Новый код покрыт `go test` (права, секреты, уникальные, файлы, кэш); UI не тронут |
| III. Codegen-дисциплина | ✅ | Новых ресурсов нет; codegen не запускается; всё hand-written |
| IV. Секреты через pkg/secrets | ✅ | Копирование в памяти, перешифровка в dalutils; в ответах — `secrets.Mask`; логирования значений нет |
| V. Коммиты по CONTRIBUTING.md | ✅ | Финальный коммит: imperative, subject ≤ 50 |
| VI. UI-конвенции | ✅ (N/A) | UI не изменяется |
| VII. RBAC и подтверждения | ✅ | Чат-инструмент `Mutating: true` (подтверждение «да»); сервисные проверки read+create; readOnly-модули отклоняются |
| VIII. AGENTS.md мастер | ✅ | В tasks входит обновление AGENTS.md (новый инструмент в списках chat/MCP) |

Нарушений нет — Complexity Tracking не требуется.

## Структура проекта

### Документация (эта фича)

```text
specs/001-duplicate-record/
├── plan.md              # этот файл
├── research.md          # Phase 0: решения и альтернативы
├── data-model.md        # Phase 1: сущности и правила
├── quickstart.md        # Phase 1: сценарии проверки
├── contracts/           # Phase 1: контракты инструментов
│   └── duplicate-record-tools.md
└── tasks.md             # Phase 2 (/skill:speckit-tasks)
```

### Исходный код (корень репозитория)

```text
server/
├── compose/
│   ├── service/
│   │   ├── record_duplicate.go        # НОВЫЙ: record.Duplicate + маскирование ответа
│   │   ├── record_duplicate_test.go   # НОВЫЙ: тесты (sqlite in-memory)
│   │   └── chat.go                    # getTools(): + module_{handle}_duplicate_record
│   │                                  #   + func moduleDuplicateRecord (рядом с moduleCreateRecord)
│   └── mcp/handlers/
│       ├── records.go                 # initModuleRecords(): + module_{handle}_duplicate_record
│       │                              #   + makeDuplicateRecordHandler + makeDuplicateRecordResult
│       └── records_duplicate_test.go  # НОВЫЙ: тест обёртки ответа (маска, warnings)
└── pkg/secrets/                       # без изменений (Mask уже есть)
```

**Решение по структуре**: новый код — в существующих пакетах по устоявшейся
идиоме (отдельный файл на фичу: `record_revisions.go`, `record_draft.go`);
новых пакетов и зависимостей не создаётся.

## Complexity Tracking

> Заполняется только при нарушениях Constitution Check — нарушений нет.

---
description: "Task list for feature 003-block-min-height"
---

# Tasks: Минимальная высота блоков по типам

**Input**: Design documents из `/specs/003-block-min-height/` (spec.md, plan.md, research.md, data-model.md, contracts/block-min-height.md, quickstart.md)

**Tests**: включены — контракт тестов (contracts/block-min-height.md §5) и quickstart.md определяют vitest-покрытие логики резолюции.

**Organization**: фазы по пользовательским историям для независимой реализации и проверки каждой истории.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: может выполняться параллельно (разные файлы, нет зависимостей от незавершённых задач)
- **[Story]**: принадлежность пользовательской истории (US1, US2, US3)
- Точные пути файлов — в описаниях

## Phase 1: Setup (базовая инфраструктура)

**Purpose**: зафиксировать исходное зелёное состояние перед изменениями

- [X] T001 Проверить базовое состояние: `cd client3/web/compose && yarn test:unit` зелёный, `yarn build` зелёный, `git status` без незакоммиченных изменений (зафиксировать baseline; несвязанные красные тесты — только зафиксировать, не чинить)

---

## Phase 2: Foundational (блокирующие предпосылки)

**Purpose**: хелперы резолюции минимумов и тип данных — без них не работает ни одна история

**⚠️ CRITICAL**: работа над историями не начинается, пока не завершена эта фаза

- [X] T002 Реализовать в `client3/web/compose/src/lib/block-layout.js`: константу `MIN_ROWS_BY_KIND` (таблица FR-04/data-model.md «Тип блока — минимальная высота по умолчанию»), функции `minRowsForKind(kind)` (fallback 5), `minRowsForBlock(block)` и `defaultRowsForBlock(block)` = max(15, minRowsForBlock). Правила валидации override `PageBlock.style.minHeight` (data-model.md): нечисловое/отрицательное → дефолт типа, px < 50 → 5 строк, иначе ceil(px/10); чистые функции без побочных эффектов, результат целое ≥ 5
- [X] T003 [P] Дополнить интерфейс `PageBlockStyle` полем `minHeight?: string` в `client3/lib/js/src/compose/types/page-block/base.ts`; проверить, что существующий `apply()` мержит поле (lodash merge) — рантайн-правок не требуется
- [X] T004 Контрольные точки конституции II для lib/js: `cd client3/lib/js && yarn build:dev && yarn test` — зелёные (зависит от T003)

**Checkpoint**: хелперы и тип готовы — можно начинать истории

---

## Phase 3: User Story 1 - Защита от слишком низких блоков (Priority: P1) 🎯 MVP

**Goal**: конструктор не позволяет уменьшить блок ниже действующего минимума (тип или override)

**Independent Test**: quickstart.md §2 п.1–3 — ресайз «Список записей» упирается в 200 px, «Автоматизация» — в 50 px, override перекрывает дефолт типа

### Tests for User Story 1

- [X] T005 [US1] Создать vitest-тесты `client3/web/compose/src/lib/block-layout.test.js` по контракту §2 и §5 (contracts/block-min-height.md): инварианты `minRowsForKind`/`minRowsForBlock`/`defaultRowsForBlock` и граничные значения override `PageBlock.style.minHeight` — 0, 49, 50, 51, 299, 300, 301, 'abc', '-10', '', undefined (data-model.md «Блок страницы»). Тесты должны FAIL до T006

### Implementation for User Story 1

- [X] T006 [US1] В `client3/web/compose/src/components/Common/Grid.vue` заменить константный `:min-h="5"` на per-item `:min-h="minRowsForBlock(blocks[item.i])"` (импорт из `src/lib/block-layout.js`); поведение контракта C1/C3/C5; запустить `yarn test:unit` — T005 зелёные

**Checkpoint**: US1 работает независимо — ресайз ограничен по типам, MVP готов

---

## Phase 4: User Story 2 - Разумная стартовая высота нового блока (Priority: P2)

**Goal**: новый блок получает высоту max(15, минимум типа) вместо фиксированных 150 px

**Independent Test**: quickstart.md §2 п.1 — новый «Список записей» открывается с 200 px, «Текст» — с 150 px

### Implementation for User Story 2

- [X] T007 [US2] В `client3/web/compose/src/views/Admin/Pages/Builder.vue` функции `calculateNewBlockPosition` ставить `h = defaultRowsForBlock(block)` вместо константы 15 (поведение контракта C2); убедиться, что типы вне таблицы получают прежние 150 px (C3); расширить `block-layout.test.js` кейсом на `defaultRowsForBlock` для типов из таблицы и вне её, `yarn test:unit` зелёный

**Checkpoint**: US1 + US2 работают независимо

---

## Phase 5: User Story 3 - Переопределение минимума для блока (Priority: P3)

**Goal**: поле «Минимальная высота» в общем конфигураторе блока, override в px хранится в `block.style.minHeight`

**Independent Test**: quickstart.md §2 п.4–5 — override 300 px ограничивает ресайз, очистка поля возвращает дефолт типа

### Implementation for User Story 3

- [X] T008 [P] [US3] Добавить i18n-ключи `general.minHeight.label` и `general.minHeight.description` (namespace `block`) в `locale/ru/corteza-webapp-compose/block.yaml` и `locale/en/corteza-webapp-compose/block.yaml`; синхронизировать копии в `server/pkg/locale/src/{ru,en}` (конституция VI); description объясняет единицы (px) и пустое значение = дефолт типа
- [X] T009 [US3] В `client3/web/compose/src/components/PageBlocks/Configurator.vue` (секция стиля, колонка с `headerStyle`/`wrap`/`border`) добавить числовой input «Минимальная высота» с суффиксом px, двусторонне связанный со `block.style.minHeight`; placeholder «по умолчанию типа»; очистка поля удаляет override (undefined). Валидация по D7/контракту §4 — тихое приведение на чтении (в `minRowsForBlock`, T002), ошибок поле не показывает (зависит от T003, T008; приёмка контракта C4/C5 совместно с T006)

**Checkpoint**: все три истории работают независимо

---

## Phase 6: Polish & Cross-Cutting Concerns

**Purpose**: сквозные проверки и документация

- [X] T010 Сборка и тесты по конституции II: `cd client3/web/compose && yarn test:unit && yarn build` зелёные; `cd client3/lib/js && yarn build:dev && yarn test` зелёные
- [X] T011 Прогнать ручные сценарии quickstart.md §2–§4 (билдер: ресайз/добавление/override; существующая страница без изменений — C6; клонирование — C9; единственный блок — C8; мобильный <768px и печать — C7; i18n ru↔en)
- [X] T012 Дополнить `AGENTS.md` заметкой о минимальных высотах блоков (новое UI-поведение; конституция VIII) — таблица в `block-layout.js`, override в `block.style.minHeight`
- [X] T013 Коммит по конституции V: imperative mood, subject ≤ 50 символов, тело «что и почему»; `git status` без побочных файлов

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: без зависимостей
- **Foundational (Phase 2)**: зависит от Setup; БЛОКИРУЕТ все истории (T004 зависит от T003)
- **User Stories (Phase 3–5)**: зависят от Foundational (T002 обязателен для всех; T003 — для US3)
- **Polish (Phase 6)**: зависит от завершения всех желаемых историй

### User Story Dependencies

- **US1 (P1)**: после Foundational; MVP; не зависит от US2/US3
- **US2 (P2)**: после Foundational; не зависит от US1/US3 (общий файл тестов с US1 — объединять в одну ветку правок)
- **US3 (P3)**: после Foundational (T003) + T008; приёмка C4/C5 — совместно с реализацией US1 (T006)

### Within Each User Story

- Тесты (T005) пишутся первыми и FAIL до T006
- Хелперы (Phase 2) до UI-изменений
- История завершена до перехода к следующей

### Parallel Opportunities

- T002 ∥ T003 (разные файлы; T002 — JS-хелперы, T003 — TS-тип)
- T008 ∥ T005/T006/T007 (i18n-файлы не пересекаются с кодом)
- После Foundational: US2 (T007) может идти параллельно US1 (T005+T006) — разные файлы, но общий `block-layout.test.js` у T005 и T007 объединяет их в одну рабочую ветку

---

## Parallel Example: User Story 1 + Foundational

```bash
# После T001 запустить вместе:
Task: "T002 MIN_ROWS_BY_KIND + minRowsForKind/minRowsForBlock/defaultRowsForBlock в src/lib/block-layout.js"
Task: "T003 minHeight?: string в client3/lib/js/src/compose/types/page-block/base.ts"

# Затем:
Task: "T005 vitest src/lib/block-layout.test.js (FAIL до реализации)"
Task: "T006 Grid.vue per-item :min-h"
```

---

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 → Phase 2 → Phase 3 (US1)
2. **STOP and VALIDATE**: quickstart.md §2 п.1–3
3. Деплой/демо: конструктор защищён от слишком низких блоков

### Incremental Delivery

1. Setup + Foundational → хелперы готовы
2. US1 → ресайз-ограничения → валидация (MVP)
3. US2 → стартовые высоты → валидация
4. US3 → override в конфигураторе → валидация
5. Polish → сквозные проверки, AGENTS.md, коммит

### Parallel Team Strategy

1. Вместе: Phase 1 + Phase 2 (T002 ∥ T003)
2. Далее: разработчик A — US1 (T005+T006), разработчик B — US2 (T007) + i18n US3 (T008), затем US3 (T009)
3. Истории интегрируются независимо через общий `block-layout.js`

---

## Notes

- Ограниченные поля и правила валидации сосредоточены в data-model.md: `PageBlock.style.minHeight` (цитировано в T002, T005, T009) и «Тип блока — минимальная высота по умолчанию» (T002)
- Каждая история независимо завершаема и тестируема (quickstart.md)
- Коммит после задачи или логической группы (конституция V)
- Стоп на любом checkpoint для независимой валидации истории
- Избегать: размытые задачи, конфликты за один файл (`block-layout.test.js` у T005/T007), кросс-историйные зависимости, ломающие независимость

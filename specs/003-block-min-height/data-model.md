# Data Model: Минимальная высота блоков по типам

**Спека**: [spec.md](./spec.md) | **Research**: [research.md](./research.md)

Изменения — декларативные, миграции БД не требуются: всё живёт в существующем JSON `page.blocks` и в новой клиентской константе.

## Сущности

### Тип блока (PageBlock kind) — платформенная константа

Атрибут: **минимальная высота по умолчанию** в строках сетки (1 строка = 10 px).

Хранение: `MIN_ROWS_BY_KIND` в `client3/web/compose/src/lib/block-layout.js` (единственное место правки).

Стартовая редакция (FR-004):

| kind | minRows | minPx |
|------|---------|-------|
| Automation, RuleChain, Variables, ImageSearch | 5 | 50 |
| Metric, Progress | 8 | 80 |
| Content, Record, File, Comment | 15 | 150 |
| RecordList, RecordOrganizer, Report, Chart, IFrame, SocialFeed, Tabs | 20 | 200 |
| Calendar | 25 | 250 |
| Geometry, RecordGraph, AiChat | 30 | 300 |
| *(любой другой)* | 5 | 50 (fallback) |

Стартовая высота нового блока производная, отдельной сущности нет: `defaultRows = max(15, minRows)`.

### Блок страницы (PageBlock) — новый атрибут стиля

```
style: {
  variants: { headerText: 'dark' },
  wrap:     { kind: 'card' },
  border:   { enabled: false },
  minHeight?: string   // "<px>", напр. "300"; undefined/'' = дефолт типа
}
```

- Тип: `minHeight?: string` в `PageBlockStyle` (`client3/lib/js/src/compose/types/page-block/base.ts`).
- Мерж через существующий `apply()` (lodash merge) — автоматически покрывает: клонирование блока, экспорт/импорт страниц, версии ресурсов, драфты (FR-006).
- Нет состояний и переходов; валидация — функциональная (D7), не структурная.

### Сетка страницы — правило резолюции

Действующий минимум блока (единая формула):

```
minRows(block) =
  clampOverride(block.style.minHeight)   // если задан и валиден
  ?? MIN_ROWS_BY_KIND[block.kind]        // если тип в таблице
  ?? 5                                   // глобальный минимум
```

где `clampOverride(px) = max(5, ceil(px / 10))`, невалидный ввод → `undefined`.

Геометрия (`xywh`) не меняет формата и семантики; ограничение применяется только в точках изменения (ресайз в билдере, добавление блока).

## Правила валидации

| Правило | Источник |
|---------|----------|
| Override px < 50 → приводится к 50 px (5 строк) | FR-005 / US3-С3 |
| Override нечисловой/отрицательный → игнорируется (дефолт типа) | FR-005 / US3-С4 |
| kind ∉ таблицы → 5 строк | FR-001 / US1-С3 |
| Стартовая высота нового блока = max(15, minRows) | FR-003 / US2 |
| Существующий `xywh` ниже минимума — не трогается при просмотре | FR-007 / SC-003 |
| `minHeight` не задан → дефолт типа | FR-005 / US3-С2 |

## Связи

- `PageBlock.style.minHeight` — атрибут сущности Блок; читается хелпером `minRowsForBlock` (`block-layout.js`).
- `MIN_ROWS_BY_KIND` — константа по `kind`, независима от экземпляров блоков.
- Серверная сторона не изменяется: `page.blocks` — прозрачный JSON, строгой серверной схемы стиля нет.

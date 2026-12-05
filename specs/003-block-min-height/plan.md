# Implementation Plan: Минимальная высота блоков по типам

**Branch**: `003-block-min-height` | **Date**: 2026-12-01 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/003-block-min-height/spec.md`

## Summary

Ввести для блоков страниц compose минимальную высоту, зависящую от типа блока: (1) конструктор не позволяет уменьшить блок ниже минимума типа, (2) новый блок получает стартовую высоту = max(15 строк, минимум типа), (3) в общем конфигураторе блока — опциональное переопределение минимальной высоты в px, хранимое в `block.style.minHeight`. Механика — только геометрия сетки (строки по 10 px), без CSS `min-height` на десктопе (абсолютное позиционирование сетки: блок «вылез бы» и перекрыл соседа). Цепочка резолюции: переопределение → минимум типа → глобальный минимум 5 строк (50 px).

## Technical Context

**Language/Version**: Vue 3 (`<script setup>`, Composition API) + JavaScript; типы TypeScript в `client3/lib/js`

**Primary Dependencies**: vue-grid-layout-v3 (per-item `min-h` уже используется), Bootstrap 5

**Storage**: `block.style` — JSON внутри `page.blocks`; сервер хранит как есть, миграции БД не требуются

**Testing**: vitest (`client3/web/compose`, тесты рядом с исходниками в `src/lib/*.test.js`); mocha (`client3/lib/js`); сборка webapp через Vite

**Target Platform**: браузер (десктоп/мобильный/печать — три режима вёрстки сетки)

**Project Type**: web-app (frontend-only изменение)

**Performance Goals**: не применимо (вычисления — дешёвые computed на блок)

**Constraints**: нельзя менять существующую геометрию сохранённых страниц при просмотре; нельзя допустить наложение блоков в десктопной, мобильной и печатной вёрстке; регрессий в режиме «единственный блок растягивается на экран» быть не должно

**Scale/Scope**: ~30 типов блоков, таблица минимумов покрывает ~20; остальные — fallback на глобальный минимум

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Принцип | Оценка | Комментарий |
|---------|--------|-------------|
| I. Язык артефактов — русский | PASS | plan/research/data-model/quickstart/contracts на русском; идентификаторы и ключи i18n — английские |
| II. Зелёные сборки и тесты | PASS | выходные критерии: `yarn test:unit` (compose), `yarn test` (lib/js), сборка Vite compose зелёные |
| III. Codegen-дисциплина | PASS | не затрагивается: новых серверных ресурсов нет, `block.style` едет в существующем JSON |
| IV. Секреты только через pkg/secrets | PASS | не затрагивается |
| V. Коммиты по CONTRIBUTING.md | PASS | на этапе implement; subject ≤ 50 символов, imperative |
| VI. UI-конвенции Vue 3 | PASS | правки в `<script setup>`-компонентах, Bootstrap 5-нативная разметка; i18n-ключи добавляются в ru и en одновременно + синхронизация `server/pkg/locale/src` |
| VII. Контроль прав и подтверждений | PASS | не затрагивается: настройка блока — штатное действие дизайнера страницы, новых операций/правил нет |
| VIII. AGENTS.md — мастер-источник | PASS | после реализации AGENTS.md дополняется заметкой о минимальных высотах (новое UI-поведение) |

Пост-дизайн (Phase 1) пере-проверка: нарушений не выявлено, Complexity Tracking не требуется.

## Project Structure

### Documentation (this feature)

```text
specs/003-block-min-height/
├── spec.md              # Спецификация (/skill:speckit-specify)
├── plan.md              # Этот файл (/skill:speckit-plan)
├── research.md          # Phase 0: решения и обоснования
├── data-model.md        # Phase 1: сущности и правила валидации
├── contracts/block-min-height.md  # Phase 1: контракт поведения и API хелперов
├── quickstart.md        # Phase 1: сценарии проверки end-to-end
└── tasks.md             # Phase 2 (/skill:speckit-tasks — НЕ этой командой)
```

### Source Code (repository root)

```text
client3/web/compose/src/
├── lib/block-layout.js            # + таблица MIN_ROWS_BY_KIND, minRowsForKind(), minRowsForBlock()
├── lib/block-layout.test.js       # + vitest-тесты резолюции минимумов (новый файл)
├── components/Common/Grid.vue     # per-item :min-h через minRowsForBlock()
├── views/Admin/Pages/Builder.vue  # calculateNewBlockPosition: h = max(15, minRows)
└── components/PageBlocks/Configurator.vue  # поле «Минимальная высота» в секции стиля

client3/lib/js/src/compose/types/page-block/base.ts   # PageBlockStyle.minHeight?: string

locale/ru/corteza-webapp-compose/block.yaml           # + general.minHeight.* (ru)
locale/en/corteza-webapp-compose/block.yaml           # + general.minHeight.* (en)
server/pkg/locale/src/{ru,en}/...                     # синхронная копия (gitignored build copy)
```

**Structure Decision**: изменения только в webapp compose + типы lib/js + locale. Сервер, store, codegen не трогаются. Таблица минимумов живёт в одном месте (`block-layout.js`) — правка значений без ползания по компонентам.

## Complexity Tracking

Нарушений конституции нет — секция не заполняется.

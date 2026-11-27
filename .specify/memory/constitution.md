# Lowcode (Corteza) Constitution

## Core Principles

### I. Язык артефактов — русский

Все артефакты spec-kit (spec.md, plan.md, tasks.md, отчёты bug- и
assess-расширений, чек-листы) пишутся на русском языке. Идентификаторы, код,
имена файлов, ключи i18n и сообщения коммитов — на английском. Обоснование:
команда и документация проекта (docs/, manual/) русскоязычные; смешение языков
в одном документе снижает читаемость.

### II. Зелёные сборки и тесты (NON-NEGOTIABLE)

Перед коммитом: `go test ./...` в `server/` зелёный. После правок в
`client3/lib/js` или `client3/lib/vue` зелёные `yarn build:dev` и `yarn test`
в соответствующем пакете. После изменений UI сборки webapp через Vite
(`client3/web/*`) зелёные. Реализация не считается завершённой, пока проверки,
затронутые изменением, красные; несвязанные красные тесты чинить не нужно, но
о них сообщается явно.

### III. Codegen-дисциплина

Новые ресурсы создаются через `make codegen` (def в `server/codegen/def/`).
`make codegen-legacy` переписывает несвязанные сгенерированные файлы: после
прогона обязателен `git status` и откат всего, что не относится к задаче
(включая case-коллидирующие дубликаты вроде `DalSchemaAlteration.go`).
`server/store/adapters/rdbms/rdbms.gen.go` поддерживается вручную: новый
codegen-ресурс требует ручных Store-методов. Ручные методы API-клиентов
(`client3/lib/js/src/api-clients/*.ts` вне сгенерированных блоков)
восстанавливаются после любой регенерации клиента.

### IV. Секреты только через pkg/secrets

Секреты хранятся только через `server/pkg/secrets` (AES-256-GCM) с ключами из
env `SECRET_FIELD_KEY`/`SECRET_FIELD_KEYS`; открытый текст в БД, логах,
ревизиях и MCP-ответах запрещён (наружу — только маска). `.env`, ключи и
токены не коммитятся. Fallback в plaintext не допускается: без ключей запись
секретных полей обязана падать с ошибкой.

### V. Коммиты по CONTRIBUTING.md

Сообщения коммитов: imperative mood, subject ≤ 50 символов без точки в конце,
тело отделено пустой строкой и переносится на 72 символах, тело отвечает
«что и почему», а не «как». Ветки и релизный процесс — по гайдам Corteza
(release cycle, terminology).

### VI. UI-конвенции Vue 3

Компоненты — только `<script setup>` + Composition API + Bootstrap 5
(нативные классы; bootstrap-vue и `<b-*>`-компоненты запрещены). Миксины
заменяются composables (`usePageBlockBase`, `useFieldConditions` и т.д.),
Vuex — Pinia stores в `src/store/`. Глобальные события — через `window`
вместо `$root.$on/$emit`. i18n ru+en синхронно: `locale/{ru,en}/` и
`server/pkg/locale/src`; новые ключи добавляются в оба языка сразу.

### VII. Контроль прав и подтверждений

Права RBAC не расширяются молча: новые операции и правила добавляются явно и
документируются. Mutating-действия агентов, чата и MCP-инструментов
(`create_*`, `update_*`, `delete_*`, `vault_*`, `run_workflow`, установка
шаблонов и т.п.) выполняются только после явного подтверждения пользователя.
Серверная проверка прав обязательна независимо от UI-ограничений.

### VIII. AGENTS.md — мастер-источник конвенций

При изменении поведения, задокументированного в `AGENTS.md` (чат/MCP-
инструменты, record cache, секреты, версии, скиллы, конвенции сборки), он
обновляется в том же изменении. Артефакты spec-kit дополняют AGENTS.md, а не
заменяют его.

## Технические ограничения

Стек: Go (`server/`, vendor-каталог обязателен к коммиту), Vue 3 + Vite +
Pinia (`client3/web/*`), Node 24, Python 3.11+ и uv для tooling. LLM — Ollama
на `http://localhost:11434`, модель по умолчанию `deepseek-v2` (override через
`<model>`-тег в compose-чате). Новая зависимость добавляется только после
проверки, что нужной возможности нет в проекте; версии библиотек согласуются
между `lib/vue` и webapp (например, `@tiptap/*`). Версия specify CLI
фиксируется в `AGENTS.md` и одинакова у всей команды.

## Рабочий процесс и quality gates

Фичи проходят флоу spec-kit: `/skill:speckit-specify` → (опционально
`/skill:speckit-clarify`) → `/skill:speckit-plan` → `/skill:speckit-tasks` →
(опционально `/skill:speckit-analyze`) → `/skill:speckit-implement` →
`/skill:speckit-converge`; артефакты живут в `specs/<NNN>-<slug>/`. Баги —
через `/skill:speckit-bug-assess` → `bug-fix` → `bug-test` с отчётами в
`.specify/bugs/<slug>/`; исправление подтверждено только вердиктом `verified`.
Новые идеи до начала SDD оцениваются через assess-флоу
(`/skill:speckit-assess-intake` … `assess-decide`). Перед каждым коммитом:
принцип II и `git status` на предмет codegen-побочек.

## Governance

Конституция выше прочих практик разработки. Поправки оформляются через
`/skill:speckit-constitution` с Sync Impact Report; версия инкрементируется по
semver: MAJOR — пересмотр или удаление принципов, MINOR — новый принцип или
существенное расширение секции, PATCH — уточнения формулировок. Соответствие
проверяется на шаге Constitution Check в `/skill:speckit-plan`, при ревью
tasks.md и в код-ревью. Рантайм-руководство для агентов — `AGENTS.md`.

**Version**: 1.0.0 | **Ratified**: 2026-11-27 | **Last Amended**: 2026-11-27

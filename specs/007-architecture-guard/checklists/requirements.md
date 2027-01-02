# Specification Quality Checklist: Архитектурный контроль (ArchUnit-подход) для кодовой базы

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-19
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- Валидация итерации 1 (первичный черновик): 14 из 16 пунктов пройдено; открытыми были «No [NEEDS CLARIFICATION] markers remain» и «Scope is clearly bounded» из-за 3 маркеров Q1–Q3.
- Валидация итерации 2 (после ответов пользователя 2026-12-19): все пункты пройдены (`[x]`). Решения Q1–Q3 записаны в секцию `Clarifications`, отражены в User Stories (US1–US5), FR-001..FR-022, Success Criteria и Assumptions:
  - **Q1**: платформа (`server/`, `client3/`) + все Go-модули в `agents/` (включая `agents/services/*`, `agents/sdk`) и `extra/`; Rust-агент `agents/syslog` вне кодового скоупа v1; вынос агентов внешних репозиториев не делается (это скоуп спеки 006), но профиль `agents-go` проектируется переносимым.
  - **Q2**: без Admin UI, без новых REST-эндпоинтов и таблиц БД для результатов проверок. Запуск: CLI + `go test` + `scripts/verify-ai.sh` + `.github/workflows/ai-guard.yml` + цели Makefile. Форматы отчётов: консоль, JSON, SARIF.
  - **Q3**: максимум проверок конституции (секреты/криптография и маскирование `Secret` с контрактными тестами, `Mutating` у chat/MCP-инструментов, RBAC на REST-маршрутах, UI-конвенции Vue 3, i18n синхронность ru/en и запрет `${` в значениях переводов, codegen-дисциплина через безопасный для рабочего дерева контроль дрейфа и реестр hand-maintained `*.gen.go`, дополнительные импорт-соглашения Go). Сложные/эвристические проверки калибруются через `allow` с причинами и `advisory`-режим перед `blocking`.
- Уточнение по критерию «No implementation details»: в спеке сознательно упоминаются фактические пути проверяемого кода (`locale/ru`, `client3/`, `server/pkg/secrets`, `Makefile` таргеты, `verify-ai.sh`) и существующие идентификаторы предметной области проверки (`chat.ToolDef.Mutating`, `kind: Secret`, `<b-*>`, `access_control`), поскольку предмет фичи — автоматический контроль этих конкретных артефактов и конвенций. Способ реализации самого движка (библиотеки, язык и расположение модулей, использование stdlib vs внешних CLI) отложен в Phase 0 research на этап `speckit-plan` и ограничен нефункциональными требованиями (0 новых runtime-зависимостей в `server/vendor` и `client3`, offline, детерминизм, скорость, безопасность рабочего дерева при `codegen.check`).
- Обновление на этапе `speckit-plan` (2026-12-19): во время планирования параллельная фича `specs/006-agents-external-repos` выполнила вынос агентов в отдельные репозитории `pnp-*` (обновлён `AGENTS.md` — раздел «Репозитории агентов», в рабочем дереве удалены `.go`/`go.mod` агентов). В `spec.md` (Clarifications, US5, Edge Cases, FR-016, FR-019, Key Entities, Assumptions) внесены уточнения без изменения принципов выбора пользователя: платформа проверяется без зависимости от `agents/`; все существующие локальные `go.mod` (`server`, форки `pkg/goqu`/`pkg/gval`, `extra/*`) покрываются матрицей `modulePolicies`; любые модули агентов, переданные через `--external-root` или размещённые в `moduleRoots`, автоматически получают правила изоляции от сервера и запрета `replace`; дополнительно поставляется самодостаточный переносимый профиль `architecture/agent-profile/` для запуска внутри отдельных репозиториев `pnp-*` (push/PR в чужие репозитории — вне скоупа). Также уточнён термин MCP (`readOnlyHint`/`destructiveHint` аннотации `mcp-go` вместо несуществующего поля `Mutating` у MCP-инструментов). Все пункты качества по-прежнему `[x]`, маркеров `NEEDS CLARIFICATION` нет.
- Готово к `/skill:speckit-plan` (опционально `/skill:speckit-clarify` не требуется — открытых маркеров нет, детали реализации выносятся в research фазы плана).

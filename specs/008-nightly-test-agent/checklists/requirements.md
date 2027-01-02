# Specification Quality Checklist: Ночной агент покрытия unit-тестами и контроля падений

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

- Валидация итерации 1 (первичный черновик): проверены все 16 пунктов. В ходе ревью устранены три локальные несогласованности: (а) FR-022 приведён в строгое соответствие с FR-023 и Assumptions — в v1 принимаются только новые тестовые файлы, существующие production- и тестовые файлы не изменяются; (б) из SC-004 и SC-007 убраны конкретные имена команд/переменных окружения (`git apply --check`, `AGENT_SHARED_SECRET`, `.mocharc`), оставлены проверяемые формулировки; (в) исправлена опечатка в разделе Edge Cases. Итерация 2: все 16 пунктов пройдены (`[x]`).
- Маркеров `[NEEDS CLARIFICATION]` нет (0 из максимум 3). Критичные развилки закрыты безопасными, проверяемыми значениями по умолчанию и зафиксированы в Assumptions:
  - **Публикация в git**: по умолчанию и всегда без явного подтверждения — только отчёт и проверенный patch внутри платформы (0 авто-push/PR/issues); push в выделенную ветку и Draft PR — отдельное действие после подтверждения пользователя с серверной проверкой прав (соответствует принципу VII конституции и не расширяет права молча).
  - **Расположение кода**: отдельный внешний репозиторий `pnp-testguard` по конвенциям уже выполняемого выноса агентов (`006`), а не новый каталог в `agents/` монорепы.
  - **Границы генерации**: только новые unit-тестовые файлы, без правки production-кода и существующих тестов, без новых внешних зависимостей и правок lock-файлов; возможные реальные баги production оформляются отдельными тестами-воспроизведениями с пометкой «для проверки человеком».
  - **Смысл «покрыть все»**: персистентный курсор полного обхода всего включённого неисключённого дерева за несколько бюджетированных ночей + отдельная очередь свежих изменений с гарантированной квотой курсора (не менее 30%), а не обещание 100% строк за одну ночь.
  - **Существующие сьюты**: unit-сьюты всех включённых контуров обязательны каждую ночь; `store`/`integration` включаются на контур при явно настроенном профиле эфемерных сервисов, иначе честно видны в отчёте как ненастроенные сьют-группы, а не считаются зелёными.
- Пояснение к пунктам про «No implementation details» (по образцу чек-листа `007`): предметная область этой фичи — автоматизированное тестирование конкретных кодовых баз и соблюдение конституции проекта. Поэтому в требованиях сознательно названы проверяемые сущности предметной области: целевые стеки и существующие тест-раннеры/манифесты, разрешённые шаблоны тестовых файлов, конкретные известные системные зависимости CI репозиториев, существующий AI-шлюз/пул моделей, штатные секретные поля и хранилище секретов платформы, флаг `Mutating` и права RBAC. Конкретный способ реализации (библиотеки, структура Go-пакетов, HTTP-маршруты агента, схема таблиц очереди, механизм передачи архивов в контейнер, выбор внешнего coverage-инструмента раннера и т.п.) отложен в Phase 0 research и Phase 1 design на шаге `speckit-plan`.
- Валидация итерации 3 (после Phase 0 проверок кода на шаге плана): повторно проверены все 16 пунктов — все `[x]`. В спеку внесены фактические уточнения без изменения целей пользователя: (а) Rust unit-тесты для binary-only крейта `pnp-syslog` разрешены через побайтовое дописывание в конец `.rs` нового `#[cfg(test)] mod nightly_testguard_<id>` (`HasPrefix(new, old)` гарантирует нулевое изменение прежнего кода и тестов); (б) новые файлы получают канонические имена `nightly_testguard_<id>` (нет коллизий и перезаписи чужих файлов); (в) 6 webapp с несовместимым legacy `tests/unit/views/layout.spec.js` (Vue 2/Jest без vitest) имеют статус `legacy_unrunnable`, `web/compose` запускается как `vitest run src` и учитывает отсутствие lockfile; (г) дефолтное покрытие v1 — Go `-coverprofile` и Node 24 `--experimental-test-coverage`, для mocha/vitest и stable Rust — честный `unavailable` без правки манифестов; (д) репозитории проверены публичными, GitHub GraphQL ограничен trade-controls → автодискавери через GraphQL не используется, Draft PR — через REST; (е) уведомления `record` через `/system/notification/` с enroll ServiceUser токеном подтверждены по RBAC bypass.
- Связанные спецификации в рабочем дереве (`006-agents-external-repos`, `007-architecture-guard`) не редактировались; их статус и пересечения учтены в FR-003, FR-018, FR-021 и Assumptions. Готово к `/skill:speckit-plan` (опциональный `speckit-clarify` не обязателен — открытых маркеров нет; пользовательские корректировки дефолтов из Assumptions можно внести в любой момент до реализации).

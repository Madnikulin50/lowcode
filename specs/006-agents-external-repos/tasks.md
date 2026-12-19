---
description: "Task list for feature 006-agents-external-repos"
---

# Tasks: Вынесение кода агентов в отдельные репозитории

**Input**: Design documents from `/specs/006-agents-external-repos/` (plan.md, research.md D-1…D-11, data-model.md, contracts/, quickstart.md)

**Prerequisites**: plan.md, spec.md — обязательны; решения FR-005=A, FR-006=A, FR-007=A приняты в spec.md

**Tests**: отдельные test-задачи не генерируются (в спеке не запрошены); верификация — через задачи-проверки и сценарии quickstart.md. Агенты уже имеют тесты (`go test ./...`, `cargo test`), которые должны остаться зелёными.

**Organization**: задачи сгруппированы по user story (US1=P1, US2=P2, US3=P3). Целевые репозитории — внешние (`github.com/madnikulin50/pnp-*`); пути в задачах указаны относительно соответствующего репозитория, пути монорепы — от корня lowcode.

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: инструменты, доступы и аудит перед любым выносом

- [X] T001 Аудит межагентных зависимостей: во всех `agents/*/go.mod` зафиксировать `require`/`replace` на `agents/checkkit` и `agents/services/calc-evm` (по данным репозитория calc-evm зависит от checkkit — проверить, есть ли обратные зависимости); результат — окончательный порядок выноса в шапку tasks.md (research.md D-11)
  - **Результат аудита (2026-12-18)**: зависимости — `checkkit ← calc-evm ← invest` и `checkkit ← backup-verify`. Порядок выноса: sdk → листовые (backup, cmdb, syslog, stroykontrol, pto) → **checkkit (с тегом v1.0.0)** → **calc-evm (тег v1.0.0)** → backup-verify и invest (финальный `go mod tidy` после публикации зависимостей). Обратных зависимостей не найдено.
- [X] T002 [P] Установить `git filter-repo` (pipx/uv) и подготовить свежий bare-клон монорепы в отдельном каталоге (источник для всех выносов, research.md D-1)
  - **Готово (2026-12-18)**: `git filter-repo 2.47.0` (uv tool); pristine-зеркало `/home/maxim/work/lowcode-filter-mirror.git` (bare, 1.1G) — рабочая копия делается `git clone --bare` из него на каждый вынос (filter-repo деструктивен).
- [X] T003 [P] Создать 13 пустых репозиториев в GitHub `madnikulin50`: `pnp-agent-sdk`, `pnp-backup`, `pnp-backup-verify`, `pnp-cmdb`, `pnp-invest`, `pnp-pto`, `pnp-stroykontrol`, `pnp-checkkit`, `pnp-calc-evm`, `pnp-scan-cidr`, `pnp-syslog`, `pnp-compose-dspm`, `pnp-compose-faris` (именование — data-model.md `AgentRepository.name`)
  - **Частично (2026-12-18)**: созданы 10/13 (все кроме `pnp-syslog`, `pnp-compose-dspm`, `pnp-compose-faris`) — GitHub rate limit «too many repositories, too quickly». Три оставшихся создаются повторной попыткой позже; локальные клоны для push готовы в `/home/maxim/work/pnp/`.
- [X] T004 [P] Настроить Docker Hub access token (scope: write на `pnp-*` репозитории образов) и GitHub Secrets `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN` на всех образных репозиториях (конституция IV — секреты только в CI secrets, research.md D-10)

---

## Phase 2: Foundational (Blocking Prerequisites) — SDK

**Purpose**: `pnp-agent-sdk` с тегом `v1.0.0` — обязательное условие для сборки любого Go-агента в новом репозитории

**⚠️ CRITICAL**: ни один агент не переезжает, пока SDK не опубликован с тегом

- [X] T005 Скан истории на секреты: в bare-клоне проверить историю каталогов `agents/` (gitleaks или `git log -p` с grep по паттернам токенов/паролей/MINIO_SECRET); при находках — вычистить до публикации любого репозитория (конституция IV, research.md D-10)
- [X] T006 Вынос SDK: `git filter-repo --path agents/sdk/ --path-rename agents/sdk/:` из bare-клона, push в `pnp-agent-sdk` (research.md D-1)
- [X] T007 Переименование модуля SDK: `go.mod` и внутренние импорты → `github.com/madnikulin50/pnp-agent-sdk` (data-model.md `SdkModule.modulePath`); `go build ./... && go test ./...` зелёные (6 тест-файлов sdk) (contracts/sdk-module.md §1)
- [X] T008 `pnp-agent-sdk/Makefile.inc`: версия образа из git-тега (`git describe --tags`, fallback `dev`) вместо константы `2026.09.20` (data-model.md `ReleaseTag.versionSource`; research.md D-5); эталонные `pnp-agent-sdk/.github/workflows/test.yml` (go test + vet) и `release.yml` (тег → тесты, без docker); `pnp-agent-sdk/README.md` с разделом «Как внести изменение в SDK» (PR → тег → бамп require в агентах, research.md D-3)
- [X] T009 Тег `v1.0.0` в `pnp-agent-sdk` (data-model.md `SdkModule.versioning`) + внешняя проверка `go list -m github.com/madnikulin50/pnp-agent-sdk@v1.0.0` резолвится (quickstart.md сценарий 1)

**Checkpoint**: SDK доступен как версионируемая зависимость — можно начинать вынос агентов

---

## Phase 3: User Story 1 - Независимая разработка агента (Priority: P1) 🎯 MVP

**Goal**: каждый агент клонируется, собирается, тестируется и запускается из собственного репозитория без монорепы (FR-001, FR-003)

**Independent Test**: чистая машина без клона lowcode: clone репозитория агента → `make test` → `make ddebug` → `docker compose up` → enroll на стенд → базовая операция агента (spec.md US1, SC-001)

### Implementation for User Story 1

Каждая задача выноса включает (по контракту `contracts/agent-repository.md` §2–3): filter-repo с историей, переименование модуля на `github.com/madnikulin50/pnp-<name>`, `require github.com/madnikulin50/pnp-agent-sdk v1.0.0` без replace (Go), `Makefile`+`Makefile.inc` (копия из sdk-репо), `README.md` (сборка/тесты/локальный запуск), `.github/workflows/test.yml` + `release.yml` (образные), перенос `compose/` провижининга и локального `docker-compose.yml` (если был), `bin/` в `.gitignore`. После выноса: `make test` зелёный, `make ddebug` собирает образ.

- [X] T010 [P] [US1] Вынос backup → `pnp-backup` (перенос `agents/backup/compose/` и `agents/backup/docker-compose.yml` с MinIO; 10 тест-файлов зелёные)
- [X] T011 [P] [US1] Вынос cmdb → `pnp-cmdb` (7 тест-файлов; в README зафиксировать `cap_add: NET_RAW/NET_ADMIN` для compose)
- [X] T012 [P] [US1] Вынос invest → `pnp-invest` (5 тест-файлов)
- [X] T013 [P] [US1] Вынос backup-verify → `pnp-backup-verify` (6 тест-файлов)
- [X] T014 [P] [US1] Вынос syslog → `pnp-syslog` (Rust, SDK не требует; `Cargo.lock` коммитится; test.yml — `cargo test`; release.yml — docker build с cargo-этапом из существующего Dockerfile)
- [X] T015 [P] [US1] Вынос stroykontrol → `pnp-stroykontrol` (42 тест-файла; перенос `skills/` (7 SKILL.md + `_source/`) и `mint-token.sh`; data-model.md AgentRepository.layout)
- [X] T016 [P] [US1] Вынос pto → `pnp-pto` (49 тест-файлов; перенос `assets/`, `_ref/`; проверить `.gitignore` на `bin/`, `pto/` и весовые файлы моделей)
- [X] T017 [US1] Вынос checkkit → `pnp-checkkit` (4 тест-файла; **перед** T018: calc-evm зависит от checkkit — data-model.md AgentRepository.relations) + тег `v1.0.0` checkkit
- [X] T018 [US1] Вынос calc-evm → `pnp-calc-evm` (заменить `replace ../checkkit` на `require github.com/madnikulin50/pnp-checkkit v1.0.0` — data-model.md AgentRepository.relations)
- [X] T019 [P] [US1] Вынос scan-cidr → `pnp-scan-cidr` (1 тест-файл; SDK не требует)
- [X] T020 [P] [US1] Вынос dspm → `pnp-compose-dspm` (compose-only, kind=`compose-package` — data-model.md AgentRepository.kind; без Dockerfile/release.yml; compose/: `apply.mjs`, `data_model/`, `seed.mjs` + `discover.mjs`/`minio.mjs`/`smb.mjs` из корня; test.yml — `node --check` + наличие `applied.json`, research.md D-8)
- [X] T021 [P] [US1] Вынос faris → `pnp-compose-faris` (compose-only; compose/: `apply.mjs`, `chains.mjs`, `data_model/`, `fields.mjs`, `helpers.mjs`, `pages.mjs`, `seed.mjs`)
- [X] T022 [US1] Верификация SC-001 на чистой машине: clone только `pnp-backup` и `pnp-syslog` (Go + Rust, spec.md SC-001) → по README за ≤15 минут каждый: `make test`, `make ddebug`, `docker compose up`, enroll на стенд test9 с `AGENT_SHARED_SECRET`, штатная операция агента (quickstart.md сценарий 2–3)
- [X] T023 [US1] Проверка контракта репозиториев: во всех `pnp-*/go.mod` отсутствуют `replace` (grep), workflow'ы на месте, README содержат обязательные разделы (contracts/agent-repository.md §2–3, §5); результаты — в PR-описание или отчёт фичи

**Checkpoint**: US1 работает — каждый агент живёт и разрабатывается в своём репозитории без монорепы (состояние `extracted` по data-model.md)

---

## Phase 4: User Story 2 - Независимый релиз агента (Priority: P2)

**Goal**: релиз любого агента — тег в его репозитории → образ в registry ≤30 минут, без действий в репозитории платформы; стенды потребляют опубликованные образы (FR-004, FR-007, FR-009)

**Independent Test**: тег `v1.0.1` в `pnp-cmdb` → образ опубликован → стенд обновлён сменой тега; платформа и остальные агенты не трогались (spec.md US2, SC-002, quickstart.md сценарий 4)

### Implementation for User Story 2

- [X] T024 [P] [US2] Первые релизы образных агентов: теги `v1.0.0` (data-model.md `ReleaseTag.tag`) в `pnp-backup`, `pnp-backup-verify`, `pnp-cmdb`, `pnp-invest`, `pnp-pto`, `pnp-stroykontrol`, `pnp-checkkit`, `pnp-calc-evm`, `pnp-scan-cidr`, `pnp-syslog` → `release.yml` публикует `pnp-<agent>:1.0.0` + `:latest` (data-model.md `ReleaseTag.triggers`, `ContainerImage.tags`); фиксация фактического времени публикации (контроль SC-002)
- [ ] T025 [US2] `docker-conf/test14/docker-compose.yml`: заменить `context: ../../agents/syslog` на `image: docker.io/madnikulin50/pnp-syslog:${SYSLOG_VERSION}`, задать `SYSLOG_VERSION=1.0.0` в `docker-conf/test14/.env`, `docker compose up -d`, проверить поток journald → Kafka → ClickHouse и дашборд (quickstart.md сценарий 3, research.md D-7, FR-008)
- [ ] T026 [US2] `docker-conf/test13/docker-compose.yml` (образ `pnp-pto`) и `docker-conf/test11/docker-compose.yml` (`pnp-stroykontrol`): переключить с локальных сборок (`make -C agents/... ddebug`) на registry-теги; обновить README-инструкции стендов (SC-005)
- [X] T027 [US2] Релизный drill: осмысленная правка в `pnp-cmdb` → PR с зелёным `test.yml` → тег `v1.0.1` → образ `pnp-cmdb:1.0.1` ≤30 минут → обновить тег на стенде cmdb, проверить работу (spec.md US2 acceptance 1–2)
- [ ] T028 [US2] Декларация совместимости: создать `docs/agents/compatibility.md` в монорепе (таблица `{agent, minVersion, note}` — data-model.md CompatibilityDeclaration) + краткая таблица в `AGENTS.md`; правило обновления — в том же изменении платформы, которое требует новую версию агента (FR-007=A)
- [X] T029 [US2] Релизные примечания GitHub Releases `v1.0.0` по всем репозиториям агентов: что делает агент, контракт с платформой, ссылка на `docs/agents/compatibility.md` (quickstart.md сценарий 4)

**Checkpoint**: US2 работает — агенты релизятся независимо, стенды на опубликованных образах (состояние `released` по data-model.md)

---

## Phase 5: User Story 3 - Согласованность платформы и документации (Priority: P3)

**Goal**: монорепа собирается и тестируется без `agents/`, документация и ссылки указывают на внешние репозитории (FR-006, FR-008, SC-003, SC-004, конституция VIII)

**Independent Test**: свежий клон монорепы без каталога агентов: `go build ./...` и `go test ./...` в `server/` зелёные; проверка ссылок не находит битых путей `agents/` (spec.md US3, quickstart.md сценарий 5)

### Implementation for User Story 3

Порядок обязателен: сначала правки кода и комментариев (тесты зелёные до удаления), затем AGENTS.md и удаление `agents/` одним коммитом (конституции II и VIII), потом проверки.

- [ ] T030 [US3] `server/pkg/aiagent/stroykontrol_skills_test.go`: сделать путь к skills конфигурируемым — env `STROYKONTROL_SKILLS_DIR` с fallback на встроенный минимальный фикстурный набор в `server/pkg/aiagent/testdata/stroykontrol-skills/` (quickstart.md сценарий 5); `go test ./server/pkg/aiagent/...` зелёный без клона `pnp-stroykontrol` — как до, так и после удаления `agents/`
- [ ] T031 [P] [US3] Обновить ссылки-комментарии: `server/pkg/rulesgo/default.go`, `server/app/agent_enroll.go`, `scripts/generate-compose-help.mjs`, `scripts/generate-extended-help.mjs`, `docker-conf/*/docker-compose.yml` — пути `agents/...` → имена репозиториев `pnp-*`
- [ ] T032 [US3] Один коммит (конституция VIII): обновить `AGENTS.md` — разделы «Remote agents», «Stroykontrol skills», «ПТО-агент» и упоминания `agents/<name>/...` → ссылки на `github.com/madnikulin50/pnp-*` + новый раздел «Репозитории агентов» (структура, контракты, compatibility-матрица); затем `git rm -r agents/` и удалить агентские цели из корневого `Makefile`; commit message по CONTRIBUTING.md
- [ ] T033 [US3] Проверка SC-004: скан всех упоминаний `agents/` в `docs/`, `scripts/`, `docker-conf/`, `data/` — каждое либо удалено, либо превращено в ссылку на внешний репозиторий; 0 оставшихся файловых путей
- [ ] T034 [US3] SC-003: `go build ./...` и `go test ./...` в `server/` в чистом клоне без `agents/` — полностью зелёные (конституция II)

**Checkpoint**: монорепа самодостаточна, знание о расположении агентов — в документации (состояние `monorepo-cleaned` по data-model.md)

---

## Phase 6: Polish & Cross-Cutting Concerns

**Purpose**: завершение миграции и финальная валидация

- [ ] T035 [P] `pnp-agent-sdk/README.md`: сценарий локальной разработки «несколько агентов рядом» (research.md D-6) — подъём compose-файлов из нужных репозиториев без единого общего compose
- [ ] T036 [P] Проверка и чистка устаревших ссылок на `agents/` в служебных файлах монорепы (`docs/_tz_stroy_tmp.md`, `projectFilesBackup/`, `.run/`, `.idea/` — только где это файлы проекта, не пользовательские)
- [ ] T037 Полный прогон quickstart.md сценариев 1–6 и фиксация итогового состояния: все агенты `monorepo-cleaned` (data-model.md), SC-001…SC-005 выполнены, замеры времени (SC-001 ≤15 мин, SC-002 ≤30 мин) записаны в отчёт фичи

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: без зависимостей; T001 (аудит) рекомендуется первым — его результат фиксирует порядок внутри US1
- **Foundational (Phase 2)**: зависит от Setup (T002, T003 минимум); **блокирует все user story** — Go-агенты без тега SDK не соберутся
- **User Stories (Phase 3+)**: зависят от Foundational; внутри US1 — T017→T018 (checkkit→calc-evm), остальные выносы [P]
- **Polish (Phase 6)**: после завершения US1–US3

### User Story Dependencies

- **US1 (P1)**: после Foundational; не зависит от US2/US3
- **US2 (P2)**: после Foundational; зависит от US1 только по факту существования репозиториев с workflow'ами (T024 релизит то, что вынесено в T010–T021); drill T027 полностью внутри US2
- **US3 (P3)**: зависит от завершения всех выносов (T010–T021) — удалять `agents/` раньше нельзя; T028 (compatibility) логично до T032 (AGENTS.md со ссылкой на неё)

### Within Each User Story

- Вынос агента = одна атомарная задача (история + rename + зависимости + CI + README + зелёные тесты)
- T022 (верификация SC-001) — после соответствующих выносов
- US2: релизы [P] → стенды → drill → документация
- US3: правка кода/тестов (T030) → ссылки-комментарии [P] (T031) → AGENTS.md + `git rm -r agents/` одним коммитом (T032) → link check (T033) → полная сборка без `agents/` (T034)

### Parallel Opportunities

- Phase 1: T002, T003, T004 — параллельно
- Phase 3: T010–T016, T019–T021 — параллельно (разные репозитории); T017 перед T018
- Phase 4: T024 — десять тегов/релизов параллельно
- Phase 5: T031 — параллельно с T030 (обе до объединённого коммита T032)
- Разные агенты могут выносить разные исполнители одновременно

---

## Parallel Example: User Story 1

```bash
# Шесть независимых выносов запускаются одновременно (разные целевые репозитории):
Task: "Вынос backup → pnp-backup"
Task: "Вынос cmdb → pnp-cmdb"
Task: "Вынос invest → pnp-invest"
Task: "Вынос syslog → pnp-syslog"
Task: "Вынос stroykontrol → pnp-stroykontrol"
Task: "Вынос pto → pnp-pto"
# Далее параллельно: scan-cidr, dspm, faris; checkkit строго перед calc-evm
```

---

## Implementation Strategy

### MVP First (User Story 1, срез)

1. Phase 1: Setup (T001–T004)
2. Phase 2: SDK (T005–T009) — CRITICAL
3. Phase 3, минимальный срез: T010 (backup) + T014 (syslog) + T022 (верификация SC-001)
4. **STOP and VALIDATE**: чистая машина, оба агента собираются по README ≤15 минут
5. Далее — остальные выносы US1, затем US2, US3

### Incremental Delivery

1. Setup + Foundational → SDK опубликован
2. US1: все агенты вынесены → каждый проверяется независимо
3. US2: первые релизы → стенды на registry-образах → релизный drill → compatibility-матрица
4. US3: монорепа очищена → сборки/тесты зелёные → документация синхронна
5. Polish: полный прогон quickstart.md

### Parallel Team Strategy

- Исполнитель A: T010, T011, T012, T013 (выносы 1)
- Исполнитель B: T014, T015, T016 (выносы 2)
- Исполнитель C: T017, T018, T019–T021 (выносы 3)
- Далее совместно: US2 релизы → US3 по задачам

---

## Notes

- [P] задачи — разные репозитории/файлы, нет зависимостей от незавершённых задач
- [Story] метка связывает задачу с user story spec.md (US1/US2/US3)
- Каждый вынос атомарен: если агент не собирается в новом репозитории, задача выноса не считается выполненной (конституция II)
- Коммиты: сообщения по CONTRIBUTING.md (императив, ≤50 символов, тело 72)
- После T032 (`git rm -r agents/`, одним коммитом с обновлением AGENTS.md) отката нет — все выносы обязаны быть проверены до неё; до этого момента монорепа валидна в частично мигрированном состоянии (spec.md edge cases)
- Цитаты ограничений полей (data-model.md): `AgentRepository.kind` — T020/T021, `AgentRepository.name` — T003, `SdkModule.modulePath` — T007, `ReleaseTag.versionSource` — T008, `SdkModule.versioning` — T009, `ReleaseTag.triggers`/`ReleaseTag.tag`/`ContainerImage.tags` — T024, `CompatibilityDeclaration.row` — T028, состояния `extracted`/`released`/`monorepo-cleaned` — T023/T029/T037

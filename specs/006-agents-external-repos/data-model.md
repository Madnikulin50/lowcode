# Data Model: Вынесение кода агентов в отдельные репозитории

**Фича**: specs/006-agents-external-repos | **Дата**: 2026-12-18

Сущности — это метаданные инфраструктуры (репозитории, релизы, образы, декларации совместимости), а не таблицы БД. Хранение: git/GitHub (репозитории, теги, workflow'ы), Docker Hub (образы), файлы документации в монорепе (матрица совместимости).

## AgentRepository (репозиторий агента)

Представляет выделенный git-репозиторий одного агента или пакета.

- **name**: имя репозитория GitHub (`pnp-backup`, `pnp-pto`, `pnp-syslog`, `pnp-compose-dspm`, …). Для агентов с образом совпадает с именем образа.
- **kind**: `go-agent` | `rust-agent` | `compose-package` — определяет набор CI-проверок и наличие release.yml с публикацией образа.
- **sourcePath**: путь в монорепе, из которого выносится история (`agents/backup`, `agents/dspm`, …) — нужен для filter-repo и проверки полноты переезда.
- **image**: имя контейнерного образа (`docker.io/madnikulin50/pnp-backup`) или `null` для compose-package.
- **layout**: обязательный состав (контракт `contracts/agent-repository.md`): `main.go|src/`, `Dockerfile` (для kind≠compose-package), `Makefile`+`Makefile.inc`, `README.md`, `.github/workflows/test.yml`, `compose/` (провижининг, если был), `docker-compose.yml` (если был).
- **relations**: зависит от SdkModule (require по тегу); может зависеть от других AgentRepository (checkkit→calc-evm→агенты); релизуется как ReleaseTag.

## SdkModule (общий SDK)

Представляет версионируемый общий код агентов.

- **modulePath**: `github.com/madnikulin50/pnp-agent-sdk` (единственное переименование модуля в рамках фичи).
- **versioning**: semver-теги `vMAJOR.MINOR.PATCH`; v1 — текущее состояние API без изменений.
- **layout**: корень = бывший `agents/sdk/` + `Makefile.inc` (эталон) + эталонные workflow'ы + README с workflow внесения изменений (PR → тег → бамп в агентах).
- **relations**: поставляется в AgentRepository через `require <modulePath> <tag>`; изменение SDK требует нового тега и обновления требований агентов.

## ReleaseTag (версия релиза)

Представляет помеченный тегом релиз агента или SDK.

- **tag**: `v1.2.3` в соответствующем репозитории.
- **triggers**: push тега запускает release.yml → сборка бинаря linux/amd64 → `docker build` → пуш образа `<image>:<tag>` и `<image>:latest` (для kind≠compose-package).
- **versionSource**: `git describe`/имя тега заменяет жёсткий `VERSION=2026.09.20` в Makefile.inc.
- **relations**: каждый ReleaseTag ровно одного AgentRepository/SdkModule; образ платформы и стендов ссылается на теги через переменные compose.

## ContainerImage (образ агента)

Представляет опубликованный контейнерный артефакт.

- **name**: `pnp-<agent>` — не меняется при переезде (FR-009); `pnp-lowcode` — образ платформы, не входит в фичу.
- **tags**: `<semver-релиза>` + `latest`; локальные dev-сборки `pnp-<agent>:dev` (ddebug) не публикуются.
- **relations**: стенды `docker-conf/test*` и локальные compose-файлы ссылаются на образ; test14 переключается с source-build (`context: ../../agents/syslog`) на образ.

## CompatibilityDeclaration (декларация совместимости)

Представляет заявленную платформой минимальную версию каждого агента.

- **location**: `docs/agents/compatibility.md` в монорепе (полная таблица) + краткая таблица в `AGENTS.md`.
- **row**: `{agent, minVersion, note}` — например `{backup, >= 1.0.0, требуется для backup_audit}`.
- **updateRule**: обновляется в том же изменении платформы, которое начинает требовать новую возможность агента.
- **relations**: ссылается на ReleaseTag агента; runtime-проверки платформой не выполняется (возможности определяются динамически через `/api/meta`).

## Состояния переезда (модель жизненного цикла фичи)

Каждый агент проходит фиксированную последовательность (для tasks.md и отслеживания прогресса):

`in-monorepo → extracted (репозиторий создан, история перенесена) → released (первый тег, образ опубликован) → monorepo-cleaned (agents/<name> удалён, ссылки обновлены)`

Допустимое промежуточное состояние для платформы: `agents/` удалён частично — сборка платформы не зависит от каталога целиком (проверка SC-003 выполняется на финальном состоянии).

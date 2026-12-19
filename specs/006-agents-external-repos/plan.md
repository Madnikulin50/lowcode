# Implementation Plan: Вынесение кода агентов в отдельные репозитории

**Branch**: `006-agents-external-repos` | **Date**: 2026-12-18 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/006-agents-external-repos/spec.md`

## Summary

Код всех агентов из каталога `agents/` монорепы lowcode переезжает в выделенные git-репозитории (репозиторий на каждого агента плюс отдельный репозиторий общего SDK) с сохранением истории коммитов через `git filter-repo`. Зависимость агентов от SDK переводится с локальных `replace ../sdk` на версионируемые теги semver. Каждый репозиторий получает собственный GitHub Actions-пайплайн (тесты на PR, сборка и публикация образа `pnp-<agent>` по тегу в `docker.io/madnikulin50` — имена образов не меняются). Монорепа платформы полностью освобождается от `agents/` (код, провижининг, skills, Makefile.inc, общий docker-compose), обратные ссылки переводятся на документационные, единственная обратная зависимость сборки (`docker-conf/test14` собирает syslog из `../../agents/syslog`) устраняется переходом на опубликованный образ. Совместимость платформа↔агент декларируется в документации монорепы (`docs/agents/compatibility.md`): минимально требуемые версии каждого агента.

## Technical Context

**Language/Version**: Go 1.25 (агенты backup, backup-verify, cmdb, invest, pto, stroykontrol, checkkit, services/*), Rust 1.89+ (syslog), Node 24 (скрипты провижининга `apply.mjs` — без зависимостей, только stdlib)

**Primary Dependencies**: `github.com/madnikulin50/lowcode/agents/sdk` (общий модуль; после переезда — модуль `github.com/madnikulin50/pnp-agent-sdk` с тегами), GitHub Actions (CI), Docker (образы в `docker.io/madnikulin50`), `git filter-repo` (разделение истории — tooling, не рантайм-зависимость)

**Storage**: git-репозитории GitHub (по одному на агента + SDK + compose-only пакеты); контейнерные образы в Docker Hub

**Testing**: `go test ./...` (Go-агенты), `cargo test` (syslog, локально через `PATH="$HOME/.local/bin:$PATH"` с cmake из uv), `node --check` для скриптов провижининга; проверка платформы — `go test ./...` в `server/` без каталога `agents/`

**Target Platform**: Linux amd64 (образы агентов); GitHub Actions runners (ubuntu-latest)

**Project Type**: devops/инфраструктурная задача (реструктуризация репозиториев + CI); затрагивает Go/Rust/Node проекты

**Performance Goals**: релиз агента от пуша тега до опубликованного образа ≤30 минут (SC-002); локальная сборка агента по README ≤15 минут (SC-001)

**Constraints**: имена образов в registry не меняются (`pnp-backup`, `pnp-cmdb`, `pnp-pto`, `pnp-stroykontrol`, `pnp-syslog` и т.д. — FR-009); серверный код не должен импортировать код агентов (FR-008); секреты только через CI secrets (Docker Hub token), не в коде (конституция IV); git-хостинг — GitHub, registry — docker.io (принято в спеке как assumption)

**Scale/Scope**: 12 агентских модулей (10 Go + 1 Rust + services/calc-evm + services/scan-cidr), общий SDK (1 Go-модуль, ~20 файлов), 2 compose-only пакета (dspm, faris — провижининг без кода агента), ~125 тестовых файлов Go + 6 в SDK, 1 Rust-пакет

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Принцип | Статус | Комментарий |
|---------|--------|-------------|
| I. Язык артефактов — русский | ✅ | spec.md, plan.md, research.md, data-model.md, quickstart.md, contracts/*, tasks.md — на русском; идентификаторы и код — на английском |
| II. Зелёные сборки и тесты | ✅ | План включает верификацию: тесты каждого агента в новом репо, `go test ./...` в `server/` после удаления `agents/`, сборка образов. Критерий приёмки фичи — все проверки зелёные |
| III. Codegen-дисциплина | ✅ | Не затрагивается: новых codegen-ресурсов нет; `make codegen*` не запускается |
| IV. Секреты только через pkg/secrets | ✅ | Docker Hub push-токен — только в GitHub Secrets репозиториев; `AGENT_SHARED_SECRET` остаётся env-переменной стендов и не коммитится; в код и скрипты переезда секреты не попадают |
| V. Коммиты по CONTRIBUTING.md | ✅ | Задачи переезда включают коммиты с сообщениями по гайду; сами артефакты spec-kit коммитятся отдельно |
| VI. UI-конвенции Vue 3 | ✅ | Не затрагивается |
| VII. Контроль прав и подтверждений | ✅ | Не затрагивается: RBAC-поверхность платформы не меняется (контракт агент↔платформа — HTTP API enroll, без изменений) |
| VIII. AGENTS.md — мастер-источник | ✅ | План включает обязательную задачу: обновить AGENTS.md в том же изменении (разделы «Remote agents», «Stroykontrol skills», «ПТО-агент», ссылки `agents/...` → внешние репозитории + новый раздел «Агенты живут в отдельных репозиториях») |

Нарушений нет. Re-check после Phase 1: новых нарушений не появилось (дизайн артефактов — документация, секреты не затрагиваются, AGENTS.md-обновление остаётся в скоупе).

## Project Structure

### Documentation (this feature)

```text
specs/006-agents-external-repos/
├── plan.md                 # Этот файл
├── research.md             # Phase 0: решения по переезду
├── data-model.md           # Phase 1: сущности инфраструктуры
├── quickstart.md           # Phase 1: сценарии верификации
├── contracts/
│   ├── agent-repository.md # Контракт устройства репозитория агента
│   └── sdk-module.md       # Контракт SDK-модуля и версионирования
├── checklists/
│   └── requirements.md     # Из speckit-specify
└── spec.md
```

### Source Code (repository root)

```text
# Монорепа lowcode ПОСЛЕ переезда (агенты удалены)
server/                  # без изменений сборки; единственная правка — тест stroykontrol skills
client3/                 # без изменений
docker-conf/             # test14: context ../../agents/syslog → образ pnp-syslog:${VERSION}
docs/
│   └── agents/
│       └── compatibility.md   # Минимально требуемые версии агентов (новый)
└── AGENTS.md            # разделы про agents/ переписаны на внешние репозитории

# Новые репозитории на GitHub (по одному на агента, имя = образ)
pnp-agent-sdk/           # бывший agents/sdk; module github.com/madnikulin50/pnp-agent-sdk
├── Makefile.inc         # общая сборочная логика (шаблон для агентов)
└── .github/workflows/   # эталонный пайплайн (test + tag release)
pnp-backup/              # бывший agents/backup + agents/backup/compose + Makefile.inc (копия)
pnp-backup-verify/       # бывший agents/backup-verify
pnp-cmdb/                # бывший agents/cmdb
pnp-invest/              # бывший agents/invest
pnp-pto/                 # бывший agents/pto
pnp-stroykontrol/        # бывший agents/stroykontrol + skills/ + mint-token.sh
pnp-checkkit/            # бывший agents/checkkit
pnp-calc-evm/            # бывший agents/services/calc-evm
pnp-scan-cidr/           # бывший agents/services/scan-cidr
pnp-syslog/              # бывший agents/syslog (Rust; CI — cargo test + docker build)
pnp-compose-dspm/        # compose-only: agents/dspm/compose + discover.mjs/minio.mjs/smb.mjs
pnp-compose-faris/       # compose-only: agents/faris/compose
```

Устройство каждого репозитория агента (детали — в `contracts/agent-repository.md`):

```text
pnp-<agent>/
├── main.go / src/       # код агента (содержимое бывшего agents/<agent>/, корень переносится в корень)
├── go.mod               # module github.com/madnikulin50/pnp-<agent>; require pnp-agent-sdk vX.Y.Z (без replace)
├── Dockerfile
├── Makefile             # копия шаблона из sdk-репо (build/test/ddebug/drelease/dpush)
├── docker-compose.yml   # локальный подъём агента (только если был; backup — с MinIO)
├── compose/             # провижининг платформы (apply.mjs, поля, страницы, цепочки)
├── skills/              # только stroykontrol
├── README.md            # как собрать, запустить, прогнать тесты (FR-003)
└── .github/workflows/
    ├── test.yml         # PR/push: go test ./... или cargo test
    └── release.yml      # push tag v*: сборка linux/amd64 + docker build/push pnp-<agent>:<tag>
```

**Structure Decision**: вариант «репозиторий на каждого агента + отдельный SDK» (решение FR-005=A). Монорепа платформы остаётся без `agents/`; compose-only пакеты (dspm, faris) получают репозитории без образного CI (проверка `node --check` + dry-run apply против стенда вручную). Общий `agents/docker-compose.yml` не переезжает целиком — локальные compose-файлы живут в тех репозиториях агентов, которым они нужны (backup — с MinIO), что зафиксировано в research.md D-6.

## Complexity Tracking

> Конституция не нарушена — секция не требуется.

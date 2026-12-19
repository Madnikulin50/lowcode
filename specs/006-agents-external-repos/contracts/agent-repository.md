# Contract: Репозиторий агента

**Фича**: specs/006-agents-external-repos | **Дата**: 2026-12-18
**Кому обязателен**: каждому репозиторию `pnp-<agent>` и `pnp-compose-*`; проверяется на этапе ревью переезда и CI.

Этот документ — контракт устройства выделенного репозитория агента. Любой новый агент создаётся по этому же контракту.

## 1. Идентификация

| Поле | Правило |
|------|---------|
| Имя репозитория | `pnp-<agent>` (образные агенты) / `pnp-compose-<name>` (пакеты провижининга без кода); совпадает с именем образа для образных агентов |
| Имя модуля (Go) | `github.com/madnikulin50/pnp-<agent>` |
| Имя образа | `docker.io/madnikulin50/pnp-<agent>` — меняется только через отдельное решение, breaking для стендов |
| Теги релизов | `vMAJOR.MINOR.PATCH`, semver; образ публикуется как `<image>:<MAJOR.MINOR.PATCH>` и `<image>:latest` |

## 2. Обязательный состав (layout)

```text
pnp-<agent>/
├── main.go | src/            # исходники (корень = бывший agents/<agent>/)
├── go.mod, go.sum            # Go-агенты: require github.com/madnikulin50/pnp-agent-sdk vX.Y.Z, replace запрещены
│                             #   (проверяется CI); rust: Cargo.toml, Cargo.lock
├── Dockerfile                # образные агенты; compose-package без Dockerfile
├── Makefile                  # include Makefile.inc; цели build/build-linux/test/ddebug/drelease/dpush
├── Makefile.inc              # копия эталона из pnp-agent-sdk (локальная, не скачивается)
├── README.md                 # разделы: что делает агент, как собрать, как запустить тесты,
│                             #   как запустить локально (docker compose), как выпустить релиз
├── docker-compose.yml        # если был в монорепе (backup — обязательно, с MinIO)
├── compose/                  # провижининг платформы (apply.mjs, fields/pages/chains, seed.mjs) — если был
├── skills/                   # только stroykontrol
├── .github/workflows/test.yml     # PR + push main
└── .github/workflows/release.yml  # push tag v* (только образные агенты)
```

Запрещено в репозитории: `replace`-директивы в закоммиченном go.mod, секреты и токены (только имена env-переменных), ссылки на `../lowcode` или любые пути монорепы, закоммиченные бинарные артефакты сборки (`bin/` в `.gitignore`).

## 3. CI-контракт

**test.yml** (на каждый PR и push в main):

- Go-агент: `go build ./...`, `go test ./...`, проверка `! grep -q replace go.mod` (замен на локальные пути).
- Rust-агент (syslog): `cargo test` (toolchain stable; cmake доступен в runner).
- compose-package: `node --check` по всем `*.mjs` и наличие `applied.json` (признак, что пакет применялся против стенда).

**release.yml** (push тега `v*`; только образные агенты):

1. Версия берётся из имени тега (без `v`) — не из константы в Makefile.
2. `make build-linux` → `docker build` → `docker push <image>:<version>` и `:latest`.
3. Авторизация в registry — GitHub Secrets `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN`; секреты не логируются.
4. Сборка и пуш не должны требовать ничего вне репозитория (ни клонов соседних проектов, ни монорепы).

**SLA (SC-002)**: от пуша тега до опубликованного образа ≤ 30 минут на стандартном runner.

## 4. Контракт релиза

- Релиз выполняется созданием тега в репозитории агента; действий в других репозиториях не требуется (FR-004).
- Если релиз агента требует новой возможности SDK: сначала релиз SDK (`pnp-agent-sdk`), затем бамп `require` в агенте, затем релиз агента (см. `sdk-module.md`).
- Стенды (`docker-conf/test*`) потребляют только опубликованные образы: обновление агента = смена тега в `.env`/compose стенда.

## 5. Минимальная документация в README

README агента обязан позволять человеку, не знакомому с монорепой, за ≤15 минут (SC-001): установить тулчейн, выполнить `make test`, собрать образ (`make ddebug`), запустить агента локально (`docker compose up`) и подключить его к указанному стенду платформы (токен/env — по именам переменных, без значений).

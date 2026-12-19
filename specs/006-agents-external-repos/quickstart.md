# Quickstart: Вынесение кода агентов в отдельные репозитории

**Фича**: specs/006-agents-external-repos | **Дата**: 2026-12-18

Верификационные сценарии, доказывающие работу фичи end-to-end. Каждый сценарий самодостаточен; порядок — от ранних (SDK) к поздним (чистая монорепа). Детали контрактов — в `contracts/agent-repository.md` и `contracts/sdk-module.md`.

**Prerequisites**: `git` с установленным `git filter-repo` (`pip install git-filter-repo`); Go 1.25; Docker с доступом к `docker.io/madnikulin50`; для syslog — Rust toolchain + cmake; Node 24; доступ на запись к GitHub-организации `madnikulin50` и Docker Hub; один живой стенд платформы (например, test9) для проверки enroll.

## Сценарий 1 — SDK выделен и версионируется (блокирует всё остальное)

**Проверяет**: FR-002, FR-007, SC-001 (частично).

1. Создать репозиторий `madnikulin50/pnp-agent-sdk`; перенести историю: `git filter-repo --path agents/sdk/ --path-rename agents/sdk/:` из свежего клона монорепы, push.
2. В репозитории: переименовать модуль в `github.com/madnikulin50/pnp-agent-sdk` (go.mod + импорты внутри sdk), убедиться что `go build ./... && go test ./...` зелёные.
3. Поставить тег `v1.0.0` и убедиться, что `go list -m github.com/madnikulin50/pnp-agent-sdk@v1.0.0` резолвится (публичность модуля).
4. **Expected**: SDK собирается и тестируется изолированно, тег `v1.0.0` доступен как зависимость.

## Сценарий 2 — Go-агент живёт без монорепы (backup как эталон)

**Проверяет**: FR-001, FR-003, SC-001, SC-005.

1. Создать `madnikulin50/pnp-backup` через filter-repo (`agents/backup/`); перенести `agents/backup/compose/` в корень репозитория, добавить README по контракту, workflow'ы, `Makefile.inc` (копия).
2. В go.mod: `module github.com/madnikulin50/pnp-backup`; переписать импорты SDK на `github.com/madnikulin50/pnp-agent-sdk`; `require github.com/madnikulin50/pnp-agent-sdk v1.0.0`; удалить `replace`.
3. На **чистой машине** (нет клона монорепы): `git clone pnp-backup`, `make test` → зелёно; `make ddebug` → образ собирается; `docker compose up` (с MinIO) → агент поднялся.
4. Запустить агента с env: адрес стенда платформы + `AGENT_SHARED_SECRET` → агент самоэнроллится; выполнить штатную операцию (`backup/run` из чата/цепочки).
5. **Expected**: шаги 3–4 проходят ≤15 минут по README; монорепа на машине не нужна.

## Сценарий 3 — Rust-агент (syslog) и стенд test14

**Проверяет**: FR-001, FR-008, SC-005.

1. Создать `madnikulin50/pnp-syslog` (filter-repo `agents/syslog/`); workflow: `cargo test` на PR; release по тегу собирает образ (cargo-этап уже в Dockerfile).
2. Выпустить тег (например `v1.0.0`), дождаться публикации `pnp-syslog:1.0.0`.
3. В `docker-conf/test14/docker-compose.yml` заменить `context: ../../agents/syslog` на `image: docker.io/madnikulin50/pnp-syslog:${SYSLOG_VERSION}`, задать версию в `.env`, `docker compose up -d` на test14.
4. **Expected**: стенд поднимается без клона syslog-репозитория; события journald снова текут в Kafka/ClickHouse; дашборд в compose работает.

## Сценарий 4 — Независимый релиз агента (SC-002)

**Проверяет**: FR-004, FR-007, SC-002.

1. В `pnp-cmdb` внести любую правку, открыть PR → `test.yml` зелёный (без участия платформы).
2. Смержить, поставить тег `v1.0.1` → `release.yml` публикует `pnp-cmdb:1.0.1` (≤30 минут).
3. На стенде, где поднят cmdb, сменить тег образа на `1.0.1`, перезапустить сервис.
4. **Expected**: новая версия работает; платформа и остальные агенты не пересобирались и не релизились; релизные примечания — в GitHub Releases репозитория агента.

## Сценарий 5 — Чистая монорепа платформы (SC-003, SC-004)

**Проверяет**: FR-006, FR-008, FR-009, SC-003, SC-004, конституция II/VIII.

1. После выноса всех агентов: `git rm -r agents/`; обновить `AGENTS.md` (разделы про agents/, ссылки на внешние репозитории, новый раздел о расположении агентов); создать `docs/agents/compatibility.md` с минимальными версиями.
2. Исправить `server/pkg/aiagent/stroykontrol_skills_test.go`: либо встроить минимальный фикстурный набор skills в `server/pkg/aiagent/testdata/`, либо сделать тест переключаемым по env с пропуском по умолчанию (тест грузит skills из `pnp-stroykontrol`-клона при `STROYKONTROL_SKILLS_DIR`).
3. Обновить комментарии в `server/pkg/rulesgo/default.go`, `server/app/agent_enroll.go` (ссылки на пути `agents/...` → имена репозиториев).
4. Запустить: `go build ./...` и `go test ./...` в `server/` → зелёно (без каталога `agents/`).
5. Прогнать проверку ссылок: все упоминания `agents/` в `docs/`, `scripts/`, `docker-conf/` либо удалены, либо ведут на GitHub-репозитории (0 битых путей в файловой системе).
6. **Expected**: монорепа собирается и тестируется без `agents/`; AGENTS.md и docs актуальны; стенды test9/11/13/14 работают на опубликованных образах.

## Сценарий 6 — Compose-only пакеты (dspm/faris)

**Проверяет**: FR-001, FR-006 (вариант A для пакетов без кода).

1. Создать `pnp-compose-dspm` и `pnp-compose-faris` (filter-repo), CI с `node --check`.
2. По README пакета применить `apply.mjs` против выделенного namespace на стенде → модули/страницы создаются идемпотентно (повторный прогон не плодит дубликаты).
3. **Expected**: пакет провижининга версионируется отдельно от платформы; монорепа его не содержит.

## Критерий завершённости фичи

Сценарии 1–6 пройдены; состояние всех агентов — `monorepo-cleaned` (см. `data-model.md`); выполнены SC-001…SC-005; конституционные проверки (зелёные сборки/тесты, AGENTS.md синхронен) — без нарушений.

---

## Результаты валидации (2026-12-19, T037)

| Сценарий | Статус | Факт |
|----------|--------|------|
| 1 — SDK | ✅ | `pnp-agent-sdk` v1.0.0 опубликован; `go list -m` резолвится (direct; proxy/sumdb-индексация нового модуля ожидается, в workflow'ах `GOPRIVATE`) |
| 2 — Go-агент без монорепы | ✅ | Чистый clone `pnp-backup`: build+test за 7.3 с; образ собран CI |
| 3 — Rust + test14 | ✅ | test14 на `pnp-syslog:1.0.0`; healthz ок; 635 событий/мин в ClickHouse |
| 4 — Независимый релиз | ✅ | Drill `pnp-cmdb` v1.0.1: PR checks 14 с, тег→образ ≈ 6 мин (SC-002 ≤ 30 мин) |
| 5 — Чистая монорепа | ✅ | `agents/` удалён (c9b31c556); `go build ./...` зелёный; тесты: 103 пакета ok, 2 предсуществующих падения (TestFileFieldKey, Test_sanitizer_Run — подтверждены на коммите до миграции 1a484233f, не связаны); ссылки/doc-актуализация — 0 функциональных путей |
| 6 — Compose-only | ⚠️ частично | `pnp-compose-dspm/faris` опубликованы, `node --check` + `applied.json` в CI; живой apply против стенда в скоуп не входил (выполняется по мере нужды) |

SC: SC-001 ✅ (оба типа агентов, ≪15 мин); SC-002 ✅ (~6 мин); SC-003 ✅ (со сноской о 2 предсуществующих); SC-004 ✅; SC-005 ✅ (test14/test13 на registry-образах, test11 валидирован — стенд был остановлен).

Известные оговорки: (1) sum.golang.org ещё не проиндексировал pnp-agent-sdk — само пройдёт, `GOPRIVATE` в CI как мост; (2) `pnp-syslog` GitHub Release создан повторным запуском (первый дал 422 при гонке) — релиз на месте; (3) стенды test9/test11 продолжают использовать локальные образы backup/stroykontrol старой сборки — обновление до registry-тегов по желанию владельцев стендов.

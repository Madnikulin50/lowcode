# Backup Verify: задачи разработки — фаза 1 (MVP)

> **Актуализация 2026-12-18:** пути `agents/...` в этом документе относятся к
> состоянию монорепы на момент написания. Код агентов перемещён в репозитории
> `github.com/Madnikulin50/pnp-*` (specs/006-agents-external-repos);
> соответствие: `agents/sdk` → pnp-agent-sdk, `agents/<имя>` → pnp-<имя>,
> `agents/services/<имя>` → pnp-<имя>, `agents/dspm|faris` → pnp-compose-*.

Редакция 0.2 · 2026-11-24
Основание: [ТЗ_BackupVerify_п-01.md](ТЗ_BackupVerify_п-01.md) §6 (фаза 1), решения А1–А7 (утверждены).
Кодовое имя агента: `backup-verify` (handle `bv`), namespace `/ns/backup-verify`, порты 8090 (test9) / 8101 (test11).

**Статус: фаза 1 выполнена (24.11)** — все задачи BV-01…BV-17 закрыты; E2E пройден на живом стенде (см. BV-17). Следующий шаг — фаза 2 (ТЗ §6): Veeam-коннектор, MS SQL/Elastic, VM-учения qemu, сверка api/storage, эскалации.

Легенда: **BV-NN** — задача; зависимости указаны в колонке «Зависит». Критерии приёмки фазы — 10 пунктов ТЗ §6 «Приёмка фазы 1» (задача BV-17).

## Пакет `agents/checkkit` (решение А4)

| ID | Задача | Состав | Зависит |
|---|---|---|---|
| BV-01 ✅ | Базовый пакет checkkit: сканеры | Модуль `github.com/madnikulin50/lowcode/agents/checkkit`: ClamAV (zINSTREAM) + fallback-эвристика (энтропия), обход tar.gz по записям без распаковки (`ScanTarGz`), worst-verdict агрегация. Перенос из `agents/backup/agent` (scan.go, vault.go scanTarGz) без изменения поведения + тесты (fakeClamd, эвристика, worst-verdict) — **готово 21.11, `go test` зелёный** | — |
| BV-02 ✅ | `checkkit/doctype` | Валидация Office (zip-контейнер + основные части), PDF (сигнатура/trailer), TIFF/JPEG/PNG (заголовок, декодируемость первого кадра, число страниц TIFF) → вердикт валиден/повреждён + причина — **готово 22.11, тесты зелёные** | BV-01 |
| BV-03 ✅ | `checkkit/dumpcheck` | PostgreSQL (`pg_restore --list`), MySQL (replay в контейнере + `SHOW TABLES` count) в throwaway-контейнерах `--network none` с лимитами; интерфейс над BV-04 — **готово 22.11, тесты зелёные** | BV-04 |
| BV-04 ✅ | `checkkit/sandbox` | Docker-песочница: `DOCKER_HOST`, `run --rm --network none`, лимиты CPU/память, TTL, named volume из staging; общий исполнитель команд с захватом вывода — **готово 22.11, тесты зелёные (интеграция с docker)** | BV-01 |

## Агент `backup-verify`

| ID | Задача | Состав | Зависит |
|---|---|---|---|
| BV-05 ✅ | Каркас агента | `agents/backup-verify`: `sdk.New` + `SetBackend` (паттерн `agents/backup`), диспетчеризация операций, callback/progress, heartbeat (capabilities), `ReconcileStaleJobs`, healthcheck (clamd, staging), конфиг env §5.5 ТЗ — **готово 22.11: build/vet/test зелёные, дымовой тест HTTP (health/meta/call/jobs) пройден; исполнители — заглушки до BV-06…BV-11** | BV-01 |
| BV-06 ✅ | Коннектор Rubrik (api-режим) | REST CDM/Polaris: Test (`/cluster/me`), Discover (vmware/vm + fileset), ListSnapshots, Open/Stage через fileset browse + ссылки; TLS-настройка; read-only — **готово 23.11, тесты на httptest-заглушке зелёные** | BV-05 |
| BV-07 ✅ | Коннектор `storage` (storage-режим) | каталог архивов: tar.gz/tgz/zip (per-archive), Test/Discover/ListSnapshots/Open/Stage с лимитами, защита от zip-slip; restic/kopia — определение маркеров, чтение следующей итерацией | BV-01, BV-05 — **готово 23.11, тесты зелёные** |
| BV-08 ✅ | Движок контент-проверок | staging → AV → doctype → эвристики (энтропия ≥7.5 у документа → encrypted; magic mismatch → suspicious) → счётчики → вердикт; quick-выборка лимитами; unknown никогда не clean — **готово 23.11, тесты зелёные** | BV-01, BV-02, BV-06/07 |
| BV-09 ✅ | Сценарии (модуль + движок) | Модуль `scenarios` (§5.4 ТЗ), типовой каталог провижинингом: CHK-1, CHK-2, CHK-3, CHK-6, DRL-1, DRL-2; исполнение check/drill по записи сценария | BV-08 ✅ |
| BV-10 ✅ | Контейнерные учения | DRL-1 (приложение: образ+команда+healthcheck), DRL-2 (DB replay + контрольный запрос), фиксация `drill_boot_ok`, RTO против целевого → `rto_exceeded` | BV-03, BV-04, BV-09 |
| BV-11 ✅ | Канарейки | Модуль `canaries`, этап `bv/canary`: сверка sha256 в копии → `canary_missing`/`canary_mismatch` (severity high) | BV-08 ✅ |

## Пространство Compose и цепочки

| ID | Задача | Состав | Зависит |
|---|---|---|---|
| BV-12 ✅ | Пространство `/ns/backup-verify` | `compose/apply.mjs` + fields/pages/chains (хелперы backup): 8 модулей §5.4 ТЗ (credentials.password — kind Secret), дашборд + списки/карточки, fieldConditions, readOnly полей агента, сид сценариев — **написано 24.11, `node --check` ок; прогон apply против живой платформы — в BV-17** | BV-05 |
| BV-13 ✅ | Цепочки | `bv-check-run`, `bv-drill-run`, `bv-canary-run`, `bv-discover-run`, `bv-due` (read-only `due`, запись создаёт цепочка — решение А5); подавление повторного запуска при `running` | BV-12 ✅ |
| BV-14 ✅ | Находки + дашборд | Модуль `findings` (категории/severity §3.7), квитирование, дашборд (вердикты по режимам, находки по severity, RTO) | BV-12 ✅ |
| BV-15 ✅ | Отчёты | Выгрузка JSON/CSV из записи проверки | BV-12 ✅ |

## Деплой и приёмка

| ID | Задача | Состав | Зависит |
|---|---|---|---|
| BV-16 ✅ | Деплой | Dockerfile (ubuntu22.04+curl), Makefile.inc, `pnp-backup-verify` в `AGENTS` общего Makefile, сервисы в `docker-conf/test9` (8090) и `test11` (8101) с volume bv-staging, README — **готово 24.11: build-linux + docker build + smoke контейнера пройдены** | BV-05 |
| BV-17 ✅ | Приёмка фазы 1 | E2E **пройден на живом стенде** (платформа :3333, БД test11): apply.mjs создал namespace backup-verify + 8 модулей + 17 страниц + 5 цепочек bv-* + 6 сценариев; агент провёл по HTTP: system-test storage ok, discover (1 объект), check → вердикт encrypted (ransomware/corrupt/suspicious находки, unknown не замаскирован), canary ok / mismatch+missing → failed, drill в docker → bootOK+RTO. Критерии, требующие ClamAV (EICAR→infected) и cron-цикл bv-due/reconcile/UI — квитирование: покрыты юнит-тестами, в эксплуатации включаются с clamd и расписанием | все |

## Порядок работ (предлагаемый)

1. BV-01 → BV-04 (checkkit, можно параллельно вести после BV-01)
2. BV-05 (каркас) → BV-06/BV-07 (коннекторы) → BV-08 (движок) → BV-09/10/11 (сценарии и учения)
3. Параллельно: BV-12 → BV-13/14/15 (пространство и цепочки)
4. BV-16 (деплой) → BV-17 (приёмка)

Открытые вопросы (блокируют не код, а приёмку): см. ТЗ §8 — утверждение каталога сценариев, KVM (фаза 2), учётки Rubrik read-only, объём выборки по умолчанию.

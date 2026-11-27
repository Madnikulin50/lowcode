# backup-verify

Независимый верификатор резервных копий внешних систем (ИС «Backup Verify»).
ТЗ: `docs/ТЗ_BackupVerify_п-01.md`, задачи фазы 1: `docs/backup-verify-phase1-tasks.md`.

## Статус

Каркас (BV-05): контракт `lowcode.agent.v1`, диспетчеризация операций,
healthcheck инфраструктуры проверок. Исполнители check/drill/canary/discover —
заглушки (BV-06…BV-11), коннекторы не зарегистрированы.

## Операции

| Операция | Режим | Назначение |
|---|---|---|
| `system-test` | sync | доступность системы РК / инфраструктуры проверок |
| `discover` | async | синхронизация объектов защиты и снапшотов |
| `check` | async | контент-проверка копии (АВ, шифровальщики, форматы) |
| `drill` | async | киберучение в песочнице (RTO) |
| `canary` | async | сверка контрольных меток |
| `due` | sync | объекты с подошедшим расписанием (read-only, А5) |

## Запуск

```bash
cd agents/backup-verify
go run . --listen=:8090 --api=http://localhost:3333
curl -sS localhost:8090/health
curl -sS localhost:8090/api/meta
curl -sS -X POST localhost:8090/api/call/system-test -H 'Content-Type: application/json' -d '{}'
```

## Конфигурация (env)

| Переменная | Default | Назначение |
|---|---|---|
| `BV_LISTEN` / `BV_PUBLIC_URL` | `:8090` / `http://localhost:8090` | адрес агента |
| `BV_CORTEZA_API` | `http://localhost:3333` | origin сервера |
| `BV_TOKEN` / `AGENT_SHARED_SECRET` | — | JWT либо enroll-секрет ([agents.md](../../docs/agents.md) §5) |
| `BV_NAMESPACE` | — | ID namespace (fallback) |
| `BV_CLAMAV_ADDR` | — | `tcp://host:3310` / `unix:///path` |
| `BV_SCAN_MAX_MB` | `256` | лимит сканирования на файл |
| `BV_STAGING_DIR` / `BV_STAGING_MAX_GB` | `/tmp/bv` / `50` | staging |
| `BV_QUICK_FILES_LIMIT` / `BV_QUICK_MB_LIMIT` | `500` / `2048` | выборка quick-профиля |
| `BV_CONCURRENCY` | `2` | семафор проверок |
| `BV_SANDBOX_TTL_MIN` | `30` | TTL песочницы |
| `DOCKER_HOST` | — | изолированный docker-хост учений |
| `BV_STORAGE_URI` / `BV_STORAGE_FORMAT` | — / `auto` | каталог с архивами копий для коннектора `storage` (до BV-12 — единственный способ настройки подключений) |
| `BV_RUBRIK_URL` / `BV_RUBRIK_TOKEN` / `BV_RUBRIK_INSECURE` | — | dev-коннектор Rubrik (api-режим); в проде — запись system + vault платформы |

Секреты систем РК — в vault платформы (Secret-поля, решение А2); env
`BV_SECRET_<handle>` — только fallback.

Staging-директория должна быть видна docker-демону (тот же хост или общий
mount) — иначе песочницы учений получат пустой `/d`.

## Порты стендов

test9 — `8090`, test11 — `8101`.

## Демо (локальный стенд платформы :3333, БД test11)

1. Архивы демо-хранилища: `var/bv-demo/root` (чистая `srv-docs.tar.gz` с
   канарейкой `canary/flag.txt` и проблемная `mixed-state.tar.gz`).
2. Пространство и данные: `cd compose && COMPOSE_DSN=…/test11 node apply.mjs`
   (модули/страницы/цепочки) и `node seed-demo.mjs` (2 системы, 3 объекта,
   7 проверок в истории, 7 находок — дашборд и диаграммы сразу живые).
3. Агент поверх демо-хранилища:

   ```bash
   BV_STORAGE_URI=$PWD/../../var/bv-demo/root \
   BV_STAGING_DIR=$PWD/../../var/bv-demo/staging \
   BV_NAMESPACE=<namespaceID из applied.json> \
   go run . --listen=127.0.0.1:8090 --api=http://127.0.0.1:3333
   ```

4. Живые сценарии: `POST /api/call/system-test` `{"connector":"storage"}`;
   `check` по `srv-docs.tar.gz` → вердикт по энтропии/форматам (без clamd —
   `unknown`-часть в статистике, находки по битым/«зашифрованным» файлам),
   по `mixed-state.tar.gz` → `encrypted` + находки; `canary` сверяет
   `canary/flag.txt`; `drill` со сценарием `drl-app-container` поднимает
   alpine-контейнер против снапшота и меряет RTO.

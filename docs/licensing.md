# Лицензирование пространств и агентов — runbook

Runbook вендора и заказчика по офлайн-лицензированию платформы
(`specs/010-namespace-agent-licensing`). Язык — русский, идентификаторы и
команды — английские.

## Что защищает и что нет

Серийный номер `LIC-XXXX-XXXX-XXXX` живёт внутри подписанного вендором
Ed25519-файла `.lic` (строка `LIC1.<kid>.<payloadB64>.<sigB64>`). Лицензия
ограничивает коммерческое использование пространств Compose (квота слотов и
разрешённые `slug`) и, начиная с US2, внешних агентов (`handle` → разрешённые
пространства). Работает полностью офлайн: ни одного исходящего обращения к
вендору.

Не защищает (принятые допущения): root/владелец хоста может пересобрать
бинарник, выставить `LICENSE_MODE=off` с рестартом (аварийный операторский
канал выгрузки данных, фиксируется в логе старта) или перенести том `/data`
вместе с ключами. Защита от случайного переноса БД на другое железо и от
простого копирования файла лицензии, а не от злонамеренного владельца
инфраструктуры.

## Режимы

- `LICENSE_MODE=off` — проверки выключены (дефолт исходной сборки).
- `LICENSE_MODE=warn` — полная оценка, счётчики и аудит нарушений без блокировок.
- `LICENSE_MODE=enforce` — принудительное ограничение (коммерческая поставка).

Коммерческий compose-файл задаёт `enforce`. Переключение — только через env с
перезапуском.

## Вендор: выпуск лицензии

```bash
# 1. Ключи (один раз; приватный ключ не покидает среду вендора)
license-tool keygen --private vendor.pem --public vendor.pub
#    → JSON: kid, publicKeyBase64, vendorPublicKeysB64

# 2. Публичный ключ в сборку сервера
make build LDFLAGS_EXTRA="-X github.com/madnikulin50/lowcode/server/pkg/license.VendorPublicKeysB64=<vendorPublicKeysB64>"

# 3. Код запроса от заказчика (LICREQ1...) → выпуск
license-tool issue \
  --private vendor.pem \
  --request @request.lreq \
  --customer "ООО Заказчик" \
  --days 365 \
  --max-namespaces 3 \
  --namespace-slugs "backup,cmdb" \
  --agent backup=* \
  --out LIC-XXXX.lic --ledger ledger.jsonl
```

Перевыпуск (перенос на другое железо, продление): `license-tool issue
--previous @LIC-XXXX.lic --request @new-request.lreq --days 365 --out
LIC-XXXX-r2.lic`. `revision` растёт автоматически; откат к старой ревизии
отклоняется (`license_revision_rollback`).

## Заказчик: активация

1. Admin → System → Лицензия → вкладка «Активация».
2. Вставить строку токена или выбрать `.lic`-файл; при желании указать
   серийный номер для сверки.
3. «Проверить» (precheck: валидность, конфликты слотов, состояние
   `stateIfActivated`) → «Активировать».
4. При необходимости распределить слоты: вкладка «Слоты пространств».

Bootstrap без UI: положить `.lic` в `LICENSE_FILE` — сервер активирует при
старте (`ActivatedBy=0`, источник `file`).

## Привязка: host vs container

- `host` (рекомендуется) — железо/ВМ; переживает пересоздание контейнера
  сервера. Источник `dmi-product-uuid` предпочтителен; `machine-id` в
  контейнере без монтирования файла с хоста требует `--allow-source-warning`.
- `container` — конкретный экземпляр контейнера/пода; пересоздание требует
  перевыпуска `revision+1`. UI предупреждает об этом до выбора режима.

## Эксплуатация

- Истечение: предупреждение за 30 дней, баннер в compose; после `expiresAt`
  льготный период (`graceHours`, по умолчанию 72 ч), затем блокировка
  бизнес-операций без изменения `Enabled` и данных. Восстановление — активация
  нового файла, слоты и `Enabled` сохраняются.
- Высокий водораздел времени в БД (`system_license_state.last_observed_at`) и
  sidecar `/data/license-state.json` (`LICENSE_STATE_FILE`, права 0600):
  перевод часов назад не «оживляет» истёкшую лицензию; простое восстановление
  старой БД не откатывает ревизию молча.
- Права RBAC: `corteza::system:license-state/*` — `read`, `activate`, `assign`.
  Управление лицензией доступно только интерактивному пользователю
  (service-токен агента получает `license_interactive_user_required`).
- Аварийная выгрузка данных при истёкшей лицензии: `LICENSE_MODE=off` +
  рестарт (операторский режим; вернуть `enforce` после выгрузки).

## Живой E2E прогон (T079, 2026-12-31, изолированный стенд lowcode-lic-e2e)

Проверено на реальном сервере (postgres, enforce-режим, Ed25519-ключи вендора):

- **SC-001**: выпуск лицензии license-tool ≤ 1 с (от запроса `LICREQ1` до
  подписанного `LIC1`, 694 байта).
- **SC-003/SC-004**: активация переживает пересоздание контейнера (проверено на
  5 редеплоях); ревизии 1→2→3 одного serial, история активаций растёт по строке
  на ревизию, активна всегда одна; слоты сохраняются.
- **SC-005**: лицензированное пространство — 200, нелицензированное — настоящий
  HTTP 403 `namespace_not_licensed` (middleware); квота 2/2 — HTTP 409
  `namespace_quota_exceeded` с `meta.code` (captureSmallJSON переписывает
  ответ `api.Send`); ручное снятие/назначение слота синхронно меняет доступ
  (FR-042, без рестарта).
- **Привязка**: подмена `/etc/machine-id` → в течение ≤5 мин (кэш перечитывания
  источника) состояние `binding_unavailable` (невалидное значение) — бизнес-операции
  403 без льготы, активации отклоняются; восстановление файла → автоматический
  возврат в `valid` за тот же интервал, перевыпуск не нужен (то же железо).
- **Найдено и исправлено по результатам прогона**: int4-переполнение ID-колонок
  license-таблиц (`dal=number` → `ref:/userref` + upgrade-fix
  `fix_2026_12_31_widenLicenseTablesIdColumns`); прод-классификация путей
  middleware (`apiRelativeNamespacePath` — `/api/compose/...` префикс); потеря
  `meta.code` в `api.Send` (`writeHttpJSON` pkg/errors извлекает код лицензионной
  ошибки до Safe/mask-пересборки); отсутствие `CanReadLicense` в compose
  accessControl (ручной файл `access_control_license.go`); синхронный
  `ReloadSnapshot` в `SetNamespaceSlot`.
- **Оперативные заметки стенда**: REST API не принимает session-cookie (только
  Bearer JWT; токен — через OAuth2 authorization_code флоу `/auth/oauth2/default-client`);
  в образах с cgroup v2 `container-cgroup-id` недоступен (`binding_source_unavailable`)
  — использовать `host/machine-id` + `-allow-source-warning`; machine-id контейнера
  живёт в слое образа (контейнеры одного образа делят отпечаток).

## Дорожная карта этапов US2/US3

US2 (платформенные проверки агентов) и US3 (permit на стороне агентов,
`AGENT_LICENSE_REQUIRED`, `X-License-Lease`) реализованы (specs/010-namespace-
agent-licensing/plan.md, контракты `contracts/agent-permit.md`); релизный пакет
US3 опубликован 2027-01-01 (см. «Проверка permit на агентах (этап US3)» ниже и
`docs/agents/compatibility.md`). На этапе US1 гранты `agents` в токене не
проверяются при операциях пространств.

## Лицензирование вызовов агентов (этап US2)

Платформа проверяет гранты `agents` подписанной лицензии (`handle` → разрешённые
`slug` либо `["*"]`) и адрес назначения по реестру известных endpoint'ов во всех
штатных путях вызова: узлы `service.call` и типизированные узлы цепочек, обычный
`http`-узел на известный адрес агента (включая GET-алиасы старта), удалённые
ИИ-инструменты и их каталог, удалённые skills (фильтр владельца на каждый вызов),
живой каталог узлов палитры и адресный прокси ПТО (`/compose/pto/*`). При отказе
лицензии к агенту не уходит ни одного байта (проверено счётчиками в тестах).

Платформа подписывает краткоживущий permit (`X-License-Lease`, `LICLEASE1`,
HMAC-SHA256, TTL 120 с, одноразовый `jti`, привязка к методу/пути/телу или
потоковому режиму/пространству) и ставит его на каждый HTTP-вызов известному
адресу агента — **в том числе в режимах `off`/`warn`**, чтобы агентов можно
было перевести на `AGENT_LICENSE_REQUIRED=true` до включения `enforce` без
разрыва штатных вызовов. Ключ подписи: `LICENSE_LEASE_SECRET` или
`AGENT_SHARED_SECRET` (деривация HMAC-SHA256, contracts/agent-permit.md §1).

Диагностика: Admin → System → Лицензия → вкладка «Агенты» (гранты, endpoint'ы,
поддержка permit из `/meta`, кнопка probe → `POST /license/agents/probe-lease`).
Диагностические маршруты агентов (`/health`, `/meta`, `GET /jobs/{id}`, статусы)
permit не требуют и лицензией агента не блокируются; новые запуски, загрузки и
скачивания результатов — защищённые операции.

Раздел permit на самих агентах (`AGENT_LICENSE_REQUIRED`, middleware SDK) —
этап US3 (contracts/agent-permit.md §4, §6) — **реализован и опубликован**.

## Проверка permit на агентах (этап US3)

SDK `pnp-agent-sdk` получил `license_lease.go`: middleware `RequireLicenseLease`
(порядок проверок — заголовок ровно один, формат/подпись HMAC, схема, срок с
допуском 30 с, handle, метод и `EscapedPath`, согласованность `namespaceID`
query/body/claim, SHA-256 тела для non-stream с восстановлением `r.Body`,
одноразовость `jti` последней — anti-poisoning), `MountLicenseLeaseProbe`
(`POST /license-lease/verify` с ForceVerify: 200 `{"ok":true}` / 403 с reason /
503 без секрета), `ValidateLicenseLeaseEnv` fail-fast, `APIError` с разбором
конверта `{"error":...}` на HTTP 200 (лицензионные отказы записей платформы
теперь доходят до агента как типизированные коды).

Кастомные роутеры: `pnp-cmdb` (scan/delete/ensure + probe), `pnp-invest`
(10 POST + probe + fail-fast в main), `pnp-pto` (7 маршрутов включая GET ВОР
и files/*, worker-results и status открыты, probe на корневом роутере).
SDK-only агенты (calc-evm, scan-cidr, backup) защищены штатным `mountAPI` SDK.

Релизы (2027-01-01): `pnp-agent-sdk v1.1.0` (GitHub Release, `go get`-абелен)
и образы агентов `madnikulin50/pnp-{backup,cmdb,invest,pto,calc-evm,scan-cidr}:1.1.0`
в Docker Hub — проверены workflow CI и `docker manifest inspect`. Фактические
теги и правила совместимости — в `docs/agents/compatibility.md`. Режим
`AGENT_LICENSE_REQUIRED=true` (коммерческий профиль) включается оператором
только на образах >= 1.1.0 с совпадающим секретом; на дефолтном профиле
(permit не обязателен) продолжают работать прежние версии агентов.

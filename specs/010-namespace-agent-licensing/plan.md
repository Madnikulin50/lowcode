# Implementation Plan: Лицензирование пространств и агентов по серийным номерам с привязкой к железу или контейнеру

**Branch**: `010-namespace-agent-licensing` (логическое имя фичи; git-ветка хуками не создавалась — в `.specify/extensions.yml` `hooks: {}`, рабочая ветка репозитория не переключалась) | **Date**: 2026-12-19 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/010-namespace-agent-licensing/spec.md`

## Summary

Проектируется и вводится простая, работающая полностью офлайн схема коммерческого
лицензирования **пространств Compose** и **внешних HTTP-агентов** (`lowcode.agent.v1`
и совместимые продуктовые HTTP API). Серийный номер (`LIC-XXXX-XXXX-XXXX`) — читаемый
идентификатор покупки внутри криптографически подписанного вендором лицензионного
файла/строки `LIC1.<kid>.<payloadB64>.<sigB64>` на **Ed25519** (только стандартная
библиотека Go). Сервер хранит публичные ключи вендора, вшитые при сборке через
`VendorPublicKeysB64` (`-ldflags -X`), и никогда не принимает публичный ключ через
окружение процесса. Приватный ключ вендора существует только у вендора (PKCS#8 PEM
`0600`) и обслуживается отдельным CLI `server/cmd/license-tool`.

Привязка выбирается в токене явно как пара `(mode, source, hash)`:
- `host` — оборудование/виртуальная машина (рекомендуемый источник
  `dmi-product-uuid`; также явные `machine-id` и `dbus-machine-id` с предупреждением,
  если файл не смонтирован с хоста в контейнер). Переживает пересоздание контейнера
  сервера (`up -d`) на том же хосте, но не перенос БД/томов на другое железо;
- `container` — строго конкретный экземпляр контейнера/пода (`container-cgroup-id`,
  `pod-uid` или явный `container-id-env`). Пересоздание контейнера меняет отпечаток
  и требует перевыпуска `revision + 1` с `--previous` в вендорском CLI (без потери
  слотов); это ограничение явно предупреждается в UI до выбора режима.

Хеш отпечатка — SHA-256 с доменным разделителем `0x00` от нормализованного
значения выбранного источника; проверка читает **строго** `source` из токена без
скрытого fallback на другой источник, сравнение — constant-time (`hmac.Equal`).

Ограничения пространств задаются квотой слотов (`maxNamespaces` или безлимит) и
необязательным списком разрешённых `slug`. Резервы хранятся в отдельной таблице
`system_license_namespaces` с уникальными ключами `SlotKey` (`"s:<i>"` при конечном
лимите, `"u:<rowID>"` при безлимите) и транзакционной сериализацией через `UPDATE`
singleton-строки `system_license_state` первым оператором `store.Tx` до любых
`SELECT`. Резервы **никогда** не изменяют флаг `Namespace.Enabled` и не удаляются
при истечении лицензии; данные не удаляются никогда. Перевыпуск с тем же
`licenseId`/`serial` требует строго большую `revision` (анти-откат с опорой на
неизменяемую историю в БД + sidecar JSON высокого водораздела в `/data`), а простой
перевод часов назад блокируется монотонным внутренним временем с сохранённым
высоким водоразделом и окном подтверждения скачков вперёд.

Ограничения агентов задаются картой `agents: { handle → разрешённые slug пространств или ["*"] }`
и проверяются на сервере по **каноническому handle реестра и нормализованному адресу
назначения** (защита от подмены `service` или `url` override), во всех путях:
узлы цепочек `service.call`, типизированные узлы и **обычные `http` узлы на известные
адреса агентов** (включая алиас `/scan` встроенной CMDB цепочки), удалённые
ИИ-инструменты `aiagent`, удалённые skills агентов (проверка владельца при каждом
`ListSkills`/`GetSkill`), адресный прокси ПТО и живой каталог узлов/discovery.
Диагностическое чтение статуса задач не блокируется; новые запуски и бизнес-
результаты блокируются, уже запущенные задачи не убиваются принудительно, Kafka
ingest на нелицензированном пространстве переходит в паузу без DLQ, коммитов и
расхода попыток.

Дополнительно (P3) агенты на обновлённом `pnp-agent-sdk` и кастомные роутеры при
включённом `AGENT_LICENSE_REQUIRED=true` проверяют **одноразовое краткоживущее
разрешение вызова** в заголовке `X-License-Lease` (`LICLEASE1`, HMAC-SHA256 из
производного ключа существующего `AGENT_SHARED_SECRET` или отдельного
`LICENSE_LEASE_SECRET`, TTL 120 с, допуск 30 с): подпись привязана к `handle`,
методу, фактическому `EscapedPath()`, `namespaceID`, SHA-256 тела (для потоков
свыше 8 МиБ — к одноразовому `jti` и маршруту без буферизации файла), а `jti`
проверяется на повтор **после** всех остальных проверок (anti-poisoning). Это
закрывает прямой `curl` к операции агента из внутренней сети, включая прямое
скачивание ВОР ПТО и алиасы. Контракт `/agents/enroll` и JSON тел операций не
меняются, старые агенты с выключенным флагом продолжают работать.

### Этапность поставки и зависимости (сводка для будущего `tasks.md`)

Реализация разбивается на три независимо проверяемых поставки по историям спеки.
Каждая завершается зелёными затронутыми проверками; платформа при этом сохраняет
обратную совместимость со старыми агентами на каждом шаге.

| Этап | Состав (истории спеки) | Внешние зависимости / релизы | Независимая ценность и проверка |
|------|------------------------|------------------------------|--------------------------------|
| **Этап 0 — Фундамент данных и ядро пакета** (общая база P1) | `pkg/license` типы `Claims`, валидация, токены Ed25519, отпечатки/нормализация источников, `Clock` с монотонным high-water, `CodeError`/`WriteHTTPError`/`HTTPStatusForError`; codegen def 3 ресурсов + `License*` structs/Filter + `make codegen` + ручные RDBMS адаптеры; копия `contracts/test-vectors.json` в `server/pkg/license/testdata/license_contract_vectors.json` | Нет внешних репозиториев и сетевых сервисов; новых Go-зависимостей нет (`google/uuid` уже в vendor) | Тесты векторов, схемы, источников ФС на `t.TempDir()`, часов и `make codegen` без посторонних файлов; полный проход компиляции `store.Storer` через ручные адаптеры |
| **Этап 1 — US1 (P1): Лицензирование пространств MVP** | Вендорский CLI `cmd/license-tool`; `system/service/license.go` (активации, ревизии, транзакции слотов `SlotKey` + `LockLicenseState`, precheck, sidecar, actionlog, RBAC + interactive user, фоновый цикл, `LICENSE_FILE`); `system/rest/license.go` + router; сервисные guards пространств + исправление `svc.store`→`s` в затронутых TX `namespace.go` + хук `updater` + фильтр `namespace.Find`; HTTP middleware пространств (`pkg/license/httpmiddleware.go`) в `compose/rest` и `anomaly/rest`; пауза Kafka по лицензии; страница лицензирования Admin (overview/activate/slots/history), баннер и экран блокировки в Compose, методы `license*` в `lib/js` (`system.ts`, `compose.ts`), локали `system.license`/`license` (ru+en и `server/pkg/locale/src`); unit/integration/REST/race тесты | Только монорепа. Сборка серверного бинарника для стенда с `LDFLAGS_EXTRA` (публичный ключ вендора); `lib/js` `yarn build:dev` и `yarn test`, оба webapp `yarn build` | **Продаваемый самостоятельный продукт — лицензирование пространств**: активация по `.lic` без интернета на конкретном сервере/контейнере, квоты, слоты, срок/льгота, перенос на новое железо `revision+1`, сохранность `Enabled`/данных. Проверяется сценариями `quickstart.md` разделов 1–4 (P1 части E2E-1..E2E-3, RBAC из E2E-5) |
| **Этап 2 — US2 (P2): Лицензирование внешних агентов через платформу** | Реестр известных адресов через provider (без импорта `aiagent` в `pkg/license`), URL нормализация/longest-prefix/ambiguity, `CheckAgentOperation`; `rulesgo`: `ExecutionContext.ChainNamespaceID`, проверка цепочки в `Engine.Run`, `componentExecutor`, `httpExecutor`, CRUD pre-check; `aiagent`: фильтр `refreshRemotes` + мгновенное удаление нелицензированных китов на пересчёте прав и фоновое добавление разрешённых, проверка внутри `callRemote`, owner-aware проверки `ListSkills`/`GetSkill`, фильтр `fetchLiveAgentNodeTypes`; прокси ПТО (внешний guard по `namespaceID` + `ReverseProxy.Transport` после `Director`); `pkg/license/lease.go` (HMAC выпуск `IssueLease`, `DeriveLeaseKey`, тест-векторы) и подстановка `X-License-Lease` на всех платформенных HTTP-вызовах агентов **уже на этом этапе**; серверный `POST /system/license/agents/probe-lease` (SSRF-защита по реестру) и `GET /system/license/agents`; вкладка «Агенты» и бейджи в Admin UI; UI-блоки ПТО передают `namespaceID`; тесты `0` сетевых запросов до заблокированного агента | Платформа по-прежнему **не импортирует** `pnp-agent-sdk`. Заголовок `X-License-Lease` — добавочный, старые агенты игнорируют его; проверяется тестом совместимости | После активации лицензии с грантами `agents` нелицензированные агенты/пространства и URL override блокируются во всех платформенных точках; probe показывает `unsupported`/`unknown` для старых агентов. На этапе 2 на агентах ещё выключен `AGENT_LICENSE_REQUIRED` — их прямые сетевые вызовы описаны как известная граница до этапа 3. Сценарии `quickstart.md` E2E (платформенные части агентов) |
| **Этап 3 — US3 (P3): Проверка разрешений на агентах и коммерческий профиль поставки** | (a) Внешний `pnp-agent-sdk`: `license_lease.go` (verifier state + `RequireLicenseLease`, `LeaseOptionsFromEnv`, `ValidateLicenseLeaseEnv`, `MountLicenseLeaseProbe`, `Meta` поля), автоматическая обёртка `POST /jobs`, `POST /call/{op}`, всех `Alias` с `operation != ""` и probe в `mountAPI`, правка `Client.Request` (`APIError` + разбор `error` на HTTP 200), тесты + `-race` → мерж PR → **semver тег** (планируется `v1.1.0`, фактический свободный minor); (b) Внешние кастомные роутеры: `pnp-cmdb` (3 маршрута + probe), `pnp-invest` (10 POST + probe + `main.go` fail-fast), `pnp-pto` (8 маршрутов включая GET ВОР/файлы + probe + `main.go` fail-fast) — каждый получает `require` на опубликованный тег SDK без `replace` и выпускает свой тег/образ по CI; при необходимости бамп SDK и новые образы SDK-only агентов (`pnp-backup`, `pnp-calc-evm`, `pnp-scan-cidr` и др.); (c) Монорепа: `docs/agents/compatibility.md` с **фактическими** опубликованными версиями для режима `AGENT_LICENSE_REQUIRED=true`, `docs/agents.md` (заголовок permit, env, middleware для custom роутеров), новый `docs/licensing.md` (runbook вендора и эксплуатации: keygen, выпуск, rebind, ротация `kid`, бэкапы, rollout `off → warn → enforce`), коммерческий профиль поставки compose (значения `LICENSE_MODE`/`AGENT_LICENSE_REQUIRED` документированы в runbook; изменения `docker-conf/test*` общих стендов — только явно согласованные и без смены потребляемых неопубликованных образов), полный `quickstart.md` E2E-1..E2E-5 на опубликованных образах | Порядок строго последовательный: сначала опубликован тег SDK → затем PR/теги и образы агентов на этом теге → затем фиксация фактических версий в `compatibility.md` и включение в коммерческом compose. Включение на стенде — безопасное окно `warn` + проверка probe `ok` до `AGENT_LICENSE_REQUIRED=true` и `enforce` | Прямой вызов операций (и защищённых бизнес-GET ПТО) без permit/с изменённым телом/с повторным `jti` получает HTTP 403 от самого агента (0 вызовов бизнес-обработчика), штатные вызовы платформы проходят, старые агенты с выключенным флагом не сломаны; `compatibility.md`, `docs/agents.md` и корневой `AGENTS.md` обновлены в том же цикле изменений |

Обновление корневого **`AGENTS.md`** (конституция VIII) планируется одним
целевым разделом в этапе, где появляется соответствующее поведение (сводное
описание лицензирования платформы — на этапе 1, раздел permit/совместимости и
фактические версии — дополняется на этапе 3 в том же PR), а не откладывается
на «потом» вне коммита.

## Technical Context

**Language/Version**: Go `1.26.0` (по `server/go.mod`; доступный тулчейн среды `go1.27.5`, сборка в режиме vendor — `server/vendor` существует и обязателен); TypeScript в `client3/lib/js` (Node 24, `yarn`); Vue 3 `<script setup>` + Vite + Bootstrap 5 native в `client3/web/admin` и `client3/web/compose`; Go внешних агентов — модуль `github.com/madnikulin50/pnp-agent-sdk` (версии `v1.x`), `pnp-invest` и `pnp-pto` — Go `chi` роутеры; Rust `pnp-syslog` в коде этой фичи не меняется (закрывается паузой Kafka/лицензией пространства приёма данных).

**Primary Dependencies**:
- только уже присутствующие в проекте библиотеки и стандартная библиотека Go:
  `crypto/ed25519`, `crypto/hmac`, `crypto/sha256`, `crypto/rand`, `crypto/x509`,
  `encoding/pem`, `encoding/base64`, `encoding/json`, `hmac.Equal`,
  `net/http`, `httputil.ReverseProxy`; `github.com/google/uuid v1.6.0` (уже в `go.mod`
  и vendor) для UUID; `github.com/go-chi/chi/v5` (уже в vendor) для URL параметров
  middleware; существующие `store`, `pkg/errors` (только для стандартного
  RBAC-ответа), `pkg/rbac`, `pkg/auth`, `pkg/actionlog`, `pkg/handle` (только
  проверка slug, с явной проверкой непустоты), `aiagent` (из `system/service` для
  bridge провайдера адресов и каталога).
- **Новых внешних зависимостей в `server/go.mod` не добавляется**, `go.mod` агентов
  меняется только штатным bump `require .../pnp-agent-sdk` на опубликованный
  semver-тег без `replace`.
- Внешние JS-зависимости не добавляются: используются уже подключённые в пакетах
  `vue`, `vue-i18n`, Bootstrap 5 (`bootstrap`), axios (внутри `lib/js`) и тестовый
  раннер пакета `lib/js`.

**Storage**:
- primary store платформы через существующий `store.Storer` (RDBMS: PostgreSQL на
  стендах, MySQL-совместимый диалект поддерживается через те же уникальные индексы и
  блокировку singleton строки, SQLite in-memory/file в unit-тестах сервиса) — три
  новые таблицы `system_license_activations` (неизменяемая история токенов),
  `system_license_state` (singleton `id=1`: активная ссылка и `last_observed_at`),
  `system_license_namespaces` (активные резервы `namespace_id` и `slot_key`).
- локальный sidecar файл высокого водораздела `/data/license-state.json` (или путь
  `LICENSE_STATE_FILE`), права `0600`, атомарная запись `tmp → fsync → rename`;
  хранит только временные отметки, `licenseRef` и `maxRevision` — не секреты.
- in-memory неизменяемый `Snapshot` под `atomic.Pointer` (быстрые проверки без БД
  и ФС на запрос) и in-memory `seenJTI` кэш одноразовости в процессе агента.
- приватные ключи вендора — только внешний файл PKCS#8 PEM `0600` на стороне
  вендора/CI подписи (никогда на сервере, в БД, в Docker image или репозитории).

**Testing**:
- Go stdlib `go test` + `go test -race` (unit пакета `pkg/license` на тест-векторах,
  фейковой ФС и фейковых часах; сервисные тесты на SQLite in-memory store по образцу
  `vault_test.go` — с `id.Init(cli.Context())` и настройкой RBAC в тестах, где
  требуется; тесты `system/rest` и middleware через `httptest` + реальный `chi`
  router; тесты `rulesgo`/`aiagent` с `httptest.Server` агента со счётчиком входящих
  запросов; подмена `newKafkaMessageReader` для тестов паузы Kafka без брокера).
- JS unit-тесты в `client3/lib/js` через существующий `yarn test` (кастомный axios
  `adapter` в `extra` проверяет URL, поля `data` и нормализацию ошибок HTTP 200/4xx).
- Во внешнем `pnp-agent-sdk` — `go test ./...` и `go test -race .` в его собственном
  CI на скопированной локальной копии `testdata/license_contract_vectors.json`
  (без обращения к соседним каталогам в CI).
- В монорепе обязательные гейты: `go test ./...` в `server/` (конституция II),
  `yarn build:dev && yarn test` в `client3/lib/js`, `yarn build` в
  `client3/web/admin` и `client3/web/compose`; `lib/vue` кодом фичи не меняется
  (если при реализации всё же потребуется правка `lib/vue` — тогда обязательны и её
  `yarn build:dev` и `yarn test` по принципу II). После `make codegen` —
  обязательная проверка `git status` на отсутствие посторонних файлов; `make codegen-legacy`
  не запускается.
- Живая верификация: изолированный Docker compose project (своя PostgreSQL и свои
  volumes, порт на `127.0.0.1`) и живой браузерный проход UI/i18n по
  `quickstart.md` (chrome-devtools MCP или эквивалентный реальный браузер).

**Target Platform**: Linux сервер платформы в контейнере Docker / на хосте (amd64; чтение DMI/sysfs, `/proc/self/cgroup`, `machine-id`), браузерные SPA admin и compose; агенты — Linux контейнеры в Docker/Kubernetes.

**Project Type**: full-stack серверная платформа (Go web service + административный
SPA + compose SPA + CLI вендора) с контрактными изменениями во внешних репозиториях
агентов по их независимым semver/релизным циклам (монорепа остаётся сборочно
независимой от исходников агентов).

**Performance Goals**:
- горячая проверка пространства/агента по снимку в памяти: `< 1 мс` p95 и без I/O БД,
  ФС и сети (измеряется `Benchmark*` проверки; SC-009);
- повторная проверка подписи активного токена при пересчёте снимка — единицы
  миллисекунд (Ed25519 verify ~микросекунды–десятки микросекунд на проверку), вне
  горячего пути запросов записей;
- выпуск HMAC permit на HTTP-вызов — микросекунды (`HMAC-SHA256` по ~200 байтам),
  добавление query/заголовка O(1), не читает потоковое тело в память; проверка permit
  на агенте для непотоковых JSON тел — `< 0.5 мс` сверх уже существующего чтения тела
  обработчиком (SHA-256 сравнивается до вызова handler), для потоковых файлов — O(1)
  без чтения `r.Body` middleware;
- полный офлайн-цикл выдачи/активации — `< 5 минут` оператора (SC-001); обновление
  снимка в памяти в том же процессе — синхронно до HTTP-ответа мутации (0 с окна
  рассинхрона для проверок); UI баннер — опрос каждые 60 с и при возврате на вкладку;
  переход времени состояния в блокировку — по `EffectiveNow()` на каждом запросе
  (0 с задержки сравнения даты), аудит/снимок фонового флага — ≤60 с (SC-006).

**Constraints**:
- полный офлайн режим: 0 исходящих сетевых обращений сервера к вендору при выпуске
  (выпуск вообще отдельный CLI), активации, периодической проверке и вызовах агентов
  (проверяется тестом и запретом исходящего трафика на стенде);
- публичный ключ вендора — только build-time `VendorPublicKeysB64` (`-ldflags -X`),
  runtime env override запрещён и проверен тестом; приватный ключ никогда не
  покидает среду вендора; HMAC-секрет и производный ключ не логируются и не пишутся
  в БД/actionlog;
- процесс сервера обязан стартовать и обслуживать login/health/лицензионную
  страницу при отсутствующем, битом, просроченном или чужом токене (SC-008);
- ни один путь лицензирования не удаляет пространства, записи, вложения и не меняет
  `Namespace.Enabled` (кроме штатного ручного `DeleteByID` администратора пространства,
  который освобождает слот);
- обратная совместимость: исходный `LICENSE_MODE` дефолт `off`, `AGENT_LICENSE_REQUIRED`
  дефолт `false`, `POST /agents/enroll` и формат `StartRequest`/`Envelope`
  не меняются, существующие unit-тесты пакетов без лицензионной инициализации
  видят глобальный `Runtime` в `off`; у существующих интерфейсов
  (`namespaceAccessController`, `NamespaceService` и др.) сигнатуры не расширяются;
- честная граница простой защиты (root, Docker socket, чтение env, `AGENT_SHARED_SECRET`,
  патч бинарника, глобальный офлайн отзыв на другой физический хост, active-active
  реплики сервера на одну БД и процессы нелицензированных фоновых циклов внешних
  коллекторов в ОС — вне криптографической гарантии v1, задокументировано);
- параллельно идущие speckit-фичи не затрагиваются: `.specify/feature.json` нашими
  скриптами не перезаписывается (`SPECIFY_FEATURE_NO_PERSIST=1`).

**Scale/Scope**:
- монорепа: 3 новых таблицы/codegen ресурса; 1 новый чистый пакет
  `server/pkg/license` (~9–12 файлов включая тесты); 1 новый CLI
  `server/cmd/license-tool` (~3–5 файлов включая тесты); 1 новый сервис + ручные
  actionlog/RBAC методы и ручной REST в `system` (~5 новых файлов); точечная
  интеграция в существующие файлы `compose/service` (~10 файлов сервисов:
  `namespace.go`, `record.go`, `module.go`, `page.go`, `page_layout.go`,
  `chart.go`, `attachment.go`, `record_draft.go`, `etl.go`, `kafka_ingest.go`,
  `import_session.go`, `pages_rag.go` — guards механические через 2 общих helper'а),
  `pkg/rulesgo` (4 файла), `pkg/aiagent` (3 файла), `compose/rest` (2 файла),
  `anomaly/rest` (1 файл), `system/service` init/RBAC hooks (3 файла);
  `client3/lib/js` (2 файла + 1 тест); `admin` webapp (1 view + 3–4 компонента,
  правки `routes.js` и `CTheMainNav.vue`); `compose` webapp (баннер + правки layout/
  обработки страницы и 3 `Pto*Base.vue`); 4 исходных YAML локалей (ru/en × 2 webapp)
  + синхронная копия в `server/pkg/locale/src`; 2 документа (`docs/licensing.md`,
  правка `docs/agents.md`, `docs/agents/compatibility.md`) и раздел `AGENTS.md`.
- внешние репозитории (на этапе P3): `pnp-agent-sdk` (2–3 новых/изменённых файла +
  `testdata` + тесты), `pnp-cmdb` (1–2 файла + тест + bump `go.mod`), `pnp-invest`
  (2 файла + тест + bump `go.mod`), `pnp-pto` (2 файла + тест + bump `go.mod`), плюс
  bump `require` SDK и выпуск образов для задействованных в коммерческом профиле
  SDK-only агентов (например `pnp-backup`, `pnp-calc-evm`, `pnp-scan-cidr` по
  потребности лицензируемых продуктов).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

### Проверка до Phase 0 (выполнена при входе в планирование)

| Принцип конституции | Статус | Как соблюдается в выбранном подходе |
|---------------------|--------|------------------------------------|
| **I. Язык артефактов — русский** | ✅ | Все тексты `spec.md`, `plan.md`, `research.md`, `data-model.md`, `quickstart.md`, `contracts/*.md`, чек-листов и будущего `tasks.md` — на русском; код, поля JSON, константы кодов ошибок, имена файлов и команды — на английском |
| **II. Зелёные сборки и тесты (NON-NEGOTIABLE)** | ✅ | План задаёт обязательные гейты: `go test ./...` в `server/`, `yarn build:dev` и `yarn test` в `client3/lib/js`, `yarn build` в `client3/web/admin` и `client3/web/compose` (+ `lib/vue` гейты только при фактической правке `lib/vue`, которой по умолчанию нет). Дефолт глобального `Runtime` в `off` и сохранение сигнатур интерфейсов/моков специально спроектированы, чтобы существующие тесты не краснели; фичевые проверки включают unit, `-race`, `httptest`, store/SQLite и изолированный Docker E2E. Реализация не считается завершённой при красных затронутых проверках |
| **III. Codegen-дисциплина** | ✅ | Новые ресурсы только через `server/codegen/def/system.go` и `make -C server codegen`; `make codegen-legacy` **не запускается**; после прогона `git status`/`git diff --stat` и откат любых несвязанных выходов. Ручные RDBMS-адаптеры и все методы интерфейсов Store написаны в отдельных `system_license_*.go` (образец `system_vault_items.go`), assertions `var _ store.X = &Store{}` в этих же новых файлах — сам `rdbms.gen.go`, который `gen_store.go:374-378` исключает из генерации, правок не требует. REST (`system/rest/license.go`), RBAC-методы (`system/service/access_control.go`), actionlog (`license_actions.go`) и методы клиентов (`lib/js/.../*.ts`) — hand-written вне `.gen.go`; `Rbac` operations объявлены в codegen def, чтобы `List()` сгенерировался штатно |
| **IV. Секреты только через `pkg/secrets`** | ✅ | Секреты и приватные ключи **не хранятся в БД или sidecar файле вообще**: приватный ключ вендора не попадает на сервер, HMAC-секрет (`AGENT_SHARED_SECRET`/`LICENSE_LEASE_SECRET`) остаётся только в env, производный ключ живёт только в памяти процесса, permit `jti` — в памяти агента. Токен `.lic` — не bearer-секрет (это подписанный вендором документ прав, привязанный к отпечатку машины: без совпадения привязки и подписи он ничего не авторизует и не является паролем/JWT для аутентификации; его поле в БД дополнительно помечено `json:"-"` и не выдаётся в API истории). Поэтому шифрование AES-GCM через `pkg/secrets` к нему не требуется и не даёт ложного ощущения секретности публичных claims; новых plaintext-хранилищ секретов фича не создаёт. Приватные ключи на машине вендора — файл PEM `0600` (`O_EXCL`), в логах/ledger/ответах API их нет |
| **V. Коммиты по `CONTRIBUTING.md`** | ✅ | План не выполняет коммиты (пользователь просил схему и план). Будущие коммиты реализации (и отдельные PR в `pnp-*` репозиториях) — с сообщениями imperative mood, subject ≤50 символов без точки, тело через пустую строку с переносом ≤72 символов («что и почему»), без закоммиченных `.env`, ключей, лицензий и временного `replace` |
| **VI. UI-конвенции Vue 3** | ✅ | Только `<script setup>` + Composition API + нативные классы Bootstrap 5 (никаких `<b-*>`), модалы через Bootstrap `Modal` API (`new Modal`/`hide`/`dispose`, слушатели с очисткой). Синхронный `i18n` ru+en одновременно с добавлением кода: `locale/{ru,en}/corteza-webapp-admin/system.license.yaml` и `locale/{ru,en}/corteza-webapp-compose/license.yaml` плюс синхронная копия в `server/pkg/locale/src/{ru,en}/...`. Учтены проверенные в коде правила `mergeMessages`/`flattenMessages` и `dropScalarParents` (без корневого ключа, удваивающего namespace, без скалярных родителей, ошибки берутся из уникального unprefixed alias `licenseErrors.<code>` с безопасным fallback) |
| **VII. Контроль прав и подтверждений** | ✅ | Новые права RBAC объявлены явно (`read`, `activate`, `assign` на wildcard `corteza::system:license-state/*` — видны в Permissions UI через codegen `List()`, описаны в документации). Серверная проверка на каждом запросе независимо от UI (UI не полагается на текущие заглушки `can` в админке — использует серверные `permissions` из `status`). Изменения лицензии дополнительно требуют интерактивного пользователя (исключены `corteza-service`/provisioner/federation, у которых bypass-роль). Mutating-действия агентов/чата/MCP: инструменты управления лицензией **не выдаются** ни чату, ни MCP, ни LLM-агентам (невозможно инициировать активацию агентом в принципе); в UI активация, замена слотов и снятие слота активного пространства подтверждаются явными модальными диалогами. Существующие RBAC-правила и подтверждения других инструментов не ослабляются |
| **VIII. `AGENTS.md` — мастер-источник конвенций** | ✅ | В план реализации явно включено обновление корневого `AGENTS.md` в том же изменении (env режимов/привязки/permit, формат токена, RBAC, REST, внешние теги/версии, ловушки `api.Send` 200/mask и `store` внутри `store.Tx`), а также `docs/agents.md` и `docs/agents/compatibility.md` при изменении контракта агента и матрицы версий |

Нарушений нет; исключения из принципов не требуются.

### Повторная проверка после Phase 1 design (после `research.md`, `data-model.md`, `contracts/*`, `quickstart.md`)

Повторно сверены спроектированные схемы, структуры и контракты с конституцией:
- **I**: все новые артефакты Phase 1 написаны на русском (идентификаторы и контрактные
  ключи — английские) — ✅.
- **II**: все тестовые гейты вшиты в этапы 0–3 и `quickstart.md`; конструктивные
  меры совместимости (глобальный `off` runtime, неизменность сигнатур интерфейсов,
  type assertion для опционального `CanReadLicense` и `LockLicenseState`,
  изолированный `off` в существующих тестах, проверки `httptest` до реальных
  сервисов) закреплены в контрактах — ✅.
- **III**: `data-model.md` использует только поддерживаемые `parseDalDirective`
  спеки (`dal=...` через `=`), не использует несуществующий `number:nil` (обход
  найден архитектурно через строковый `SlotKey` без правки общего генератора),
  не содержит `DeletedAt`/`deleted` фильтров на таблицах без soft delete, ручные
  Store-методы в отдельных файлах `system_license_*.go` и явно не трогают
  `rdbms.gen.go`/legacy генератор — ✅.
- **IV**: ни одна новая таблица, sidecar или лог не содержит секретов в открытом
  виде (приватный ключ вендора не приходит на сервер; HMAC ключи только в памяти;
  sidecar `0600` содержит только время/ревизии/UUID-ссылки; `Token` имеет `json:"-"`
  и не выдаётся в REST истории; в actionlog при неудачной подписи не пишутся
  недоверенные строки `serial`/`licenseId` из payload) — ✅.
- **V**: внешние релизы — через теги и CI в своих репозиториях, без коммитов
  `replace`/`go.work`, без секретов в Git; коммиты монорепы и внешних репо — по
  правилам `CONTRIBUTING.md` — ✅.
- **VI**: UI полностью на `<script setup>` и нативном Bootstrap 5, модалы — на
  `Modal` API; деревья ключей `system.license.yaml`/`license.yaml` выверены по
  фактическому коду `flattenMessages`/`mergeMessages` (`i18n.ts`), обе языковые
  версии ru+en и синхронная серверная копия локалей обязательны в каждом этапе,
  где вводится UI — ✅.
- **VII**: все права `read`/`activate`/`assign` выдаются только явными
  RBAC-правилами на wildcard ресурс и проверяются на сервере; операции изменения
  лицензии дополнительно проверяют интерактивного субъекта; инструменты лицензии
  отсутствуют у LLM/чата/MCP; UI мутации защищены модальными подтверждениями —
  ✅.
- **VIII**: обновления `AGENTS.md` (включая исправление при необходимости устаревших
  описаний ручного `rdbms.gen.go` — Store-методы новых ресурсов размещаются в
  отдельных ручных файлах пакета `rdbms` и не требуют правки самого `rdbms.gen.go`,
  что подтверждено `gen_store.go` и `system_vault_items.go`) и `docs/agents*.md`/
  `compatibility.md` включены прямо в этапы поставки — ✅.

**Итог Constitution Check (pre и post Phase 1)**: PASS, нарушений и
необоснованных исключений нет.

## Project Structure

### Documentation (this feature)

```text
specs/010-namespace-agent-licensing/
├── spec.md                              # Спецификация фичи (specify), 42 FR, 9 SC — проверена чек-листом
├── plan.md                              # Этот файл — технический план (/skill:speckit-plan)
├── research.md                          # Phase 0: 19 решений D-1..D-19 с обоснованиями и ссылками на код
├── data-model.md                        # Phase 1: таблицы/фильтры/индексы, claims, снимок, SlotKey, состояния, коды
├── quickstart.md                        # Phase 1: runnable гейты, офлайн CLI проверки и живой Docker/UI E2E
├── contracts/
│   ├── license-token.md                 # Формат LIC1, проверка подписи/схемы/срока/привязки/ревизии, LICREQ1, CLI, VendorPublicKeysB64
│   ├── rest-api.md                      # Эндпоинты /system/license/* и /compose/license/availability, middleware, статусы/meta.code
│   ├── agent-permit.md                  # Формат LICLEASE1, HMAC деривация, stream/body/ns/jti, матрицы маршрутов, probe, Client.Request
│   ├── ui-and-i18n.md                   # Методы lib/js, экраны/вкладки/модалы UI, RBAC-флаги, PTO query, дерево ключей и тексты ru/en
│   └── test-vectors.json                # Реально сгенерированные и криптографически проверенные векторы (Ed25519, HMAC, SHA-256)
├── checklists/
│   └── requirements.md                  # Чек-лист качества спецификации — все пункты [x]
└── tasks.md                             # Phase 2 output (/skill:speckit-tasks — НЕ создаётся командой plan и на этом шаге отсутствует)
```

### Source Code (repository root)

Монорепа `lowcode` (`(new)` — новый файл, остальные строки — точечные правки
существующих файлов):

```text
server/
├── pkg/license/                                 # Чистый домен, криптография, отпечатки, часы, permit и HTTP middleware
│   ├── claims.go                                # (new) Binding, Claims, Validate(), проверка serial/ревизии/дат/грантов
│   ├── token.go                                 # (new) IssueToken, ParseAndVerify (Ed25519, Strict base64, строгий JSON), LICREQ1 request-code
│   ├── fingerprint.go                           # (new) Источники host/container, FingerprintReader, нормализация, хеш SHA-256, mountinfo warnings
│   ├── clock.go                                 # (new) Монотонные EffectiveNow и high-water с окном подтверждения скачков, инъекция часов для тестов
│   ├── lease.go                                 # (new) DeriveLeaseKey, IssueLease, VerifyLeaseToken, LeaseClaims, NewPlatformLeaseClaims, stream предикат
│   ├── runtime.go                               # (new) Runtime на atomic.Pointer[Snapshot], режимы off/warn/enforce, Evaluate, CheckNamespace*/CheckAgent*/CheckAgentBaseURL/ResolveAgentEndpoint, AgentDirectory provider, PrepareAgentHTTPCall, warn счётчики
│   ├── urlmatch.go                              # (new) Нормализация BaseURL/URL, longest-prefix с границей сегмента, ambiguity, ClassifyAgentHTTPAccess
│   ├── errors.go                                # (new) CodeError, константы стабильных кодов ошибок, CodeOf, IsLicenseCode
│   ├── httperror.go                             # (new) WriteHTTPError (явный HTTP статус + JSON error.meta.code), HTTPStatusForError и HTTPErrContext
│   ├── httpmiddleware.go                        # (new) NamespaceHTTPMiddleware: бизнес-отказы 403 до handler + captureSmallJSON ≤4 МиБ только на namespace lifecycle путях
│   ├── trusted_keys.go                          # (new) var VendorPublicKeysB64 (для -ldflags -X) и DefaultVerifier() sync.Once — env публичного ключа не читается
│   ├── testdata/license_contract_vectors.json   # (new) Побайтовая копия specs/010-namespace-agent-licensing/contracts/test-vectors.json
│   └── *_test.go                                # (new) Векторы, 40+ мутаций, ФС на t.TempDir(), часы, permit, снимок/URL, middleware, бенчмарки проверки
├── cmd/license-tool/
│   ├── main.go                                  # (new) Диспетчер подкоманд, правило @file/stdin/литерал, коды выхода 0/1/2
│   ├── keygen.go                                # (new) keygen (PKCS#8 0600 O_EXCL без перезаписи) и pubkey-ldflags, request-info
│   ├── issue.go                                 # (new) issue с наследованием --previous через flag.Visit и ledger fsync + атомарным .lic
│   ├── inspect.go                               # (new) inspect с/без pubkey, JSON-отчёт verified/schemaValid
│   └── *_test.go                                # (new) Интеграционные тесты CLI во временных каталогах
├── codegen/def/system.go                        # Регистрация license-activation, license-state (с Rbac), license-namespace
├── system/types/license.go                      # (new) LicenseActivation, LicenseState, LicenseNamespace и ручные Filter structs
├── system/model/                                # Сгенерированные make codegen models.gen.go / init.gen.go (модели в Models())
├── system/types/rbac.gen.go                     # Сгенерирован make codegen (тип и конструктор ресурса license-state)
├── system/service/
│   ├── access_control.gen.go                    # Сгенерирован make codegen (Rbac List() операций license-state)
│   ├── access_control.go                        # Ручные CanReadLicense, CanActivateLicense, CanAssignLicenseNamespaces
│   ├── license.go                               # (new) DefaultLicense, NewLicenseService, Activate/Precheck, транзакционные слоты (LockLicenseState + SlotKey), ревизии/maxRevision, ReloadSnapshot, RBAC+интерактивный субъект, провайдер адресов агентов, кэш probe/agents
│   ├── license_state_file.go                    # (new) Sidecar JSON high-water (0600, tmp+fsync+rename), объединение с БД, тикерная функция пересчёта/чтения отпечатка
│   ├── license_actions.go                       # (new) Hand-written actionlog события (по образцу vault_actions.go)
│   ├── service.go                               # Вызов инициализации снимка лицензии и провайдера адресов в конце Initialize; запуск фонового цикла лицензии в Activate (service.go:380) с lifecycle ctx
│   └── license_test.go                          # (new) SQLite store тесты активаций, ревизий, слотов, гонок, отката, sidecar, RBAC и интерактивного субъекта
├── store/
│   ├── interfaces.gen.go                        # Сгенерирован make codegen (интерфейсы и встраивание в store.Storer)
│   └── adapters/rdbms/
│       ├── aux_types.gen.go, queries.gen.go, filters.gen.go # Сгенерированы make codegen
│       ├── system_license_activations.go        # (new) Ручной Store-адаптер + var _ store.LicenseActivations = &Store{}
│       ├── system_license_state.go              # (new) Ручной адаптер + метод LockLicenseState через s.ExecR (проверка RowsAffected)
│       ├── system_license_namespaces.go         # (new) Ручной адаптер с физическим удалением строк резервов
│       └── system_license_store_test.go         # (new) Тесты ручных адаптеров, фильтров и уникальных индексов на sqlite
├── system/rest/
│   ├── license.go                               # (new) Hand-written эндпоинты /license/... (на проводе под /system/license/...), MaxBytesReader 64 KiB, DisallowUnknownFields, Cache-Control: no-store
│   ├── router.go                                # Добавлен вызов MountLicenseRoutes(r) в приватной группе рядом с MountVaultRoutes/MountLLMPoolRoutes
│   └── license_test.go                          # (new) httptest по реальному chi роутеру: статусы, конверты, RBAC, interactive service-user отказ, SSRF отказ probe
├── compose/service/
│   ├── namespace.go                             # Авторезерв в Create на s, общий лицензионный хук в updater после fn и до Update (на s), Clone/ImportRun резерв и проверка источника, лицензионное условие в filter.Check Find; правка svc.store → s в затронутых транзакциях
│   ├── namespace_license_guard.go               # (new) Внутренние helper'ы guards и композиции фильтров списков
│   ├── record.go                                # Guards публичных методов матрицы по m.NamespaceID (Bulk — pre-verify всех целей до первого элемента)
│   ├── module.go                                # Guards публичных методов (Create/Update/Delete/Undelete/Find*/SearchSensitive; Update — old+new NamespaceID)
│   ├── page.go, page_layout.go, chart.go        # Guards публичных методов по namespaceID/объекту/фильтру
│   ├── attachment.go                            # Guards методов по att.NamespaceID/namespaceID (>0; глобальные иконки не блокируются)
│   ├── record_draft.go                          # List/Save и pre-verify всех d.NamespaceID до удаления в Delete/Clear
│   ├── etl.go, connector.go, data_privacy.go    # ETL по j.NamespaceID, connector.Fetch по mod.NamespaceID, privacy по NamespaceID
│   ├── import_session.go                        # Create — guard namespaceID + m.NamespaceID до разбора файла
│   ├── kafka_ingest.go                          # Статус paused_license, пауза ДО FetchMessage и удержание уже fetched сообщения без attempts/DLQ/commit до успеха
│   ├── pages_rag.go                             # Skip блока без прав по лицензии до чтения и записи эмбеддингов (Debug-лог, per-block recover сохранён)
│   └── *_test.go (license tests)                # (new) Табличные тесты всех методов матрицы, service user, Bulk, Kafka fake reader pause/resume, неизменность Enabled
├── compose/rest/
│   ├── router.go                                # r.Use(license.NamespaceHTTPMiddleware()) сразу после auth.HttpTokenValidator в приватной группе до MountRoutes + регистрация GET /license/availability
│   ├── license_availability.go                  # (new) Hand-written handler GET /license/availability через DefaultNamespace.Find и снимок
│   ├── attachment.go                            # В custom handler скачивания без {namespaceID} в URL — guard по загруженному att.NamespaceID перед отдачей байтов
│   ├── rulechain_agent_nodes.go                 # fetchLiveAgentNodeTypes: фильтр адресов и дескрипторов по лицензии
│   ├── pto_proxy.go                             # Внешний guard (namespaceID query в enforce + RBAC FindByID + слот + грант pto) и permitRoundTripper в proxy.Transport (после переписи пути Director)
│   └── *_test.go (license tests)                # (new) Walk-аудит маршрутов {namespaceID}, HTTP статусы/meta.code, прозрачность не-лицензионных ответов captureSmallJSON, тесты ПТО прокси с mock upstream
├── pkg/rulesgo/
│   ├── chain.go                                 # ExecutionContext.ChainNamespaceID (json:"-")
│   ├── engine.go                                # Engine.Run: проверка chain.NamespaceID до узлов (непустой ChainResult Success=false + типизированная ошибка) и ec.ChainNamespaceID; ExecuteNode берёт namespaceID из input
│   ├── nodes.go                                 # crudExecutor проверка nsID до LookupModule; httpExecutor стирает входной X-License-Lease и вызывает проверку/permit для известных адресов агентов
│   ├── upsert.go                                # Проверка целевого nsID узла upsert
│   └── *_test.go (license tests)                # (new) 0 HTTP-запросов к httptest агенту при отказе, типы узлов/алиас /scan/URL override, RunWithLog журнал
├── pkg/aiagent/
│   ├── remote.go                                # Поля LicenseLease/LicenseLeaseRequired в remoteMetaJSON и RemoteService; канонический handle в remoteComponentTool/callRemote; проверка и permit в callRemote до HTTP; фильтр refreshRemotes; DropUnlicensedRemotes (мгновенно в памяти) + фоновый RefreshRemotesNow после пересчёта прав
│   ├── remote_skills.go                         # ListSkills фильтр по сервису-владельцу и сортировка ключей; GetSkill сохраняет handle сервиса-владельца и проверяет лицензию до HTTP на каждый вызов
│   └── *_test.go (license tests)                # (new) Каталог/tools/skills до и после отзыва лицензии, 0 запросов в callRemote
├── anomaly/rest/
│   ├── router.go                                # r.Use(license.NamespaceHTTPMiddleware()) сразу после auth.HttpTokenValidator в приватной группе (rules, findings, scanWindowRoutes)
│   └── router_license_test.go                   # (new) Тест 403 на нелицензированном пространстве и прохождения разрешённого запроса

client3/
├── lib/js/src/api-clients/
│   ├── system.ts                                # Hand-written блок 10 методов license* + локальный wrapper (URL '/license/...' относительно baseURL с /system)
│   ├── compose.ts                               # Hand-written метод licenseAvailability (URL '/license/availability' относительно /compose baseURL)
│   └── license.test.ts                          # (new) Unit-тесты URL, правила namespaceIDs (нет ключа/[]/null) и нормализации resolve/reject через axios adapter
├── web/admin/src/
│   ├── views/routes.js                          # lookup['System/License/Index'] и r('system.license', 'license', 'System/License/Index') внутри /system
│   ├── i18n.js                                  # (точечно) Добавлен namespace 'system.license' в список стартовой загрузки i18n
│   ├── views/System/License/Index.vue           # (new) Страница с 5 вкладками, серверными permissions, опросом 60 с и баннерами
│   └── components/
│       ├── License/
│       │   ├── CLicenseActivateCard.vue         # (new) Файл/строка токена, serialConfirm, editSlots=false по умолчанию, precheck со свежестью входа, модал Bootstrap Modal
│       │   ├── CLicenseSlotsTable.vue           # (new) Таблица слотов и различий Enabled/reserved/licenseAllowed/usable, модал снятия слота
│       │   ├── CLicenseAgentsCard.vue           # (new) Гранты агентов, endpoints, кнопки probe и бейджи поддержки permit
│       │   ├── licenseError.js                  # (new) licenseCodeFromError и licenseErrorText(t, err) по глобальному licenseErrors.<code> с fallback
│       │   └── licenseMenuState.js              # (new) Общий canReadLicenseMenu ref и refreshLicenseMenuAccess для меню и страницы
│       └── CTheMainNav.vue                      # Пункт «Лицензия» виден только при серверном licenseStatus.permissions.read (остальные пункты меню не меняются)
└── web/compose/src/
    ├── components/License/CLicenseBanner.vue    # (new) Баннер состояния/льготы/истечения/warn с опросом 60 с и очисткой таймера/listeners
    ├── views/Layout.vue                         # Подключение CLicenseBanner в публичный layout
    ├── i18n.js                                  # (точечно) Добавлен namespace 'license' в список стартовой загрузки i18n
    ├── lib/license-error.js                     # licenseCodeFromError, isPageBlockLicenseCode и translateLicenseError (+ license-error.test.js vitest)
    ├── views/Namespace/View.vue                 # Централизованный на уровне загрузки пространства экран license.blocked (вместо вечного спиннера и uncaught reject из errHandler)
    └── components/PageBlocks/
        ├── PtoActionsBase.vue                   # Query namespaceID во всех запросах через прокси ПТО + локализованный отказ лицензии
        ├── PtoVorBase.vue                       # Query namespaceID для вызовов прокси (в т.ч. vor.json) + локализованный отказ
        └── PtoExtractionBase.vue                # Query namespaceID для вызовов прокси + локализованный отказ

locale/
├── ru/corteza-webapp-admin/system.license.yaml # (new) RU namespace system.license (секции licensePage/licenseStates/licenseFingerprints/.../licenseErrors)
├── en/corteza-webapp-admin/system.license.yaml # (new) EN синхронный аналог
├── ru/corteza-webapp-compose/license.yaml      # (new) RU namespace license (секции banner/blocked/licenseErrors)
└── en/corteza-webapp-compose/license.yaml      # (new) EN синхронный аналог
# + синхронная копия этих 4 файлов в server/pkg/locale/src/{ru,en}/... для embedded FS (проверяется раздачей на стенде)

docs/
├── licensing.md                                 # (new) Runbook вендора и заказчика: ключи/сборка, выпуск, host vs container, rebind, ротация kid, бэкапы, модель угроз, rollout off→warn→enforce и порядок AGENT_LICENSE_REQUIRED
├── agents.md                                    # Контракт агента: заголовок X-License-Lease, env AGENT_LICENSE_REQUIRED и LICENSE_LEASE_SECRET, Meta поля, probe endpoint, middleware в custom роутерах
└── agents/compatibility.md                      # Фактические минимальные версии агентов для режима защиты прямого вызова + правило совместимости при выключенном флаге

AGENTS.md                                        # Новый раздел лицензирования (конституция VIII): env, формат, RBAC, REST, ловушки api.Send/TX s/SlotKey/ldflags pubkey/ServiceUser bypass, версии SDK/агентов
```

Внешние репозитории агентов (живут вне монорепы, у каждого свой git, semver теги,
GitHub Actions `test.yml`/`release.yml` и Docker Hub образы `pnp-<agent>`;
локально для чтения/разработки лежат в `/home/maxim/work/pnp/<имя>`):

```text
pnp-agent-sdk/                                   # Модуль github.com/madnikulin50/pnp-agent-sdk
├── license_lease.go                             # (new) LeaseOptions (с неэкспортируемым invalidEnv), LeaseOptionsFromEnv, ValidateLicenseLeaseEnv, RequireLicenseLease (общий leaseVerifierState closure), MountLicenseLeaseProbe (ForceVerify)
├── service.go                                   # Поля leaseOptions/leaseMW в Service; обёртка POST /jobs, POST /call/{op}, всех Alias с Operation != "" и probe в mountAPI; проверка ValidateLicenseLeaseEnv в Listen до ListenAndServe
├── component.go                                 # Поля Meta LicenseLease ("licenseLease,omitempty") и LicenseLeaseRequired ("licenseLeaseRequired,omitempty"); заполнение в Service.Meta()
├── compose.go                                   # APIError{Status,Code,Message} и разбор верхнеуровневого "error" при HTTP >=400 и HTTP 200 в Client.Request
├── testdata/license_contract_vectors.json       # (new) Побайтовая копия того же test-vectors.json (в тестах читается поле lease)
└── license_lease_test.go, compose_test.go       # (new/дополнение) Векторы, stream без Read, jti anti-poisoning и -race, матрица маршрутов, env ошибки, UpdateValues error

pnp-cmdb/
├── api/handlers.go                              # leaseMW на POST /scan, DELETE /devices/{recordID}, POST /modules/ensure (/debug/network не оборачивается — только расчёт CIDR), probe относительным паттерном
├── api/*_test.go                                # Тесты защищённых операций и открытых GET при Required=true
└── go.mod, go.sum                               # require опубликованного тега SDK без replace

pnp-invest/
├── api/handlers.go                              # Все 10 POST операций под leaseMW, GET /health открыт, probe на /license-lease/verify внутри /api
├── main.go                                      # sdk.ValidateLicenseLeaseEnv() до ListenAndServe
├── api/*_test.go                                # Тесты маршрутов permit и открытых путей
└── go.mod, go.sum                               # Bump опубликованного тега SDK без replace

pnp-pto/
├── internal/api/api.go                          # leaseMW ("pto") на POST /files, /processing, /restart и GET /files/*, /vor.xlsx, /vor.json, /extraction; worker-results и /status открыты; probe на корневом r вне /kits/{kitID}
├── main.go                                      # sdk.ValidateLicenseLeaseEnv() до ListenAndServe
├── internal/api/*_test.go                       # Тесты permit включая GET ВОР и потоковый upload, открытых status/worker-results
└── go.mod, go.sum                               # Bump опубликованного тега SDK без replace

SDK-only агенты, чьи образы входят в коммерческий профиль с AGENT_LICENSE_REQUIRED=true
(например pnp-backup, pnp-calc-evm, pnp-scan-cidr — по фактической поверхности без custom MountAPI):
└── go.mod, go.sum                               # Только bump require на опубликованный тег SDK и штатный релизный тег образа через CI
```

**Structure Decision**:
- Выбрана структура «чистое ядро `server/pkg/license` + тонкие адаптеры в
  существующих пакетах сервисов и REST»:
  - `pkg/license` не импортирует `store`, `system`, `compose`, `automation`,
    `aiagent`, `rulesgo` — его могут безопасно импортировать и `rulesgo`, и
    `aiagent`, и `compose/service`, и `anomaly/rest`, и `system/service` без
    циклических зависимостей Go (`system/service` уже импортирует `aiagent`, а
    `compose/service` уже импортирует `system/service`). Проверка прав на
    горячем пути работает по неизменяемому снимку в `atomic.Pointer` без БД и ФС.
  - Живой реестр адресов агентов и каталог удалённых инструментов передаются в ядро
    через функцию-провайдер (по существующему образцу `SetConnectorsProvider` в
    `aiagent`); регистрация провайдера выполняется из `system/service`, который
    уже знает `aiagent`.
  - Хранение, транзакции, RBAC, проверка интерактивного субъекта, actionlog и
    sidecar сосредоточены в `system/service` и загружаются в `Initialize`
    (`service.go:125`), вызываемом из `boot_levels.go:378` **до** init/Activate
    automation и compose и **до** открытия HTTP (`app/cli.go:95`); фоновый тикер
    запускается в штатном `system/service.Activate` (`service.go:380`). Это
    исключает окно работы фоновых подписок/планировщиков с дефолтным `off` снимком.
  - Ручные Store-методы новых ресурсов лежат в собственных файлах пакета `rdbms`
    (`system_license_*.go`, как `system_vault_items.go` и `automation_states.go`).
    Они полностью реализуют сгенерированные интерфейсы, встроенные в `store.Storer`,
    и не требуют правок `rdbms.gen.go` (который `make codegen` не трогает).
  - REST — hand-written по образцу `vault`/`llm_pool` (без `rest.yaml` и без
    `make codegen-legacy`). Повторно используемое middleware пространств находится
    в `pkg/license` и подключается один раз в каждую из двух приватных групп
    роутеров, где есть URL с `{namespaceID}` (`compose` и `anomaly`), а ручки
    регистрируются внутри существующих роутеров — `server/app` правок не требует.
  - Агентская функциональность разделена на P2 (платформенные проверки, фильтрация
    каталога/skills, выпуск permit и его подстановка в HTTP-вызовы — заголовок
    добавочный и безвреден для старых агентов) и P3 (приём permit в SDK и
    кастомных роутерах агентов с тегированными релизами). Так монорепа полностью
    реализуется и тестируется независимо от внешних репозиториев, а коммерческое
    включение прямой защиты происходит контролируемо на опубликованных образах.
- Файл `tasks.md` на шаге плана намеренно не создаётся (он — выход следующей
  команды `/skill:speckit-tasks`, которая должна вызываться с явным путём
  `SPECIFY_FEATURE_DIRECTORY=specs/010-namespace-agent-licensing` и
  `SPECIFY_FEATURE_NO_PERSIST=1`, чтобы не задеть параллельную фичу `009` и её
  указатель в `.specify/feature.json`).

## Complexity Tracking

Нарушений принципов конституции, требующих обоснования исключений, нет.
Дополнительной инфраструктурной сложности сверх запрошенной схемы («простая
защита») не вводится: нет сервера активации вендора, нет PKI-ключей подписи permit
на серверах заказчика, нет новых внешних зависимостей Go/JS, нет изменений общего
codegen генератора и нет изменений общего RBAC-стора или `lib/vue`. Основные
архитектурные усложнения, которые оказались необходимы для корректности внутри
существующей кодовой базы (транзакционная блокировка `SlotKey`/`LockLicenseState`,
`WriteHTTPError` с реальным статусом из-за поведения `api.Send`, middleware с
точечной буферизацией только маленьких namespace JSON ответов, permit HMAC с
`jti` и потоковым режимом файлов), уже обоснованы фактами кода в `research.md`
(D-5, D-6, D-12, D-14..D-17) и проверены тестовыми контрактами в `quickstart.md`.

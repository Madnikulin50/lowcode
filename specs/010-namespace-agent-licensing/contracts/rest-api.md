# Contract: REST API лицензирования, HTTP middleware и контрактные ошибки

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Version**: 1

Все пути в документе указаны **относительно базового пути API сервера**
(`HTTP_API_BASE_URL` / настройки `HTTP_WEBAPP_ENABLED`). Браузерные API-клиенты
(`$SystemAPI`, `$ComposeAPI` из `client3/lib/js`) сами подставляют правильную базу.
Вручную в тестах URL зависит от стенда: в Docker поставке типично `/api/...`
(например `/api/system/license/status`), а при `HTTP_WEBAPP_ENABLED=false` (GoLand
на `:3333`) маршруты смонтированы в корень (`/system/license/status` без `/api` —
зафиксировано в AGENTS.md).

---

## 1. Базовые правила транспорта и безопасности

1. Все маршруты лицензирования монтируются внутри **приватных** групп роутеров
   (`r.Use(auth.HttpTokenValidator("api"))`):
   - `system/rest/router.go` — вызов `MountLicenseRoutes(r)` в приватной группе
     рядом с `MountVaultRoutes(r)` / `MountLLMPoolRoutes(r)` (`router.go:56-62`).
     При невалидном или отсутствующем токене запрос отсекается самим
     `HttpTokenValidator` до handler с реальным статусом отказа (стандартно 401).
   - `compose/rest/router.go` — middleware пространства (раздел 5) и
     `GET /compose/license/availability` (раздел 6) в приватной группе после
     `auth.HttpTokenValidator("api")` (`router.go:36-38`).
2. **Почему на ошибках лицензии НЕ используется обычный `api.Send(w, r, err)`**:
   - `api.Send` → `errors.ServeHTTP` всегда ставит HTTP **200**
     (`server/pkg/errors/http.go:29-33`);
   - при `mask=true` (`!Debug`) `writeHttpJSON` заменяет `*errors.Error` на plain
     error и выбрасывает `meta` (`errors/http.go:137-141`), то есть теряется `code`;
   - `pnp-agent-sdk/compose.go:222-228` на HTTP 200 считает ответ успешным, а
     `UpdateValues` вернёт `nil`.
3. Поэтому в проекте вводится **одна** экспортируемая функция
   `license.WriteHTTPError(w http.ResponseWriter, status int, err error)`
   (`server/pkg/license/httperror.go`, использует только `net/http` и stdlib):
   - ставит `Content-Type: application/json; charset=utf-8`;
   - вызывает `w.WriteHeader(status)` (точный переданный HTTP статус — никогда не
     подменяется на 200 и не переназначается на 401);
   - кодирует JSON строго следующей формы:
     ```json
     {
       "error": {
         "message": "человекочитаемое сообщение",
         "meta": {
           "code": "namespace_not_licensed"
         }
       }
     }
     ```
     Ключ `meta` присутствует всегда (`"code"` обязателен; дополнительные
     небольшие безопасные детали — например `meta.details.conflicts` — только
     там, где прямо разрешено разделами ниже). Поле `error` всегда **объект**
     `{message, meta}`, никогда строка. В `meta` и `message` **не кладутся**
     приватные ключи, секреты, сырой подписанный токен целиком, стеки или пути
     внутренних файлов (для диагностики отпечатка допустимы только коды причин
     чтения и публичные системные пути вроде `/etc/machine-id` из фиксированного
     набора `SourceLabel`).
4. **Успешные ответы** отдаются через `api.Send(w, r, payload)` — стандартный
   конверт платформы `{"response": payload}`. Клиентские методы Corteza и
   `pnp-agent-sdk` понимают этот конверт.
5. **Ошибки RBAC** (нет права `license.read`/`activate`/`assign`) и
   **требование интерактивного пользователя**:
   - нет права RBAC → HTTP **403** через `errors.ServeHTTPWithCode(w, r, http.StatusForbidden, err, true)`
     (штатное тело `{"error":{"message":...}}` без лицензионного `code`; клиент
     показывает стандартное сообщение об отсутствии прав);
   - запрос с валидным токеном, но субъект — системный пользователь
     (`corteza-service`, `corteza-provisioner`, `corteza-federation` — по ID
     загруженных системных пользователей и handle) либо `Identity() == 0` на
     операции, требующие интерактивного пользователя → HTTP **403** через
     `license.WriteHTTPError` с кодом **`license_interactive_user_required`**
     (добавляется в словарь констант и i18n — список FR-039 «минимум», поэтому
     расширение допустимо).
6. `POST /agents/enroll` (`server/app/agent_enroll.go`) и тесты
   `server/app/agent_enroll_test.go` **не изменяются**: ни формат тела (пустое
   тело, заголовок `X-Agent-Secret`), ни ответ `{"access_token": "..."}`, ни коды
   401/503, ни условие «не монтируется при пустом `AGENT_SHARED_SECRET`».
   Сервисные токены `corteza-service` проходят лицензионные проверки пространства
   наравне с обычными токенами — лицензия не делает исключения по RBAC bypass.
7. Инструменты чата (`chat_tools.go`), MCP handlers (`compose/mcp/handlers/`) и
   `AllChatToolDefs()` **не получают** ни одного лицензионного инструмента.

---

## 2. Общие типы payload (JSON)

ID сущностей (`namespaceID`, `activationID`, `activeActivationId` и пр.) в JSON
передаются **строками** (конвенция проекта `json:",string"` во избежание потери
точности snowflake). Поле `revision` — JSON integer (`number`), даты — строки
RFC3339 UTC или `null` (если значения нет).

Перечисления:
- `mode` (эффективный режим): `"off"` | `"warn"` | `"enforce"`;
- `state` / `tokenState`:
  `"disabled"`, `"unlicensed"`, `"valid"`, `"grace"`, `"expired"`, `"invalid"`,
  `"not_yet_valid"`, `"binding_mismatch"`, `"binding_unavailable"`,
  `"revision_rollback"`, `"verifier_unconfigured"`. Поле `tokenState` никогда
  не принимает значение `"disabled"`: когда активного токена нет — `tokenState`
  равен `""` (пустая строка); когда токен есть — одно из состояний токена из
  перечисления выше кроме `"disabled"`, при ошибке подписи/схемы — `"invalid"`.

### 2.1. `LicenseStatusPayload`
```json
{
  "mode": "enforce",
  "configuredMode": "enforce",
  "invalidModeValue": false,
  "state": "grace",
  "tokenState": "grace",
  "denyCode": "",
  "observedCode": "license_grace_active",
  "expiringSoon": false,
  "expiresAt": "2027-01-20T00:00:00Z",
  "graceUntil": "2027-01-23T00:00:00Z",
  "notBefore": "2026-12-19T00:00:00Z",
  "serverTime": "2026-12-19T12:30:00Z",
  "checkedAt": "2026-12-19T12:29:55Z",
  "permissions": { "read": true, "activate": false, "assign": false }
}
```
Семантика полей:
- `mode` — эффективный режим (после fail-closed приведения неизвестной строки
  `LICENSE_MODE` к `"enforce"`); `configuredMode` — исходное значение из env
  (trim; пустое показывается как `"off"` — значение по умолчанию); `invalidModeValue`
  — true, если исходное непустое значение не входило в `off|warn|enforce`.
- `state` — эффективное состояние с учётом режима (`"disabled"` в `off`).
  `tokenState` — состояние активного подписанного токена **без учёта режима**
  (чтобы админ в `off` видел, что будет в `enforce`), `""` если активного
  токена нет.
- `denyCode` — код реальной текущей блокировки глобальных операций: непустой
  **только** при `mode == "enforce"` и `state` не в `{"valid", "grace"}`; в
  остальных случаях `""`.
- `observedCode` — информационный код для баннера/UI:
  `""` при `state` `"valid"` или `"disabled"`; `"license_grace_active"` при
  `state == "grace"` (операции разрешены, но идёт льгота!); при остальных
  нерабочих состояниях — соответствующий код причины (`license_missing`,
  `license_expired`, `license_not_yet_valid`, `license_clock_invalid`,
  `binding_mismatch`, `binding_source_unavailable`, `license_revision_rollback`,
  `license_verifier_unconfigured`, `license_signature_invalid`,
  `license_schema_invalid` или `license_key_unknown` для `invalid` — конкретный
  сохранённый `reasonCode` токена, чтобы UI сказал точную причину). В `warn`
  `denyCode` всегда `""`, а `observedCode` показывает то, что блокировалось бы в
  `enforce` (и для не-рабочего пространства/агента счётчики `warn` в `details`).
- `permissions`: `read` — `CanReadLicense` по RBAC; `activate` — `CanActivateLicense`
  по RBAC **И** субъект удовлетворяет интерактивному правилу (п. 5 раздела 1);
  `assign` — `CanAssignLicenseNamespaces` **И** интерактивный субъект.
- Поле `details` (`LicenseAdminDetails`) присутствует **только если**
  `permissions.read == true` (`json:"details,omitempty"`). При `read == false`
  ключ `"details"` в JSON отсутствует.

Структура `details` (`LicenseAdminDetails`):
- `serial` string, `licenseId` string (это UUID `licenseId` из claims; внутренний
  DB-термин `licenseRef` наружу не выставляется — внешний JSON всегда `licenseId`),
  `revision` number, `customer` string, `issuedAt` string (`""` если нет токена);
- `graceHours` number;
- `binding` объект или `null`: `{ "mode": string, "source": string, "fingerprint": string, "available": boolean, "matches": boolean, "warningCode": string, "checkedAt": string }`
  (при отсутствии активного токена — `null`; при наличии токена, но ошибке
  `available=false` поле `fingerprint` содержит ожидаемый хеш из лицензии — его
  и так видно в лицензии — а `matches=false`);
- `limits` объект: `{ "maxNamespaces": number|null, "usedSlots": number, "namespaceSlugs": string[] }`
  (`maxNamespaces: null` = без ограничения; `namespaceSlugs` — всегда массив, `[]`
  означает «любые slug», `null` в этом поле не отдаётся — нормализуется в `[]`;
  `usedSlots` — фактическое число активных резервов по неудалённым пространствам);
- `agents` — массив `{ "handle": string, "namespaceSlugs": string[] }`, отсортированный
  по `handle` лексикографически (`[]` если пусто; у `namespaceSlugs` внутри тоже
  `[]` нормализован, `["*"]` для безлимита по пространствам);
- `warn` объект: `{ "namespaceViolations": number, "agentViolations": number }`
  (счётчики с момента старта процесса, обнуляются при рестарте — документировано);
- `activeActivationId` string (десятичный ID строки истории или `"0"`);
- `clock` объект: `{ "lastObservedAt": string|null, "backwardStepObserved": boolean }`;
- `stateFile` объект: `{ "enabled": boolean, "path": string, "warningCode": string }`;
- `reloadError` string (`""` или краткое безопасное описание последней ошибки
  перезагрузки из БД — без DSN и паролей).

---

## 3. Эндпоинты `/system/license/*` (админка)

Сводная таблица и детали ниже. «RBAC + I» означает проверку права RBAC и условия
интерактивного субъекта (п. 5 раздела 1).

| Метод и путь (от API base) | Права | Тело / Query | Успех (`response`) |
|---------------------------|-------|--------------|--------------------|
| `GET /system/license/status` | любой аутентифицированный | — | `LicenseStatusPayload` |
| `GET /system/license/fingerprints` | `license.read` | — | `{candidates, activeBinding}` (раздел 3.1) |
| `POST /system/license/request-code` | `license.read` | JSON `{mode, source}` | `{requestCode, mode, source, fingerprint, warningCode}` |
| `POST /system/license/precheck` | `license.activate` + I | JSON `{token, serialConfirm?, namespaceIDs?}` | `PrecheckReport` (раздел 3.2), HTTP 200 |
| `POST /system/license/activate` | `license.activate` + I | JSON `{token, serialConfirm?, namespaceIDs?}` | `LicenseStatusPayload` нового активного состояния |
| `GET /system/license/namespaces` | `license.read` | query `query?` (опциональный подстрочный фильтр slug/name) | `{items: [...], slots: {maxNamespaces, usedSlots, namespaceSlugs}}` (раздел 3.3) |
| `PUT /system/license/namespaces/{namespaceID}` | `license.assign` + I | JSON `{reserved: bool}` | `{namespace: {...}, slots: {...}}` (раздел 3.3) |
| `GET /system/license/activations` | `license.read` | query `limit?` (1..100, default 50), `pageCursor?` | `{items: [...], nextCursor: string, hasMore: bool}` (раздел 3.4) |
| `GET /system/license/agents` | `license.read` | — | `{grants: [...], endpoints: [...]}` (раздел 3.5) |
| `POST /system/license/agents/probe-lease` | `license.read` | JSON `{handle, baseURL?}` (адрес строго из реестра известных) | `{handle, baseURL, status, leaseSupport, leaseRequired, code}` (раздел 3.6) |

Общие лимиты тел JSON для `POST/PUT` этого раздела: чтение через
`http.MaxBytesReader(w, r.Body, 64<<10)` (64 КиБ). Превышение лимита (`*http.MaxBytesError`)
→ HTTP **413** через `license.WriteHTTPError` с `Code = "license_schema_invalid"`
и сообщением «слишком большое тело запроса». Пустое тело или синтаксически битый
JSON → HTTP **400** (`Code = "license_schema_invalid"`). В `PUT namespaces/{id}`
поле `reserved` обязательно — отсутствие ключа `"reserved"` в JSON отклоняется как
HTTP 400 (нельзя молча принять `false` при опечатке имени поля! Проверяется через
`*bool` в request struct или map ключей: `*bool == nil` → 400).

### 3.1. `GET /system/license/fingerprints`
`response`:
```json
{
  "candidates": [
    {
      "mode": "host",
      "source": "dmi-product-uuid",
      "sourceLabel": "/sys/class/dmi/id/product_uuid",
      "available": true,
      "recommended": true,
      "fingerprint": "sha256:f6a448...",
      "warningCode": "",
      "unavailableReason": ""
    }
  ],
  "activeBinding": null
}
```
- `candidates` — всегда полный набор из **6** разрешённых источников в фиксированном
  порядке: сначала `host` (`dmi-product-uuid`, `machine-id`, `dbus-machine-id`),
  затем `container` (`container-cgroup-id`, `pod-uid`, `container-id-env`).
  Каждый элемент имеет поля из `data-model.md` раздела 4.1 (`mode`, `source`,
  `available`, `fingerprint` — `""` при `available=false`, `recommended`,
  `warningCode` — `""` если нет, `sourceLabel`, `unavailableReason` — `""` при
  доступности). Сырые значения идентификаторов железа **никогда** не включаются.
- `activeBinding` — `null`, если нет активного токена; иначе объект
  `{mode, source, fingerprint, available, matches, status, checkedAt}` где `status`
  — `"match"` | `"mismatch"` | `"unavailable"` (`data-model.md` 4.2). Чтение ФС
  для этого отчёта использует кэш кандидатов (не старше 5 минут) либо свежий
  пересчёт по явному запросу — для простоты этого эндпоинта он выполняет свежее
  чтение кандидатов при вызове (6 маленьких файлов sysfs/proc, редкий
  админский клик; если ФС недоступна — возвращаются `available=false`, сервер не
  падает). Отпечатки обновляются в кэше снимка.

### 3.2. `POST /system/license/precheck` и `POST /system/license/activate`
Тело запроса (обе ручки используют одну request struct):
```json
{
  "token": "LIC1....",
  "serialConfirm": "LIC-7J3Q-9K2M-P4VN",
  "namespaceIDs": ["501", "502"]
}
```
- `token` — обязательная непустая строка (`TrimSpace` после удаления пробельных
  символов непустой).
- `serialConfirm` — необязательная строка: если после `TrimSpace` непустая,
  сравнивается с `claims.Serial` **только после успешной проверки подписи и
  схемы**; несовпадение → на precheck `valid=false, canActivate=false,
  code="license_schema_invalid"`, на activate — HTTP **400** с тем же кодом.
- `namespaceIDs` — JSON-массив строковых десятичных uint64 ID (>0) либо отсутствие
  поля/`null`:
  - **отсутствует или `null`** → сохранить текущий набор активных резервов (новые
    слоты не добавляются и старые не снимаются); затем проверяется его совместимость
    с лимитом и `namespaceSlugs` нового токена;
  - **массив (включая пустой `[]`)** → заменить набор резервов на ровно этот набор.
    В Go request struct используется тип `NamespaceIDs *[]string`: `nil`
    означает отсутствие ключа ИЛИ явный JSON `null` → оба трактуются как «не
    менять существующие резервы»; non-nil указатель на пустой срез `[]` означает
    «снять все резервы». Дубликаты в массиве удаляются, результирующий набор
    сортируется по возрастанию числового ID перед проверками и записью (детерминизм).
    Элемент, не парсящийся как десятичный uint64 или `0` → HTTP **400**
    (`license_schema_invalid` с сообщением про некорректный `namespaceID`).
  - Несуществующий или мягко удалённый `namespaceID` среди выбранных → попадает в
    `conflicts` с `reasonCode: "namespace_not_found"`, `canActivate=false`;
    на `activate` — HTTP **409** `license_slot_conflict` (не 404 для элемента
    списка внутри активации — сам URL ресурса `/system/license/activate` существует).

`PrecheckReport` (внутри `{"response": ...}`, всегда **HTTP 200** для любых
бизнес-причин отказа — precheck не бросает HTTP-ошибку на невалидный токен, чтобы
форма показала отчёт встроенно):
```json
{
  "valid": false,
  "canActivate": false,
  "code": "license_slot_conflict",
  "message": "текущий набор слотов не соответствует новой лицензии",
  "tokenSHA256": "...",
  "serial": "LIC-7J3Q-9K2M-P4VN",
  "licenseId": "6f9619ff-8b86-d011-b42d-00cf4fc964ff",
  "revision": 1,
  "expiresAt": "2027-12-19T12:00:00Z",
  "graceUntil": "2027-12-22T12:00:00Z",
  "stateIfActivated": "valid",
  "binding": {
    "mode": "host",
    "source": "dmi-product-uuid",
    "fingerprint": "sha256:...",
    "available": true,
    "matches": true
  },
  "limits": {
    "maxNamespaces": 2,
    "currentReservedCount": 3,
    "reservedAfter": 3,
    "namespaceSlugs": ["backup", "cmdb"]
  },
  "conflicts": [
    { "namespaceID": "503", "slug": "other", "code": "namespace_quota_exceeded", "reasonCode": "quota_exceeded" }
  ]
}
```
Точные правила полей `PrecheckReport`:
- `valid` — истинно iff токен прошёл подпись, схему, сверку `serialConfirm`,
  привязку к этому серверу, проверку ревизии относительно `maxRevision` этой
  инсталляции (нет отката ревизии) **и** проверку времени/срока на активацию
  (шаги 2–4 раздела 1.3 `license-token.md` — не истёк полностью, не из будущего
  `notBefore`). Кодом ошибки ревизии является `license_revision_rollback`.
- `canActivate` — истинно iff `valid == true` **И** `conflicts` пуст (нет ни
  конфликта квоты, ни запрещённого `slug`, ни несуществующего `namespaceID` в
  выбранном наборе резервов).
- `code`/`message`:
  - если токен невалиден (`valid == false`) — `code` = точный первый код отказа
    токена (`license_signature_invalid`, `binding_mismatch` и т.д.), `message` —
    его человекочитаемое описание;
  - если токен валиден (`valid == true`), но `conflicts` непуст — `code` =
    `"license_slot_conflict"`;
  - если `canActivate == true` — `code` = `""`, `message` = `""`.
- Поля `serial`, `licenseId`, `revision`, `expiresAt`, `graceUntil`,
  `stateIfActivated`, `binding`, `limits`, `tokenSHA256`:
  - `tokenSHA256` заполняется всегда (SHA256 нормализованной строки из запроса);
  - `serial`, `licenseId`, `revision`, `expiresAt`, `graceUntil`, `stateIfActivated`,
    `binding` и содержательные значения `limits.maxNamespaces`/`namespaceSlugs`
    заполняются из claims **только если подпись и схема прошли** (шаг `ParseAndVerify`
    успешен — даже если позже токен не прошёл по сроку или привязке: эти claims
    уже криптографически подлинные от вендора, их безопасно и полезно показать
    админу!); если подпись/схема не прошла — `serial=""`, `licenseId=""`,
    `revision=0`, `expiresAt=null`, `graceUntil=null`, `stateIfActivated=""`,
    `binding=null`, `limits.maxNamespaces=null`, `limits.namespaceSlugs=[]`.
  - `conflicts` всегда массив (`[]`, не `null`):
    - при непройденной подписи/схеме — `[]`;
    - при валидной подписи возвращаются **все** типы нарушений итогового набора
      резервов сразу (не только первое), в строго следующих трёх формах элементов
      `{namespaceID, slug, code, reasonCode}` (порядок элементов внутри группы —
      по возрастанию числового `namespaceID`, группы — в порядке пунктов ниже;
      конкретные пространства при нехватке общего лимита не «обвиняются»
      выборочно, поэтому для квоты одна сводная запись):
      1. превышение общего количества (`reservedAfter > maxNamespaces` при
         конечном лимите) → ровно один элемент
         `{"namespaceID":"", "slug":"", "code":"namespace_quota_exceeded", "reasonCode":"reserved_count_exceeds_max"}`
         (а `limits` показывает `currentReservedCount`/`reservedAfter` и `maxNamespaces`);
      2. запрещённый `slug` резерва (для каждого пространства итогового набора,
         чей `slug` не проходит `slugAllowed`) → по одному элементу на каждое
         такое пространство
         `{"namespaceID":"<id>", "slug":"<slug>", "code":"namespace_slug_not_licensed", "reasonCode":"slug_not_allowed"}`;
      3. несуществующий или мягко удалённый ID из явно переданного `namespaceIDs`
         → по одному элементу на такой ID
         `{"namespaceID":"<id>", "slug":"", "code":"namespace_not_licensed", "reasonCode":"namespace_not_found"}`
         (при `namespaceIDs` не переданном в запросе в БД остаются только
         существующие неудалённые пространства, поэтому группа 3 тогда пуста).
- `stateIfActivated` — `state` из `Evaluate(now)` (может быть `"grace"`, если
  активируется токен в льготном периоде); если токен полностью непригоден по
  подписи/схеме — `""`.
- Precheck **не пишет** ни в БД, ни в actionlog и **не меняет** in-memory снимок.

Ошибки `POST /system/license/activate` (возвращаются не `response`, а
`WriteHTTPError` — активного изменения при этом **0**):
- все причины `valid == false` из precheck (`license_signature_invalid`,
  `license_schema_invalid`, `license_key_unknown`, `license_not_yet_valid`,
  `license_clock_invalid`, `license_expired`, `binding_mismatch`,
  `binding_source_unavailable`, ошибка `serialConfirm`) → HTTP **400**
  (`Code` = соответствующий код);
- `license_verifier_unconfigured` (сервер собран без валидного `VendorPublicKeysB64`
  или с битой строкой) → HTTP **503**;
- `license_revision_rollback` (меньшая ревизия того же `licenseId` или конфликт
  ревизии в истории; также откат глобального состояния при повторном указании
  старого токена) → HTTP **409**;
- `canActivate == false` из-за `conflicts` (при `valid == true`) → HTTP **409**
  с `Code = "license_slot_conflict"`, и в `meta.details.conflicts` передаётся
  тот же массив `conflicts`, что показывает precheck, чтобы UI сразу показал
  список мешающих пространств и на самом `activate`;
- ошибка записи в БД не из-за уникальности (внутренняя/недоступна БД) → HTTP
  **500** (стандартное сообщение без утечки SQL), снимок в памяти остаётся прежним
  (обновление снимка выполняется только после успешного коммита `store.Tx`).
- Идемпотентный повтор активации **того же активного токена** (`TokenSHA256`
  совпадает с активным, и `namespaceIDs` не передан либо совпадает по набору с
  текущими резервами) → HTTP **200** с текущим `LicenseStatusPayload`, **без**
  новой строки в `system_license_activations` и без дублирующей записи в actionlog.
  Если тот же активный токен прислан, но с **изменённым** `namespaceIDs` — при
  валидном новом наборе слоты атомарно приводятся к нему в той же операции и
  ответ HTTP 200 (это уже не идемпотентный no-op: пишется actionlog изменения
  слотов, строка истории активаций **не** дублируется — новая строка истории
  добавляется только при новом `TokenSHA256` в истории! Важное уточнение: если
  этот токен уже есть в истории как активный, его повторная установка со сменой
  `namespaceIDs` меняет только строки резервов и `ActiveActivationID`, не
  вставляя вторую строку активации с тем же `token_sha256` — unique index это
  и так гарантирует, а сервис обязан развести ветку «токен уже в истории» от
  ветки «новый токен» до вставки!). Зафиксируем явно:
  **вставка в `system_license_activations` выполняется только для `TokenSHA256`,
  которого ещё нет в истории; иначе используется существующая строка истории**
  (с обязательной проверкой правила `revision >= maxRevision` для неактивных
  ранее сохранённых токенов — ранее активированный токен текущей `maxRevision`
  можно переподключить, старый `revision < maxRevision` нельзя). Это делает
  повторную загрузку `.lic` чисто идемпотентной всегда.

### 3.3. Слоты пространств: `GET` и `PUT /system/license/namespaces`

Как читаются пространства сервисом лицензий в `system/service` (без импорта
`compose/service` и без цикла пакетов):
- через `nf := composeType.NamespaceFilter{Deleted: filter.StateExcluded}; nf.Limit = 0; set, _, err := store.SearchComposeNamespaces(ctx, s, nf)` (`composeType` — алиас импорта `compose/types`; `Limit` встроен из `filter.Paging` и задаётся присваиванием после литерала, как `vault.go:165-167`; пакетная `Search*` возвращает три значения `set, fOut, err`)
  (`filter.StateExcluded = 0` по умолчанию даёт `deleted_at IS NULL` —
  `server/pkg/filter/state.go:15-16`, `server/store/adapters/rdbms/filter.go:446-449`;
  `Limit: 0` = без постраничного усечения, проверено конвенцией `vault.go:164`).
  Если пространств в инсталляции очень много (>10 000) — при реализации стоит
  учитывать `Limit: 0` как стандартное «все» в Corteza store; для лицензионного
  экрана это штатный размер справочника.

Элемент `items` (`NamespaceSlotView`):
```json
{
  "namespaceID": "501",
  "slug": "backup",
  "name": "Резервное копирование",
  "enabled": true,
  "reserved": true,
  "slotIndex": 0,
  "slotKey": "s:0",
  "usable": true,
  "reasonCode": ""
}
```
- `slotIndex` — `number` или `null` (вычисляется в Go из `SlotKey`: для `"s:<i>"`
  — число `i`, для `"u:..."` — `null`); поле вспомогательное для отображения
  «Слот #i+1» или «Без номера (безлимит)».
Итоговые флаги элемента `NamespaceSlotView` (каждый однозначен, считается из снимка):
  - `reserved` — есть строка резерва слота;
  - `usable` — реальная доступность сейчас с учётом режима (то, что проверяет
    серверный guard `CheckNamespaceBusiness(ctx, nsID) == nil`: в `off`/`warn`
    всегда `true`, в `enforce` = глобальный `state` в `valid/grace` И `reserved`;
    RBAC зрителя сюда не смешивается — это свойство пространства);
  - `licenseAllowed` — доступность по правилам лицензии **как если бы режим был
    `enforce`** (`tokenState` в `{"valid","grace"}` и `reserved == true`),
    независимо от текущего `mode` — чтобы админ в `off`/`warn` видел, какие
    пространства заработают при переходе в `enforce`.
  - `reasonCode` — `""` если `licenseAllowed == true`; иначе
    `namespace_not_licensed` (нет слота при валидном токене) либо код
    `observedCode` глобального состояния (когда глобальный токен нерабочий,
    например `license_expired` — глобальная причина показывается первой).

`slots` summary объект (возвращается в `GET` и `PUT`):
`{ "maxNamespaces": number|null, "usedSlots": number, "namespaceSlugs": string[], "availableSlots": number|null }`
(`availableSlots` = `max(0, maxNamespaces - usedSlots)` при заданном лимите, `null`
при безлимите).

`PUT /system/license/namespaces/{namespaceID}`:
- URL-параметр `{namespaceID}` обязан быть десятичным uint64 >0 — иначе HTTP 400;
  пространство не найдено или мягко удалено (`DeletedAt != nil`) → HTTP **404**
  через `license.WriteHTTPError` с `Code = "namespace_not_licensed"`.
- Тело строго JSON объект с обязательным boolean `reserved` (`{"reserved": true}`
  или `{"reserved": false}`). Неизвестные поля
  отклоняются через `DisallowUnknownFields` с HTTP 400 (`license_schema_invalid`) —
  защита от опечатки вроде `{"reserve": true}`. Единое правило для всех JSON тел
  `POST`/`PUT` эндпоинтов `/system/license/*`: `DisallowUnknownFields` + проверка
  `io.EOF` после первого JSON-значения (trailing JSON отклоняется).
- `{reserved: false}` — идемпотентное снятие (даже если слота не было — вернёт
  успех `reserved:false`; RBAC и I проверяются до этого, конечно).
- `{reserved: true}` — транзакционная проверка по правилам раздела 7
  `data-model.md` (лимит `namespace_quota_exceeded` → HTTP **409**, запрет
  `namespace_slug_not_licensed` → HTTP **409**, глобальная лицензия нерабочая в
  `enforce` (`license_expired`/`license_missing`/etc) → HTTP **403**). В `off`/`warn`
  при валидном по подписи токене лимиты проверяются по нему; без валидного токена
  в `off`/`warn` резервы можно назначать свободно (режим планирования, доступ всё
  равно решается лицензией только в `enforce`).

### 3.4. `GET /system/license/activations` — курсорная пагинация проекта
Реальный стор Corteza использует курсоры, а не `offset` (`filter.Paging` —
`server/pkg/filter/pagination.go:16-41`):
- Query параметры: `limit` (необязательный, целое 1..100; при пустом или `<=0` —
  50; при `>100` — приводится к 100), `pageCursor` (необязательная opaque строка
  из предыдущего ответа `nextCursor`).
- Валидный query `pageCursor` парсится штатным `filter.NewPaging(uint(limit), pageCursorString)`
  (как `compose/rest/namespace.go:124`); при невалидной строке курсора
  `NewPaging` вернёт error → HTTP **400** с `Code = "license_schema_invalid"`
  (`message`: «некорректный pageCursor»).
- Сортировка фиксирована сервером — `id DESC` (по PK). Клиентский query-параметр
  `sort` handler не читает (игнорируется): сервер сам ставит
  `f.Sorting = filter.SortExprSet{&filter.SortExpr{Column: "id", Descending: true}}`
  (поля `Column` и `Descending` в `filter.SortExpr` экспортируемы —
  `server/pkg/filter/sorting.go`).
  В сгенерированном `fetchFullPage` шаблон при наличии `f.PageCursor` проверяет
  совместимость курсора с `sort` — курсор, построенный этой же сортировкой `id DESC`,
  совместим; при пустом sort от клиента ошибки `ErrIncompatibleSort` не будет.
- Для ответа следующего курсора используется `f.NextPage` из `Search` результата:
  - `hasMore = f.NextPage != nil`;
  - `nextCursor` — если `f.NextPage != nil`, сериализуется штатным способом в
    строку, которую принимает `parseCursor`/`NewPaging`:
    `buf, err := f.NextPage.MarshalJSON()`, затем
    `base64.StdEncoding.EncodeToString(buf)` (подтверждено `filter/pagination.go:573-589`
    и `MarshalJSON` строки 200); если `NextPage == nil` → `nextCursor: ""`.
- Формат `response`:
  `{"items": [ ... ], "hasMore": true, "nextCursor": "...", "limit": 50}`.
  `items` элементы (сырой `Token` **никогда** не включается):
  `{ "activationID": "string", "serial": "...", "licenseId": "...", "revision": 1, "customer": "...", "expiresAt": "string|null", "bindingMode": "host", "bindingSource": "...", "fingerprintHash": "sha256:...", "activatedAt": "RFC3339", "activatedBy": "string uint64", "active": true, "tokenSHA256": "..." }`.

### 3.5. `GET /system/license/agents`
`response`:
- `grants` — массив объектов `{handle, namespaceSlugs}` из активной подписанной
  лицензии, отсортированный по `handle` (`[]`, если пусто);
- `endpoints` — массив известных адресов из реестра провайдера (объединённого по
  парам `(handle, normalizedBaseURL)`), каждый элемент плоский объект с полями:
  - `handle` string (канонический lowercase handle);
  - `baseURL` string — нормализованный отображаемый базовый URL **без**
    userinfo, query и fragment (если оператор вписал пароль в userinfo URL,
    наружу пароль не уходит);
  - `source` string — источник адреса (`"env"`, `"settings"`, `"toolkit-env"`);
  - `toolkitEnabled` boolean — прежний флаг `IsEnabled()` AI toolkit для этого
    адреса (информационно, не ограничивает rule chains);
  - `licensed` boolean — истинно, если этот `handle` присутствует в карте `agents`
    активного подписанного токена **и** этот нормализованный `baseURL`
    зарегистрирован в реестре за этим `handle` (состав гранта + адрес; работоспособность
    срока отображается отдельно в `state` страницы);
  - `namespaceSlugs` — массив строк списка гранта (`["*"]` для любых пространств),
    либо `null`, если гранта для этого `handle` в токене нет;
  - `leaseSupport` — строго одно из трёх значений: `"supported"`, `"unsupported"`,
    `"unknown"`. Означает только «поддерживает ли endpoint протокол разрешений v1»,
    **не** совпадение секрета и **не** флаг принуждения (они показываются
    отдельными полями ниже). При `lastProbeStatus != "never"` значение вычисляется
    по результату последнего probe (раздел 3.6); иначе — по последним известным
    данным `/api/meta` (`licenseLease == "v1"` → `"supported"`, если meta агента
    получена без этого поля — `"unknown"`, не `"unsupported"`: агент мог просто
    отдавать старую meta или meta ещё не опрашивалась);
  - `leaseRequired` — `boolean` или `null`: фактическое значение
    `licenseLeaseRequired` из последнего известного `/api/meta` (`true`/`false`),
    либо `null`, если агент не отдаёт `/api/meta` (например `invest`) или meta ещё
    не получена (для проверки флага на агентах без meta служит подсказка в UI
    «проверить env `AGENT_LICENSE_REQUIRED` контейнера»);
  - `leaseStatusSource` — `"meta"`, `"probe"` или `"none"` (источник текущего
    `leaseSupport`/`leaseRequired`);
  - `lastProbeStatus` — `"never"`, `"ok"`, `"secret_or_time_mismatch"`,
    `"unsupported"` или `"unreachable"`;
  - `lastProbeCode` — string (`""`, если нет кода причины последнего probe).
  Элементы `endpoints` сортируются по `(handle, baseURL)` — порядок стабилен.

### 3.6. `POST /system/license/agents/probe-lease`
- Тело JSON (при `DisallowUnknownFields`):
  `{ "handle": "<agent handle>" }` (обязателен) и опционально `"baseURL": "<url>"`.
- **Защита от SSRF**: сервер **никогда** не делает HTTP-запрос по произвольному URL
  из тела клиента. Он находит записи в `AgentDirectory` для `handle` (если `baseURL`
  указан — только ту запись реестра, чей нормализованный `BaseURL` в точности
  равен нормализованному переданному `baseURL` без userinfo/query). Если такой
  записи нет в реестре → HTTP **400** с `Code = "agent_endpoint_not_licensed"`
  (`message`: «адрес не зарегистрирован для этого агента»), и **0** исходящих
  запросов не выполняется. Нормализованный URL в исходящем HTTP-запросе берётся
  из **записи реестра** (`entry.BaseURL`), а не из клиентской строки.
- Для выбранного `entry.BaseURL` строится URL проверки:
  `probeURL = strings.TrimRight(entry.BaseURL, "/") + "/license-lease/verify"`
  (пример: `CMDB_AGENT_URL=http://cmdb:8085/api` → `http://cmdb:8085/api/license-lease/verify`;
  `PTO_AGENT_URL=http://pto:8101` → `http://pto:8101/license-lease/verify`;
  `INVEST_AGENT_URL=http://invest:8086/api` → `http://invest:8086/api/license-lease/verify`).
- Сервер выпускает permit (`pkg/license.IssueLease`) на:
  `handle = entry.Handle`, `method = "POST"`, `path = probeURL.EscapedPath()`,
  `ns = ""` (и **не ставит** query `namespaceID` в probe URL — чтобы request ns
  был пустым и соответствовал `ns=""`!), `st = false`, `bh = SHA256Hex(nil)`
  (SHA-256 пустого тела — хеш байтов `[]byte{}` — обязательно вычисляется по тем же
  байтам, которые реально уйдут в `req.Body`: для пустого `strings.NewReader("")`
  `http.NewRequest` ставит `ContentLength = 0` и тело пустое — middleware читает
  0 байт и получает тот же SHA-256 пустой строки, совпадает!). `jti` — свежий
  случайный на каждый вызов probe (никогда не кэшировать и не переиспользовать
  permit между двумя нажатиями кнопки!). Таймаут HTTP-клиента — **3 секунды**
  (`context.WithTimeout`), метод `POST`, `Content-Type: application/json`,
  пустое тело, заголовок `X-License-Lease: <token>` (и **не** ставится
  `Authorization` пользователя платформы — агентский endpoint probe проверяет
  только permit, утечка пользовательского JWT агенту не нужна и запрещена!).
- Разбор результата probe и сохранение результата в памяти кэша сервиса лицензии
  для последующего отображения в `GET /system/license/agents`:
  - HTTP **200** и JSON тело имеет `"ok": true` →
    `lastProbeStatus = "ok"`, `leaseSupport = "supported"`, `lastProbeCode = ""`,
    `code` в ответе = `""`;
  - HTTP **403** и JSON тела содержит `"error"` равный `"license_lease_required"` или
    `"license_lease_invalid"` → маршрут permit существует, но наш permit не принят
    (поскольку сервер выписал свежий корректный permit с точным путём и пустым телом,
    причина — несовпадение общего секрета/derivedKey либо расхождение часов
    агента и сервера >30 с) → `lastProbeStatus = "secret_or_time_mismatch"`,
    `leaseSupport = "supported"`, а `lastProbeCode` извлекается по единому
    правилу: если в JSON тела есть непустая строка `"reason"` — она
    (`"signature"`, `"expired"`, `"not_yet_valid"` и т.д.); иначе если `"error"`
    — непустая строка — значение `"error"`; иначе `""`;
  - HTTP **503** и `"error": "license_lease_not_configured"` → маршрут существует
    (агент поддерживает v1), но на самом агенте `AGENT_LICENSE_REQUIRED=true`
    выставлен **без** секрета → `lastProbeStatus = "secret_or_time_mismatch"`
    (не «ok»! UI показывает «на агенте не задан секрет разрешений» по коду
    `license_lease_not_configured` — сохраняем этот точный код в `lastProbeCode`),
    `leaseSupport = "supported"`, `lastProbeCode = "license_lease_not_configured"`;
  - HTTP **404** (или HTTP 405 / HTML-страница 404) → `lastProbeStatus = "unsupported"`,
    `leaseSupport = "unsupported"`, `lastProbeCode = ""`;
  - сетевой сбой / timeout / TLS ошибка → `lastProbeStatus = "unreachable"`,
    `leaseSupport` **не меняется** на `"unsupported"` (оставляет прежнее знание или
    `"unknown"`), `lastProbeCode = "agent_unreachable"` (служебный код для UI);
  - любой другой HTTP статус (например 401 от внешнего прокси перед агентом, 500) →
    `lastProbeStatus = "unreachable"`, `lastProbeCode = "agent_http_" + status`
    (диагностика, не помечает агента unsupported).
- `leaseSupport` кэшируется в памяти процесса сервера (перезапуск сервера
  сбрасывает последние probe — пока probe не нажат и `/meta` признаков не дал,
  `leaseSupport = "unknown"`, `leaseStatusSource = "none"`). Пассивные признаки
  `licenseLease`/`licenseLeaseRequired` из `FetchRemoteMeta` (поля уже добавлены
  в `remoteMetaJSON`/`RemoteService`) обновляют кэш поддержки при discovery и
  `GET /system/license/agents` (для `source = "meta"` выставляются `leaseSupport`
  и `leaseRequired`; при этом предыдущий свежий результат probe не хуже meta —
  если есть свежий `lastProbeStatus != "never"` от кнопки в этой сессии, показываем
  его как более свежий факт проверки секрета).
- Ответ этого endpoint — обычный `{"response": {...}}` HTTP 200 даже когда probe
  показал `mismatch`/`unsupported`/`unreachable` (это диагностический отчёт, а не
  ошибка выполнения запроса админки; ошибки HTTP 4xx возникают только на RBAC,
  невалидном `handle` или незарегистрированном `baseURL`). Поля `response`:
  `{handle, baseURL, status: lastProbeStatus, leaseSupport, leaseRequired: bool|null, code: lastProbeCode}`.

---

## 4. RBAC и кэш снимка при вызовах REST

- На каждом из перечисленных запросов сервер проверяет права через текущий
  `DefaultAccessControl` (`system/service`) — серверный RBAC обязателен независимо
  от UI (конституция VII).
- Ответы лицензионных `GET` и мутаций **не кэшируются браузером/прокси** как
  неизменяемые: hand-written handler ставит заголовок `Cache-Control: no-store`
  на все `/system/license/*` и `/compose/license/*` ответы (чтобы после активации
  не получить закэшированный `unlicensed` от корпоративного reverse proxy).
- В ответах `GET /system/license/*` и `POST .../precheck` возвращаются только
  те данные, на которые у вызывающего есть право (`details` скрыт без `read`,
  `fingerprints`/история/слоты требуют `read`, `probe` требует `read` и делает
  только безопасный самотест).

---

## 5. HTTP middleware пространств

### 5.1. Реализация и точки монтирования
- Middleware реализуется один раз в чистом пакете `pkg/license` (новый файл
  `server/pkg/license/httpmiddleware.go`, функция-конструктор
  `func NamespaceHTTPMiddleware() func(http.Handler) http.Handler`).
  Используются только стандартная библиотека Go (`net/http`, `encoding/json`,
  `bytes`, `strconv`, `strings`) и `github.com/go-chi/chi/v5` (уже в vendor,
  чистая HTTP-библиотека маршрутизации — циклических зависимостей с проектом не
  создаёт; `chi.URLParam` и `chi.RouteContext` доступны напрямую).
- Подключается в **двух** приватных группах роутеров сразу после строки
  `r.Use(auth.HttpTokenValidator("api"))` и **до** регистрации хендлеров:
  1. `server/compose/rest/router.go` — в группе строк 36-38 через
     `r.Use(license.NamespaceHTTPMiddleware())` (до строк 39-69 со всеми
     `MountRoutes(...)`, включая hand-written `resource_versions`, `rulechain`,
     `record_drafts`, `page_export` и др.);
  2. `server/anomaly/rest/router.go` — в приватной группе строк 12-18 сразу после
     `r.Use(auth.HttpTokenValidator("api"))` (строка 13) и до строк 15-17
     (`NewRule`, `NewFinding`, `scanWindowRoutes(r)`) — потому что anomaly
     маршруты монтируются отдельно через `anomalyRest.MountRoutes()`
     (`app/servers.go:122`) с URL `/namespace/{namespaceID}/anomaly/...` и
     `/namespace/{namespaceID}/anomaly/scan-window`.
- Других маршрутов с параметром URL `{namespaceID}` вне этих двух групп не
  обнаружено; дополнительно это проверяется автоматическим тестом-аудитом
  зарегистрированных маршрутов через `chi.Routes().Walk` (тест собирает реальный
  chi router обеих групп и проверяет, что каждый маршрут с `{namespaceID}` вне
  белого списка метаданных обрабатывается этим middleware).

### 5.2. Алгоритм без буферизации больших ответов
Обозначение `ctxKind` ниже — параметр `HTTPErrContext` функции
`license.HTTPStatusForError` (раздел 7 и `data-model.md` раздел 10).
`captureSmallJSON` — вспомогательная обёртка с лимитом **4 МиБ** (применяется
ТОЛЬКО к маленьким JSON-ответам одного объекта пространства, перечисленным ниже;
никогда не оборачивает списки записей, отчёты, экспорт или скачивание файлов):

1. `idStr := chi.URLParam(r, "namespaceID")`:
   - если `idStr == ""` (или строка не парсится `strconv.ParseUint(idStr, 10, 64)`
     либо даёт `0`):
     - проверяется, является ли текущий маршрут коллекционным lifecycle маршрутом
       (раздел 5.3): если да — запрос пропускается через `captureSmallJSON`
       с `ctxKind = license.HTTPErrNamespaceLifecycle` (раздел 5.4);
     - иначе — немедленный `next.ServeHTTP(w, r)` без обёртки `ResponseWriter`
       (штатная валидация `namespaceID` в `Fill` не маскируется).
     - Далее шаги 2–4 не выполняются.
2. Для валидного `namespaceID > 0` вычисляется `tail` — хвост
   `chi.RouteContext(r.Context()).RoutePattern()` после последнего вхождения
   подстроки `"/namespace/{namespaceID}"` (`strings.LastIndex`; если подстроки
   в `RoutePattern()` нет — `next` без обёртки). Пример: паттерн
   `/api/compose/namespace/{namespaceID}/record/` даёт `tail = "/record/"`.
3. Классификация `(method, tail)`:
   - **Белый список чистых метаданных без риска лицензионной ошибки** — прямой
     `next` без обёртки:
     - `GET` и `tail == ""` (чтение метаданных пространства);
     - `GET` или `PATCH` и `tail == "/translation"` (переводы метаданных);
     - `DELETE` и `tail == ""` (мягкое удаление — снятие слота в сервисе всегда
       разрешено при RBAC, лицензионного отказа здесь нет).
   - **Lifecycle/update/clone пути с маленьким JSON-ответом** — пропускаются в
     handler через `captureSmallJSON` с `ctxKind = license.HTTPErrNamespaceLifecycle`
     (чтобы если сервис вернул лицензионную ошибку, а generated handler отправил
     её через `api.Send` со статусом 200, middleware переписала её в правильный
     HTTP статус и сохранила `meta.code`):
     - `POST` и `tail == ""` (`namespace.Update` — переход `Enabled`/`Slug`);
     - `POST` и `tail == "/clone"`: **перед** передачей в `captureSmallJSON`
       выполняется предварительная проверка исходного пространства
       `CheckNamespaceBusiness(ctx, namespaceID)` — если источник нелицензирован,
       middleware сразу пишет HTTP **403** через `WriteHTTPError` и не вызывает
       `next` (клонирование из нелицензированного пространства запрещено);
       если источник разрешён — handler идёт под `captureSmallJSON` (ошибка
       слота цели превращается в 409/403 по таблице раздела 7).
   - **Все остальные `(method, tail)` с `namespaceID > 0`** — бизнес-доступ:
     - вызывается `err := license.Default().CheckNamespaceBusiness(ctx, namespaceID)`;
     - `err == nil` → немедленный `next.ServeHTTP(w, r)` **без** обёртки (стриминг
       и объём ответов не меняются вообще);
     - `err != nil` → `license.WriteHTTPError(w, http.StatusForbidden, err)` и
       `return`: handler не вызывается, обращений к DAL/записям не происходит.
       Статус всегда ровно **HTTP 403** (не 401 и не 200).

Сюда же под бизнес-ветку попадают все маршруты модулей, страниц, раскладок,
графиков, записей (`record` CRUD, `report`, `import`, `export`, `revisions`,
`attachment`, `versions`), `etl`, chat prompt внутри namespace, anomaly rules/
findings/window scan — все они отсекаются до handler с HTTP 403.

### 5.3. Коллекционные маршруты пространств без `{namespaceID}` в URL
В Compose REST распознаются по `RoutePattern()` и методу:
- `POST` и `RoutePattern()` оканчивается на `"/namespace/"` либо на
  `"/namespace"` (создание пространства — не путать с `/namespace/import`,
  которое на `"/namespace"` не оканчивается);
- `POST` и `RoutePattern()` оканчивается на `"/namespace/import"` или
  `"/namespace/import/{sessionID}"` (инициализация/запуск импорта пространства;
  в `handlers/namespace.go:276-277` оба маршрута — `POST`).

Именно эти маршруты пропускаются через `captureSmallJSON` с
`ctxKind = license.HTTPErrNamespaceLifecycle` (ответ создания — один объект
пространства, размером далеко меньше 4 МиБ).

### 5.4. Работа `captureSmallJSON`
Обёртка буферизует локально код ответа (по умолчанию 200), копию заголовков и
тело до 4 МиБ, не трогая клиентский `ResponseWriter` до завершения `next`:

- Если тело не превысило 4 МиБ и разобрано как JSON-объект с верхнеуровневым
  ключом `"error"` — **объектом**, внутри которого `meta` — объект с непустым
  строковым `"code"`, и этот `code` принадлежит фиксированному множеству
  лицензионных кодов (`license.IsLicenseCode(code)` — защита от случайного
  перехвата чужих доменных ошибок): создаётся `CodeError{Code: code, Message:
  извлечённое message}` и вызывается
  `license.WriteHTTPError(w, license.HTTPStatusForError(codeErr, ctxKind), codeErr)`.
  Исходный статус 200 от `api.Send` отбрасывается, `meta.code` и безопасные
  `meta.details` (если добавлены сервисом и прошли whitelist полей) сохраняются.
- Во всех остальных случаях (успех `{"response":...}`, обычная ошибка валидации/
  RBAC, не-JSON или переполнение буфера) буфер отдаётся обратно клиенту **как есть**:
  исходные заголовки (кроме пересчитываемого `Content-Length` — он удаляется,
  чтобы `net/http` выставил правильную длину), исходный HTTP-статус и исходные
  байты тела без изменений. Существующее поведение в `off`/`warn` и на успехах
  побайтово неизменно, generated `rest/handlers/namespace.go` и контроллер
  `compose/rest/namespace.go` при этом **не правятся вообще**.

### 5.5. Список пространств `namespace.Find` для навигации
В `server/compose/service/namespace.go` (`filter.Check`, строки 126-132):
- Сначала штатный `svc.ac.CanReadNamespace(ctx, res)` (как сейчас).
- Затем если `!licenseCanSeeAllNamespaces(ctx, svc.ac)` (type assertion к
  `interface{ CanReadLicense(context.Context) bool }`, если интерфейс `svc.ac`
  этого метода не имеет — возвращается `false`, ничего не ломая в моках) и
  `!license.Default().AllowsNamespaceInList(res.ID)` — возвращается `false`.
  `AllowsNamespaceInList` возвращает `true` в режиме `off`/`warn`, а в `enforce` —
  только если глобальное лицензионное состояние `valid`/`grace` и у `res.ID` есть
  активный слот в снимке. Флаг `Namespace.Enabled` в это условие не смешивается.
- `namespace.Find` сам формирует `filter.Check` в строке 126 (перезаписывая входной
  `filter.Check` — прежнее поведение Corteza); лицензионное условие добавляется
  внутрь этого блока сервиса, сигнатуры `Find` и `NamespaceService` не меняются.

---

## 6. Compose вспомогательный эндпоинт доступности
`GET /compose/license/availability` (в приватной группе Compose REST, доступен
любому аутентифицированному пользователю):
- Выборка пространств делается одним вызовом `DefaultNamespace.Find(ctx, types.NamespaceFilter{})`:
  он уже применяет и `CanReadNamespace`, и правило 5.5 (для обычного пользователя —
  только доступные пространства, для владельца `CanReadLicense` — все
  RBAC-видимые ему пространства). Дополнительного SQL в ручке не пишется.
- Ответ — `{"response": {"mode": ..., "state": ..., "observedCode": ..., "denyCode": ..., "items": [{"namespaceID": "...", "allowed": true, "licenseAllowed": true, "reserved": true}]}}`.
- Для каждого такого пространства из снимка считаются `reserved`, `allowed`
  (`CheckNamespaceBusiness == nil`), `licenseAllowed` (как в разделе 3.3).
  Используется UI для бейджей/проверки при навигации и работает быстро из памяти
  (`Find` делает store запрос списка namespace — допустимо раз в 60 с для баннера,
  а сам `namespace.Find` список у обычного пользователя уже содержит только
  доступные пространства).
- Поле `namespace` в успешном ответе `PUT /system/license/namespaces/{namespaceID}`
  (раздел 3.3) имеет ровно структуру элемента `NamespaceSlotView` раздела 3.3,
  пересчитанную после коммита по новому снимку.
- На эндпоинте `/compose/license/availability` стоит `Cache-Control: no-store`.

---

## 7. Сводная таблица «код → HTTP статус по контексту»
Статус выбирается строго по тому месту (контексту), откуда вызвана проверка, и
функции `license.HTTPStatusForError(err, kind)` (или явному вызову `WriteHTTPError`
для точно указанных ниже статусов):

| Код (`meta.code`) | Доступ к данным/операциям пространства и глобальные запреты (`HTTPErrDataAccess`: middleware до handler, отказы глобального состояния в `PUT slots`) | Lifecycle пространства (`HTTPErrNamespaceLifecycle`: `namespace.Create`, `Update` enable/slug, `ImportRun`, `Clone` через `captureSmallJSON`) | `POST /system/license/activate` (`HTTPErrTokenActivate`) | `PUT /system/license/namespaces/{id}` `{reserved:true}` (ручной выбор статуса в handler) |
|---|---|---|---|---|
| `license_missing`, `license_expired`, `binding_mismatch`, `binding_source_unavailable`, `license_not_yet_valid`, `license_signature_invalid`, `license_schema_invalid`, `license_key_unknown` | **403** | **403** | **400** | **403** |
| `license_verifier_unconfigured` | **403** | **403** | **503** | **403** |
| `namespace_not_licensed` | **403** | **403** | **400** (если прямо возвращён как отказ токена) | **403** при глобальном запрете / нерабочем токене; **404** — явный `WriteHTTPError(w, 404, ...)` при несуществующем или мягко удалённом `{namespaceID}` в URL |
| `namespace_quota_exceeded`, `namespace_slug_not_licensed` | **403** (если возникли на доступе к данным) | **409** | **409** | **409** |
| `license_slot_conflict` | **403** | **409** | **409** (в `meta.details.conflicts` массив конфликтов) | **409** (если явно используется при назначении; обычно возвращаются точные `namespace_quota_exceeded`/`namespace_slug_not_licensed` из первой строки выше) |
| `license_revision_rollback` | **403** (когда активное состояние лицензии в состоянии отката) | **409** | **409** | **403** (если глобальная лицензия в откате) |
| `license_clock_invalid` | **403** | **403** | **400** | **403** |
| `license_interactive_user_required` | — (не выдаётся на бизнес-CRUD) | **403** (если применимо) | **403** (как и на `precheck`) | **403** (и на `reserved:false` — RBAC и I проверяются до ветвления `reserved`) |
| `agent_not_licensed`, `agent_namespace_not_licensed`, `agent_endpoint_not_licensed` | **403** на платформенных HTTP endpoints запуска агента/прокси ПТО. При вызове из цепочки правил — HTTP-запрос к агенту вообще не выполняется (0 байт к агенту), узел завершается ошибкой с этим кодом в `NodeResult.Error`/`ChainResult.Error`; при вызове из удалённого ИИ-инструмента — строка результата начинается с `<code>:` по существующему string-контракту `ToolDef.Handler`, HTTP к агенту не выполняется | — | — | — |
| `license_lease_required`, `license_lease_invalid` — ответ **самого агента** на permit | Платформа не переписывает ответ агента: `pto_proxy` пробрасывает HTTP **403** и JSON агента как есть; в `callRemote` / `http` узле цепочки ошибка содержит HTTP 403 и тело агента (узел получает ошибку, ИИ-инструмент — строку с `HTTP 403: ...`) | — | — | — |
| Ошибки RBAC (нет права `read`/`activate`/`assign`) и неаутентифицированный вызов | Стандартный RBAC/Auth ответ платформы: HTTP **403** (отказ права) через `errors.ServeHTTPWithCode` либо HTTP **401** от `auth.HttpTokenValidator` (отсутствующий/невалидный токен) — без лицензионного `meta.code` | то же | то же | то же |

Дополнительные нормы:
- `license_grace_active` — исключительно информационное значение `observedCode` в
  `LicenseStatusPayload` (и баннера UI) при `state == "grace"`: в льготном
  периоде операции разрешены, поэтому этот код **никогда не отдаётся как ошибка
  HTTP** (ни 403, ни другого статуса ошибки с этим `code` в ответе нет).
- На `precheck` любая бизнес-невалидность токена, несовпадение `serialConfirm`
  или конфликт слотов возвращается с **HTTP 200** и отчётом `{"response": {...}}`
  (`valid`/`canActivate`/`code`/`conflicts`), а HTTP ошибки на `precheck` бывают
  только при: отсутствии аутентификации (401), отказе RBAC (403), запрете
  системного/неинтерактивного субъекта (`license_interactive_user_required`,
  **403**), битом JSON или невалидной строке `namespaceIDs` (**400**), превышении
  лимита тела 64 КиБ (**413**).
- `PUT /system/license/namespaces/{id}` с `{reserved:false}` при RBAC `assign` и
  интерактивном пользователе возвращает **HTTP 200** успех идемпотентно в любых
  состояниях лицензии (и при уже отсутствующем слоте); 404 бывает только если
  само пространство не существует или мягко удалено.
- Лицензионные HTTP endpoints возвращают `Cache-Control: no-store` на всех ответах.

# Data Model: Лицензирование пространств и агентов по серийным номерам

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Date**: 2026-12-19

Все имена Go-полей, теги, таблицы, коды ошибок и JSON-поля ниже — обязательный
контракт согласованности между `research.md`, `contracts/*`, сервисами и тестами.
Пояснения на русском, идентификаторы на английском (конституция I).

---

## 1. Физические таблицы в primary store (новые, через `make codegen`)

Все три таблицы — **новые**. Изменений существующих таблиц нет, поэтому
`upgrade_fixes.go` (`fixesPre`/`fixesPost`) не требуется: `store.Upgrade` →
`createTablesFromModels` создаёт их и их индексы до запуска сервисов
(`server/store/adapters/rdbms/upgrade.go:62-87`).

Общие правила моделей в `server/system/types/license.go`:
- Теги пишутся как `schema:"col=<snake_col>,dal=<spec>"` — ключ `dal` отделяется
  от значения знаком `=`, опции разделяются запятыми.
- Используются только проверенные значения `parseDalDirective`
  (`server/codegen/def/reflectattr.go:149-226`): `id`, `text:<n>`/`text`,
  `number:default0`, `bool:false`/`bool:true`, `timestamp:now`,
  `timestamp:nil`. Для числа `number:nil` **не существует** — nullable числа
  в БД не используем вовсе (поэтому слот кодируется строкой `SlotKey`).
- FK-теги `store=rel_*` и `dal=ref:...` на колонках ссылок **не ставятся**:
  `namespace_id`, `active_activation_id` — обычные integer-колонки без внешних
  ключей СУБД (сервис сам проверяет существование цели в своей транзакции, а
  физическое удаление резерва при soft-delete не зависит от FK cascade).
- У всех трёх таблиц нет `DeletedAt` и нет `deleted`/`ByNilState` фильтров по
  `deleted_at` — физических удалённых «мягких» строк не существует.
- В `Filter` встроены `filter.Sorting` и `filter.Paging` и есть поле
  `Check func(*T) (bool, error) json:"-"` (стандартный образец — `VaultItemFilter`
  в `server/system/types/vault.go:54-71`).

### 1.1. `LicenseActivation` → таблица `system_license_activations`

Неизменяемый журнал принятых (активированных хотя бы раз) токенов. Записи этой
таблицы никогда не обновляются по бизнес-полям и не удаляются сервисом лицензий
(единственное исключение `Truncate*` — стандартный метод store-интерфейса для
тестов, не вызывается из HTTP API).

| Go поле | Тип | `json` | `schema` tag | Назначение / правила |
|---------|-----|--------|--------------|----------------------|
| `ID` | `uint64` | `json:"id,string"` | `col=id,dal=id,unique` | PK snowflake (`nextID()` в `system/service`, используется в `vault.go` service Create) |
| `LicenseRef` | `string` | `json:"licenseRef"` | `col=license_ref,dal=text:36` | Стабильный `licenseId` (UUID в канонической lower-case форме 36 символов) из claims |
| `Serial` | `string` | `json:"serial"` | `col=serial,dal=text:64` | Серийный номер из claims |
| `Revision` | `uint64` | `json:"revision"` | `col=revision,dal=number:default0` | `revision` из claims (≥1) |
| `Customer` | `string` | `json:"customer"` | `col=customer,dal=text:255` | Название заказчика (≤200 символов по валидации) |
| `Token` | `string` | `json:"-"` | `col=token,dal=text` | Нормализованный подписанный токен `LIC1...` (без пробелов/переносов). **Никогда** не отдаётся в JSON сервиса/API |
| `TokenSHA256` | `string` | `json:"tokenSHA256"` | `col=token_sha256,dal=text:64` | `hex(SHA256(normalizedTokenString))`, 64 hex — для идемпотентного сравнения |
| `IssuedAt` | `time.Time` | `json:"issuedAt"` | `col=issued_at,dal=timestamp` | `issuedAt` из claims (UTC) |
| `NotBefore` | `*time.Time` | `json:"notBefore,omitempty"` | `col=not_before,dal=timestamp:nil` | `notBefore` из claims (UTC) |
| `ExpiresAt` | `*time.Time` | `json:"expiresAt,omitempty"` | `col=expires_at,dal=timestamp:nil` | `expiresAt` из claims (`nil` = бессрочно) |
| `GraceHours` | `int` | `json:"graceHours"` | `col=grace_hours,dal=number:default0` | 0..720 |
| `BindingMode` | `string` | `json:"bindingMode"` | `col=binding_mode,dal=text:16` | `host` или `container` |
| `BindingSource` | `string` | `json:"bindingSource"` | `col=binding_source,dal=text:64` | Точное имя `source` |
| `FingerprintHash` | `string` | `json:"fingerprintHash"` | `col=fingerprint_hash,dal=text:80` | `sha256:<64hex>` (71 символ) |
| `ActivatedAt` | `time.Time` | `json:"activatedAt"` | `col=activated_at,dal=timestamp:now` | Когда принята в эту БД (UTC) |
| `ActivatedBy` | `uint64` | `json:"activatedBy"` | `col=activated_by,dal=number:default0` | User ID интерактивного администратора; `0` = системный bootstrap из `LICENSE_FILE` |

Индексы в `Model.Indexes` def (`license-activation`):
- `"primary": {Attribute: "id"}` (первичный ключ);
- `"unique_token_sha256": {Attribute: "token_sha256"}` — два одинаковых токена
  не вставятся дважды (гонка повторной активации на уровне СУБД);
- `"unique_license_revision": {Fields: []IndexField{{Attribute: "license_ref"}}, ...}` —
  точнее multi-attribute форма `{Attributes: []string{"license_ref", "revision"}}`
  (проверенное поле `Index.Attributes` в `server/codegen/def/dal.go:123`):
  `{"unique_license_revision": {Attributes: []string{"license_ref", "revision"}}}`
  — одна и та же `revision` данного `licenseRef` не может иметь двух разных
  записей в истории;
- `"license_ref": {Attribute: "license_ref"}` — неуникальный индекс для быстрого
  поиска истории/максимальной ревизии по `license_ref` (имя ключа без подстроки
  `unique` → обычный индекс, `server/codegen/def/gen_dal.go:41-42`);
- `"serial": {Attribute: "serial"}`;
- `"activated_at": {Attribute: "activated_at"}`.

Поля ручной `LicenseActivationFilter` в `types/license.go` должны в точности
совпадать с `ExpIdent` из `Filter.Struct` и специальным полем `Query` ниже:
`ID []uint64` (`json:"id"`), `LicenseRef string` (`json:"licenseRef"`),
`Serial string` (`json:"serial"`), `TokenSHA256 string` (`json:"tokenSHA256"`),
`Query string` (`json:"query"`), а также встроенные `filter.Sorting`,
`filter.Paging` и `Check func(*LicenseActivation) (bool, error) json:"-"`.

`Filter` в def (`license-activation`):
- `Struct`:
  - `"id": {GoType: "[]uint64", Ident: "id", ExpIdent: "ID", StoreIdent: "id"}` —
    генерирует условие на `f.ID` по `goqu.C("id").In(...)` (явный `ExpIdent: "ID"`
    задан потому, что `titleFirst("id")` вернул бы `"Id"` — `codegen/def/base.go:21-26`);
  - `"license_ref": {GoType: "string", Ident: "licenseRef", ExpIdent: "LicenseRef", StoreIdent: "license_ref"}` → `f.LicenseRef`;
  - `"serial": {GoType: "string", Ident: "serial", ExpIdent: "Serial", StoreIdent: "serial"}` → `f.Serial`;
  - `"token_sha256": {GoType: "string", Ident: "tokenSHA256", ExpIdent: "TokenSHA256", StoreIdent: "token_sha256"}` → `f.TokenSHA256`.
  Ключа `"query"` в `Filter.Struct` нет.
- `Query: []string{"serial", "customer"}` — шаблон `filters` для `Query` ищет
  имена в `modelAttrs` (`store.go:108`) и строит при `f.Query != ""` группу
  `OR` `ILike` по этим колонкам, читая саму строку запроса из поля `f.Query`
  (проверено на сгенерированном `VaultItemFilter` в `filters.gen.go:1855-1861`).
  Поэтому в Go-структуре фильтра обязательно присутствует `Query string`.
- `ByValue: []string{"id", "license_ref", "serial", "token_sha256"}`;
- `Store.Lookups`: только `{Fields: []string{"id"}}` → `LookupLicenseActivationByID`
  (остальной поиск идёт через `SearchLicenseActivations` с фильтрами `LicenseRef`,
  `Serial`, `TokenSHA256`, `ID` и `Sorting` по `revision`/`activated_at`).
  Максимальная ревизия по `LicenseRef` вычисляется вызовом
  `SearchLicenseActivations(ctx, s, LicenseActivationFilter{LicenseRef: ref, ...})`
  с `Limit: 1` и сортировкой по `revision DESC` (поле `sort` формата
  `"revision DESC"` — стандартный `filter.Sorting` Corteza). В индексах/схеме поле
  сортировки называется `revision` (`col=revision`). Никакого ручного SQL `MAX` не нужно.

### 1.2. `LicenseState` → таблица `system_license_state` (singleton `id = 1`)

| Go поле | Тип | `json` | `schema` tag | Назначение |
|---------|-----|--------|--------------|------------|
| `ID` | `uint64` | `json:"id,string"` | `col=id,dal=id,unique` | Всегда `1` (`const LicenseStateSingletonID uint64 = 1`) |
| `ActiveActivationID` | `uint64` | `json:"activeActivationID,string"` | `col=active_activation_id,dal=number:default0` | `ID` строки в `system_license_activations` или `0` (нет активной) |
| `LastObservedAt` | `*time.Time` | `json:"lastObservedAt,omitempty"` | `col=last_observed_at,dal=timestamp:nil` | Высокий водораздел внутреннего времени (UTC), см. раздел 5 |
| `UpdatedAt` | `*time.Time` | `json:"updatedAt,omitempty"` | `col=updated_at,dal=timestamp:nil` | Обновляется в том числе методом `LockLicenseState` |

- Индексы: только `"primary": {Attribute: "id"}`.
- `Filter` и ручная Go-структура `LicenseStateFilter`:
  - `Filter.Struct` в def: `"id": {GoType: "[]uint64", Ident: "id", ExpIdent: "ID", StoreIdent: "id"}`;
  - `Filter.ByValue`: `[]string{"id"}`, `Filter.Query`/`ByNilState` пустые;
  - Go-структура `LicenseStateFilter` содержит `ID []uint64` (`json:"id"`), встроенные
    `filter.Sorting`/`filter.Paging` и `Check func(*LicenseState) (bool, error) json:"-"`
    (генерируемое SQL-условие использует `f.ID` с `StoreIdent: "id"`, т.е. `LicenseStateFilter.ID`
    обязан называться именно так); обычное чтение singleton делается через `LookupLicenseStateByID`.
- `StoreConfig.Lookups`: `{Fields: []string{"id"}}`.
- `Rbac` (только у этого ресурса из трёх):
  ```go
  Rbac: &Rbac{Operations: map[string]RbacOperation{
      "read":     {Description: "Read license status, fingerprints, namespaces and history"},
      "activate": {Description: "Precheck and activate signed license token"},
      "assign":   {Description: "Assign and release namespace license slots"},
  }}
  ```
  Ресурс проверки в `access_control.go` — `types.LicenseStateRbacResource(0)` →
  `corteza::system:license-state/*` (операции `read`, `activate`, `assign`).
- Ручной метод на `*rdbms.Store` (не часть интерфейса `store.Storer`):
  `LockLicenseState(ctx context.Context, at time.Time) error` — через
  `s.Dialect.GOQU()` строит update `system_license_state` поля `updated_at`
  по `id = 1` и вызывает `s.ExecR(ctx, query)`; проверяет
  `res.RowsAffected() == 1`. Исполняется **первым оператором транзакции** до
  любых `SELECT` (подробности и обоснование — D-6 `research.md`).

### 1.3. `LicenseNamespace` → таблица `system_license_namespaces`

Активные резервирования слотов. Строка удаляется физически при снятии слота или
мягком удалении пространства; кто и когда снял — фиксируется в actionlog.

| Go поле | Тип | `json` | `schema` tag | Назначение |
|---------|-----|--------|--------------|------------|
| `ID` | `uint64` | `json:"id,string"` | `col=id,dal=id,unique` | PK строки резерва (snowflake, заранее назначается сервисом до `Create`) |
| `NamespaceID` | `uint64` | `json:"namespaceID,string"` | `col=namespace_id,dal=number:default0` | `ID` пространства `compose_namespace` (логическая ссылка без FK) |
| `SlotKey` | `string` | `json:"slotKey"` | `col=slot_key,dal=text:32` | `"s:<i>"` при конечном лимите, `"u:<ID>"` при безлимитном лимите |
| `CreatedAt` | `time.Time` | `json:"createdAt"` | `col=created_at,dal=timestamp:now` | Когда назначен резерв |
| `CreatedBy` | `uint64` | `json:"createdBy"` | `col=created_by,dal=number:default0` | User ID назначившего; `0` для авто-резерва внутри транзакции системного потока |

Индексы:
- `"primary": {Attribute: "id"}`;
- `"unique_namespace": {Attribute: "namespace_id"}` — не больше одного активного
  резерва на одно пространство;
- `"unique_slot_key": {Attribute: "slot_key"}` — физическая защита от двух строк
  с одним конечным ключом `"s:<i>"`.

`LicenseNamespaceFilter`:
- `ID []uint64` (`json:"id"`); `NamespaceID uint64` (`json:"namespaceID"`);
  `NamespaceIDs []uint64` (`json:"namespaceIDs"` — удобно читать резервы пачкой,
  через `goqu.C("namespace_id").In(...)` при `StoreIdent:"namespace_id"`);
  `SlotKey string` (`json:"slotKey"`); `Sorting`, `Paging`, `Check`.
- `Filter.Struct`:
  - `"id": {GoType: "[]uint64", Ident: "id", ExpIdent: "ID", StoreIdent: "id"}`;
  - `"namespace_id": {GoType: "uint64", Ident: "namespaceID", StoreIdent: "namespace_id"}` → `f.NamespaceID > 0`;
  - `"namespace_ids": {GoType: "[]uint64", Ident: "namespaceIDs", StoreIdent: "namespace_id"}` → `f.NamespaceIDs` через `In`;
  - `"slot_key": {GoType: "string", Ident: "slotKey", StoreIdent: "slot_key"}` → `f.SlotKey`;
- `ByValue: []string{"id", "namespace_id", "namespace_ids", "slot_key"}`;
- `StoreConfig.Lookups`: `{Fields: []string{"id"}}` (`LookupLicenseNamespaceByID`).
- Примечание: для `namespace_id` в сгенерированном `filters.gen.go` проверка
  условия значения scalar зависит от `ByValue` шаблона — у `uint64` шаблон
  обычно проверяет `> 0` (образец `OwnerID` → `if f.OwnerID > 0`). `namespaceID`
  в резерве всегда `> 0` (валидируется сервисом — пространство с ID 0 не
  существует), поэтому это безопасно. Для `[]uint64` `ByValue` шаблон проверяет
  `len(...) > 0` (образец `ItemID` → `if len(f.ItemID) > 0`).

### 1.4. Ручные RDBMS-адаптеры и соглашения удаления

Файлы `server/store/adapters/rdbms/`:
- `system_license_activations.go`
- `system_license_state.go`
- `system_license_namespaces.go`

Каждый содержит:
- `var _ store.LicenseActivations = &Store{}` (соответствующий интерфейс в своём
  файле — как `system_vault_items.go:26`; `rdbms.gen.go` не правим);
- все методы интерфейса из `interfaces.gen.go` (`Search*`, `Create*`, `Update*`,
  `Upsert*`, `Delete*`, `Delete*ByID`, `Truncate*`, `Lookup*ByID`), а также
  приватные вспомогательные функции пагинации/запроса по образцу
  `system_vault_items.go` (используя сгенерированные `license*InsertQuery`,
  `license*UpdateQuery`, `License*Filter` и aux-типы из `queries.gen.go`,
  `filters.gen.go`, `aux_types.gen.go`);
- `DeleteLicenseNamespaceByID`/`DeleteLicenseNamespace` физически удаляют строки
  через штатный delete query builder (потому что у модели нет `DeletedAt`);
- `LockLicenseState` дополнительно в `system_license_state.go`.

Правило ID: сервис присваивает `ID` до `Create` пакетной функцией `nextID()` в
`system/service` (проверено использование в `server/system/service/vault.go:402`),
а для `LicenseState` — фиксированный `1`.

---

## 2. Подписанные claims лицензии (внутри `Token`, не таблица БД)

Go-структуры в `server/pkg/license/claims.go` (чистый пакет; общий для сервера и
`cmd/license-tool`). Порядок объявления полей фиксирован — он определяет байты
`json.Marshal` при выпуске и совпадает с эталонным вектором:

```go
type Binding struct {
    Mode   string `json:"mode"`   // "host" | "container"
    Source string `json:"source"`
    Hash   string `json:"hash"`   // "sha256:" + 64 lowercase hex
}

type Claims struct {
    V              int                 `json:"v"` // 1
    LicenseID      string              `json:"licenseId"`
    Serial         string              `json:"serial"`
    Revision       uint64              `json:"revision"`
    Customer       string              `json:"customer"`
    IssuedAt       string              `json:"issuedAt"`   // RFC3339 UTC
    NotBefore      string              `json:"notBefore,omitempty"`
    ExpiresAt      string              `json:"expiresAt,omitempty"` // пусто = бессрочно
    GraceHours     int                 `json:"graceHours"`
    Binding        Binding             `json:"binding"`
    MaxNamespaces  *uint64             `json:"maxNamespaces"`       // nil = без лимита; 0 = 0 слотов
    NamespaceSlugs []string            `json:"namespaceSlugs,omitempty"`
    Agents         map[string][]string `json:"agents,omitempty"`
}
```

Правила `Claims.Validate()` (чистая проверка схемы без часов и привязки — возвращает
`(*CodeError)` с `code = "license_schema_invalid"` и безопасным `field`/`detail` для
сообщения вендору; коды конкретного этапа проверки см. `contracts/license-token.md`):

Канонический формат серийного номера: `LIC-XXXX-XXXX-XXXX` — префикс `LIC-` и
три группы ровно по 4 символа Crockford Base32, итого **18 символов**
(15 буквенно-цифровых + 3 дефиса). Все символы групп берутся из алфавита
`0123456789ABCDEFGHJKMNPQRSTVWXYZ` (32 символа без `I, L, O, U`; ~60 бит энтропии
как идентификатор покупки — защита от подделки обеспечивается подписью Ed25519,
а не секретностью `serial`). Эталонный токен в `contracts/test-vectors.json`
использует `LIC-7J3Q-9K2M-P4VN` (`len == 18`) и ему соответствует.

| Поле | Обязательность и ограничения |
|------|------------------------------|
| `v` | строго `1` |
| `licenseId` | непустой, парсится `uuid.Parse`, `parsed != uuid.Nil`, и `parsed.String() == licenseId` (это одним сравнением требует ровно каноническую 36-символьную форму с дефисами в lower-case) |
| `serial` | ровно 18 символов: `LIC-` + `<4 символа>` + `-` + `<4 символа>` + `-` + `<4 символа>`, каждый символ групп из алфавита `0123456789ABCDEFGHJKMNPQRSTVWXYZ` (проверяется посимвольно) |
| `revision` | целое `>= 1` |
| `customer` | `strings.TrimSpace(customer) != ""`, длина в символах `<= 200` (само значение в токене не триммится при подписи, но валидатор отклоняет чисто пробельные) |
| `issuedAt` | непустая RFC3339 строка, парсится `time.Parse(time.RFC3339, s)`; также обязано выполняться `!issuedAtTime.After(notBeforeEffectiveTime)` (`issuedAt <= notBeforeEffective`) |
| `notBefore` | опционально; если `""` при вычислении считается равным `issuedAt`; если задана — валидная RFC3339; `issuedAt <= notBeforeEffective` и `expiresAt > notBeforeEffective` (если `expiresAt` задан) обязательны |
| `expiresAt` | опционально; `""`/`omitempty` = бессрочно; если задана — RFC3339 и `expiresAt.After(notBeforeEffective)` |
| `graceHours` | целое в диапазоне `0..720` включительно (явное поле в JSON; при `omitempty` НЕ помечено — в сериализации всегда пишется `0` или число, поэтому отсутствие поля в JSON отклоняется отдельной проверкой обязательных полей) |
| `binding.mode` | `"host"` или `"container"` |
| `binding.source` | пара `(mode, source)` обязана входить в фиксированную таблицу источников D-3: `host` → `{dmi-product-uuid, machine-id, dbus-machine-id}`, `container` → `{container-cgroup-id, pod-uid, container-id-env}` |
| `binding.hash` | строка вида `sha256:` + ровно 64 символа lowercase hex (`[0-9a-f]`), декодируется в 32 байта |
| `maxNamespaces` | тег `json:"maxNamespaces"` **без `omitempty`**: `nil` при сериализации записывается как явный JSON `"maxNamespaces": null`. `*uint64` декодирует и отсутствие ключа, и JSON `null` как `nil` — оба означают «без ограничения»; JSON число `0` → указатель на `0` («0 слотов»). Отрицательное значение в JSON не декодируется в `uint64` (ошибка разбора JSON → `license_schema_invalid`); значение `> 1_000_000` отклоняется как неразумный лимит |
| `namespaceSlugs` | `nil` или `[]` = любые slug; каждый элемент непустой, `len >= 2`, `handle.IsValid(s) == true`, не `"*"`, без дублей; максимум 1024 элемента |
| `agents` | `nil`/пустая map = ни один агент не лицензирован. Каждый ключ — `handle` по regex `^[a-z0-9][a-z0-9_-]{0,63}$` (ключ `"*"` запрещён); значение — список длины `1..1024`, каждый элемент либо `"*"` (тогда список обязан состоять только из `["*"]`), либо непустой валидный `namespace slug` (правило выше, без дублей внутри одного списка). Максимум 256 разных ключей handle |

Дополнительно о строгом наличии обязательных полей в JSON:
- В Go `encoding/json` при отсутствии ключа `revision` оставит `0`, который поймается
  проверкой `revision >= 1`. При отсутствии ключа `graceHours` поле осталось бы `0`
  и было бы неотличимо от явного `0` — поэтому проверяем исходный JSON: перед
  `DisallowUnknownFields` decode проверяем наличие ключей обязательного набора
  (`v`, `licenseId`, `serial`, `revision`, `customer`, `issuedAt`, `graceHours`,
  `binding`) в сыром `map[string]json.RawMessage` (декодируем этот map из тех же
  проверенных байтов payload) — обязательный `graceHours` не может быть «неявно 0».
  Вектор содержит все 8 обязательных ключей (`"graceHours":72`).

---

## 3. Код запроса лицензии (`LICREQ1`) — передаваемая структура

Передаётся строкой `LICREQ1.<base64url_no_pad(JSON)>` или сохраняется в файл
`.lreq` (содержимое то же самое одной строкой + `\n`). Не подписывается вендором
и не является секретом (содержит только хеш публичного по природе отпечатка).

Go-структура `LicenseRequest` (порядок полей):
- `V int` (`json:"v"`) — `1`;
- `Product string` (`json:"product"`) — строго `"lowcode"`;
- `Mode string` (`json:"mode"`) — `"host"` или `"container"`;
- `Source string` (`json:"source"`) — допустимая пара с `Mode` по таблице источников;
- `Fingerprint string` (`json:"fingerprint"`) — `"sha256:<64hex>"`, совпадает с
  `HashBinding(Mode, Source, raw)` форматом;
- `GeneratedAt string` (`json:"generatedAt"`) — RFC3339 UTC;
- `WarningCode string` (`json:"warningCode,omitempty"`) — например
  `"machine_id_not_host_mounted"` или `""`.

Лимит длины строки запроса — 8192 символа (после удаления whitespace, как у токена).

---

## 4. Отпечаток и кандидаты привязки (runtime, в БД отдельно не хранятся)

### 4.1. `FingerprintCandidate` (для API статуса кандидатов и UI)
Поля Go-структуры (имена и JSON-теги совпадают с `contracts/rest-api.md` §3.1):
- `Mode string` (`json:"mode"`) — `"host"` или `"container"`;
- `Source string` (`json:"source"`) — точный идентификатор источника из таблицы источников;
- `SourceLabel string` (`json:"sourceLabel"`) — путь файла или имя env-переменной из фиксированного набора
  (НЕ значение идентификатора железа);
- `Available bool` (`json:"available"`) — источник успешно прочитан и дал валидное значение;
- `Recommended bool` (`json:"recommended"`) — `true` только у одного кандидата `host` по приоритету
  `dmi-product-uuid` → `machine-id` → `dbus-machine-id` среди доступных и с `WarningCode == ""`;
  если таких нет — `false` у всех;
- `Fingerprint string` (`json:"fingerprint"`) — `"sha256:<64 lowercase hex>"` при `Available == true`,
  иначе обязательно `""`;
- `WarningCode string` (`json:"warningCode"`) — `""` либо `"machine_id_not_host_mounted"`
  (только для конкретного источника; предупреждение о пересоздании контейнера режима
  `container` UI выводит отдельно по `mode == "container"` и в это поле не пишет);
- `UnavailableReason string` (`json:"unavailableReason"`) — `""` при `Available == true`,
  иначе один из 7 кодов причины из `BindingCheck.UnavailableReason` ниже.

### 4.2. Результат сравнения привязки (`BindingCheck`)
Поля структуры:
- `Mode string` — `"host"` или `"container"` (из подписанных claims);
- `Source string` — точный `source` из подписанных claims;
- `ExpectedHash string` — ожидаемый хеш `binding.hash` из подписанных claims (`sha256:<64hex>`);
- `CurrentHash string` — вычисленный текущий хеш (пусто, если источник недоступен; выводится
  только в защищённых admin-данных, не в логи/неавторизованные ответы);
- `Status string` — строго `"match"`, `"mismatch"` или `"unavailable"`;
- `CheckedAt time.Time` — момент проверки по внутреннему времени (в API статуса форматируется RFC3339 UTC);
- `UnavailableReason string` — `""` когда `Status != "unavailable"`, а при `Status == "unavailable"`
  один из ровно 7 кодов: `"file_not_found"`, `"permission_denied"`,
  `"empty_or_placeholder"`, `"cgroup_id_not_found"`, `"cgroup_id_ambiguous"`,
  `"env_not_set"`, `"invalid_format"`. Те же 7 значений используются в
  `FingerprintCandidate.UnavailableReason`.

Результат кэшируется в снимке с моментом последнего чтения источника (не старше 5 минут);
`Status == "mismatch"` ставит глобальную причину `binding_mismatch`, `Status == "unavailable"` —
`binding_source_unavailable`.

## 5. Внутренние часы и sidecar-файл высокого водораздела

### 5.1. Файл состояния (`LICENSE_STATE_FILE` или `/data/license-state.json`)
Структура файла — JSON (`LicenseStateFile`), права файла `0600`, атомарная запись через
`<path>.tmp` в том же каталоге → `fsync` → `rename`. Поля:
- `Version int` (`json:"version"`) — строго `1`;
- `LastObservedAt string` (`json:"lastObservedAt"`) — RFC3339 UTC последнего подтверждённого `floor`;
- `UpdatedAt string` (`json:"updatedAt"`) — RFC3339 UTC записи файла;
- `MaxRevisions map[string]RevisionRecord` (`json:"maxRevisions"`) — не более **256** записей,
  ключ — `licenseRef` (`licenseId` UUID в lower-case); значение — `RevisionRecord`:
  - `MaxRevision uint64` (`json:"maxRevision"`) — максимальная виденная ревизия этого `licenseRef` (≥1);
  - `LastSeenAt string` (`json:"lastSeenAt"`) — RFC3339 UTC последнего обновления записи, по ней
    выбираются самые давние для вытеснения при превышении 256 записей.

Объединение с БД при чтении:
- `effectiveFloorTime = max(db.LastObservedAt, parsedSidecar.LastObservedAt)` (UTC);
- для каждого запрашиваемого `licenseRef`:
  `maxRevision(ref) = max(dbHighestRevisionForLicenseRef(ref), sidecar.MaxRevisions[ref].MaxRevision)`;
- `MaxRevisions` в sidecar обновляется **после коммита** каждой успешной активации (и периодически
  вместе с `LastObservedAt`); ошибка записи sidecar логируется WARN и выставляет предупреждение в
  диагностике статуса, но не откатывает уже закоммиченную валидную активацию в БД. Высокий
  водораздел никогда не записывается в сторону уменьшения (`max(старое, новое)`).

Если при старте sidecar повреждён (невалидный JSON, версия != 1 или нечитаемые типы):
сервер не падает и продолжает работу по БД; повреждённый файл не перезаписывается молча до
сохранения диагностической копии (переименование в `<path>.corrupt-<unix>` с правами `0600`,
при ошибке rename — просто WARN и флаг блокировки слепой перезаписи до следующего успешного
полного цикла записи нового валидного состояния через новый временный файл), а в лог пишется
WARN и в статус `details.stateFile.warningCode` попадает `"state_file_corrupt"`.

## 6. Снимок прав в памяти и Runtime (`pkg/license`)

### 6.1. Неизменяемый `Snapshot` (хранится под `atomic.Pointer[Snapshot]`)
Поля после публикации никогда не мутируются; `Slots`, `Agents`, `NamespaceSlugList` и `Claims`
глубоко копируются при сборке (ни один читатель не меняет их на месте):
- `Mode string` — эффективный режим (`off`, `warn`, `enforce`; неизвестное непустое значение env
  приводится к `enforce`);
- `ConfiguredMode string` — исходная строка режима из env (пустая приводится к `"off"`);
- `InvalidModeValue bool` — `true`, если исходное непустое значение не входило в `off|warn|enforce`;
- `HasToken bool` — в снимке есть активная строка активации с токеном;
- `StaticDenyCode string` — `""` если подпись/схема/`kid`/ревизия/привязка в порядке, иначе
  точный стабильный код отказа (`license_signature_invalid`, `license_schema_invalid`,
  `license_key_unknown`, `license_verifier_unconfigured`, `binding_mismatch`,
  `binding_source_unavailable`, `license_revision_rollback`);
- `Claims *Claims` — декодированные проверенные claims (`nil` при `HasToken == false` либо
  если токен не прошёл подпись/схему — тогда выставлен `StaticDenyCode`);
- `IssuedAt time.Time` — `issuedAt` из claims (UTC; нулевое при `!HasToken` или невалидной схеме);
- `NotBefore time.Time` — эффективный `notBefore` (`claims.notBefore`, если непустой, иначе `issuedAt`);
- `ExpiresAt *time.Time` — `expiresAt` (`nil` = бессрочно либо токена нет);
- `GraceHours int` — 0..720 из claims;
- `TokenSHA256 string` — SHA-256 hex активного нормализованного токена (`""` если токена нет);
- `ActivationID uint64` — внутренний ID строки `LicenseActivation` (`0` если нет активной);
- `Slots map[uint64]SlotInfo` — только резервы по существующим **не мягко-удалённым**
  пространствам (`DeletedAt == nil`, проверено при сборке по свежему чтению БД):
  элемент `SlotInfo` имеет поля `NamespaceID uint64`, `Slug string` (свежий `Slug` из БД на
  момент сборки снимка), `SlotKey string` и `ReservedAt time.Time` (`LicenseNamespace.CreatedAt`);
- `HasNamespaceLimit bool` — `false` когда `Claims.MaxNamespaces == nil` (без лимита);
- `MaxNamespaces uint64` — значение лимита (осмысленно только при `HasNamespaceLimit == true`);
- `NamespaceSlugList []string` — список разрешённых slug из claims (`nil` или пустой срез =
  разрешены любые slug; проверяется хелпером `slugAllowed(slug)` по правилу
  `len(list) == 0 || contains(list, slug)` — никакой двусмысленности пустой map);
- `Agents map[string][]string` — неизменяемая глубокая копия карты грантов из claims
  (`nil`/пустая map = ни один агент не лицензирован в `enforce`);
- `Serial string` — серийный номер активной лицензии для статуса/аудита;
- `LicenseID string` — `licenseId` (UUID) активной лицензии для статуса/аудита;
- `Revision uint64` — `revision` активной лицензии;
- `Customer string` — `customer` активной лицензии;
- `ActiveLicenseRefMaxRevision uint64` — высокий водораздел `maxRevision` для `licenseId`
  активного токена на момент сборки (для контроля отката и диагностики);
- `LastLoadedAt time.Time` — момент последней успешной сборки снимка из БД;
- `FingerprintCheckedAt time.Time` — момент последней проверки источника отпечатка;
- `LastReloadError string` — `""` либо краткий безопасный код/текст последней ошибки перезагрузки
  БД (без DSN/паролей; прежний валидный снимок при ошибке БД остаётся действующим, а проверка
  срока продолжает идти по часам).

### 6.2. Эффективное состояние `Evaluate(effectiveNow time.Time)` (детерминированная функция)
Результат функции — структура `Evaluation` со следующими полями:
- `State string` — эффективное состояние (одно из значений `state` из `contracts/rest-api.md` §2);
- `DenyCode string` — код реальной блокировки с учётом режима (`""` в `off`/`warn` и в `valid`/`grace`);
- `ObservedCode string` — информационный код состояния для баннера (`""` при `valid`/`disabled`,
  `"license_grace_active"` при `grace`, иначе код причины состояния);
- `ExpiringSoon bool` — признак истечения ≤30 дней (при `state == "grace"` равен `false`);
- `GraceUntil *time.Time` — конец льготного периода `expiresAt + graceHours` (указатель не `nil`
  только при `state == "grace"`, иначе `nil`).

Порядок вычисления `State` и `DenyCode` (первое сработавшее условие сверху вниз):
1. Если `Mode == "off"` → `State = "disabled"`, `DenyCode = ""` (операции всегда
   разрешены; в `details.tokenState` отдельно вычисляется состояние токена без
   учёта `Mode` по тем же шагам 2–6 — поле `tokenState` в payload API).
2. Если `!HasToken` → `State = "unlicensed"`, `DenyCode = "license_missing"`.
3. Если `StaticDenyCode != ""` → `State` соответствует коду:
   - `license_verifier_unconfigured` → `verifier_unconfigured`;
   - `binding_mismatch` → `binding_mismatch`;
   - `binding_source_unavailable` → `binding_unavailable`;
   - `license_revision_rollback` → `revision_rollback`;
   - прочие (`license_signature_invalid`, `license_schema_invalid`, `license_key_unknown`)
     → `invalid`.
4. Если `now + 15 мин < IssuedAt` → `State = "not_yet_valid"`, `DenyCode = "license_clock_invalid"`.
5. Если `now + 5 мин < NotBefore` → `State = "not_yet_valid"`, `DenyCode = "license_not_yet_valid"`.
6. Если `ExpiresAt != nil`:
   - если `now.After(*ExpiresAt)` и `GraceHours == 0` → `expired` / `license_expired`;
   - `graceEnd = ExpiresAt.Add(GraceHours * time.Hour)`:
     - если `now.After(graceEnd)` → `State = "expired"`, `DenyCode = "license_expired"`;
     - если `now.After(*ExpiresAt)` (и `now <= graceEnd`, `GraceHours > 0`) →
       `State = "grace"`, `DenyCode = ""` (`GraceUntil = graceEnd`).
7. Иначе → `State = "valid"`, `DenyCode = ""`.

`ExpiringSoon`: `ExpiresAt != nil && !now.After(*ExpiresAt) && !ExpiresAt.After(now.Add(30 * 24 * time.Hour))`
(за последние 30 суток до `expiresAt`, в том числе в последний день; в `grace`
`expiringSoon = false` — там уже более сильный индикатор `grace`).

Режим `warn`: `State` вычисляется так же (для прозрачности, кроме `off`, который
даёт `disabled`), но **все методы `Check*`** в `warn` возвращают `nil` (разрешено),
лишь инкрементируя атомарные счётчики нарушений `WarnCounters` и вызывая
троттлированный callback аудита (реализуется в `LicenseService` — вне пакета
`pkg/license` либо через hook-функцию `Runtime.SetWarnObserver(fn)` без импорта
`system`/`actionlog` пакетом `pkg/license`).

---

## 7. Машина переходов состояния и неизменяемые инварианты

| Событие | Что происходит в транзакции БД | Снимок, слоты и `Enabled` | Аудит (actionlog) |
|---------|--------------------------------|---------------------------|-------------------|
| Успешная первая активация нового токена | Вставка строки в `system_license_activations`; `license_state.ActiveActivationID` устанавливается на её ID. Резервы либо приводятся к переданному `namespaceIDs`, либо сохраняются текущие (проверенные на отсутствие конфликтов с новым лимитом и списком slug). | После коммита синхронный `ReloadSnapshot` до ответа HTTP; `Namespace.Enabled` не меняется. | `license.activate` (Info; `licenseId`, `serial`, `revision`, `bindingMode`/`source`, слоты до/после, источник `api` или `bootstrap`). |
| Повтор активации токена, чей `TokenSHA256` уже есть в истории | Новая строка в `activations` НЕ вставляется никогда (защищено также unique index `token_sha256`). Если это уже текущий активный токен и набор резервов не меняется — БД не меняется (идемпотентный no-op). Если набор `namespaceIDs` передан явно и отличается — резервы приводятся к нему в той же транзакции и подтверждается указатель на существующую строку истории. | После коммита синхронный `ReloadSnapshot`; `Enabled` не меняется. | При no-op запись не добавляется. При изменении резервов — записи `license.namespace_assign`/`license.namespace_unassign` (без дублирующего `license.activate`). |
| Повторная активация ранее активированного, но сейчас НЕ активного токена из истории | Разрешено только если подпись/схема/привязка/срок валидны И его `revision == maxRevision` для этого `licenseId` И набор резервов совместим. При `revision < maxRevision` — отказ `license_revision_rollback`, 0 изменений в БД. | При успехе — синхронный `ReloadSnapshot` до ответа. | `license.activate` (Info, `reason: "reactivate_existing"`). |
| Переход `valid → grace` (наступление `now > expiresAt`) | БД не меняется | Блокировки нет; `Check*` разрешают; баннер показывает `grace`. | Один раз на переход (`license.state_change`, Severity `Warning`). |
| Переход `grace → expired` (прохождение `graceUntil`) | БД не меняется | Операции блокируются `Check*` по времени `EffectiveNow()` на каждом запросе сразу после `graceUntil` (без ожидания тикера); фоновый тикер лишь обновляет статусные отметки. | `license.state_change` (Severity `Warning`) один раз на переход. |
| Активация нового `licenseId` или новой `revision > maxRevision` | Проверка `revision > maxRevision` при перевыпуске того же `licenseId` и совместимости итогового набора резервов с новым лимитом/slug; двухфазная нормализация `SlotKey` (раздел 8); вставка строки истории и `Update` `ActiveActivationID` в той же транзакции. | Синхронный `ReloadSnapshot` после коммита; существующие резервы и `Namespace.Enabled` сохраняются при совместимости. | `license.activate` (Info; при смене прежнего токена в meta `previousLicenseId` и `previousRevision`). |
| Неуспешная попытка активации | Откат транзакции: **0 изменений** в БД (ни истории, ни `ActiveActivationID`, ни резервов). | Снимок в памяти остаётся прежним. | `license.activate_failed` (Severity `Warning`, `meta.reasonCode` и `tokenSHA256` всегда; `serial`/`licenseId`/`revision` — только если подпись и схема токена уже проверены успешно). |
| `PUT namespaces/{id}` `{reserved:true}` | Под singleton lock проверка лимита/`slug`/глобального состояния по правилам ниже → `Insert` строки `LicenseNamespace` (при уже существующем резерве того же `namespaceID` — идемпотентный успех без второй строки). | Синхронный `ReloadSnapshot` после коммита; `Enabled` не меняется. | `license.namespace_assign` (Info). |
| `PUT namespaces/{id}` `{reserved:false}` | Под singleton lock физическое удаление строки резерва, если она есть (не было — тоже успех). | Синхронный `ReloadSnapshot` после коммита; в `enforce` бизнес-доступ пространства сразу прекращается, а `Enabled` остаётся прежним. | `license.namespace_unassign` (Info; при идемпотентном no-op строка не добавляется — пишется только при реальном удалении резерва). |
| Мягкое удаление пространства (`DeleteByID`) | В общей `store.Tx` на `s`: установка `DeletedAt` и физическое удаление строки резерва этого `namespaceID`. | После коммита синхронный `ReloadSnapshot`; слот свободен. | Штатный namespace delete + `license.namespace_unassign` (`reason: "namespace_deleted"`, только если резерв существовал). |
| Перевод системных часов назад | `last_observed_at` не уменьшается (`max` старого и нового high-water). | `EffectiveNow()` не опускается ниже `floor + монотонный ход процесса`; уже истёкшая лицензия не «оживает». | Одна информационная запись WARN при шаге назад >5 мин (внутренний лог, без спама). |

Пояснение про «мгновенность» отказа при истечении:
- `CheckNamespaceBusiness` и `CheckAgentOperation` на каждом вызове вызывают
  `snapshot.Evaluate(rt.EffectiveNow())` (только сравнение 3–4 чисел `time.Time` в
  памяти — это наносекунды, без мьютекса и I/O), а не читают заранее закэшированную
  строку `state`! Поэтому после `graceUntil` запросы блокируются **в ту же секунду**
  без ожидания 60-секундного тикера. Тикер нужен лишь для фонового снятия
  статистики/аудита перехода состояния и для чтения повторной привязки из ФС и
  обновления high-water времени в БД/sidecar. Это строго сильнее SC-006 («не
  позднее 60 секунд» — достигается 0 с задержки блокировки и ≤60 с обновления
  отображаемого UI баннера, который сам опрашивает каждые 60 с или получает
  серверное `state` из каждого ответа статуса).

Правило управления слотами (`PUT namespaces/{id}` и `namespaceIDs` в активации) по режимам:

- **`reserved: false` (снятие резерва)** разрешено всегда при RBAC `assign` и интерактивном
  пользователе — в любой фазе срока, при любой привязке, при отсутствии лицензии и при
  отсутствии самого резерва (идемпотентный успех). Это позволяет освобождать место перед
  активацией меньшей лицензии.
- **`reserved: true` (назначение нового резерва на существующее не удалённое пространство)**:
  - в `enforce`: активный токен обязан существовать и иметь рабочее состояние `valid` или `grace`
    (в `grace` перестановка слотов разрешена); при нерабочем состоянии отказ — HTTP **403** с
    глобальным `DenyCode` (`license_missing`/`license_expired` и т.д.). Дополнительно проверяются
    лимит `maxNamespaces` (HTTP **409** `namespace_quota_exceeded`) и список `namespaceSlugs`
    (HTTP **409** `namespace_slug_not_licensed`).
  - в `off`/`warn` (режим планирования слотов): если активный токен есть и прошёл проверку
    подписи и схемы (`ParseAndVerify`), то его `maxNamespaces` и `namespaceSlugs` проверяются
    при назначении резерва **так же**, даже если срок токена истёк или привязка сейчас не
    совпадает (чтобы заранее распределённые слоты не оказались невалидными по квоте). Если
    активного токена, прошедшего подпись и схему, нет — число резервов в `off`/`warn` не
    ограничивается (только уникальность `namespaceID` и существование пространства).
  - при активации (`namespaceIDs` omitted/null = сохранить текущие, массив = заменить набор)
    итоговый набор резервов в любых режимах обязан удовлетворять `maxNamespaces` и
    `namespaceSlugs` активируемого токена, иначе активация отклоняется HTTP **409**
    `license_slot_conflict` (либо специфичный код по таблице `rest-api.md` §7).

## 8. Алгоритмы слотов (`SlotKey`) — детерминированные шаги

Все шаги выполняются внутри транзакции `store.Tx` с уже взятой блокировкой
`LockLicenseState` первым оператором.

### 8.1. Выбор ключа при добавлении одного резерва (`assignOne`)
Вход: список существующих строк резервов `existing` (свежие, после лока),
`effectiveMax` (если применим лимит конечный: `HasLimit=true, N`), `namespaceID`, `ID` новой строки.

1. Если среди `existing` уже есть строка с `NamespaceID == namespaceID` →
   операция идемпотентно успешна (возвращаем существующую строку, второй не создаём).
2. Если `HasLimit == false` (безлимит):
   `SlotKey = "u:" + strconv.FormatUint(newRowID, 10)`.
3. Если `HasLimit == true`:
   - если `len(existing) >= N` → ошибка `namespace_quota_exceeded` (409);
   - строим множество занятых целых `i` из ключей `existing` вида `"s:<i>"`;
     ключи `"u:..."` или `"t:..."` в нормальном состоянии при конечном лимите
     не должны встречаться (нормализованы при активации), но если встретятся —
     считаем их число в `len(existing)` (уже проверено `len(existing) < N`), а
     выбираем `i` — наименьшее целое `0 <= i < N`, не входящее в множество
     занятых `"s:<i>"`. Такой `i` гарантированно существует, так как занятых
     `"s:<i>"` ключей не больше `len(existing) < N`, и множество `{0..N-1}` имеет
     мощность `N`;
   - `SlotKey = "s:" + strconv.FormatUint(i, 10)`.

### 8.2. Нормализация при активации/замене целевого набора резервов
Вход: целевой список `namespaceIDs` (проверенный: все существуют, не удалены,
все проходят `slugAllowed`, длина `<= maxNamespaces` если лимит конечный).

1. Удаляем строки `existing`, чьих `NamespaceID` нет в целевом наборе (в БД через
   `DeleteLicenseNamespace` внутри `s`).
2. Загружаем оставшиеся строки `keep`.
3. Для каждой строки `keep` проверяем: если `HasLimit == true`, то её текущий
   `SlotKey` парсится как `"s:<i>"` с `0 <= i < N`, и этот `i` ещё не встречался у
   уже оставленных строк (при итерации в детерминированном порядке сортировки
   `keep` по `(CreatedAt ASC, ID ASC)`). Если ключ валиден и не повторяется —
   оставляем ключ как есть, фиксируем `i` в занятых.
4. Для строк, не прошедших проверку шага 3:
   - при `HasLimit == true`: сначала **одним батчем UPDATE** присваиваем им
     временные уникальные ключи `SlotKey = "t:" + FormatUint(row.ID, 10)`
     (длина ≤23 ≤32), затем в том же порядке `(CreatedAt ASC, ID ASC)` назначаем
     наименьший свободный `i` в `[0, N)` с `SlotKey = "s:<i>"`, добавляя `i` в
     занятые (промежуточный `"t:"` предотвращает конфликт unique index со старыми
     ключами других переставляемых строк);
   - при `HasLimit == false`: сразу присваиваем финальный
     `SlotKey = "u:" + FormatUint(row.ID, 10)` (промежуточный `"t:"` не нужен,
     так как `row.ID` уникален; уже корректные `"u:<own ID>"` признаны валидными
     на шаге 3 и сюда не попадают).
5. Добавляем новые строки для `namespaceIDs`, которых не было среди оставленных,
   в детерминированном порядке входного массива или сортировки по `namespaceID`
   (фиксируем **сортировку по возрастанию `namespaceID`** — детерминировано и
   не зависит от порядка элементов в JSON клиента!), выбирая им ключи по 8.1
   с учётом уже выделенных свободных индексов из шага 4 (чтобы не столкнуться с
   ключами только что переназначенных строк — ведём единое множество занятых
   ключей на всю операцию в памяти внутри лока!).

Единое множество `usedKeys` ведётся локально во всей операции и проверяется перед
каждым `Create`/`Update` — ни одна промежуточная вставка/обновление не столкнётся
с уникальным индексом, а финальный набор содержит ровно запрошенные `namespaceIDs`.

---

## 9. Структуры разрешения вызова (permit) и проверки агента

### 9.1. `LeaseClaims` (payload внутри `LICLEASE1...`, в БД НЕ хранится)
Поля строго в порядке объявления Go структуры:
- `V int` (`json:"v"`);
- `H string` (`json:"h"`);
- `M string` (`json:"m"`);
- `P string` (`json:"p"`);
- `NS string` (`json:"ns"`);
- `BH string` (`json:"bh"`);
- `ST bool` (`json:"st"`);
- `IAT int64` (`json:"iat"`);
- `EXP int64` (`json:"exp"`);
- `JTI string` (`json:"jti"`).

Проверка полей на верификаторе: `V == 1`; `H` по regex agent handle;
`M` непустой uppercase метод; `P` начинается с `/` и не длиннее 2048 символов
(без query string — в permit `P` только путь, query передаётся в самом URL и
отражается проверкой `NS`); `NS == ""` или каноническое десятичное число
`strconv.FormatUint(n, 10)` с `n > 0` (без ведущих нулей!); `ST == true` тогда и
только тогда, когда `BH == ""` (`ST == false` → `BH` ровно 64 lowercase hex);
`EXP > IAT` и `EXP - IAT <= 600`; `JTI` ровно 32 символа lowercase hex.
Подробности шагов и формат заголовка — `contracts/agent-permit.md`.

### 9.2. `AgentEndpoint` (вход провайдера адресов в `pkg/license`)
- `Handle string` (lowercase);
- `BaseURL string` (сырой конфигурационный URL; перед сравнением нормализуется);
- `Enabled bool` (для каталога/ИИ-инструментов; не отключает rule chains при
  сравнении адресов, см. D-14);
- `Source string` (`"env"`, `"settings"`, `"toolkit-env"` — для отображения в UI).

### 9.3. Виды доступа агента для правила FR-031 (`AgentAccessKind`)
- `AgentAccessDiagnostic` — health/meta/статус/список/items по GET:
  в `enforce` не блокируется правами лицензии (проверка auth/RBAC выше по стеку
  остаётся); permit на входе агента не требуется и не ставится (или снимается).
- `AgentAccessOperation` — запуск, синхронный вызов, `POST` remote tool, алиасы
  с `operation`, мутации CMDB/PTO/invest:
  в `enforce` требует `CheckAgentOperation` полностью + подписывает permit
  (на известный адрес агента).
- `AgentAccessResult` — скачивание бизнес-результатов/ВОР/извлечения файлов
  (например GET `vor.json` через прокси ПТО, remote tool `browse`/`extract`):
  проверяется как `AgentAccessOperation` (нужна глобальная `valid`/`grace` +
  грант handle + слот и slug пространства), и на агента с включённым флагом
  передаётся permit (для GET permit валиден с `st=false` и `BH` пустого тела).

---

## 10. Стабильные коды ошибок (`meta.code`) и HTTP-маппинг

Константы строк в `server/pkg/license/errors.go`:
- `CodeMissing = "license_missing"`
- `CodeExpired = "license_expired"`
- `CodeGraceActive = "license_grace_active"` (информационный код для UI баннера;
  как причина блокировки не используется — в `grace` операции разрешены!)
- `CodeSignatureInvalid = "license_signature_invalid"`
- `CodeSchemaInvalid = "license_schema_invalid"`
- `CodeKeyUnknown = "license_key_unknown"`
- `CodeVerifierUnconfigured = "license_verifier_unconfigured"`
- `CodeNotYetValid = "license_not_yet_valid"`
- `CodeClockInvalid = "license_clock_invalid"`
- `CodeBindingMismatch = "binding_mismatch"`
- `CodeBindingUnavailable = "binding_source_unavailable"`
- `CodeRevisionRollback = "license_revision_rollback"`
- `CodeNamespaceNotLicensed = "namespace_not_licensed"`
- `CodeNamespaceQuotaExceeded = "namespace_quota_exceeded"`
- `CodeNamespaceSlugNotLicensed = "namespace_slug_not_licensed"`
- `CodeSlotConflict = "license_slot_conflict"` (конфликт текущих резервов с
  новым токеном при активации — содержит список конфликтных `namespaceIDs` в
  `meta.details` только на precheck/ответе админа)
- `CodeAgentNotLicensed = "agent_not_licensed"`
- `CodeAgentNamespaceNotLicensed = "agent_namespace_not_licensed"`
- `CodeAgentEndpointNotLicensed = "agent_endpoint_not_licensed"`
- `CodeLeaseRequired = "license_lease_required"`
- `CodeLeaseInvalid = "license_lease_invalid"`
- Неоднозначность адреса (`ambiguous == true` при longest-prefix) маппится на
  ту же константу `CodeAgentEndpointNotLicensed = "agent_endpoint_not_licensed"`
  — отдельная константа не вводится (один код, без дублей).

Реализация ошибки в чистом `pkg/license`:
Дополнительный код для попытки управлять лицензией с токена системного
пользователя (не интерактивной сессии):
`CodeInteractiveUserRequired = "license_interactive_user_required"`.

Структура и API ошибок в чистом `pkg/license`:
- `type CodeError struct { Code string; Message string; Meta map[string]any }`
  с методом `Error() string` (`return e.Code + ": " + e.Message`);
- `func CodeOf(err error) string` — извлекает код через `errors.As` в `*CodeError`;
- `pkg/license` НЕ импортирует `server/pkg/errors` — ошибка полностью
  самостоятельна, циклических зависимостей нет;
- единая экспортируемая сериализация HTTP-ошибки в `pkg/license/httperror.go`:
  **`license.WriteHTTPError(w http.ResponseWriter, httpStatus int, err error)`**
  — принимает **явный** HTTP-статус от места вызова (никогда не вычисляет 200 и
  не меняет переданный статус), ставит `Content-Type: application/json`,
  вызывает `w.WriteHeader(httpStatus)` и пишет компактный JSON
  `{"error":{"message":..., "meta":{"code":..., ...безопасные details}}}`
  (для `CodeError` поля `Meta` переносятся в `meta` дополнительно к `code`,
  но только ключи из явно допустимого списка — например `field` и `details` с
  уже очищенными структурами — никаких стеков/DSN/сырого токена);
- единая функция выбора HTTP-статуса по контексту вызова (используется и
  middleware пространств, и `system/rest`, чтобы все ручки согласованы):
  `license.HTTPStatusForError(err error, kind license.HTTPErrContext) int`
  с тремя значениями `HTTPErrContext`:
  - `HTTPErrDataAccess` (доступ к данным/операциям в пространстве, запуск агента
    через платформенный HTTP endpoint, глобальный блок на `PUT reserved:true`) —
    любые лицензионные отказы → **403**;
  - `HTTPErrNamespaceLifecycle` (`namespace.Create`/`Update` enable или slug/
    `ImportRun`/`Clone` — операции жизненного цикла пространства): коды
    `namespace_quota_exceeded`, `namespace_slug_not_licensed`,
    `license_slot_conflict`, `license_revision_rollback` → **409**; все прочие
    лицензионные отказы (`license_missing`, `license_expired`, `namespace_not_licensed`,
    `binding_*` и т.д.) → **403**;
  - `HTTPErrTokenActivate` (`POST /system/license/activate`): `license_verifier_unconfigured`
    → **503**; `namespace_quota_exceeded`, `namespace_slug_not_licensed`,
    `license_slot_conflict`, `license_revision_rollback` → **409**; прочие
    ошибки присланного токена (`license_signature_invalid`, `license_schema_invalid`,
    `license_key_unknown`, `license_expired`, `license_not_yet_valid`,
    `license_clock_invalid`, `binding_mismatch`, `binding_source_unavailable`) → **400**;
    `license_interactive_user_required` → **403**.
  Полная пользовательская таблица — в `contracts/rest-api.md` раздел 7.
- RBAC-отказы (нет права `license.read`/`activate`/`assign`) обрабатываются
  стандартно: `errors.ServeHTTPWithCode(w, r, http.StatusForbidden, err, true)`
  (тело `{"error":{"message":...}}`), лицензионными кодами не маскируются.

---

## 11. Матрица сервисных guards пространств (точные методы по коду)

Легенда колонок:
- **T (target)** — какой `namespaceID` проверяется: `arg` (аргумент `namespaceID`),
  `model` (`m.NamespaceID` загруженного модуля из БД), `field` (поле структуры
  объекта/фильтра), `old+new` (и старый, и новый при переносе между пространствами).
- **Режим**: `B` — стандартный `CheckNamespaceBusiness` (требует слот и глобальное
  рабочее состояние в `enforce`); `F` — фильтрация списка через обёрнутый
  `filter.Check` (сохраняет исходный `Check`!).

| Файл | Методы (публичные) | T / Режим / примечание |
|------|--------------------|------------------------|
| `compose/service/record.go` | `Find`, `FindN`, `Iterator`, `BulkModifyByFilter`, `RecordExport` | Guard размещается внутри блока `err = func() error { ... }()` ПОСЛЕ штатной проверки `filter.NamespaceID == 0` и загрузки модуля `m` через `loadModule` — и проверяет `m.NamespaceID` через `B` (штатная ошибка невалидного ID не меняется). Если конкретный из перечисленных методов по существующему контракту штатно допускает cross-namespace `NamespaceID == 0`, то при `0` вместо ошибки применяется `F` — фильтрация выборки по слотам через композицию с существующим `filter.Check` |
| `compose/service/record.go` | `FindByID`, `Report`, `ReportWithOptions`, `DatasourcePreview`, `SearchRevisions`, `RestoreRevision`, `DeleteByID`, `UndeleteByID`, `Organize`, `TriggerScript` | после штатной проверки/загрузки `m` (`loadModuleCombo` или `loadModule`) → guard по `m.NamespaceID` до `dal`/DAL-операций |
| `compose/service/record.go` | `Create`, `Update`, `Bulk` | `Create`: после `loadModuleCombo` (строка 1606 `m.NamespaceID`) guard до `procCreate`/записи DAL; `Update`: внутри блока загрузки `m` (`m.NamespaceID`) до записи; `Bulk`: в существующем блоке «pre-verify all» (`record.go:1286-1298`, до основного цикла обработки элементов) проверяются все `p.NamespaceID` / `p.Record.NamespaceID` через `CheckNamespaceBusiness` — при любом нарушении весь `Bulk` возвращает ошибку **до исполнения первого элемента** (независимо от `skipFailed`: атомарный по лицензии отказ без половинчатых записей) |
| `compose/service/record.go` | `Validate`, `DupDetection`, `CreateSynthetic`, `RemoveSynthetic` | `m.NamespaceID` / `rec.NamespaceID` (при `m != nil` берём `m.NamespaceID`) → `B` |
| `compose/service/record.go` | `SearchSensitive` | `F` по каждому загруженному модулю (`m.NamespaceID`) или проверка `filter.NamespaceID` |
| `compose/service/import_session.go` | `Create` | `namespaceID` + проверка `moduleID` (`m.NamespaceID`) → `B` до разбора файла/envoy |
| `compose/service/import_session.go` | `FindByID`, `DeleteByID` | метаданные сессии импорта — не блокируются guard (запуск импорта через `record.Create` и HTTP middleware всё равно блокируется; удаление черновика сессии допустимо) |
| `compose/service/module.go` | `Find`, `FindByID`, `FindByName`, `FindByHandle`, `FindByAny`, `Create`, `Update`, `DeleteByID`, `UndeleteByID`, `SearchSensitive` | `Find`: по `filter.NamespaceID` (`B` или `F`); `FindBy*`: `namespaceID` аргумент `B` после загрузки модели (`m.NamespaceID`); `Create`: `new.NamespaceID` `B`; `Update`: старый `m.NamespaceID` и `upd.NamespaceID` (`old+new` если меняется) `B`; `DeleteByID`/`UndeleteByID`: `namespaceID`/`m.NamespaceID` `B` (замечание: `DeleteByID`/`UndeleteByID` модулей внутри нелицензированного пространства — бизнес-структурное изменение, блокируется по FR-018 «модули», в отличие от метаданных самого namespace) |
| `compose/service/page.go` | `FindByID`, `FindByHandle`, `FindByPageID`, `FindBySelfID`, `Find`, `Tree`, `Reorder`, `Create`, `Update`, `DeleteByID`, `UndeleteByID`, `UpdateIcon` | одиночные и `Tree`/`Reorder`: `arg`/`m` (`nsID` страницы) `B`; `Find` по `filter.NamespaceID` `B`/`F`; `Create` `new.NamespaceID` `B`; `Update` `old+new` `B` |
| `compose/service/page_layout.go` | `FindByID`, `FindByHandle`, `FindByPageLayoutID`, `Find`, `Create`, `Reorder`, `Update`, `DeleteByID`, `UndeleteByID` | аналогично `namespaceID` аргумента/объекта/фильтра (`B`/`F`), `Update` `old+new` |
| `compose/service/chart.go` | `Find`, `FindByID`, `FindByHandle`, `Create`, `Update`, `DeleteByID`, `UndeleteByID` | аналогично |
| `compose/service/attachment.go` | `Find`, `FindByID`, `DeleteByID`, `OpenOriginal`, `OpenPreview`, `CreatePageAttachment`, `CreateRecordAttachment`, `CreateRecordAttachmentVersion`, `ListVersions`, `CreateDocumentAttachment`, `CreateImported` | по `filter.NamespaceID`/`att.NamespaceID`/`namespaceID` `B`, но `namespaceID == 0` (глобальные иконки) пропускается без guard (0 не является пространством); `Find` с `NamespaceID == 0` и `Kind != IconAttachment` штатно сам возвращает `InvalidNamespaceID` (строка 147-148) — guard ставится после этой проверки |
| `compose/service/attachment.go` | `CreateIconAttachment`, `CreateNamespaceAttachment` | **не** лицензируются слотом (`namespaceID == 0`, системные/создаваемые иконки); файл скачивания через custom `compose/rest/attachment.go` handler — если в URL есть `namespaceID`, его уже закрывает middleware; если URL по `attachmentID` без namespace — в handler перед `OpenOriginal` загрузить `att` и вызвать guard по `att.NamespaceID` (добавляется в hand-written `rest/attachment.go` список проверяемых мест) |
| `compose/service/record_draft.go` | `List`, `Save` | `f.NamespaceID` / `d.NamespaceID` `B`; при `0` в `List` — фильтр по слотам |
| `compose/service/record_draft.go` | `Delete`, `Clear` | `B` — оба метода уже загружают строки `set` черновиков (`record_draft.go:124-129` и `145-150`, у каждого `d.NamespaceID`); перед первым `DeleteComposeRecordDraftByID` выполняется pre-verify всех `d.NamespaceID` через `CheckNamespaceBusiness` — при любом нарушении ни одна строка не удаляется, метод возвращает лицензионную ошибку |
| `compose/service/etl.go` | `Find`, `FindByID`, `Create`, `Update`, `Delete`, `Run` | `Run` и `Create`/`Update` (по `j.NamespaceID` старому и новому) — `B`; `FindByID`/`Delete`/`Find` — после загрузки `j.NamespaceID` `B` (для `Run` дополнительно проверяется `j.NamespaceID` непосредственно перед запуском работы) |
| `compose/service/connector.go` | `Fetch` | `mod.NamespaceID` `B` (при `mod.NamespaceID > 0`); `Test` конфига без namespace — по решению: тест сети до конкретного модуля не даёт данных пространства, оставляем вне guard (или проверяем `cfg` только через RBAC хендлера) |
| `compose/service/data_privacy.go` | `FindModules` и методы privacy с `NamespaceID` | по `filter.NamespaceID` `B`/`F` — только исключая записи нелицензированных пространств из выборки |
| `compose/service/namespace.go` | `Create`, `Update`/`updater` (включая `DeleteByID`, `UndeleteByID` — общий хук по `old` vs `ns` после `fn`), `Clone`, `ImportRun`, `Find` | `Create` — транзакционный резерв внутри `s`; `updater` после `fn` и до `UpdateComposeNamespace(ctx, s, ns)` — `licenseHookOnNamespaceUpdate(ctx, s, old, ns)` (транзакционные проверки переходов `Enabled`/`Slug`/`DeletedAt` и мутации слота); `Clone` и `ImportRun` — проверка источника (`B` на чтение источника при экспорте/клонировании) и транзакционный резерв создаваемого `dup` внутри их `store.Tx` `s`; `Find` — композиция `filter.Check` с фильтром слота для вызывающих без `CanReadLicense` (в `off`/`warn` фильтр слота не применяется); `FindByID`/`FindByHandle`/`FindByAny` — **не блокируются** (чтение метаданных namespace с `CanReadNamespace`, нужно админке и RBAC) |
| `compose/service/kafka_ingest.go` | цикл consumer до `FetchMessage` + обработчик `process` | `CheckNamespaceBackground(m.NamespaceID)` → пауза `paused_license` (D-13), не DLQ и не commit |
| `compose/service/pages_rag.go` | `fetchBlockData` / обход страниц при crawl | `ns.ID`/`namespaceID` слот проверяется до `Report`/чтения записей — ошибка лицензии пропускает блок без записи эмбеддингов (Debug-лог, per-block recover остаётся) |
| `pkg/rulesgo/engine.go` | `Engine.Run` | `chain.NamespaceID` (если >0) до обхода узлов → возврат непустого `ChainResult` с `Success=false` и типизированную ошибку |
| `pkg/rulesgo/nodes.go` (`crudExecutor`), `upsert.go` | `Execute` | `nsID` (уже вычисленный с учётом `ec.Get("namespaceID")`) при `nsID > 0` → `CheckNamespaceBusiness` до switch/LookupModule |

Проверка целостности сигнатур и интерфейсов:
- Все guards вызывают `license.Default()` (из `pkg/license`) либо
  `systemService.DefaultLicense` для транзакционных операций с `s` — сигнатуры
  публичных сервисных методов, `NamespaceService`, `recordAccessController`,
  `namespaceAccessController` **не меняются**.
- В тестах, где runtime поставлен в `enforce` вручную, `t.Cleanup` возвращает
  прежний `license.Default()` (сохранённый через `orig := license.Default()`).

---

## 12. Связи сущностей (обзор)

```text
Vendor Ed25519 private key (вне сервера, файл PEM 0600)
   └── signs ──> Signed License Token (LIC1.kid.payload.sig)
                     │ claims: licenseId, serial, revision, customer, даты,
                     │         graceHours, Binding(mode,source,hash),
                     │         maxNamespaces, namespaceSlugs, agents{handle→slugs}
                     ▼
        LicenseActivation (system_license_activations — immutable история,
                           хранит Token json:"-", TokenSHA256, денормализацию)
                     ▲ ID
                     │ active_activation_id (один указатель)
        LicenseState (system_license_state — singleton id=1, last_observed_at)
                     │
        LicenseNamespace (system_license_namespaces — активные резервы:
                          namespace_id UNIQUE, slot_key UNIQUE)
                     │ namespace_id (логическая ссылка, без FK)
                     ▼
        Compose Namespace (существующая compose_namespace; Enabled и DeletedAt
                           НЕ меняются лицензионной машиной состояний, кроме
                           штатного DeleteByID администратора, который
                           освобождает слот в той же транзакции)

LicenseService (system/service) ── ReloadSnapshot после коммита ──► license.Runtime (atomic snapshot)
                                                                        │ O(1) Check*
        rulesgo / aiagent / compose service guards / REST middleware / pto proxy
                                                                        │ CheckAgentOperation OK
                                                                        ▼
                                                          HMAC Permit (LICLEASE1, X-License-Lease)
                                                                        │ HTTP
                                                                        ▼
                                                     Агент (sdk.RequireLicenseLease / sdk.Service):
                                                     verify HMAC → route/ns/body/stream → jti once → handler
```

Секреты и ключи в модели данных:
- В БД и sidecar файлах **нет** ни приватных ключей вендора, ни HMAC-секретов
  разрешений, ни открытых UUID железа.
- Подписанный токен хранится в БД как открытая текстовая строка (`dal=text`),
  потому что это не bearer-секрет: криптографическая подпись доказывает права, а
  токен без совпадения `fingerprint` хеша этого сервера на другом железе бесполезен.
  Это обоснование несекретности относительно принципа IV конституции зафиксировано
  также в `plan.md` Constitution Check.


## 13. Приложение A — канонический реестр ограниченных полей (`Entity.field`)

Этот реестр фиксирует однозначные идентификаторы полей с типовыми, диапазонными,
перечислимыми и обязательностными ограничениями для трассировки задач в `tasks.md`.
Каноническим определением ограничений остаётся секция сущности (ссылка в задачах:
`data-model.md (Entity.field, ...)` — сами ограничения в текст задачи не переписываются,
если задача не добавляет своящийся к месту вызова аспект, который прямо отмечается).

| Entity | Определение | Ограниченные поля (`Entity.field`) |
|--------|-------------|-------------------------------------|
| `LicenseActivation` | §1.1 | LicenseActivation.ID, LicenseActivation.LicenseRef, LicenseActivation.Serial, LicenseActivation.Revision, LicenseActivation.Customer, LicenseActivation.Token, LicenseActivation.TokenSHA256, LicenseActivation.IssuedAt, LicenseActivation.NotBefore, LicenseActivation.ExpiresAt, LicenseActivation.GraceHours, LicenseActivation.BindingMode, LicenseActivation.BindingSource, LicenseActivation.FingerprintHash, LicenseActivation.ActivatedAt, LicenseActivation.ActivatedBy |
| `LicenseState` | §1.2 | LicenseState.ID, LicenseState.ActiveActivationID, LicenseState.LastObservedAt, LicenseState.UpdatedAt |
| `LicenseNamespace` | §1.3 | LicenseNamespace.ID, LicenseNamespace.NamespaceID, LicenseNamespace.SlotKey, LicenseNamespace.CreatedAt, LicenseNamespace.CreatedBy |
| `LicenseActivationFilter` | §1.1 (фильтр) | LicenseActivationFilter.ID, LicenseActivationFilter.LicenseRef, LicenseActivationFilter.Serial, LicenseActivationFilter.TokenSHA256, LicenseActivationFilter.Query |
| `LicenseNamespaceFilter` | §1.3 (фильтр) | LicenseNamespaceFilter.ID, LicenseNamespaceFilter.NamespaceID, LicenseNamespaceFilter.NamespaceIDs, LicenseNamespaceFilter.SlotKey |
| `LicenseStateFilter` | §1.2 (фильтр) | LicenseStateFilter.ID |
| `Claims` | §2 | Claims.V, Claims.LicenseID, Claims.Serial, Claims.Revision, Claims.Customer, Claims.IssuedAt, Claims.NotBefore, Claims.ExpiresAt, Claims.GraceHours, Claims.Binding, Claims.MaxNamespaces, Claims.NamespaceSlugs, Claims.Agents |
| `Binding` | §2 (type Binding) | Binding.Mode, Binding.Source, Binding.Hash |
| `LicenseRequest` | §3 | LicenseRequest.V, LicenseRequest.Product, LicenseRequest.Mode, LicenseRequest.Source, LicenseRequest.Fingerprint, LicenseRequest.GeneratedAt, LicenseRequest.WarningCode |
| `FingerprintCandidate` | §4.1 | FingerprintCandidate.Mode, FingerprintCandidate.Source, FingerprintCandidate.SourceLabel, FingerprintCandidate.Available, FingerprintCandidate.Recommended, FingerprintCandidate.Fingerprint, FingerprintCandidate.WarningCode, FingerprintCandidate.UnavailableReason |
| `BindingCheck` | §4.2 | BindingCheck.Mode, BindingCheck.Source, BindingCheck.ExpectedHash, BindingCheck.CurrentHash, BindingCheck.Status, BindingCheck.CheckedAt, BindingCheck.UnavailableReason |
| `LicenseStateFile` | §5.1 | LicenseStateFile.Version, LicenseStateFile.LastObservedAt, LicenseStateFile.UpdatedAt, LicenseStateFile.MaxRevisions |
| `RevisionRecord` | §5.1 (значение MaxRevisions) | RevisionRecord.MaxRevision, RevisionRecord.LastSeenAt |
| `Snapshot` | §6.1 | Snapshot.Mode, Snapshot.ConfiguredMode, Snapshot.InvalidModeValue, Snapshot.HasToken, Snapshot.StaticDenyCode, Snapshot.Claims, Snapshot.IssuedAt, Snapshot.NotBefore, Snapshot.ExpiresAt, Snapshot.GraceHours, Snapshot.TokenSHA256, Snapshot.ActivationID, Snapshot.Slots, Snapshot.HasNamespaceLimit, Snapshot.MaxNamespaces, Snapshot.NamespaceSlugList, Snapshot.Agents, Snapshot.Serial, Snapshot.LicenseID, Snapshot.Revision, Snapshot.Customer, Snapshot.ActiveLicenseRefMaxRevision, Snapshot.LastLoadedAt, Snapshot.FingerprintCheckedAt, Snapshot.LastReloadError |
| `SlotInfo` | §6.1 (элемент Slots) | SlotInfo.NamespaceID, SlotInfo.Slug, SlotInfo.SlotKey, SlotInfo.ReservedAt |
| `Evaluation` | §6.2 | Evaluation.State, Evaluation.DenyCode, Evaluation.ObservedCode, Evaluation.ExpiringSoon, Evaluation.GraceUntil |
| `LeaseClaims` | §9.1 | LeaseClaims.V, LeaseClaims.H, LeaseClaims.M, LeaseClaims.P, LeaseClaims.NS, LeaseClaims.BH, LeaseClaims.ST, LeaseClaims.IAT, LeaseClaims.EXP, LeaseClaims.JTI |
| `AgentEndpoint` | §9.2 | AgentEndpoint.Handle, AgentEndpoint.BaseURL, AgentEndpoint.Enabled, AgentEndpoint.Source |
| `CodeError` | §10 | CodeError.Code, CodeError.Message, CodeError.Meta |

Правило проверки полноты `tasks.md`: каждый `Entity.field` из этого реестра встречается
хотя бы в одной задаче **реализации** с явной ссылкой на `data-model.md` и этим точным
идентификатором в описании задачи.

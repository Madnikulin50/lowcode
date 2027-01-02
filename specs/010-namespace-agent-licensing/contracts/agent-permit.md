# Contract: Разрешения на вызов агентов (`X-License-Lease`), middleware SDK и матрица маршрутов

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Protocol version**: `LICLEASE1` (v1)

Назначение: дополнительная защита прямого HTTP-вызова контейнера агента внутри
сети развёртывания в обход платформы. Разрешение выписывает **только платформа**
после успешной проверки лицензии; агент проверяет лишь подлинность разрешения,
его привязку к этому конкретному HTTP-запросу, срок и одноразовость. Файл лицензии
и приватный ключ вендора на агенте не используются.

Эталонные байты, ключи деривации и токены — в разделе `lease` файла
[`test-vectors.json`](./test-vectors.json). Этот файл целиком копируется
**побайтово одинаковым** в оба репозитория под одним и тем же именем:
`testdata/license_contract_vectors.json` — то есть:
- `server/pkg/license/testdata/license_contract_vectors.json` (монорепа — тесты
  `fingerprint`, `licenseToken` и `lease`);
- `pnp-agent-sdk/testdata/license_contract_vectors.json` (внешний репозиторий
  SDK — тесты читают поле `lease` этого же файла через `json.Unmarshal` в struct
  с полем `Lease`, остальные верхнеуровневые поля игнорируются штатно; тесты SDK
  не обращаются к монорепе). Одинаковое имя позволяет при наличии соседних
  локальных клонов одним `cmp` проверить, что векторы не разъехались.

---

## 1. Секреты и окружение

| Переменная окружения | Где читается | Смысл и правила |
|----------------------|--------------|-----------------|
| `AGENT_SHARED_SECRET` | сервер и агенты (уже существующая) | Общий секрет развёртывания. Для permit используется как источник ключа, если не задан `LICENSE_LEASE_SECRET`. В permit, логи, БД или API не выводится |
| `LICENSE_LEASE_SECRET` | сервер и агенты (новая, опциональная) | Непустое значение после `strings.TrimSpace` заменяет `AGENT_SHARED_SECRET` как источник ключа permit. Позволяет разделить секрет входа агентов и секрет подписи permit; на сервере и на каждом проверяющем агенте должна совпадать парой |
| `AGENT_LICENSE_REQUIRED` | **только агенты** (на сервере платформы не читается) | Включает обязательность permit на защищённых маршрутах этого агента. Допустимы значения (без учёта регистра после trim): `true` или `1` → включено; `""` (пусто/не задано), `false` или `0` → выключено. **Любое другое непустое значение** (например `yes`, `on`, `tru`) считается ошибкой конфигурации: процесс агента отказывается запускать HTTP-сервер (fail fast в `Listen`/`main`), а в тестовом вызове `Router()` middleware отвечает fail-closed HTTP 503 `{"error":"license_lease_not_configured"}`. Опечатка не отключает защиту молча |

Правило выбора сырого секрета на обеих сторонах одинаковое:
`secret = strings.TrimSpace(os.Getenv("LICENSE_LEASE_SECRET"))`; если `secret == ""` —
`secret = strings.TrimSpace(os.Getenv("AGENT_SHARED_SECRET"))`.
Пустой итоговый `secret` при `AGENT_LICENSE_REQUIRED=true` (или при `ForceVerify`
probe-обработчика без секрета) — ошибка конфигурации (поведение как выше:
fail fast при старте сервера агента, HTTP 503 `license_lease_not_configured` на
middleware при прямом тестовом вызове).

**Деривация ключа подписи** (один раз при создании verifier/issuer, в памяти):
```text
derivedKey = HMAC_SHA256(key = UTF8(secret), msg = UTF8("lowcode-license-lease:v1"))
```
`derivedKey` — ровно 32 байта. Проверяется тест-вектором `lease.derivedKeyHex`.

---

## 2. Формат разрешения и claims

Строка permit:
```text
permit     = "LICLEASE1" "." payloadB64 "." macB64
payloadB64 = base64.RawURLEncoding(payloadJSON)   ; без '=' padding, Strict при декоде
macB64     = base64.RawURLEncoding(HMAC_SHA256(derivedKey, UTF8("LICLEASE1." + payloadB64)))
```
MAC считается по ASCII-строке `"LICLEASE1."` + **исходный строковый сегмент**
`payloadB64` из переданного заголовка. Пересериализация JSON для проверки MAC
не выполняется. Длина всей строки permit — **не более 4096 символов**, внутри
неё не должно быть ни одного пробельного символа (`unicode.IsSpace` запрещён).
Заголовок — строго один (`len(r.Header.Values("X-License-Lease")) == 1`).

Имя заголовка — константа:
- в платформе `pkg/license.HeaderLicenseLease = "X-License-Lease"`;
- в SDK `sdk.LicenseLeaseHeader = "X-License-Lease"`.

### 2.1. `LeaseClaims` — порядок полей обязателен
Go struct с полями строго в этом порядке (совпадает с `canonicalPayloadJSON` векторов):

| Порядок | Поле Go | JSON тег | Тип | Валидация |
|---------|---------|----------|-----|-----------|
| 1 | `V` | `json:"v"` | `int` | ровно `1` |
| 2 | `H` | `json:"h"` | `string` | `handle` агента, regex `^[a-z0-9][a-z0-9_-]{0,63}$` |
| 3 | `M` | `json:"m"` | `string` | HTTP-метод в верхнем регистре, regex `^[A-Z][A-Z0-9-]{0,15}$` |
| 4 | `P` | `json:"p"` | `string` | путь запроса **без query и fragment**: начинается с `/`, длина `1..2048`, не содержит `?` или `#` (сравнение на верификаторе — с `r.URL.EscapedPath()`, пустой path приводится к `"/"`) |
| 5 | `NS` | `json:"ns"` | `string` | либо `""` (без пространства), либо каноническое десятичное целое `uint64 > 0` без ведущих нулей (`strconv.FormatUint(n, 10) == NS`) |
| 6 | `BH` | `json:"bh"` | `string` | при `ST == false` — ровно 64 символа lowercase hex (`[0-9a-f]{64}`, SHA-256 тела); при `ST == true` — обязательно `""` |
| 7 | `ST` | `json:"st"` | `bool` | режим потокового тела (предикат в разделе 3) |
| 8 | `IAT` | `json:"iat"` | `int64` | Unix-секунды UTC; `IAT > 0` |
| 9 | `EXP` | `json:"exp"` | `int64` | Unix-секунды UTC; `EXP > IAT` и `EXP - IAT <= 600` (максимальный выпуск TTL 10 минут; платформа выпускает по умолчанию **120 с**) |
| 10 | `JTI` | `json:"jti"` | `string` | ровно 32 символа lowercase hex от 16 случайных байт `crypto/rand` |

Платформа выпускает claims с `IAT = nowUTC.Unix()` (по внутренним часам сервера,
`EffectiveNow` — чтобы перевод часов сервера назад не выписывал permit в прошлое
относительно уже виденного времени; перекос часов между сервером и агентом
компенсируется допуском 30 с), `EXP = IAT + 120`, свежим `JTI` через `crypto/rand`
(при ошибке чтения `crypto/rand` выпуск permit возвращает ошибку — никакого
fallback на `math/rand`).

---

## 3. Потоковый режим тела (без чтения многогигабайтных файлов)

Константа: `MaxBodyHashBytes = 8 << 20` (`8388608` байт = 8 МиБ). В SDK совпадает с
существующим лимитом `readBody` (`pnp-agent-sdk/http.go:46-52`).

Детерминированный предикат по фактическому HTTP `ContentLength`:
```text
isStream(contentLength) = (contentLength < 0) || (contentLength > MaxBodyHashBytes)
```
- На сервере платформы `http.Request.ContentLength` перед отправкой и на стороне
  агента `r.ContentLength` при приёме одинаковы для тела по проводу (`0` — нет
  тела, `N > 0` — фиксированная длина, `-1` — chunked/неизвестная длина). Если
  между платформой и агентом есть прокси, меняющий chunked на фиксированный
  Content-Length или обратно, режим `st` не совпадёт и permit отклонится — для
  permit-требующих прямых сетевых маршрутов docker-сети платформа обращается к
  агенту **напрямую по `entry.BaseURL` без промежуточного переписывающего прокси**
  (прямая docker-сеть стендов — штатный режим).

Правила обработки тела на верификаторе:
- Если `ST == true`:
  - верификатор **ни разу не вызывает `r.Body.Read`** и не подменяет/не закрывает
    `r.Body` (юнит-тест передаёт reader, паникующий при `Read`);
  - `BH` валидируется равным `""` ещё на этапе схемы;
  - в обработчик уходит исходный непрочитанный поток (загрузка файла до 2 ГиБ в
    ПТО не буферизуется в оперативной памяти). Защиту этого permit дают подпись
    HMAC, привязка к `POST` и точному пути с `kitID` и `namespaceID`, короткий
    срок жизни и одноразовый `jti`.
- Если `ST == false`:
  - читаются байты `raw` через `io.ReadAll(io.LimitReader(r.Body, MaxBodyHashBytes+1))`
    (только после прохождения дешёвых проверок HMAC, схемы, маршрута и срока из
    раздела 4 — мусорные просроченные запросы не заставляют читать 8 МиБ тела);
  - если `len(raw) > MaxBodyHashBytes` → отказ `reason = "body"`;
  - проверяется `lowercaseHex(SHA256(raw)) == claim.BH` (для пустого тела — это
    стандартный SHA-256 от нулевого числа байт `e3b0c442...b855` — вычисляется
    через `sha256.Sum256(raw)`, не константой в коде) → несовпадение даёт
    `reason = "body"`;
  - после совпадения тело восстанавливается для обработчика:
    `r.Body = io.NopCloser(bytes.NewReader(raw))`,
    `r.ContentLength = int64(len(raw))`,
    `r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }`.

---

## 4. Порядок проверки в middleware агента (строгий порядок шагов)

Middleware создаётся конструктором с параметрами `LeaseOptions` (см. раздел 6) и
держит указатель на **общий экземпляр состояния `leaseVerifierState`** (`mu sync.Mutex`,
`seen map[string]int64` — значение `JTI → expiryDeadlineUnix = claim.EXP + 30`,
`lastCleanup int64`). При построении одного middleware для нескольких маршрутов
все эти маршруты разделяют один `leaseVerifierState`.

Обозначения ответов отказа (все с `Content-Type: application/json` и
`Cache-Control: no-store`, без стеков и без ожидаемых/полученных значений ключей):
- `503` — `{"error":"license_lease_not_configured"}`;
- `403` без permit — `{"error":"license_lease_required"}`;
- `403` невалидный permit — `{"error":"license_lease_invalid","reason":"<reason>"}`
  где `<reason>` — одно из строго фиксированных значений: `"malformed"`,
  `"signature"`, `"request"`, `"not_yet_valid"`, `"expired"`, `"stream"`,
  `"body"`, `"namespace"`, `"replay"`, `"header"`.
Обратите внимание: поле `"error"` в ответах агента — **строка** (конвенция
`jsonError` в `pnp-agent-sdk/http.go:42-44` — отличается от объекта `error` в
сервисных ответах самой платформы Corteza). Контракт probe (раздел 7) это учитывает.

Шаги выполнения на каждый HTTP-запрос к защищённому маршруту:
1. Если `!opts.invalidEnv && !opts.Required && !opts.ForceVerify` → немедленно
   `next.ServeHTTP(w, r)` (legacy-режим: заголовок `X-License-Lease` полностью
   игнорируется, тело не трогается — даже если заголовок мусорный). При
   `opts.invalidEnv == true` шаг 1 не пропускает запрос, управление переходит к
   шагу 2 (fail-closed HTTP 503).
2. Проверка конфигурации verifier: если конфигурация секрета/handle невалидна
   (пустой `Secret` при необходимости проверки, пустой/невалидный `Handle`,
   неразбираемое значение env `AGENT_LICENSE_REQUIRED` переданное в конструктор
   из env) → HTTP **503** `license_lease_not_configured`, handler не вызывается.
3. Заголовок:
   - `len(r.Header.Values(HeaderName)) == 0` → HTTP **403** `license_lease_required`;
   - `len(...) > 1` → 403 `reason = "header"`;
   - значение пустое, длина `> 4096` или содержит `unicode.IsSpace` → 403
     `reason = "malformed"`.
4. Разбор по `.` ровно на 3 сегмента, `parts[0] == "LICLEASE1"` → иначе 403
   `reason = "malformed"`.
5. `macBytes` = `base64.RawURLEncoding.Strict().DecodeString(parts[2])` —
   успех и `len(macBytes) == 32` (иначе 403 `reason = "signature"`);
   вычисление ожидаемого HMAC по строке `"LICLEASE1." + parts[1]` и сравнение
   через `hmac.Equal` — несовпадение → 403 `reason = "signature"`.
6. Декодирование `payloadJSON` из `parts[1]` (`Strict`, длина ≤ 4096 байт) и
   строгий `json.Decoder` (`DisallowUnknownFields()`) в `LeaseClaims` + проверка
   `io.EOF` следующего токена декодера + валидация полей из таблицы 2.1 → при
   любой ошибке 403 `reason = "malformed"`.
7. Сверка привязки к маршруту и агенту:
   - `claim.H == opts.Handle` (сравнение с handle сервера из конфигурации SDK/
     middleware, НЕ из заголовка/тела запроса и НЕ из динамического URL);
   - `claim.M == strings.ToUpper(r.Method)`;
   - `claim.P == escapedPath(r)` где `escapedPath` = `r.URL.EscapedPath()`, а
     если результат `""` — `"/"`.
   Несовпадение любого → 403 `reason = "request"`.
8. Временное окно (допуск `skew = 30` секунд, `nowSec` из `opts.Now` или `time.Now`):
   - `nowSec < claim.IAT - 30` → 403 `reason = "not_yet_valid"`;
   - `nowSec > claim.EXP + 30` → 403 `reason = "expired"`.
   (Для вектора `future-iat` при `nowUnix` результат именно `not_yet_valid`, для
   вектора `expired` — `expired`, что записано в поле `expectedResult` вектора.)
9. Режим тела и проверка тела (раздел 3): `claim.ST` обязан равняться
   `isStream(r.ContentLength)` (несовпадение → 403 `reason = "stream"`); в
   непотоковом режиме проверка SHA-256 и восстановление `r.Body` (`body` при
   несовпадении). В потоковом режиме тело не читается.
10. Проверка пространства (после проверки `BH`, на уже проверенных байтах тела):
    - Из query `r.URL.Query()` берутся все значения ключа `"namespaceID"`:
      каждое `strings.TrimSpace(v)` — пустое или `"0"` считается отсутствием;
      непустое нечисловое (`strconv.ParseUint(v, 10, 64)` ошибка) → отказ
      `reason = "namespace"`; непустые значения нормализуются
      `strconv.FormatUint(n, 10)` (`n > 0`). Если среди них более одного разного
      значения — отказ `namespace`; иначе `qNS` = единственное значение или `""`.
    - Из тела: только если `!claim.ST` и в `strings.TrimLeft(string(raw), " \t\r\n")`
      первый байт — `'{'`: пробуем `json.Unmarshal(raw, &m)` в
      `map[string]json.RawMessage`; если разбор успешен и ключ `"namespaceID"`
      присутствует и не `null` — извлекаем строку (если JSON string) или число
      (`json.Number` / `float64` без дробной части через `Decoder` с `UseNumber`
      для map — проще декодировать map через `json.NewDecoder(bytes.NewReader(raw))`
      с `UseNumber()`, чтобы не терять точность больших `uint64` в `float64`!);
      пустая строка или число `0` → отсутствие; нечисловое значение → отказ
      `namespace`; `bNS` — нормализованное каноническое число строкой или `""`.
      Если первый байт не `'{'` или map не распарсился — `bNS = ""` (байты тела
      уже аутентифицированы хешем `BH` в шаге 9 — подменить их нельзя; ошибку
      синтаксиса не-JSON тела обработает сам бизнес-handler, а `qNS` уже проверен).
    - Если `qNS != ""` и `bNS != ""` и `qNS != bNS` → 403 `reason = "namespace"`.
    - Эффективное `reqNS`: если `qNS != ""` — `qNS`, иначе `bNS`.
    - Сравнение: `reqNS != claim.NS` → 403 `reason = "namespace"` (одно
      равенство покрывает обе стороны: пустой `claim.NS` требует отсутствия
      namespace в запросе, непустой `claim.NS` требует точного совпадения и
      присутствия в запросе).
11. **Одноразовость `jti` — строго последним перед вызовом handler** (защита от
    отравления `jti` чужим битым запросом):
    под `state.mu`:
    - если `nowSec - state.lastCleanup >= 60` — пройти по map и удалить записи
      с `deadline <= nowSec`, обновить `state.lastCleanup = nowSec` (полный проход
      не чаще раза в 60 с; lookup/insert в остальное время O(1));
    - если в `state.seen` уже есть `claim.JTI` с `deadline > nowSec` → unlock и
      403 `reason = "replay"`;
    - иначе `state.seen[claim.JTI] = claim.EXP + 30`, unlock.
12. `next.ServeHTTP(w, r)` — бизнес-обработчик вызывается ровно один раз и видит
    исходные байты тела.

Гарантии модели `jti` (честно документируются):
- `seen` живёт в памяти процесса агента и сбрасывается при его рестарте — окно
  повторения перехваченного permit ограничено остатком его короткого TTL
  (≤2 минут от платформы) и тем, что `jti` уже был использован до рестарта;
- при нескольких репликах одного агента за балансировщиком без sticky-сессий
  одноразовость проверяется на уровне каждого процесса отдельно (для «простой»
  защиты принято; в штатных compose агенты — по одному контейнеру на URL);
- два разных процесса/контейнера никогда не делят `jti` друг друга и не должны —
  платформа выписывает отдельный permit с новым `jti` на каждый HTTP-вызов.

---

## 5. Выпуск permit платформой и привязка к исходящему HTTP-запросу

### 5.1. Чистые функции в `pkg/license` (тестируются по векторам без HTTP-сервера)
- `DeriveLeaseKey(secret string) []byte` — формула раздела 1.
- `IssueLease(derivedKey []byte, claims LeaseClaims) (string, error)`:
  - проверяет длину `derivedKey == 32` и полную схему `LeaseClaims` из таблицы 2.1
    (при невалидной схеме — ошибка `*CodeError` с `CodeSchemaInvalid` — выпуск
    невалидного permit запрещён);
  - `payloadJSON := json.Marshal(claims)` (порядок полей struct из 2.1);
  - возвращает строку по формату раздела 2.
  Тест на векторах проверяет **байтовое равенство**:
  `string(marshaledClaims) == vector.canonicalPayloadJSON` и
  `issuedToken == vector.token` для всех векторов (включая `expired`/`future-iat`
  — для чистого `IssueLease` они криптографически подписаны правильно, просто
  временно непригодны при проверке по `nowUnix` вектора! Поэтому тест делит два
  утверждения: (а) `IssueLease` воспроизводит `token` для **всех 6** кейсов, и
  (б) верификация middleware в момент `nowUnix` даёт `expectedResult` — для
  первых 4 `valid` проходит и handler вызывается, для последних двух 403 с
  `reason == expectedResult` и handler не вызывается).
- `NewPlatformLeaseClaims(handle, method, escapedPath, ns string, contentLength int64, body []byte, now time.Time, ttl time.Duration) (LeaseClaims, error)`:
  - `method = strings.ToUpper(method)`, `escapedPath` пустой → `"/"`;
  - `st = isStream(contentLength)`;
  - если `!st` → `bh = hex(SHA256(body))` (для `body == nil` — хеш пустого среза,
    совпадает с `sha256([]byte(""))`); если `st` → `bh = ""`;
  - `iat = now.UTC().Unix()`, `exp = iat + int64(ttl.Seconds())` (платформа
    вызывает с `ttl = 120 * time.Second`);
  - `jti` из 16 байт `crypto/rand` hex;
  - поля схемы проверяются через ту же проверку перед возвратом.
- `VerifyLeaseToken(derivedKey []byte, token string) (*LeaseClaims, error)` —
  чистая функция проверки формата `LICLEASE1` (без пробельных символов, длина ≤4096),
  строгого base64 MAC и проверки `hmac.Equal`, затем strict JSON + валидации полей
  схемы из таблицы 2.1. Она проверяет **только подлинность и схему** (как и положено
  чистой криптографической функции): все 6 эталонных векторов, включая `expired`
  и `future-iat`, проходят `VerifyLeaseToken` успешно (их `exp`/`iat` отклоняются
  уже временной проверкой middleware на шаге 8 по конкретному `nowUnix`). При
  ошибке возвращается `*CodeError` с `Code = CodeLeaseInvalid`. Платформа в
  production использует только `IssueLease`/`DeriveLeaseKey`, а `VerifyLeaseToken`
  нужен для кросс-проверки векторов в unit-тестах `pkg/license`.

### 5.2. Подстановка в исходящий HTTP-запрос (`req *http.Request`)
Платформа применяет общий алгоритм к уже проверенному вызову агента:
1. Входящий/внешний заголовок `X-License-Lease` в исходящем запросе **всегда**
   удаляется первым (`req.Header.Del("X-License-Lease")`) — клиент цепочки/прокси
   не может передать свой permit через платформу.
2. Для `AgentAccessDiagnostic` (классификация раздела 5.3) разрешение проверки
   лицензии агента не требуется: запрос идёт без `X-License-Lease` (и агент
   принимает эти диагностические маршруты без permit — раздел 6.1).
3. Для `AgentAccessOperation` и `AgentAccessResult` на известный endpoint агента:
   - платформа вызывает `Runtime.CheckAgentOperation(...)` (проверка
     `valid`/`grace` глобальной лицензии, гранта `handle` в `agents`, `namespaceID`
     слота и `slug` в гранте — при провале возвращается `*CodeError` с кодом
     `license_*`/`namespace_*`/`agent_*` **до** отправки сетевого запроса);
   - определяется итоговый `namespaceID` запроса:
     - кандидаты в `namespaceID`: из JSON body (`bodyBytes`, если JSON-объект с
       полем `namespaceID`), из query `req.URL.Query().Get("namespaceID")`, и
       переданный caller'ом `contextNS` (цель операции: параметр инструмента /
       `namespaceID` входа цепочки / `ChainNamespaceID` — в этом порядке приоритета);
     - все **явно присутствующие** непустые `namespaceID` (body, query, явный
       `namespaceID` контекста вызова) независимо проверяются `CheckNamespaceBusiness`
       (чтобы ни один параметр не указывал в нелицензированное пространство);
     - целевой `ns` = первый непустой из body `namespaceID` → query `namespaceID`
       → `contextNS` (по FR-029); `slug` этого пространства проверяется против
       гранта агента; если все пустые — `ns = ""` (и `CheckAgentOperation`
       требует для пустого `ns` список `["*"]` в гранте агента);
     - если в `req.URL` query параметр `"namespaceID"` есть, но пустой/`"0"`, а
       итоговый `ns` пуст — удаляется пустой параметр (`q.Del("namespaceID")`),
       чтобы `reqNS` на агенте тоже получился пустым;
     - если итоговый `ns` непуст (`ns != ""`) — в query ставится ровно одно
       значение: `q.Set("namespaceID", ns)`, `req.URL.RawQuery = q.Encode()`.
       **Важно**: эта запись query `namespaceID` выполняется **всегда** для
       непустого `ns` — и в `off`, и в `warn`, и в `enforce`. В `off`/`warn`
       `CheckAgentOperation` не блокирует, но `ns` для permit вычисляется из
       запроса/контекста так же (если в исходном запросе уже был query или body
       `namespaceID` — он и берётся как `ns` при отсутствии `contextNS`, поэтому
       в `off` с уже переданным `namespaceID` в query рассинхрона с `claim.NS`
       не возникает!);
     - проверка согласованности body/query: если в исходном JSON body было
       непустое `namespaceID = B`, а в исходном query было непустое другое `A ≠ B`
       — permit **не выписывается** (отказ `agent_namespace_not_licensed`), чтобы
       агент заведомо не получил конфликт `qNS != bNS`. Если `q.Set` выставил query
       равным body `B` (они совпадают) — ок.
   - Теперь формируется claims по **финальному** `req`:
     `method = req.Method`, `escapedPath = req.URL.EscapedPath()`, `ns` = итоговый,
     `contentLength = req.ContentLength` (если `ContentLength == 0` и
     `len(bodyBytes) > 0` — caller обязан передавать правильный `req` с
     `ContentLength`, созданный через `http.NewRequestWithContext(ctx, method, url, bytes.NewReader(bodyBytes))` — стандартный конструктор сам выставляет
     точный `ContentLength = len(bodyBytes)` и `GetBody`);
     `body` = `bodyBytes` (байты, которые будут отправлены; для proxy non-stream
     прочитанные и восстановленные в `req.Body` байты);
   - `token = IssueLease(derivedKey, claims)` и `req.Header.Set("X-License-Lease", token)`;
   - отправка через `client.Do(req)` (одна отправка → один permit → один `jti`;
     повтор HTTP-запроса в retry-логике, если она есть у вызывающего, обязан
     **перевыпустить новый permit**, а не повторять тот же header с тем же `jti` —
     иначе собственный retry попадёт в `replay`! Добавляем явное правило: у
     платформенных remote-вызовов собственных повторов HTTP на этом уровне нет,
     клиенты `http.Client` по умолчанию повторяют только безопасные идемпотентные
     запросы при закрытии соединения до отправки и только с `GetBody` — для POST
     `GetBody` установлен, но автоматический повтор net/http внутри `Do` при
     сетевом сбое передаёт **тот же заголовок permit**: чтобы и этот случай
     не упирался в `jti` при потере ответа, повтор POST после реального сбоя
     выполняется вызывающей стороной заново с новым `IssueLease`. Стандартный
     `http.Transport` сам ретраит POST только если запрос ещё не был отправлен
     на провод — тогда агент его ещё не видел и `jti` не израсходован, коллизии
     нет. Задокументировать это объяснение в коде).

### 5.3. Классификация HTTP-запроса к известному адресу агента
Общая чистая функция `pkg/license`:
`ClassifyAgentHTTPAccess(method string, u *url.URL, matchedEntryBaseURL string) AgentAccessKind`.
Сначала вычисляется относительный путь `rel` относительно нормализованного пути
базы `matchedEntryBaseURL` (если база имеет путь `"/api"`, а полный путь
`"/api/jobs/123"` — `rel = "/jobs/123"`; если база с путём `""` — `rel` = полный путь):
- `AgentAccessDiagnostic` — метод `GET` и `rel` равен одному из:
  `"/health"`, `"/meta"`, `"/jobs"`, либо `rel` соответствует regex
  `^/jobs/[^/]+$` или `^/jobs/[^/]+/items$` (проверка `chi`-подобного шаблона
  без параметров внутри сегмента — сегмент после `/jobs/` непустой и без `/`),
  Точный корень базы и любые другие пути к диагностике **не** относятся —
  диагностикой считаются только явно перечисленные выше пути.
- Все остальные методы/пути (включая `POST /jobs`, `POST /scan`, `POST /call/...`,
  `POST /restore`, `POST /recalculate-evm`, `DELETE /devices/...` и любые
  неизвестные пути на адрес известного агента) → `AgentAccessOperation` (или
  `AgentAccessResult` для явно известных прокси-скачиваний — по поведению
  `AgentAccessResult` проверяется идентично `Operation` на уровне проверки прав,
  различие только смысловое для логов/метрик).

Для **обычного HTTP-узла** цепочек (`rulesgo/nodes.go` `httpExecutor`) применяется
именно эта классификация: даже GET по нестандартному пути на известный агент
(который может запускать долгую операцию — например GET-алиас старта!) считается
`AgentAccessOperation`, проверяется лицензией и получает permit; это согласуется с
тем, что SDK вешает lease middleware на GET-алиасы с непустым `Operation`.

---

## 6. SDK (`pnp-agent-sdk`) — API, маршруты и поля `Meta`

### 6.1. Экспортируемые типы и функции (новый файл `license_lease.go` в корне модуля SDK)
```go
const LicenseLeaseHeader = "X-License-Lease"

type LeaseOptions struct {
    Handle      string        // ожидаемый handle этого сервиса (обязателен)
    Secret      string        // итоговый секрет (после выбора LICENSE_LEASE_SECRET/AGENT_SHARED_SECRET)
    Required    bool          // AGENT_LICENSE_REQUIRED
    ForceVerify bool          // проверять permit даже при Required == false (probe endpoint)
    Now         func() time.Time // nil → time.Now (в тестах фиксированное время)
}

func LeaseOptionsFromEnv(handle string) LeaseOptions
func ValidateLicenseLeaseEnv() error // для main/Listen fail-fast проверки env секрета и bool-значения
func RequireLicenseLease(opts LeaseOptions) func(http.Handler) http.Handler
func NewLeaseVerifyOKHandler() http.Handler // handler пишет 200 {"ok":true} (вызывается только ПОСЛЕ прохода middleware)
```
Также удобный хелпер монтирования probe одной строкой (внутри создаёт middleware с
`ForceVerify = true` поверх того же секрета и handle):
```go
func MountLicenseLeaseProbe(r chi.Router, fullPattern string, opts LeaseOptions)
```
— регистрирует `r.Method(http.MethodPost, pattern, mw(http.HandlerFunc(...200 {"ok":true}...)))`,
  где `mw` — middleware с `Required = true` и `ForceVerify = true`, построенный на
  общем `leaseVerifierState` (в `sdk.Service` используется внутренний хелпер
  `s.leaseMiddleware(true)` с общим state сервиса; в standalone хелпере — вызов
  `RequireLicenseLease` с скопированными `opts`, у которых выставлены `Required = true`
  и `ForceVerify = true`). Аргумент называется **`pattern`** (роутерный паттерн chi
  относительно текущего `r`, без автодобавления префиксов — передаётся в
  `r.Method` как есть): в `mountAPI` передаётся `"/license-lease/verify"` (chi сам
  даст `/api/license-lease/verify`), а в корневом роутере `pnp-pto` — тоже
  `"/license-lease/verify"` (получится корневой `/license-lease/verify`). Для probe
  `pattern` всегда статический, без параметров `{...}`. В permit поле `P` всегда
  вычисляется из **фактического** `r.URL.EscapedPath()` запроса (не из шаблона
  роутера) — поэтому реальные маршруты с `{kitID}`, `{op}`, `{recordID}` проверяются
  по своему фактическому URL с подставленными ID.

Структура `LeaseOptions` дополнительно содержит неэкспортируемое поле
`invalidEnv bool` (доступно функциям пакета `sdk`; у литерала `LeaseOptions{...}`
из тестов снаружи пакета оно `false`).

Поведение `LeaseOptionsFromEnv(handle string) LeaseOptions`:
- `Handle = strings.ToLower(strings.TrimSpace(handle))`;
- `Secret = strings.TrimSpace(os.Getenv("LICENSE_LEASE_SECRET"))`, при пустом —
  `strings.TrimSpace(os.Getenv("AGENT_SHARED_SECRET"))`;
- `Required` — парсинг `AGENT_LICENSE_REQUIRED` строго по правилу раздела 1;
  при непустой невалидной строке `Required = false`, а `invalidEnv = true`
  (middleware на шаге 2 fail-closed отвечает HTTP 503
  `license_lease_not_configured`, а `Listen`/`main` отказывается стартовать через
  `ValidateLicenseLeaseEnv()`).
- `ValidateLicenseLeaseEnv() error` проверяет: если распарсенный `Required == true`
  (при валидном bool) и итоговый `Secret == ""` → возвращает ошибку
  «AGENT_LICENSE_REQUIRED=true requires AGENT_SHARED_SECRET or LICENSE_LEASE_SECRET»;
  если `AGENT_LICENSE_REQUIRED` задан невалидной строкой → возвращает ошибку
  с именем переменной (значение env в ошибку пишется, это не секрет — `"yes"`).
  `sdk.Service.Listen` вызывает `ValidateLicenseLeaseEnv()` до `http.Server` и
  возвращает ошибку при `err != nil`; custom `main` `pnp-invest` и `pnp-pto`
  делают `if err := sdk.ValidateLicenseLeaseEnv(); err != nil { log.Fatal(err) }`
  до `ListenAndServe`.

`Meta` в `pnp-agent-sdk/component.go` (`Meta` struct) получает два новых поля:
- `LicenseLease string \`json:"licenseLease,omitempty"\`` — `Service.Meta()` ставит `"v1"`;
- `LicenseLeaseRequired bool \`json:"licenseLeaseRequired,omitempty"\`` —
  `Service.Meta()` ставит `s.leaseOptions.Required` (при `false` JSON-поле
  опускается — `omitempty`; платформа трактует отсутствие как `false`).

Внутренние поля `Service` в `service.go`: `leaseOptions LeaseOptions` и
`leaseMW func(http.Handler) http.Handler` — оба создаются **один раз** в
`New(cfg)` вызовом `s.leaseMW = RequireLicenseLease(s.leaseOptions)`, поэтому
все защищённые маршруты одного `Service` разделяют один `leaseVerifierState`
(одну map `seen` для `jti` на все операции сервиса). В `mountAPI` обращение идёт
к полю `s.leaseMW` (не вызовом `RequireLicenseLease` внутри цикла маршрутов).

Probe монтируется вызовом `MountLicenseLeaseProbe(r, "/license-lease/verify", s.leaseOptions)`:
хелпер копирует переданные `opts`, ставит копии `Required = true` и
`ForceVerify = true` и строит свой middleware через `RequireLicenseLease`.
Отдельная map `seen` у probe безопасна: permit probe подписан на фиксированный
путь `.../license-lease/verify` и пустой `NS`, а `claim.P` проверяется на шаге 7
**до** шага `jti` — перенести permit probe на любой операционный путь (или
наоборот) невозможно (`reason = "request"`).

### 6.2. Матрица защиты маршрутов `sdk.Service` (пути провода — wire paths)
Префикс `/api` уже входит в маршруты `mountAPI` (`service.go:130-172`), корневой
`Router` также имеет `GET /health` вне `/api` (`service.go:122`).

| Маршрут (wire path, метод) | Оборачивается `s.leaseMW` при `Required=true`? | Примечание |
|---------------------------|-----------------------------------------------|------------|
| `POST /api/jobs` | **Да** | запуск задачи / sync через backend |
| `POST /api/call/{op}` | **Да** | синхронный вызов |
| `Alias` с `Operation != ""` на любой метод `a.Method` (в т.ч. `POST /api/restore`, `POST /api/scan`, `GET` алиас с непустым `operation`, `/api/jobs/due` и т.д.) | **Да** — для каждого зарегистрированного `a.Path` внутри `/api` | в `service.go:155-167` alias с `Operation != ""` всегда вызывает `startJobHTTPOp`, даже для `GET` — поэтому проверяем по `a.Operation != ""`, а не по HTTP-методу. В `s.mountAPI` для таких aliases монтируется через `r.With(s.leaseMW).Method(a.Method, p, h)` |
| `GET` alias с пустым `Operation == ""` (например `/api/scans/{scanID}` у `scan-cidr`) | **Нет** | идёт на `s.getJobHTTP` — чтение статуса |
| `POST /api/register` | **Нет** | heartbeat (не запуск операции) |
| `GET /health`, `GET /api/health`, `GET /api/meta` | **Нет** | liveness/meta |
| `GET /api/jobs`, `GET /api/jobs/{jobID}`, `GET /api/jobs/{jobID}/items` | **Нет** | диагностическое чтение статуса |
| `GET /api/skills/{handle}` | **Нет** | получение skill-текста (само содержимое skill уже отфильтровано платформой при выдаче; прямое чтение skill-инструкций не стартует задачу) |
| `POST /api/license-lease/verify` (probe) | **Да, всегда (`ForceVerify`)** | монтируется внутри `mountAPI` вызовом `MountLicenseLeaseProbe(r, "/license-lease/verify", s.leaseOptions)` — `r` внутри `r.Route("/api", ...)` уже имеет префикс `/api`, хелпер сам префиксов не добавляет и передаёт `pattern` как есть в `r.Method(http.MethodPost, pattern, ...)` → wire `<mountPrefix>/license-lease/verify` |
| `MountAPI(fn)` — кастомные маршруты вызывающего | **Не автоматически** | владелец агента оборачивает нужные маршруты `sdk.RequireLicenseLease` (матрицы ниже) |
| `MountRoot(fn)` — `/metrics`, статический SPA `/*` | **Нет (никогда автоматически)** | Prometheus и веб-UI агента не ломаются |

Уточнение про `MountLicenseLeaseProbe` с `{kitID}`: для probe `pattern` всегда
статический путь без URL-параметров (`"/license-lease/verify"`). При этом permit
проверяет **фактический** `r.URL.EscapedPath()` запроса (не шаблон chi!) — поэтому
даже если кто-то вызовет реальный бизнес-маршрут с параметром `{kitID}` или
`{op}`/`{recordID}`, проверка `claim.P == r.URL.EscapedPath()` сравнивает реальный
путь (например `/kits/abc/files` или `/api/call/evm`), а не шаблон `/kits/{kitID}/files`.
Это важно и уже заложено в шаг 7 (используется `r.URL.EscapedPath()`, не
`chi.RouteContext(r).RoutePattern()`).

### 6.3. Кастомные роутеры и `MountAPI` агентов (wire paths)
1. **`pnp-cmdb`** (`api/handlers.go` — `Mount` вызывается через `svc.MountAPI(api.New(ag).Mount)`,
   поэтому относительные пути `"/scan"` внутри получают префикс `/api`):
   - локальная переменная в начале `Mount`:
     `leaseMW := sdk.RequireLicenseLease(sdk.LeaseOptionsFromEnv("cmdb"))`;
   - маршруты операций оборачиваются:
     - `r.With(leaseMW).Post("/scan", h.startScan)` → wire `POST /api/scan`
       (путь встроенной цепочки `cmdb-trigger-scan` — `cmdb_chains.go:105`!);
     - `r.With(leaseMW).Delete("/devices/{recordID}", h.deleteDevice)` → wire
       `DELETE /api/devices/{recordID}` (реальный путь — фактический URL, в permit
       `P` будет реальный ID устройства, не шаблон `{recordID}`);
     - `r.With(leaseMW).Post("/modules/ensure", h.ensureModule)` → wire
       `POST /api/modules/ensure`.
     - `GET /debug/network` **не** оборачивается: `debugNetwork`
       (`api/handlers.go:120-131`) только вычисляет `ResolveScanCIDRs` и
       `LocalIPv4CIDRs` и не выполняет сетевых запросов (проверено по коду);
       остальные чисто читающие `GET`
       (`/scans`, `/scans/{scanID}`, `/scans/{scanID}/devices`, `/devices`,
       `/devices/{recordID}`, `/debug/db`) **не** оборачиваются.
   - Probe монтируется внутри `Mount` относительным паттерном:
     `sdk.MountLicenseLeaseProbe(r, "/license-lease/verify", sdk.LeaseOptionsFromEnv("cmdb"))`
     → wire `POST /api/license-lease/verify` (совпадает с `<CMDB_AGENT_URL>/license-lease/verify`,
     когда `CMDB_AGENT_URL` заканчивается `/api`; если оператор указал
     `CMDB_AGENT_URL` с другим базовым префиксом, probe идёт по `<entry.BaseURL>/license-lease/verify` — если сервис смонтирован ровно на этом `BaseURL`, путь совпадает; это требование к тому, чтобы `BaseURL` реестра указывал на фактический mount point API агента — то же требование, что сейчас у `FetchRemoteMeta` и `/jobs`).
   - `/api/meta` отдаёт `sdk.Service` — новые поля `licenseLease` /
     `licenseLeaseRequired` появляются там автоматически.

2. **`pnp-invest`** (`api/handlers.go` — вызывается из `main.go` внутри
   `r.Route("/api", func(r chi.Router) { api.New(eng).Mount(r) })`, собственный
   chi router, **без** `/api/meta`):
   - `leaseMW := sdk.RequireLicenseLease(sdk.LeaseOptionsFromEnv("invest"))`;
   - все 10 `POST` операций оборачиваются `leaseMW` (wire пути с префиксом `/api`):
     `POST /api/recalculate-evm`, `POST /api/critical-path`, `POST /api/alerts`,
     `POST /api/submit-approval`, `POST /api/decide-approval`,
     `POST /api/escalate-approval`, `POST /api/simulate-rfc`,
     `POST /api/approve-rfc`, `POST /api/reject-rfc`, `POST /api/clone-wbs`
     (примечание: `aiagent` fallback-кит инвеста использует `comp.Path` вроде
     `"/recalculate-evm"` поверх `base = INVEST_AGENT_URL = .../api` → wire путь
     `/api/recalculate-evm`, что совпадает!);
   - `GET /api/health` не оборачивается;
   - probe монтируется в `Mount` относительным `"/license-lease/verify"` → wire
     `POST /api/license-lease/verify` (`<INVEST_AGENT_URL>/license-lease/verify`);
   - `main.go` до `ListenAndServe` вызывает `sdk.ValidateLicenseLeaseEnv()`;
   - фоновый планировщик `eng.RunScheduled` в `main.go` сам по себе HTTP-запросов
     к `/api/*` не делает — он идёт напрямую в engine и пишет в платформу через
     REST. Его записи в нелицензированное пространство отклоняются платформой с
     HTTP 403 (платформенный middleware + сервисный guard). Платформа не убивает
     этот фоновый цикл — документируется для оператора.

3. **`pnp-pto`** (`internal/api/api.go` — `apiSrv.Routes(r)` вызывается на корневом
   роутере `r` в `main.go:151` без префикса `/api`, маршруты сразу `/kits/...`;
   `PTO_AGENT_URL` обычно `http://...:8101` без `/api`):
   - `leaseMW := sdk.RequireLicenseLease(sdk.LeaseOptionsFromEnv("pto"))`
     (импорт в `internal/api/api.go`: `sdk "github.com/madnikulin50/pnp-agent-sdk"`
     — явный алиас `sdk`, совпадающий с `package sdk` модуля в `go.mod`);
   - оборачиваются внутри `r.Route("/kits/{kitID}", ...)`:
     - `POST /kits/{kitID}/files` (`r.With(leaseMW).Post("/files", s.uploadFile)` —
       большой multipart stream работает в режиме `ST=true` без чтения тела middleware);
     - `POST /kits/{kitID}/processing`, `POST /kits/{kitID}/restart`;
     - `GET /kits/{kitID}/files/*`, `GET /kits/{kitID}/vor.xlsx`,
       `GET /kits/{kitID}/vor.json`, `GET /kits/{kitID}/extraction`
       (закрываются permit на стороне самого агента при `AGENT_LICENSE_REQUIRED=true` —
       прямое скачивание готовой ВОР мимо платформы тоже блокируется!);
   - **не** оборачиваются:
     - `POST /kits/{kitID}/worker-results` (отчёт уже запущенного воркера);
     - `GET /kits/{kitID}/status` (диагностика);
     - `/health`, `/metrics`;
   - probe монтируется **на корневом `r` вне** блока `r.Route("/kits/{kitID}", ...)`:
     `sdk.MountLicenseLeaseProbe(r, "/license-lease/verify", sdk.LeaseOptionsFromEnv("pto"))`
     → wire `POST /license-lease/verify` (совпадает с
     `<PTO_AGENT_URL>/license-lease/verify` для базы без `/api`).

### 6.4. Совместимость при `AGENT_LICENSE_REQUIRED=false` (дефолт)
- На агенте с новой версией SDK и `AGENT_LICENSE_REQUIRED` пустым/`false`:
  - все legacy-вызовы без заголовка permit продолжают работать на 100% маршрутах
    без изменений (шаг 1 middleware пропускает сразу);
  - дополнительно в `/api/meta` появляются `licenseLease: "v1"` (и
    `licenseLeaseRequired` опускается) — старые платформы игнорируют эти поля;
  - доступен probe `POST .../license-lease/verify`: при `ForceVerify` он проверяет
    permit даже при `Required=false`, поэтому оператор может проверить совпадение
    секретов **до** переключения флага в `true` — безопасный порядок rollout.

---

## 7. Платформа: где ставится permit и как проверяется endpoint в админке

### 7.1. Платформенный `Runtime` — API, используемый точками интеграции
В `pkg/license` методы `Runtime` (реализация над текущим снимком и provider адресов):
- `CheckNamespaceBusiness(ctx context.Context, namespaceID uint64) error`;
- `CheckAgentOperation(handle string, baseURL string, targetNS uint64) error` —
  проверка прав вызова (без подписи permit) для гранта `handle` на адрес `baseURL`
  и пространства `targetNS` (в `enforce` — полная проверка срока/гранта/адреса/
  слота/`slug`; в `off`/`warn` — `nil`, но счётчики `warn` учитываются). Используется
  на внешнем guard прокси ПТО перед `ServeHTTP`, где подпись откладывается в Transport;
- `CheckAgentCatalog(handle string, baseURL string) bool` — для фильтрации
  публикации tools/skills/живых узлов (в `off`/`warn` возвращает `true`; в `enforce`
  — проверяет `handle` в `agents` активного рабочего токена и пару
  `(handle, baseURL)` в реестре адресов; URL не из реестра — `false`).
- `ResolveAgentEndpoint(fullURL string) (handle string, entryBaseURL string, known bool, ambiguous bool)` —
  находит в реестре кандидатов по границе сегмента пути и longest-prefix правилу
  (D-14); `ambiguous = true`, если два разных `handle` имеют одинаковый максимальный
  базовый префикс.
- `PrepareAgentHTTPCall(ctx context.Context, req *http.Request, bodyBytes []byte, canonicalHandle string, contextNS uint64, kind AgentAccessKind) error` —
  вызывается точками HTTP-интеграции **после сборки `req` и проверки адреса, но до
  `client.Do(req)`**, с уже подтверждённым каноническим `canonicalHandle` (для
  `componentExecutor`/`callRemote` полученным из `CheckAgentBaseURL`, для generic
  `http` узла — из `ResolveAgentEndpoint(fullURL)` при `known && !ambiguous`).
  Алгоритм:
  - всегда выполняет `req.Header.Del(HeaderLicenseLease)`;
  - при `kind == AgentAccessDiagnostic` сразу возвращает `nil` (запрос идёт без
    permit и без лицензионной блокировки агента — auth/RBAC платформы выше остаются);
  - для `AgentAccessOperation`/`AgentAccessResult` вызывает внутреннюю проверку
    прав `checkAgentOperation(canonicalHandle, targetNS, kind)` (та же логика, что
    у публичного `CheckAgentOperation`, который вызывает её с
    `AgentAccessOperation`; `Operation` и `Result` проверяются одинаково):
    - в `enforce`: глобальный `state` лицензии обязан быть `valid`/`grace`,
      `canonicalHandle` обязан быть в `agents` токена, итоговое целевое
      пространство при его непустом значении обязано иметь слот и `slug`,
      разрешённый в `agents[canonicalHandle]`, а при пустом итоговом пространстве
      список `agents[canonicalHandle]` обязан быть `["*"]`;
    - в `off` и `warn`: проверка прав не блокирует (`nil`); при этом permit на
      известный адрес агента **всё равно выпускается и ставится** — тогда агенты
      можно перевести на `AGENT_LICENSE_REQUIRED=true` ещё до перехода платформы
      в `enforce`, и штатные вызовы от платформы продолжат работать без разрыва;
  - вычисление `targetNS` (строка для `LeaseClaims.NS`, пустая при отсутствии):
    собираются все явно присутствующие непустые `namespaceID` из JSON `bodyBytes`
    (если body — JSON-объект с полем `namespaceID` числом или десятичной строкой) и
    из query `req.URL.Query()["namespaceID"]` (все непустые значения ключа); при
    различии двух непустых значений между body и query — отказ
    `agent_namespace_not_licensed` до выпуска permit. В `enforce` каждое явно
    присутствующее непустое значение проверяется `CheckNamespaceBusiness`.
    Итоговый числовой `ns` = первый непустой из body `namespaceID` → query
    `namespaceID` → `contextNS` (по FR-029); `nsStr` = десятичная запись `ns` либо
    `""`, если `ns == 0` (все источники пустые/нулевые);
  - нормализация query `namespaceID` (выполняется во всех режимах до расчёта
    claims): если `nsStr != ""` — `q.Set("namespaceID", nsStr)` (одно каноническое
    значение); если `nsStr == ""` — `q.Del("namespaceID")`. `req.URL.RawQuery`
    обновляется через `q.Encode()`;
  - формирует claims через `NewPlatformLeaseClaims(canonicalHandle, req.Method,
    req.URL.EscapedPath(), nsStr, req.ContentLength, bodyBytes, rt.EffectiveNow(), 120*time.Second)`
    и подписывает через `IssueLease` производным ключом `DeriveLeaseKey(secret)` —
    где `secret = strings.TrimSpace(os.Getenv("LICENSE_LEASE_SECRET"))`, а если пуст —
    `strings.TrimSpace(os.Getenv("AGENT_SHARED_SECRET"))`. Ключ вычисляется на каждый
    выпуск permit чистым HMAC-SHA256 **без** процессного кэша `sync.Once` (стоимость
    ~микросекунды против миллисекунд сетевого вызова ничтожна, зато смена env и тесты
    с `t.Setenv` всегда видят актуальный секрет без залипшего кэша первого ключа).
    Если сырой `secret` пуст, `DeriveLeaseKey` не вызывается с пустым ключом:
    `PrepareAgentHTTPCall` завершается `nil` после всех проверок прав и нормализации
    query **без** подстановки заголовка `X-License-Lease` (он уже удалён первым
    шагом) — это не блокирует legacy-агентов в `enforce` и не выпускает permit на
    пустом секрете. Иначе ставится `req.Header.Set(HeaderLicenseLease, token)`.

Для проверки пары `(handle, baseURL)` и поиска адреса используются два метода `Runtime`:
- `CheckAgentBaseURL(handle string, baseURL string) (canonicalHandle string, err error)`
  — для `service.call`/`componentExecutor`/`callRemote`, где базовый URL `base`
  известен до добавления `/jobs`: нормализует `handle` (`trim` + `lower`) и `base`
  (`cleanBase`) и ищет в provider-реестре запись с этим `Handle` и
  `cleanBase(BaseURL) == cleanBase(baseURL)` (поле `Enabled` записи реестра при
  сравнении адресов не фильтрует — D-14). При совпадении возвращает
  `(entry.Handle, nil)` во всех режимах. При несовпадении (неизвестная база или
  база другого `handle`): в `enforce` возвращает `agent_endpoint_not_licensed`;
  в `off`/`warn` возвращает `("", nil)` — вызывающая точка видит пустой
  `canonicalHandle`, **не** вызывает `PrepareAgentHTTPCall` и выполняет прежний
  HTTP-вызов без permit (если на целевом агенте вручную включён
  `AGENT_LICENSE_REQUIRED=true`, агент сам отклонит такой вызов за отсутствием
  permit — известный override не получает подписанный permit платформы).
- `ResolveAgentEndpoint(fullURL string) (handle string, entryBaseURL string, known bool, ambiguous bool)` —
  для обычного `http` узла цепочек и прокси, где известен полный URL запроса:
  longest-prefix по границе сегмента пути среди записей реестра (D-14, `Enabled`
  не фильтрует); при неоднозначности разных `handle` на один максимальный префикс
  `ambiguous=true` и в `enforce` вызов отклоняется `agent_endpoint_not_licensed`
  (в `off`/`warn` permit не ставится и прежний вызов выполняется).

Для **обычного HTTP-узла** цепочек (`rulesgo/nodes.go` `httpExecutor`) применяется
именно эта классификация: даже GET по нестандартному пути на известный агент
(который может запускать долгую операцию — например GET-алиас старта!) считается
`AgentAccessOperation`, проверяется лицензией и получает permit; это согласуется с
тем, что SDK вешает lease middleware на GET-алиасы с непустым `Operation`.

Для защищённых путей прокси ПТО в `permitRoundTripper` используется тот же
публичный `PrepareAgentHTTPCall` с `canonicalHandle` из `ResolveAgentEndpoint`
(проверенного `== "pto"` во внешнем guard), `contextNS = ns` из финального query и
`bodyBytes` = восстановленные байты тела (для non-stream; для stream — `nil`), а
`kind` = `AgentAccessResult` для GET скачиваний и `AgentAccessOperation` для
остальных защищённых путей — поскольку `NS` берётся из того же query `namespaceID`,
значение `claim.NS` на агенте гарантированно совпадает с `reqNS` при проверке.

### 7.2. Точки вызова на сервере (проектные пути)
| Файл / место | Как вызывается проверка и permit |
|--------------|--------------------------------|
| `server/pkg/rulesgo/component_exec.go` (`componentExecutor.Execute`) | После формирования `body` (`raw, _ := json.Marshal(body)`), `base` и `req` (строки 95-137) и **до** `client.Do` (строка 140): вызывается `CheckAgentBaseURL(resolvedSpecService, base)` (для `spec.Service == ""` handle берётся из `cfg.Service` resolved; проверяет соответствие handle и адреса; в `off`/`warn` ошибок лицензии не возвращает и при совпадении адреса с реестром возвращает `canonicalHandle` для подстановки permit; при пустом `canonicalHandle` `PrepareAgentHTTPCall` пропускается, при непустом — `PrepareAgentHTTPCall` ставит permit на известный адрес и в `off`, и в `warn`!), затем `PrepareAgentHTTPCall(ctx, req, raw, canonicalHandle, contextNS, AgentAccessOperation)` где `contextNS` вычисляется как `ec.Get("namespaceID")`, а если он пуст — `ec.ChainNamespaceID` (новое поле контекста из `Chain.NamespaceID`). При ошибке возвращается `result, err` до HTTP — к агенту уходит 0 запросов |
| `server/pkg/rulesgo/nodes.go` (`httpExecutor.Execute`) | После заполнения headers (`nodes.go:262-267`) выполняется `req.Header.Del("X-License-Lease")`. Через `ResolveAgentEndpoint(url)` проверяется, матчится ли URL на известный endpoint агента: если `known && !ambiguous` — класс `kind = ClassifyAgentHTTPAccess(method, req.URL, entryBase)` и вызывается `PrepareAgentHTTPCall(ctx, req, []byte(body), matchedHandle, nsFromECOrChain, kind)` до `client.Do` (`body` — строка из `resolveTemplateJSON` строки 244, её байты передаются как `[]byte(body)`; при ошибке `return result-or-nil, err` до HTTP). Если `known && ambiguous` — отказ `agent_endpoint_not_licensed` (кроме `off`/`warn` — в них не блокируем). Если `!known` — permit не ставится, запрос уходит без `X-License-Lease` |
| `server/pkg/aiagent/remote.go` (`callRemote` и `RemoteKit`) | `remoteComponentTool` получает параметр `handle string` (вызов из `RemoteKit` передаёт канонический `name`/`svc.Handle` коннектора) и передаёт его в `callRemote(ctx, handle, base, op, path, token, p)`. Внутри `callRemote`: формируется `raw` и `req` (`url` — `base + "/jobs"` или `base + comp.Path`), вызывается `CheckAgentBaseURL(handle, base)` → `PrepareAgentHTTPCall(ctx, req, raw, canonicalHandle, contextNS, AgentAccessOperation)` (при `ctx` без namespace и пустом `p["namespaceID"]` и гранте без `"*"` правило namespace-less вернёт отказ — как и задумано; `contextNS` из `p["namespaceID"]` либо `chat.EnvNamespaceID` контекста чата, если там uint64/строка — безопасное приведение типов). При ошибке `callRemote` возвращает строку `"<code>: <message>"` (стабильный машинный код в начале строки — существующий контракт string-результата инструмента) и **не делает** `remoteHTTPClient.Do(req)`. `getRemote` (чтение job status GET) идёт без permit (маршрут `GET /jobs/{id}` на агенте не защищён lease middleware) |
| `server/compose/rest/pto_proxy.go` | Два слоя: (1) внешний handler перед `proxy.ServeHTTP` классифицирует путь после снятия префиксов `/api/compose/pto` или `/compose/pto` и метод: диагностика (`GET /health`, `GET /kits/{id}/status`) и `POST /kits/{id}/worker-results` пропускаются сразу (auth private group уже проверена); остальные защищённые пути (список в 6.3.3 — `POST /files`, `/processing`, `/restart` и `GET` `/vor.xlsx`, `/vor.json`, `/extraction`, `/files/*`): в `enforce` требуют валидный query `namespaceID > 0` (иначе HTTP **403** `namespace_not_licensed` с сообщением передать namespaceID/обновить страницу); если `namespaceID > 0` передан (в любом режиме) — проверяется RBAC чтения пространства (`composeService.DefaultNamespace.FindByID(ctx, nsID)` — ошибка RBAC → HTTP 403 стандартным RBAC ответом) и `CheckNamespaceBusiness` + `CheckAgentBaseURL("pto", ptoBaseURL)` и `CheckAgentOperation` (используется публичная проверка прав `CheckAgentOperation(handle, baseURL, targetNS)`, которая делает те же проверки прав без выпуска permit; выпуск permit выполняется в Transport после `Director`). (2) `proxy.Transport` заменяется на `permitRoundTripper{base: http.DefaultTransport}`: в его `RoundTrip(req)` `req` уже прошёл `Director` (путь переписан в `/kits/...`, `Host` установлен в target). В `Director` дополнительно выполняется `req.Header.Del("X-License-Lease")`. В `RoundTrip` для диагностики/`worker-results` просто вызывается `base.RoundTrip(req)` без permit; для защищённых путей берётся `ns` из `req.URL.Query().Get("namespaceID")` (если пусто и `off` — `ns` пуст, проверка namespace permit у агента пройдёт потому что `claim.NS` тоже `""` — при условии что query/body не несёт другого ns!), для non-stream читается тело до `8 MiB` и восстанавливается в `req.Body`/`ContentLength`/`GetBody`, для stream тело не читается, выпускается свежий permit через общий runtime helper по уже финальному `req.URL.EscapedPath()` и ставится `req.Header.Set(...)` перед `base.RoundTrip(req)`. Ответ агента (включая его HTTP 403 с `license_lease_*`) передаётся клиенту штатным `ReverseProxy` без подмены |
| `server/compose/rest/rulechain_agent_nodes.go` (`fetchLiveAgentNodeTypes`) | Перед GET `/meta` для каждого URL фильтруется по `CheckAgentCatalog(handle, url)` (для cmdb/backup — известные handles из списка); возвращаемые `nodeTypeDef` дополнительно фильтруются по полю `Service` (если у дескриптора указан `Service` не из разрешённых в `enforce` — пропускается) |

Для всех точек интеграции правило проверки сетевого теста одно: при отказе
лицензии **ни один байт HTTP-запроса к серверу агента не отправляется**
(проверяется `httptest.Server` со счётчиком запросов `atomic.Int32`, равным 0).

### 7.3. Проба разрешений из админки (протокол `POST <baseURL>/license-lease/verify`)
Повторяет `rest-api.md` 3.6 кратко на стороне проверяемого маршрута:
- Агент отвечает на probe **тем же middleware** (с `ForceVerify = true`), поэтому:
  - валидный свежий permit, совпадающий секрет и часы → handler пишет HTTP **200**
    `{"ok":true}` (поле `"ok"` boolean);
  - отсутствующий permit (не должен присылаться платформой в probe — платформа
    всегда шлёт permit) → 403 `{"error":"license_lease_required"}`;
  - неверный MAC → 403 `{"error":"license_lease_invalid","reason":"signature"}`;
  - рассинхрон часов → 403 с `reason` `"expired"` или `"not_yet_valid"`;
  - пустой секрет на агенте при `ForceVerify` → 503
    `{"error":"license_lease_not_configured"}`.
- Правило извлечения `lastProbeCode` и маппинга статусов полностью совпадает с
  нормативным разделом `rest-api.md` §3.6 (при JSON с непустым `reason` —
  `reason`, иначе непустой строковый `error`, иначе `""`; для сетевой ошибки —
  `agent_unreachable`; для иного HTTP статуса — `agent_http_<код>`).
  UI локализует подсказку по `lastProbeCode` (маппинг ключей — в `ui-and-i18n.md`).

---

## 8. Изменение `Client.Request` в `pnp-agent-sdk/compose.go`

Контракт исправления ложного успеха при HTTP 200 `{error:...}` (независимо от
permit — полезно всегда):
- Новый экспортируемый тип в `compose.go` (или `errors.go` SDK):
  `type APIError struct { Status int; Code string; Message string }`,
  метод `Error() string` возвращает строку, начинающуюся с `"API error "` (для
  сохранения совместимости с логами/проверками существующего текста `"API error %d: ..."` —
  например `fmt.Sprintf("API error %d: %s", e.Status, e.Message)` когда `Code == ""`,
  и `fmt.Sprintf("API error %d [%s]: %s", e.Status, e.Code, e.Message)` когда
  `Code != ""`). Для HTTP 200 с `error` в конверте `Status` = `resp.StatusCode` (`200`),
  но `Error()` тогда тоже честно содержит `"API error 200 [<code>]: ..."` и возвращается
  non-nil `error` — вызывающие проверяют `err != nil`, это главное.
- Разбор тела `raw` общей маленькой функцией в SDK:
  - структура `{"response": ..., "error": <json.RawMessage>}` (декодируется через
    `map[string]json.RawMessage`, чтобы отличать отсутствие ключа `"error"` от
    `"error": null`);
  - `error` считается ошибкой тогда и только тогда, когда ключ присутствует и
    `string(bytes.TrimSpace(rawError)) != "null"` (в том числе `{"error":{}}` —
    считается ошибкой с пустым `message`, чтобы не проглотить отказ);
  - из значения `error` извлекаются:
    - если JSON строка → `msg` = эта строка;
    - если JSON объект → поле `"message"` string, а из вложенного `"meta"` объекта
      поле `"code"` string (если есть);
  - правило возврата из `Request`:
    - сначала при `resp.StatusCode >= 400` — сформировать `msg` (из разобранного
      `error`, а если не разобралось — прежний `strings.TrimSpace(string(raw))`
      с сохранением текста-замены `HTML 404 ...` при `looksLikeHTML(raw)`) и
      вернуть `nil, &APIError{Status: resp.StatusCode, Code: code, Message: msg}`;
    - при `resp.StatusCode < 400` — если ключ `"error"` присутствует и не `null`:
      вернуть `nil, &APIError{Status: resp.StatusCode, Code: code, Message: msg}`;
      иначе прежняя логика `response` envelope (если `envelope.Response` есть и
      непуст — вернуть его, иначе `raw`), что сохраняет обратную совместимость
      для списков `{"set": ...}` и сырых JSON.
- Проверяется тестами SDK: HTTP 200 `{"error":{"message":"denied","meta":{"code":"namespace_not_licensed"}}}`
  → `Client.Request` возвращает non-nil error (`errors.As` в `*APIError` даёт
  `Code == "namespace_not_licensed"`), а `UpdateValues` против такого mock-сервера
  возвращает **non-nil** error; `{"response":{"recordID":...}}`, `{"set":[]}` и
  JSON с полем `"error"` **внутри** `"response"` → не считаются ошибкой и
  возвращают данные как раньше.

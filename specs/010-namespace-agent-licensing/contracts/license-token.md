# Contract: Лицензионный токен, отпечаток привязки, код запроса и вендорский CLI

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Version**: 1

Этот документ — нормативный контракт формата. Эталонные криптографически
проверенные значения (ключ, seed только для повторной генерации в тестах, байты
payload, подписанный токен, значения хешей отпечатков) лежат в
[`test-vectors.json`](./test-vectors.json) в разделах `licenseToken` и
`fingerprint`. Файл самодостаточен и копируется в `testdata` пакета при тестах.

---

## 1. Формат токена `LIC1`

Грамматика:

```text
token    = "LIC1" "." kid "." payloadB64 "." sigB64
kid      = 1*64( ALPHA / DIGIT / "_" / "-" )        ; без точки и пробелов
payloadB64 = base64.RawURLEncoding(payloadJSON)     ; без '=' padding, Strict при декоде
sigB64     = base64.RawURLEncoding(ed25519Sig64)    ; без '=', декодируется ровно в 64 байта
```

- Общая длина нормализованного токена — не более **32768** символов (при типичном
  размере около 700–1300 символов). Перед проверкой из исходной строки удаляются
  все пробельные символы Unicode (`strings.Join(strings.Fields(raw), "")`):
  допускается перенос строк в письме/файле, CRLF, обрамляющие пробелы. Значащие
  символы алфавита base64url не являются пробелами, поэтому удаление пробелов
  безопасно и детерминированно.
- Хеш токена `tokenSHA256Hex` — `lowercase hex(SHA256([]byte(normalizedToken)))`,
  где `normalizedToken` — строка после удаления пробельных символов (4 сегмента
  через точку, ровно в том виде, в котором проверялась подпись).

### 1.1. Подписание (вендор)

1. `priv` — `ed25519.PrivateKey` длиной ровно 64 байта (из PKCS#8 PEM; структура
   закрытого ключа проверяется через `x509.ParsePKCS8PrivateKey`, тип утверждается
   `ed25519.PrivateKey`).
2. `kid` валидируется правилом выше.
3. `claims.Validate()` выполняется **до подписи** — вендорский CLI физически не
   может выпустить схематически невалидный токен.
4. `payloadJSON, err := json.Marshal(claims)` (конкретная Go-struct с порядком
   полей из `data-model.md` раздел 2; `encoding/json` сортирует ключи map `agents`
   лексикографически — выпуск детерминирован для одинаковых входных данных и
   одинакового `priv`).
5. `payloadB64 = base64.RawURLEncoding.EncodeToString(payloadJSON)`.
6. `signingInput = []byte("LIC1." + kid + "." + payloadB64)` (ASCII/UTF-8 строка
   трёх первых сегментов, без trailing точки).
7. `sig = ed25519.Sign(priv, signingInput)` (64 байта).
8. `token = "LIC1." + kid + "." + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig)`.

Нормализация дат при выпуске CLI: `issuedAt`, `notBefore`, `expiresAt` форматируются
в UTC с секундной точностью `time.RFC3339` (`2006-01-02T15:04:05Z07:00`, при UTC
суффикс `Z`). `notBefore` при выпуске всегда записывается явной строкой (если
оператор не передал — вычисленное значение по правилам CLI ниже). `graceHours`
пишется всегда (тег без `omitempty`), `maxNamespaces` пишется всегда (для
безлимита — JSON `null`, тег без `omitempty`).

### 1.2. Проверка подписи и схемы на сервере (`Verifier.ParseAndVerify`)

Функция **не зависит от текущего времени и от локального отпечатка сервера** —
она чисто проверяет подлинность и схему. Срок, часы и привязка проверяются
отдельным шагом (раздел 1.3). Порядок шагов и строгие коды ошибок (`CodeError.Code`):

| Шаг | Условие | При нарушении `Code` |
|-----|---------|----------------------|
| 1 | Удалить whitespace, проверить непустоту и длину `<= 32768`, разбить по `.` ровно на 4 части, `parts[0] == "LIC1"`, `parts[1]` соответствует regex `kid` | `license_schema_invalid` |
| 2 | Набор доверенных ключей сервера (`map[kid]ed25519.PublicKey`) непуст? Если набор пуст — ошибка независимо от токена | `license_verifier_unconfigured` |
| 3 | `kid = parts[1]` присутствует в map доверенных ключей и соответствующий ключ имеет 32 байта | `license_key_unknown` |
| 4 | Декодировать `parts[3]` через `base64.RawURLEncoding.Strict()` — успех и ровно 64 байта | `license_signature_invalid` |
| 5 | `ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]+"."+parts[2]), sig)` == true | `license_signature_invalid` |
| 6 | Декодировать `parts[2]` через `base64.RawURLEncoding.Strict()` — успех, длина `1..16384` байта | `license_schema_invalid` |
| 7 | На декодированных байтах: (а) декодировать в `map[string]json.RawMessage` и проверить отсутствие trailing-данных; (б) проверить наличие всех **8 обязательных ключей**: `v`, `licenseId`, `serial`, `revision`, `customer`, `issuedAt`, `graceHours`, `binding`; (в) прогнать `json.Decoder` с `DisallowUnknownFields()` в `Claims` и проверить `io.EOF` после первого значения (двойной decode: map проверяет ключи/EOF, структурный decoder проверяет типы/unknown fields/EOF — оба на тех же байтах) | `license_schema_invalid` |
| 8 | Выполнить `claims.Validate()` (правила схемы `data-model.md` раздел 2: серийник `LIC-XXXX-XXXX-XXXX` 18 символов из Crockford алфавита без `I,L,O,U`, UUID `licenseId` lower-case не nil, `revision >= 1`, `customer` 1..200 trim-символов, валидные RFC3339 даты и `expiresAt > notBeforeEffective`, `graceHours` 0..720, допустимая пара `(mode, source)` и формат `hash`, правила `maxNamespaces`/`namespaceSlugs`/`agents`) | `license_schema_invalid` (в `Meta["field"]` — имя поля верхнего уровня, без содержимого payload целиком) |

Результат успешного `ParseAndVerify`: структура
`ParsedToken{Claims Claims, NormalizedToken string, TokenSHA256 string}`.
`Token` сырой и `payloadB64` не логируются.

### 1.3. Проверка времени и привязки (поверх `ParseAndVerify`)

Выполняется в `precheck`, `activate`, при сборке снимка из БД и фоновом пересчёте.

1. Парсинг дат уже прошёл в `Validate`; вычисляются UTC `issuedAt`, `notBeforeEff`
   (`notBefore`, если непустой, иначе `issuedAt`), `expiresAt` (`nil`, если `""`).
2. Отпечаток вычисляется **строго** по `claims.Binding.Mode` и
   `claims.Binding.Source` через `FingerprintReader`:
   - ошибка чтения/недоступности источника → отказ с `Code = "binding_source_unavailable"`;
   - источник прочитан, `hmac.Equal(currentRawHash32, expectedHash32)` ложно →
     `Code = "binding_mismatch"`;
   - хеши совпали → привязка ок. Сравнение идёт по декодированным 32 байтам хеша.
3. Проверка ревизии на данной инсталляции (в `precheck` и `activate`, где доступна
   история БД и высокий водораздел `maxRevision` для `claims.licenseId` — вычисленный
   по правилам `data-model.md` из истории БД и sidecar файла): если
   `claims.revision < maxRevision` для этого `licenseId` **или** в неизменяемой
   истории уже существует строка с тем же `(licenseId, revision)` и другим
   `TokenSHA256` (такая вставка и так блокируется unique index, но на precheck мы
   обязаны вернуть точную причину до попытки записи) → `Code = "license_revision_rollback"`
   (`valid = false` на precheck, HTTP **409** на activate). При `claims.revision == maxRevision`
   допускается повторный ввод того же токена (идемпотентность/переключение слотов
   по правилам активации).
4. Проверки времени по внутреннему времени сервера `now` (UTC, см. модель часов в
   `data-model.md` раздел 5):
   - `issuedAt.After(now.Add(15 * time.Minute))` → `Code = "license_clock_invalid"`
     (часы сервера сильно отстают или у токена опечатанный год выдачи);
   - `notBeforeEff.After(now.Add(5 * time.Minute))` → `Code = "license_not_yet_valid"`;
   - если `expiresAt != nil` и `now.After(expiresAt.Add(graceHours * time.Hour))` →
     `Code = "license_expired"` (**на активации уже полностью истёкший токен
     запрещён**; токен, который уже в `grace` (`now > expiresAt`, но ещё
     `now <= graceEnd`), активировать **можно** — после активации он сразу имеет
     состояние `grace` и остаток льготы).

При активации `license_expired`/`license_not_yet_valid`/`license_clock_invalid`/
`binding_*` токена в `enforce` — отказ HTTP 400 (см. `rest-api.md`), и старое
активное состояние лицензии в БД **не меняется**. В `off`/`warn` правила активации
на проверку подписи, схемы и совместимость слотов остаются теми же: активировать
чужой по подписи или откатный токен нельзя и в `off` (лицензия в БД всегда
криптографически валидна и согласована по ревизиям — режим влияет только на то,
включаются ли ограничения). **Уточнение важного правила**: привязка и срок при
активации проверяются **во всех режимах** (`off`, `warn`, `enforce`) — подсунуть
платформе заранее «чужую» или просроченную лицензию и потом включить `enforce`
нельзя. Единственное различие режимов при записи — набор доступных для выбора
слотов в `off` (см. `rest-api.md` — лимиты токена проверяются на совместимость
резервов при активации всегда, во всех режимах!).

---

## 2. Отпечаток привязки и источники

### 2.1. Формула хеша
```text
domain = UTF8("lowcode-license-fp:v1") || byte(0x00)
       || UTF8(mode) || byte(0x00)
       || UTF8(source) || byte(0x00)
       || UTF8(normalizedValue)
hashString = "sha256:" + lowercaseHex(SHA256(domain))   ; длина строки = 7 + 64 = 71
```

### 2.2. Источники и нормализация `normalizedValue`
Таблица нормативная (полное описание причин — `research.md` D-3):

| `mode` | `source` | Нормализация и отбраковка | Метка пути (`SourceLabel`) |
|--------|----------|--------------------------|----------------------------|
| `host` | `dmi-product-uuid` | Первый существующий путь `/sys/class/dmi/id/product_uuid`, `/sys/devices/virtual/dmi/id/product_uuid` → trim; `uuid.Parse`; отказ на `uuid.Nil`; `u.String()` (lower-case канонический UUID 36 символов) | `/sys/class/dmi/id/product_uuid` |
| `host` | `machine-id` | `/etc/machine-id` → trim, lower-case; либо 32 hex, либо UUID-36 → нормализуется в 32 hex без дефисов; отказ на пустой и на 32 нуля | `/etc/machine-id` |
| `host` | `dbus-machine-id` | `/var/lib/dbus/machine-id` → та же нормализация в 32 hex | `/var/lib/dbus/machine-id` |
| `container` | `container-cgroup-id` | `/proc/self/cgroup` → сегменты пути (поле после второго `:` каждой строки, разбитое по `/`); валидный сегмент — ровно 64 hex, либо `<prefix>-<64hex>` с опциональным суффиксом `.scope` для префиксов `docker`, `cri-containerd`, `libpod`, `crio`; собирается множество уникальных lowercase 64hex ID из всех строк: мощность ровно 1 → значение, 0 → недоступен (`cgroup_id_not_found`), >1 → недоступен (`cgroup_id_ambiguous`); fallback на `HOSTNAME` не выполняется никогда | `/proc/self/cgroup` |
| `container` | `pod-uid` | env `POD_UID` → trim; 8..128 символов из `[A-Za-z0-9-]`; lower-case | `POD_UID` |
| `container` | `container-id-env` | env `LICENSE_CONTAINER_ID` → trim, lower-case; строго 64 hex | `LICENSE_CONTAINER_ID` |

Пояснение уточнения для `container-cgroup-id` выше — нормативное правило:
**собрать множество уникальных валидных 64-hex ID из всех строк `/proc/self/cgroup`;
при мощности множества ровно 1 — нормализованное значение; при 0 или >1 — источник
недоступен/неоднозначен, fallback на `HOSTNAME` не выполняется никогда.** Так
один контейнерный ID, повторяющийся в нескольких контроллерах cgroup v1, работает
надёжно независимо от порядка строк, а странный хост с несколькими разными ID не
получит случайный.

Предупреждение источника `machine-id` / `dbus-machine-id` в контейнере:
- контейнер определяется по `/.dockerenv`, `/run/.containerenv` или маркерам
  docker/kubepods/containerd/crio/libpod в `/proc/1/cgroup`;
- отдельное монтирование файла проверяется по точному совпадению пути файла с
  `mount point` строк `/proc/self/mountinfo` — это пятое поле по man `proc_pid_mountinfo`,
  т.е. `strings.Fields(line)[4]` (0-based индекс 4, проверено на живом выводе);
- если контейнер и файла нет среди отдельных mount points — кандидат остаётся
  `available = true`, но получает `warningCode = "machine_id_not_host_mounted"`.
  В `LICREQ1` этот `warningCode` передаётся вендору; `issue` без флага
  `--allow-source-warning` при непустом `warningCode` в коде запроса завершается
  с ошибкой (exit 1) и **не создаёт** файл токена.

---

## 3. Код запроса лицензии `LICREQ1`

Формат: `LICREQ1.<base64url_no_pad(JSON)>`. Переносы/пробелы вокруг или внутри
строки удаляются перед разбором (нормализация такая же, как токена). Длина после
нормализации ≤ 8192 символов.

JSON поля (порядок объявления в Go struct):
- `v` int = `1` (обязателен);
- `product` string = `"lowcode"` (обязателен);
- `mode` string (`"host"`/`"container"`, обязателен);
- `source` string (допустимая пара с `mode`, обязателен);
- `fingerprint` string (`"sha256:<64 lowercase hex>"`, обязателен);
- `generatedAt` string (RFC3339 UTC, обязателен);
- `warningCode` string (`omitempty`, необязателен — пусто или
  `"machine_id_not_host_mounted"`; другие значения отклоняются при валидации
  кодека запроса).

Неизвестные поля, trailing JSON, неверный `product`/`v`, невалидный `fingerprint`
или несоответствие `mode`/`source` отклоняются на сервере при формировании/проверке
и в CLI `request-info`/`issue --request`. Код запроса не содержит сырых UUID железа
и сам не подписывается — его назначение удобно и без ошибок перенести публичный
хеш отпечатка в инструмент вендора.

---

## 4. Вендорский CLI `license-tool`

Расположение в монорепе: `server/cmd/license-tool/` (`package main`), пакеты
только stdlib + общий `github.com/madnikulin50/lowcode/server/pkg/license` и уже
входящий в vendor `github.com/google/uuid`. Сборка из каталога `server/`:
`go build -o bin/license-tool ./cmd/license-tool`.

Общие соглашения CLI:
- Первая позиционная подкоманда обязательна: `keygen`, `pubkey-ldflags`,
  `request-info`, `issue`, `inspect`. Неизвестная или отсутствующая подкоманда →
  usage в stderr и exit code **2**.
- Ошибки разбора флагов (`flag.ContinueOnError` с направленным в stderr output) →
  exit **2**. Ошибки валидации/криптографии/записи файлов → сообщение в stderr
  (одна понятная строка с префиксом `license-tool: <code>: ...`, без стека
  паники) и exit **1**. Успех → exit **0**.
- Чтение входного аргумента строки токена/запроса по единому правилу для
  `--request`, `--previous`, `--in`:
  - значение `"-"` → читается stdin (с лимитом 1 МиБ — защита от бесконечного
    stdin);
  - значение начинается с `"@"` → читается файл с путём после `@` (лимит 1 МиБ);
  - иначе значение трактуется как литеральная строка (должна начинаться с
    `LIC1.` для токена или `LICREQ1.` для кода запроса — иначе понятная ошибка
    `stdin/путь/@ указываются явно`).
- Для `--in <file>` в `inspect`: если путь существует как файл — читается файл;
  флаг `-` — stdin; иначе строка трактуется как литеральный токен только если
  начинается с `LIC1.`, в противоположном случае ошибка «файл не найден».

### 4.1. `keygen`
Флаги: **только** `--private <path.pem>` (обязателен) и `--public <path.pub.pem>`
(обязателен). Флаг `--force` в `keygen` **не существует** — существующий ключевой
файл не перезаписывается никогда (исключает случайную потерю ключа вендора).
Перед генерацией проверяется, что оба пути различны и ни одного из файлов нет;
открытие обоих выполняется безусловно через `os.OpenFile(..., O_CREATE|O_EXCL|O_WRONLY, perm)`
— атомарная защита от race-перезаписи.
Действие: генерирует пару `ed25519.GenerateKey(rand.Reader)`; приватный пишет
PKCS#8 PEM с правами `0600`, публичный — PKIX PEM с правами `0644`. При ошибке
записи второго файла только что созданный первый удаляется (best effort, не
трогая чужие существовавшие файлы) и возвращается exit 1.
`kid` по умолчанию: `"k" + lowercaseHex(SHA256(rawPub32))[:15]` (16 символов: `k` + 15 hex,
валидный `kid`).
Stdout: одна строка JSON:
`{"kid":"...","publicKeyBase64":"<base64Std raw32>","vendorPublicKeysB64":"<готовое значение для сборки>"}`.

### 4.2. `pubkey-ldflags`
Две формы взаимоисключающе:
- повторяемый флаг `--pair <kid=path.pub.pem>` (1..32 пар), или
- одиночные `--kid <id> --public <path.pub.pem>`.
Читает PKIX PEM, проверяет `ed25519.PublicKey` (32 байта), собирает JSON-map
`map[string]string{kid: base64.StdEncoding(pubRaw)}`, сортирует ключи через
`json.Marshal` (детерминировано), кодирует JSON в `base64.StdEncoding` и печатает
**только эту строку + `\n`** в stdout. Никаких кавычек и пробелов в выводе.

### 4.3. `request-info`
Флаг: `--request <LICREQ1...|@file|->` (обязателен).
Парсит по правилам раздела 3, проверяет `warningCode` (если непустой — выводит
предупреждение в stderr). Stdout — pretty JSON декодированной структуры с
дополнительным вычисляемым полем `requiresSourceWarningAck: bool`
(`warningCode != ""`). При ошибке формата — exit 1.

### 4.4. `issue`
Флаги:
- ключ и идентификатор: `--key <priv.pem>` (обязателен — PKCS#8 PEM Ed25519),
  `--kid <id>` (необязателен; по умолчанию derived `"k"+sha256[:15]` от публичного
  ключа из закрытого ключа — закрытый ключ в вывод не попадает);
- вход привязки (взаимоисключающе):
  - `--request <LICREQ1...|@file|->`, либо
  - явные `--mode <host|container>`, `--source <source>`, `--fingerprint sha256:<64hex>`
    (если `--request` НЕ задан и это **не** `--previous` с наследованием привязки —
    все три обязательны; если `--request` задан вместе с явными `--mode`/`--source`/
    `--fingerprint` — ошибка взаимоисключающих флагов);
  - при `--previous` без `--request` и без явной тройки привязка наследуется из
    предыдущего токена (режим чистого перевыпуска на то же железо / продления).
- предыдущий токен: `--previous <LIC1...|@file|->` — декодируется и проверяется
  подпись ключом, соответствующим `--key` (`priv.Public()`), плюс `claims.Validate()`.
  `--previous` выпущенный **другим** закрытым ключом отклоняется до подписи
  (нельзя случайно «украсть» серийник чужого вендорского ключа — и при смене ключа
  вендора явно заводится новая лицензия без `--previous`, документируется).
- идентичность и ревизия:
  - без `--previous`: `--customer "<text>"` (обязателен, 1..200 trim-символов),
    `--serial` (необязателен — генерируется Crockford `LIC-XXXX-XXXX-XXXX` из
    `crypto/rand`; переданный валидируется), `--license-id` (необязателен —
    `uuid.NewString()`; переданный парсится и нормализуется в lower-case `.String()`
    до валидации — CLI нормализует, чтобы ручной upper-case UUID не падал),
    `--revision` (по умолчанию 1; ≥1);
  - с `--previous`: `customer` берётся из previous, если флаг `--customer` не
    передан явно (через `flag.Visit`); `serial` и `licenseId` **всегда**
    наследуются из previous — флаги `--serial`/`--license-id` при `--previous`
    запрещены (если переданы вообще — ошибка usage 2, защита от опечатки смены
    идентичности на rebind); `--revision` если передан обязан быть **строго больше**
    `prev.revision` (иначе ошибка exit 1 `license_revision_rollback`), если не
    передан — `prev.revision + 1`.
- срок и льгота:
  - без `--previous`: ровно один из `--days <int>`, `--expires-at <RFC3339>`,
    `--perpetual` обязателен (`--days` целое `1..36500` — до 100 лет максимум для
    периодической, а бессрочная только через явный `--perpetual`);
  - `--expires-at` и `--days` взаимоисключающиеся, `--perpetual` взаимоисключается
    с обоими; `--days N` вычисляет `expiresAt = notBeforeEffective.Add(time.Duration(days) * 24 * time.Hour)`;
  - `--not-before <RFC3339>`: без `--previous` по умолчанию текущее UTC-время
    вендора; с `--previous` и с явным флагом срока (`--days`/`--expires-at`/`--perpetual`)
    по умолчанию текущее время вендора (продление вступает сразу); с `--previous`
    и без флагов срока наследуется `prev.notBefore` (или `prev.issuedAt`, если
    пустой); явный `--not-before` всегда побеждает;
  - `--issued-at <RFC3339>` (необязательный флаг воспроизводимой генерации/тестов):
    по умолчанию текущее время вендора UTC; инварианта `Claims.Validate()` требует
    `!issuedAtTime.After(notBeforeEffective)` (`issuedAt <= notBeforeEffective`,
    см. `data-model.md` раздел 2): при досрочном перевыпуске с отложенным
    `notBefore` `issuedAt` — текущее время выдачи (`<= notBefore`).
  - `--grace-hours <int>`: по умолчанию `72` без `--previous`, из previous с
    `--previous` (явный флаг побеждает), проверяется `0..720`.
- лимиты и пространства:
  - без `--previous`: ровно один из `--max-namespaces <int>=0..1000000` или
    `--unlimited-namespaces` обязателен;
  - с `--previous`: при отсутствии флагов наследуется `prev.MaxNamespaces`; если
    передан `--max-namespaces` — заменяется числом; если `--unlimited-namespaces` —
    ставится `nil` (передача обоих флагов вместе → ошибка);
  - `--namespace-slugs <csv>`: если передан явно (даже `""` через `flag.Visit`) —
    новое значение (пустая строка → пустой срез `nil` = любые slug; иначе split по
    `,` с `TrimSpace` каждого элемента, пустые элементы между запятыми вроде
    `"a,,b"` отклоняются ошибкой, а не молча выбрасываются); при `--previous` и
    отсутствии флага — наследуется.
- гранты агентов:
  - повторяемый флаг `--agent <handle>=<slug1,slug2|*>` (пример `--agent backup=*`,
    `--agent cmdb=cmdb,monitoring`); значение после `=` парсится тем же правилом,
    что `namespaceSlugs` список, кроме разрешённого одиночного `"*"` (`handle=*` →
    `[]string{"*"}`, `handle=*,foo` запрещено схемой);
  - если хотя бы один `--agent` передан → карта `agents` строится **полностью**
    из всех переданных `--agent` (повтор одного и того же `handle` в двух флагах
    `--agent` → ошибка дублирования handle, а не тихое перезаписывание);
  - флаг `--agents-json '<JSON object handle → []slug>'` (взаимоисключается с
    `--agent`) — полная явная карта, удобно для больших наборов;
  - если ни `--agent`, ни `--agents-json` не переданы: при `--previous` карта
    наследуется из previous (глубокая копия), без `--previous` ставится пустая map.
- вывод и журнал:
  - `--out <path|->` (обязателен): путь файла `.lic` или `-` для stdout. При
    `--out -` в stdout печатается **только** строка токена + `\n`, а краткое
    человекочитаемое summary — в stderr. При файловом `--out` файл пишется `0600`
    через временный файл в том же каталоге → `fsync` → `rename`; существующий
    файл без `--force` → ошибка до любых побочных записей (ledger проверяется на
    доступность записи заранее, но запись ledger происходит после успешной
    подготовки временного файла и **до** rename);
  - `--force` — разрешает замену существующего файла `--out` (`.lic`, атомарным
    rename); к `keygen` этот флаг не применяется (раздел 4.1);
  - `--ledger <ledger.jsonl>` (необязателен): append-only JSONL строка с полями
    `issuedAt` (RFC3339 реального момента записи ledger), `serial`, `licenseId`,
    `revision`, `kid`, `customer`, `expiresAt` (string, `""` если бессрочно),
    `binding` (объект `{mode,source,hash}` — хеш, не сырой ID), `maxNamespaces`
    (число или `null`), `graceHours`, `tokenSHA256`, `out` (путь из `--out`).
    Файл создаётся с `0600`, открывается `O_WRONLY|O_CREATE|O_APPEND`, строка
    пишется одним `Write` с завершающим `\n` и `file.Sync()` до финального rename
    `.lic` (при `--out -` — до записи токена в stdout!). Если запись ledger не
    удалась — временный `.lic` удаляется/не переименовывается, в stdout при
    `--out -` ничего не выводится, exit 1;
  - `--allow-source-warning`: снимает отказ при непустом `warningCode` во входном
    `--request` (при ручной тройке `--mode/--source/--fingerprint` предупреждения
    `warningCode` нет — но для `source` `machine-id`/`dbus-machine-id` в режиме
    ручной тройки CLI не может проверить mount хоста, поэтому просто печатает
    предупреждение в stderr о необходимости host bind-mount, без блокировки).

### 4.5. `inspect`
Флаги: `--in <file.lic|LIC1...|->` (обязателен), необязательный `--pubkey <pub.pem>`
(PKIX PEM `ed25519.PublicKey`).
Поведение:
- Всегда разбирает токен синтаксически (4 сегмента, strict base64 payload/sig) и
  декодирует JSON claims строго; при битой структуре — exit 1.
- Без `--pubkey`: проверяет `Claims.Validate()` (schema), печатает JSON
  `{"verified": false, "signatureChecked": false, "schemaValid": true/false, "kid": ..., "tokenSHA256": ..., "claims": {...}}`.
  Если `schemaValid == false` — exit 1, но JSON-отчёт всё равно печатается в stdout
  для диагностики вендором; если `schemaValid == true` — exit 0.
- С `--pubkey`: проверяет подпись этим публичным ключом (при несовпадении — JSON с
  `"verified": false`, exit **1**). Для проверки по `kid` в многоключевой сборке
  `inspect` проверяет переданным ключом **независимо от совпадения строки `kid`**
  (при желании вендор сравнивает `kid` сам — поле в отчёте есть); при верной
  подписи и схеме `verified: true`, `signatureChecked: true`, exit 0.
- Сырое поле `token` в JSON-вывод `inspect` не дублируется (только его SHA256,
  `kid` и `claims`); секретов в токене нет, но вывод компактный и чистый.

### 4.6. Встраивание публичного ключа в сервер и ротация ключей

Серверная переменная пакета `server/pkg/license/trusted_keys.go`:
`var VendorPublicKeysB64 string = ""` (именно string-переменная для `-ldflags -X`).
Формат её значения: `base64.StdEncoding( compactJSON(map[kid]base64.StdEncoding(rawPub32)) )`.
Декодирование на сервере:
1. Если переменная пустая — доверенный набор пуст (`verifier_unconfigured`).
2. `base64.StdEncoding.DecodeString` → `json.Unmarshal` в `map[string]string` →
   каждое значение декодируется `base64.StdEncoding` в 32 байта, ключ `kid`
   валидируется regex. Если декодирование или структура невалидны — логируется
   ERROR на старте (`vendor_public_keys_build_config_invalid`) и набор считается
   невалидно сконфигурированным (`verifier_unconfigured`), **процесс сервера при
   этом не падает** (в `off` стенд работает как раньше, в `enforce` показывает
   честное состояние `verifier_unconfigured` и ждёт правильную сборку).
3. Переменные окружения с ключом сервер **не читает**. Парсинг набора выполняется
   один раз лениво через `sync.Once` при первом `DefaultVerifier()` — горячие
   проверки токена при перезагрузке снимка используют уже разобранную map ключей.

Пример команды сборки сервера с ключом (`Makefile` имеет готовый `LDFLAGS_EXTRA`):
```bash
KEYS_B64="$(cd server && go run ./cmd/license-tool pubkey-ldflags --kid prod-1 --public /path/to/vendor.pub.pem)"
cd server && make build LDFLAGS_EXTRA="-X github.com/madnikulin50/lowcode/server/pkg/license.VendorPublicKeysB64=${KEYS_B64}"
```
Поскольку `KEYS_B64` — только символы base64 (`A-Za-z0-9+/=`), он безопасно
проходит через двойные кавычки `LDFLAGS` в Makefile.

Ротация ключей:
- Добавить новый ключ в сборку: `VendorPublicKeysB64` содержит map с **обоими**
  `kid` (`old-1` и `new-1`). Новые токены выпускаются с `--kid new-1`, старые
  продолжают проходить по `old-1`.
- Удалить старый `kid` из map можно только после того, как все активные лицензии
  на всех инсталляциях, получающие эту сборку, перевыпущены на новый `kid` (иначе
  старый активный токен начнёт возвращать `license_key_unknown` и в `enforce`
  заблокирует пространства). Это явно пишется в `docs/licensing.md` и AGENTS.md.

---

## 5. Эталонные векторы (`contracts/test-vectors.json`)

На этапе реализации этот файл целиком копируется побайтово в
`server/pkg/license/testdata/license_contract_vectors.json` (монорепа, тесты
читают разделы `fingerprint`, `licenseToken` и `lease` из одной копии; тот же
файл с тем же именем кладётся в `pnp-agent-sdk` для тестов `lease`). Продакшн-код
эти файлы не читает — только `*_test.go`.

Раздел `licenseToken`:
- `publicKeyBase64` — стандартный base64 от raw 32 байт публичного ключа теста;
- `publicKeyBase64URL` — то же в RawURLEncoding;
- `kid` = `"test-kid-1"`;
- `canonicalPayloadJSON` — точные байты payload до base64 (UTF-8);
- `payloadB64` — сегмент payload;
- `token` — полный эталонный токен (уже проверен независимой `ed25519.Verify`);
- `tokenSHA256Hex` — SHA-256 строки `token`;
- `vendorPublicKeysB64` — эталонное значение для `VendorPublicKeysB64` из одного
  ключа `test-kid-1` (`base64` от `{"test-kid-1":"<publicKeyBase64>"}`), проверено
  round-trip декодированием;
- `suggestedNowRFC3339` = `"2026-12-19T12:30:00Z"` — время, внутри которого
  токен находится в состоянии `valid`;
- `fakeDMIFileContent` — содержимое файла DMI во фейковой ФС, чей отпечаток
  (`host_hash` в `fingerprint.cases[0].hash`) равен `claims.binding.hash`
  внутри токена! Интеграционный тест записывает `fakeDMIFileContent` в
  `<tempDir>/sys/class/dmi/id/product_uuid` и настраивает `FingerprintReader` на
  этот `tempDir` — проходит **и подпись, и привязка** одним тестовым токеном;
- `seedHexForRegenerationOnly` — детерминированный seed (32 байта hex) для
  генерации этого тестового ключа. Помечен как тестовый; продакшн-код никогда его
  не использует (в коде `pkg/license` и сервера нет обращений к этому JSON —
  только `*_test.go` читают копию в `testdata`). На время разработки тестовый
  ключ публичен, поэтому `test-kid-1` **никогда** не включается в production
  `VendorPublicKeysB64` релизных сборок (только dev/test `-ldflags` на локальном
  стенде при тестировании).

Раздел `fingerprint`:
- `cases[0]`: `host` / `dmi-product-uuid` — верхний регистр UUID на входе и
  нормализованный lower-case, ожидаемый `hash`;
- `cases[1]`: `container` / `container-cgroup-id` — верхний регистр 64 hex на
  входе и нормализованный lower-case, ожидаемый `hash` (проверяет нормализацию
  регистра и формулу с доменным разделителем).

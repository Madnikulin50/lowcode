# Quickstart: Проверка лицензирования пространств и агентов (валидационные сценарии)

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Plan**: [`plan.md`](./plan.md) | **Модель**: [`data-model.md`](./data-model.md)

Это руководство — сценарии проверки после реализации (сам план не выполняет код и
не требует поднятых сервисов). Команды в разделах 1–2 запускаются в песочнице
`mktemp` и **не оставляют** ключей или сгенерированных файлов в Git.
Ссылки на форматы токена, поля REST и маршруты разрешений даны на контракты, без
повторения их полных схем здесь.

---

## 0. Предварительные требования и правила безопасности стенда

1. Инструменты:
   - Go-инструмент с поддержкой версии из `server/go.mod` (`go 1.26.0`; в среде
     проверки установлен `go1.27.5`, `go` доступен в PATH; Go собирается в
     режиме vendor по наличию `server/vendor`);
   - Node 24 и `yarn` для `client3/lib/js`, `client3/web/admin`, `client3/web/compose`
     (`node_modules` уже установлены в рабочем дереве либо устанавливаются
     стандартным `yarn install --frozen-lockfile` пакета до запуска проверок);
   - Docker + Docker Compose v2 для изолированного живого стенда (раздел 4);
   - Python 3 (stdlib) для извлечения полей из JSON тест-векторов и подготовки
     PEM публичного ключа из base64 вектора.
2. Правила изоляции и конкурентной работы:
   - В репозитории может параллельно идти другая speckit-фича
     (`specs/009-ransomware-detection`), а `.specify/feature.json` указывает на неё.
     Этот план и его проверки **не перезаписывают** `.specify/feature.json`.
     Для будущих команд speckit (`tasks`, `analyze` и др.) передавайте явный путь
     без персистентности:
     `SPECIFY_FEATURE_NO_PERSIST=1 SPECIFY_FEATURE_DIRECTORY=specs/010-namespace-agent-licensing SPECIFY_FEATURE=010-namespace-agent-licensing`.
   - Не останавливайте и не пересоздавайте чужие/общие контейнеры (`test13-*`,
     `test14-*` и их базы) — живой стенд лицензирования поднимается как
     **отдельный compose project** (`-p lowcode-lic-e2e`) с собственной БД и
     собственными именованными томами.
   - Тестовый приватный ключ из вектора (`test-kid-1`) и любые локальные ключи
     вендора хранятся только вне Git (`mktemp` или `~/.config/lowcode-license` с
     правами `700`). Продакшн-образы никогда не собираются с тестовым ключом
     `test-kid-1` в `VendorPublicKeysB64`.
3. Модель ошибок API перед стендовыми curl-проверками:
   - Пути REST ниже указаны относительно API base; в Docker поставке это обычно
     `<origin>/api` (например `http://127.0.0.1:33341/api`), при настройке
     `HTTP_WEBAPP_ENABLED=false` без префикса — `<origin>` (проверяйте реальный
     base URL в переменной окружения `API_BASE` стенда, чтобы не получить 404 из-за
     двойного или отсутствующего `/api`).
   - Бизнес-запрет доступа к пространству — настоящий **HTTP 403** с телом
     `{"error":{"message":...,"meta":{"code":...}}}` (а не HTTP 200 и не 401).

---

## 1. Автоматические гейты (конституция II и III)

### 1.1. Codegen-дисциплина
Из корня репозитория:

```bash
cd server
make codegen
cd ..
git status --short
git diff --stat
```

Ожидаемый результат:
- Изменены/добавлены только ожидаемые выходы генератора для новых `license-*`
  ресурсов в `system/types/*.gen.go`, `system/types/rbac.gen.go`,
  `system/model/{models,init,corteza}.gen.go` (конкретный список по факту
  генератора), `store/interfaces.gen.go`, `store/adapters/rdbms/{aux_types,queries,filters}.gen.go`
  и ручные новые файлы задачи.
- **Нет** изменений `server/compose/rest/request/*.go`, `*_handler.gen.go`,
  `automation/rest/*`, и **нет** case-конфликтных дублей вроде
  `DalSchemaAlteration.go` (`make codegen-legacy` не запускался вообще).
- Новые модели видны в `server/system/model/models.gen.go` внутри `Models()`
  (проверка одной командой ниже), а в `server/system/service/access_control.gen.go`
  `List()` присутствуют операции `read`, `activate`, `assign` для ресурса
  `license-state`:

```bash
grep -n 'system_license_activations\|system_license_state\|system_license_namespaces' server/system/model/models.gen.go
grep -n -A 35 'types.LicenseStateResourceType' server/system/service/access_control.gen.go | grep -E '"read"|"activate"|"assign"'
```

Ожидание: первая команда находит все 3 новые таблицы в моделях; вторая — три
операции `read`, `activate`, `assign` в RBAC списке `license-state` (плюс полная
проверка прав работает через RBAC тесты ниже).

### 1.2. Тесты сервера (Go)
Проверка целевых пакетов фичи, включая тесты векторов и гонок:

```bash
cd server
go test ./pkg/license ./cmd/license-tool ./store/adapters/rdbms ./system/service ./system/rest \
  ./compose/rest ./compose/service ./pkg/rulesgo ./pkg/aiagent ./anomaly/rest ./app
go test -race ./pkg/license
```

Ожидаемый результат: все команды `PASS` (exit 0).

Что конкретно доказывают эти тесты (матрица покрытия SC ↔ проверка; тела тестов
не приводятся здесь — они пишутся на реализации по контрактам):

| Группа тестов | Что проверяется и по каким критериям SC |
|---------------|-----------------------------------------|
| Векторы и схема токена (`pkg/license`, `cmd/license-tool`) | Побайтовое совпадение `Issue` с `licenseToken.token` и `canonicalPayloadJSON` из `testdata/license_contract_vectors.json`, прохождение с тестовым `Verifier` по `publicKeyBase64` в `suggestedNowRFC3339`, отказ **всех** мутаций: бит подписи/пэйлоада, чужой `kid`, пустой набор ключей (`license_verifier_unconfigured`), неизвестный `kid` (`license_key_unknown`), неизвестное поле JSON, trailing JSON, отсутствие `graceHours` среди 8 обязательных ключей, отрицательный/дробный `maxNamespaces`, `serial` с `I/L/O/U` или неверной длины, `issuedAt > notBefore`, `graceHours = 721`, `agents` с `handle = "*"` или списком `["*", "cmdb"]`, дубли `slug`, пробелы/переносы вокруг токена принимаются и дают тот же `TokenSHA256` (SC-001, SC-002; 40+ независимых мутаций — счётчик тестов подтверждает число) |
| Источник привязки (`pkg/license`) | Фейковые корни ФС в `t.TempDir()`: нормализация UUID/machine-id/cgroup, `fingerprint.cases[0..1]` хеши, нулевой UUID и OEM-строки недоступны, пустой/множественный разный cgroup ID недоступен/неоднозначен, **никакого** fallback с `dmi-product-uuid` на `machine-id`, предупреждение `machine_id_not_host_mounted` через фейковые mountinfo/container-маркеры, отсутствие сырого UUID в `requestCode` (SC-003) |
| Часы и high-water (`pkg/license`, `system/service`) | Фейковый `wall` + монотонный счётчик: перевод назад после `expired` не возвращает `valid`; монотонное продолжение при замороженных часах идёт вперёд; краткий скачок вперёд <15 мин не фиксируется в `LastObservedAt` и не отравляет память после возврата; стабильное новое время принимается после окна 15 мин; точные границы `expiresAt` и `graceUntil` (`>` vs `>=` из `data-model`), `graceHours=0` (SC-006) |
| Хранение и транзакции слотов (`system/service`, sqlite store + проверка на Postgres в стенде) | Активация и слоты в `store.Tx` через `s` (включая проверку `LockLicenseState`); первая активация с явным `namespaceIDs` и с сохранением существующих; идемпотентность повтора того же активного токена (0 новых строк истории, 0 дубль actionlog); повтор того же токена с новым набором `namespaceIDs` меняет слоты **без** второй строки в истории; откат `revision` ниже max отклоняется; rebind `revision+1` сохраняет 100% слотов; уменьшенный лимит со старыми конфликтующими слотами отклоняется с точными записями `conflicts`, явный новый набор проходит; `SlotKey` двухфазная нормализация без конфликтов уникального индекса; мягкое удаление пространства освобождает слот, восстановление проверяет лимит; `Namespace.Enabled` не меняется ни при каком состоянии лицензии; ручной `UPDATE` денормализованных колонок в БД не меняет эффективные лимиты (SC-001, SC-003, SC-004, SC-006) |
| Гонки слотов и активаций | Не менее 20 (и отдельно 100 в нагруженном сценарии) параллельных попыток на последний слот → ровно 1 успех (`namespace_quota_exceeded` у остальных), сумма резервов = лимит; 10 параллельных активаций разных токенов → ровно одна активная строка указателя и корректный maxRevision; инъекция ошибки после вставки namespace/слота проверяет **отсутствие** namespace в БД (доказывает перевод `namespace.go` на `s` внутри `store.Tx`) (SC-004) |
| Service guards и REST middleware (`compose/service`, `compose/rest`, `anomaly/rest`) | Для нелицензированного пространства в `enforce`: методы из матрицы `data-model.md` раздел 11 (включая `Bulk` pre-verify без половинчатых записей, `record_draft` Delete/Clear, `SearchRevisions`, `attachment` открытие файла, ETL `Run`, сервисный пользователь `corteza-service`) отклоняются; `loadNamespace`/RBAC `access_control` и чтение метаданных `Namespace.FindByID` **не** ломаются; HTTP middleware на реальном chi router возвращает HTTP **403** с `meta.code` и 0 вызовов handler на всех не-metadata путях, а `captureSmallJSON` на `POST /namespace/` и `POST /namespace/{id}` переписывает `api.Send` ошибку квоты/slug в **409** и сохраняет исходные байты успешного ответа; `Walk` аудит `{namespaceID}` маршрутов compose и anomaly; `namespace.Find` скрывает нелицензированные пространства от обычного пользователя и показывает владельцу `license.read` (SC-005) |
| RBAC и интерактивный субъект (`system/rest`, `system/service`) | Без токена — 401; пользователь без `license.read` получает `status` без ключа `details` и `permissions.read=false`; без `activate` — 403 на `precheck`/`activate`; service-токен `corteza-service` (с bypass-ролью!) получает **403 `license_interactive_user_required`** на `activate` и `PUT slots` (и там же `precheck`); `read` не может `assign`; все неуспешные активации пишут безопасный actionlog без `serial` из непроверенного payload; интерактивный пользователь успешно активирует и получает обновлённый статус сразу в ответе (FR-008, FR-027, FR-038) |
| Агенты, `rulesgo`, `aiagent`, skills (`rulesgo`, `aiagent`, `compose/rest`) | `service.call`, typed `backup/*`, обычный `http` узел на `POST /scan` (алиас встроенной CMDB цепочки), `callRemote` и обработчик из уже полученного кита: при запрете **0 HTTP-запросов** на `httptest.Server` агента (счётчик `atomic.Int32 == 0`), корректные коды в `ChainResult.Error`/node error/строке инструмента; `Chain.NamespaceID` попадает в `ec.ChainNamespaceID` и проверяется до первого узла; cross-namespace A→B блокируется; `url` override на чужой адрес отклоняется; namespace-less вызов агенту с ограниченным списком slug отклоняется; `ListSkills` и `GetSkill` не отдают skills нелицензированного сервиса (и `GetSkill` проверяет сервис-владелец, а не просто первое имя); `job_status` GET разрешён; клиентские/пользовательские заголовки `X-License-Lease` из `cfg.Headers` стираются; на разрешённый вызов ставится валидный permit (проверяется его содержимое тестовой проверкой HMAC) (SC-005) |
| Kafka pause (`compose/service`, подмена `newKafkaMessageReader`) | Лицензия невалидна до цикла → `FetchMessage` вообще не вызывается (счётчик fetch = 0), `CommitMessages` = 0, DLQ = 0, статус `paused_license`; истечение после fetch → сообщение удерживается и обрабатывается после восстановления без увеличения `attempts` и без DLQ, коммит ровно один после успешного `process` (SC-005) |
| Прокси ПТО (`compose/rest`) | В `enforce` запуск/ВОР без query `namespaceID` → 403 `namespace_not_licensed`; с чужим нелицензированным `namespaceID` или без RBAC read на него → 403; `status` и `worker-results` проходят; на разрешённый вызов `ReverseProxy` отправляет на mock upstream путь `/kits/...` (после `Director` перезаписи!), query `namespaceID` и permit, в котором `P` равен **переписанному** пути `/kits/...`, а не `/compose/pto/...`; большой потоковый upload идёт без буферизации тела middleware (проверяется reader) (SC-005) |
| Клиентские методы `lib/js` | URL без двойного `/system`, правило `namespaceIDs` (нет ключа / `[]` / `null`), unwrap `response`, нормализация ошибки HTTP 200 и HTTP 409 в `{message, meta.code, httpStatus}` (контракт `ui-and-i18n.md` 1.2) |
| Внешний `pnp-agent-sdk` (свой репозиторий, см. раздел 5) | Все `lease` векторы; stream без `Read`; `jti` anti-poisoning и `go test -race` одноразовости; `MountRoot` и `MountAPI` не перехвачены случайно; все `Alias` с непустым `operation` (включая GET-алиас!) защищены; `Client.Request` распознаёт `error` на HTTP 200 (в т.ч. `UpdateValues` получает non-nil ошибку) (SC-007) |

Полный гейт монорепы по конституции II перед коммитом:
```bash
cd server && go test ./...
```
Ожидается exit 0. Если в базовой ветке уже есть несвязанный красный тест — по
конституции II он не чинится молча в рамках фичи, а явно фиксируется с выводом
и проверкой, что целевые пакеты выше зелёные.

### 1.3. JS/TS клиент и сборки webapp
```bash
cd client3/lib/js && yarn build:dev && yarn test
cd ../web/admin && yarn build
cd ../compose && yarn build
```
Ожидаемый результат: все три команды завершаются с кодом 0, Vite сборки без
ошибок импорта/компиляции шаблонов.

Статическая проверка YAML локалей (одноразовый Python скрипт в shell без записи
файлов в репо — парсинг через установленный в проекте `yaml`/Node или Python
`yaml`, если доступен; альтернатива без зависимостей — `node -e` с `js-yaml` из
`node_modules` webapp):
- одинаковое множество плоских ключей в `ru` и `en` для всех 4 файлов из
  `contracts/ui-and-i18n.md` раздела 4;
- все 22 ключа `licenseErrors.*` присутствуют в обоих наборах, и значения `ru` и
  `en` различаются;
- нет скалярного ключа, который является префиксом `key + "."` другого ключа
  (проверка логики `dropScalarParents` до мержа — ни одна пара не подпадает под
  удаление).

---

## 2. Офлайн-проверка вендорского CLI (без сети и без стенда)

Выполняется в отдельной временной директории — в репо ничего не пишется.
**Разделы 2, 3 и 4 выполняются в одной открытой shell-сессии**, чтобы сохранялись
переменные `$ROOT`, `$WORK`, `$PRIV`, `$PUB`, `$KID`, `$VENDOR_KEYS_B64`. Очистка
`$WORK` выполняется явно только в самом конце (раздел 6), а не `trap EXIT` — чтобы
переход между блоками не удалял ключи стенда раньше времени:

```bash
ROOT="$(git rev-parse --show-toplevel)"
WORK="$(mktemp -d /tmp/lowcode-license-e2e.XXXXXX)"
cd "$ROOT/server"
go build -o "$WORK/license-tool" ./cmd/license-tool
cd "$ROOT"
```

### 2.1. Проверка эталонного токена из контракта (`inspect`)
Собираем из `test-vectors.json` `.lic` файл и валидный PKIX PEM публичного ключа
через stdlib Python (фиксированный DER префикс SPKI Ed25519):

```bash
python3 - "$ROOT/specs/010-namespace-agent-licensing/contracts/test-vectors.json" "$WORK" <<'PY'
import sys, json, base64, pathlib, textwrap
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
w = pathlib.Path(sys.argv[2])
lt = v["licenseToken"]
(w / "vector.lic").write_text(lt["token"] + "\n", encoding="utf-8")
raw_pub = base64.b64decode(lt["publicKeyBase64"])
spki = bytes.fromhex("302a300506032b6570032100") + raw_pub
b64 = base64.b64encode(spki).decode()
pem = "-----BEGIN PUBLIC KEY-----\n" + "\n".join(textwrap.wrap(b64, 64)) + "\n-----END PUBLIC KEY-----\n"
(w / "vector-pub.pem").write_text(pem, encoding="utf-8")
PY

"$WORK/license-tool" inspect --in "$WORK/vector.lic" --pubkey "$WORK/vector-pub.pem" \
  | python3 -c 'import sys,json; d=json.load(sys.stdin); assert d["verified"] is True and d["claims"]["serial"]=="LIC-7J3Q-9K2M-P4VN"; print("vector verified OK")'
```
Ожидание: печатается `vector verified OK`, exit code 0.

Негативная проверка изменения одного значащего символа (без изменения длины/формата):
```bash
python3 - "$WORK" <<'PY'
import sys, pathlib
w = pathlib.Path(sys.argv[1])
t = (w / "vector.lic").read_text().strip()
parts = t.split(".")
p = list(parts[2])
p[10] = "A" if p[10] != "A" else "B"
parts[2] = "".join(p)
(w / "tampered.lic").write_text(".".join(parts) + "\n")
PY

if "$WORK/license-tool" inspect --in "$WORK/tampered.lic" --pubkey "$WORK/vector-pub.pem" >/dev/null 2>&1; then
  echo "FAIL: tampered token accepted" >&2; exit 1
else
  echo "tampered token rejected OK"
fi
```
Ожидание: `tampered token rejected OK`.

### 2.2. Цикл `keygen → issue → rebind --previous` и безопасные отказы CLI

```bash
PRIV="$WORK/vendor-private.pem"
PUB="$WORK/vendor-public.pem"

# 1) keygen создаёт пару с правами 0600 и не перезаписывает существующую пару
"$WORK/license-tool" keygen --private "$PRIV" --public "$PUB" > "$WORK/keygen.json"
test "$(stat -c '%a' "$PRIV")" = "600"
KID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["kid"])' "$WORK/keygen.json")"
VENDOR_KEYS_B64="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["vendorPublicKeysB64"])' "$WORK/keygen.json")"

if "$WORK/license-tool" keygen --private "$PRIV" --public "$PUB" >/dev/null 2>&1; then
  echo "FAIL: keygen overwrote existing key" >&2; exit 1
fi

# 2) Выпуск без явного --perpetual/--days и без --max-namespaces/--unlimited-namespaces — отказ
if "$WORK/license-tool" issue --key "$PRIV" --kid "$KID" --customer "Тест" \
    --mode host --source dmi-product-uuid --fingerprint "sha256:$(python3 -c 'print("11"*32)')" \
    --out "$WORK/should-not-exist.lic" >/dev/null 2>&1; then
  echo "FAIL: license issued without explicit expiry/limit flags" >&2; exit 1
fi
test ! -e "$WORK/should-not-exist.lic"
echo "explicit expiry/limit flags enforced OK"

# 3) Выпуск первой лицензии по хешу из тест-вектора fingerprint
FP1="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["fingerprint"]["cases"][0]["hash"])' "$ROOT/specs/010-namespace-agent-licensing/contracts/test-vectors.json")"
python3 - "$ROOT" "$FP1" "$WORK/req1.txt" <<'PY'
import sys, json, base64, pathlib
root, fp, out = sys.argv[1], sys.argv[2], sys.argv[3]
obj = {"v":1,"product":"lowcode","mode":"host","source":"dmi-product-uuid",
       "fingerprint":fp,"generatedAt":"2026-12-19T12:00:00Z"}
b = base64.urlsafe_b64encode(json.dumps(obj, separators=(',',':')).encode()).rstrip(b'=').decode()
pathlib.Path(out).write_text("LICREQ1." + b + "\n")
PY

"$WORK/license-tool" request-info --request "@$WORK/req1.txt" >/dev/null
"$WORK/license-tool" issue --key "$PRIV" --kid "$KID" --request "@$WORK/req1.txt" \
  --customer "ООО Стенд" --days 365 --grace-hours 72 --max-namespaces 2 \
  --namespace-slugs backup,cmdb --agent 'backup=*' --agent 'cmdb=cmdb' \
  --ledger "$WORK/ledger.jsonl" --out "$WORK/v1.lic"

# 4) Rebind на «новое железо» (второй хеш отпечатка) через --previous
FP2="sha256:$(python3 -c 'print("22"*32)')"
"$WORK/license-tool" issue --key "$PRIV" --kid "$KID" --previous "@$WORK/v1.lic" \
  --mode host --source dmi-product-uuid --fingerprint "$FP2" \
  --out "$WORK/v2.lic"

python3 - "$WORK/v1.lic" "$WORK/v2.lic" <<'PY'
import sys, json, base64, pathlib
def claims(p):
    seg = pathlib.Path(p).read_text().strip().split(".")[2]
    seg += "=" * (-len(seg) % 4)
    return json.loads(base64.urlsafe_b64decode(seg))
a, b = claims(sys.argv[1]), claims(sys.argv[2])
assert a["serial"] == b["serial"] and a["licenseId"] == b["licenseId"]
assert b["revision"] == a["revision"] + 1
assert b["binding"]["hash"] != a["binding"]["hash"]
assert b["agents"] == a["agents"] and b["maxNamespaces"] == a["maxNamespaces"]
print("rebind revision+1 and slot/grant inheritance OK")
PY

# 5) Откат ревизии при --previous запрещён; запись ledger сделана 2 строки
if "$WORK/license-tool" issue --key "$PRIV" --kid "$KID" --previous "@$WORK/v1.lic" \
    --revision 1 --out "$WORK/rollback.lic" >/dev/null 2>&1; then
  echo "FAIL: rollback revision issued" >&2; exit 1
fi
test "$(wc -l < "$WORK/ledger.jsonl")" = "2"
echo "CLI offline scenarios ALL PASSED (keys never touched repo)"
```
Ожидание: последняя строка `CLI offline scenarios ALL PASSED (...)`, ни одного
файла внутри `$ROOT` (проверить `git status --short`).

---

## 3. Сборка сервера с публичным ключом вендора

Переменная для сборки — `VendorPublicKeysB64` (одна base64-строка без кавычек и
пробелов). Для единого живого стенда сервер и вендорский CLI используют **одну
и ту же пару ключей** из раздела 2.2 (`$PRIV`, `$PUB`, `$KID` и `$VENDOR_KEYS_B64`,
который уже напечатан в `keygen.json`).

Если раздел 2.2 в этой shell-сессии не выполнялся (запуск сборки отдельно от
офлайн-проверок), создайте пару и переменные одним подготовительным блоком:
```bash
ROOT="$(git rev-parse --show-toplevel)"
WORK="${WORK:-$(mktemp -d /tmp/lowcode-license-build.XXXXXX)}"
cd "$ROOT/server"
[ -x "$WORK/license-tool" ] || go build -o "$WORK/license-tool" ./cmd/license-tool
if [ -z "${VENDOR_KEYS_B64:-}" ]; then
  "$WORK/license-tool" keygen --private "$WORK/vendor-private.pem" --public "$WORK/vendor-public.pem" > "$WORK/keygen.json"
  KID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["kid"])' "$WORK/keygen.json")"
  VENDOR_KEYS_B64="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["vendorPublicKeysB64"])' "$WORK/keygen.json")"
fi
PRIV="$WORK/vendor-private.pem"
PUB="$WORK/vendor-public.pem"
cd "$ROOT"
```

Сборка сервера со встроенным этим публичным ключом:
```bash
cd "$ROOT/server"
make build LDFLAGS_EXTRA="-X github.com/madnikulin50/lowcode/server/pkg/license.VendorPublicKeysB64=${VENDOR_KEYS_B64}"
ls -1 dist/lowcode-server-*-linux-amd64
```
Ожидаемый результат: `make build` завершается кодом 0 (также выполняется штатная
цель `docs.pack` Makefile — она пакует docs в `server/docs`/`assets` согласно
существующему Makefile; проверить `git status --short` после сборки на предмет
изменённых отслеживаемых пакетов документации и не включать посторонние изменения
в коммит лицензирования). Бинарник лежит в `server/dist/lowcode-server-<version>-linux-amd64`.

Для коммерческой сборки используется `vendorPublicKeysB64` из `keygen` (или
`pubkey-ldflags` по существующему PEM) точно таким же параметром `LDFLAGS_EXTRA`
(или через `ARG` Docker pipeline, подставляемый в `go build -ldflags`). Приватный
ключ в build context, Dockerfile, переменные сборки и образ **не копируется** —
в бинарник вшивается только публичная часть. Runtime-переменной окружения
публичного ключа не существует.

---

## 4. Живой изолированный Docker-стенд и браузерная проверка (E2E)

Цель: доказать сквозные критерии SC-001, SC-003..SC-009 на реальном HTTP и UI
без интернета на стороне сервера лицензирования (образы заранее собраны/загружены
на машине стенда; сама проверка сервера лицензии не делает внешних запросов).

### 4.1. Подъём изолированного стенда (не трогая test13/test14)
1. Рабочий каталог стенда создаётся **внутри** `docker-conf/` (например
   `docker-conf/test14/data/license-e2e-work` — требование snap-Docker из
   AGENTS: Docker из snap не видит `/tmp` хоста как build context!). В конце
   проверки каталог удаляется.
2. В этот каталог кладётся копия бинарника из раздела 3 и минимальный `Dockerfile`
   патч-образа (`FROM madnikulin50/pnp-lowcode:2026.09.20` + `COPY` бинарника в
   `/pnp/lowcode-server--linux-amd64` — точный путь бинарника в базовом образе
   проверяется `docker image inspect`/существующим `Dockerfile` проекта: в
   корневом `Dockerfile` entrypoint `/pnp/...` или рабочий каталог `/pnp` —
   сверить строку `ENTRYPOINT` выбранного базового образа перед сборкой).
   Собирается локальный тег `lowcode-license-e2e:dev` (новые webapp бандлы
   `client3/web/admin/dist` и `client3/web/compose/dist` также копируются в
   образ/том по существующему скрипту `docker-conf/test14/build-server-image.sh`
   или принципу очистки `webapp-assets` из AGENTS — иначе стенд покажет старый UI
   без страницы «Лицензия»!).
3. Используется **изолированный** compose файл проекта `-p lowcode-lic-e2e` на
   базе топологии стенда, но:
   - своя отдельная БД PostgreSQL (собственный контейнер postgres и свой volume в
     этом compose project — не общая БД `test14`/`postgres` других стендов);
   - свои `SECRET_FIELD_KEY`, `AGENT_SHARED_SECRET` (случайные строки в `.env` этого
     каталога, `chmod 600 .env`, файл не коммитится и удаляется после проверки);
   - HTTP порт сервера только на loopback: например
     `127.0.0.1:33341:80` (проверить `ss -ltn`, что 33341 свободен);
   - у сервера volume `./data-server:/data` (постоянный `/data` для sidecar
     `license-state.json` и проверки пересоздания);
   - env сервера на старте: `LICENSE_MODE=warn` (первый запуск для безопасного
     размещения слотов), `AGENT_SHARED_SECRET=<значение>`, ключи шифрования
     полей по необходимости стенда; выключаются внешние warmup/AI фоновые задачи,
     не нужные тесту (`AI_WARMUP_AT_START=false`), и `HTTP_BASE_URL=/`.
   - поднимается 1 тестовый Go-агент на новом SDK с известным handle `calc-evm`
     или `backup` (используется тестовый образ из внешнего репозитория после
     локальной сборки PR ветки — для e2e на локальной машине допустим локальный
     образ `pnp-calc-evm:lease-e2e`, потому что это изолированный временный
     стенд, а не закреплённый общий `docker-conf`), его URL зарегистрирован в
     реестре агентов (`AI_TOOLKITS` или настройки toolkits) как handle, который
     будет в грантах лицензии; для проверки ПТО прокси можно добавить
     mock/стендовый контейнер ПТО или проверять прокси через интеграционный
     Go-тест (автоматические тесты раздела 1.2 обязательны в любом случае).
4. Проверка доступности: `curl -fsS http://127.0.0.1:33341/healthcheck` (или
   существующий health endpoint образа) возвращает 200, сервер в логе старта
   пишет эффективный режим лицензии `warn` и отсутствие активной лицензии (не
   падает и не рестартится в цикле).

### 4.2. Сценарий E2E-1 — офлайн активация, слоты, режимы и сохранность данных (P1)
Выполняется через реальный браузер (chrome-devtools инструменты или вручную по
шагам с фиксацией результата):
1. Войти под супер-администратором стенда. В админке открыть пункт меню
   «Лицензия» (`/system/license` внутри админки):
   - пункт меню виден; страница рендерится без ошибок в консоли (проверка списка
     console messages); показаны 5 вкладок, режим `warn`, состояние токена
     отсутствует (`unlicensed`), `details` присутствует (админ имеет `read`).
2. На вкладке «Обзор и привязка» выбрать `host` → `dmi-product-uuid` (или
   доступный рекомендуемый источник) → «Сформировать код запроса» → скачать/скопировать
   `requestCode` в файл `$WORK/req-live.txt`.
3. На машине вендора (в этой же shell-сессии) выпустить **тем же приватным
   ключом `$PRIV`**, чей публичный ключ встроен в образ сервера при сборке в
   разделе 3 (`$VENDOR_KEYS_B64` получен именно из этой пары — никаких ключей из
   `test-vectors.json` в живом стенде не используется), лицензию на **2 слота**.
   Перед выпуском определить два существующих на стенде `slug` пространств,
   которые будут покрыты лицензией (например `backup` и `cmdb`, если они созданы
   провижинингом стенда; если стенд пустой — заранее создать два тестовых
   пространства через UI с `slug` `lic-ns-a` и `lic-ns-b` и подставить их в
   `LIVE_NS1`/`LIVE_NS2`):

   ```bash
   LIVE_NS1="${LIVE_NS1:-lic-ns-a}"
   LIVE_NS2="${LIVE_NS2:-lic-ns-b}"
   "$WORK/license-tool" issue --key "$PRIV" --kid "$KID" \
     --request "@$WORK/req-live.txt" --customer "ООО Live E2E" --days 30 \
     --grace-hours 24 --max-namespaces 2 --namespace-slugs "$LIVE_NS1,$LIVE_NS2" \
     --agent 'backup=*' --out "$WORK/live-v1.lic" --ledger "$WORK/live-ledger.jsonl"
   ```
   (Грант `--agent 'backup=*'` в этом примере предполагает, что тестовый агент
   на стенде имеет handle `backup` и зарегистрированный адрес; если для стенда
   выбран тестовый агент с другим handle, например `calc-evm`, замените грант на
   `--agent 'calc-evm=*'` — тот же handle используется в проверках запуска ниже.)

4. Во вкладке «Активация» загрузить `live-v1.lic`, включить «Изменить выбор
   пространств» и выбрать ровно 2 пространства (совпадающие со `slug` списком):
   - `precheck` показывает зелёный статус (`canActivate: true`);
   - «Активировать» открывает модал Bootstrap с корректной сводкой; подтверждение
     завершается успешно, тост «Лицензия активирована», данные формы очищены.
5. Переключить режим сервера в `enforce`: в `.env` каталога стенда изменить
   `LICENSE_MODE=enforce` и выполнить **`docker compose ... up -d server`**
   (не `restart` — `restart` не перечитывает `.env`, зафиксированная в проекте
   ловушка). Дождаться healthcheck.
6. Проверки в `enforce` (через UI и через `curl` с реальным интерактивным JWT
   админа, скопированным из заголовка `Authorization` сетевого запроса в DevTools
   в переменную `ADMIN_TOKEN` и `API_BASE="http://127.0.0.1:33341/api"` — подставить
   фактический base путь):
   - `curl -sS -H "Authorization: Bearer $ADMIN_TOKEN" "$API_BASE/system/license/status" | python3 -m json.tool`
     → `state == "valid"`, `permissions.read == true`, `details.limits.usedSlots == 2`;
   - открыть оба зарезервированных пространства — записи/модули/страницы грузятся;
   - выбрать **третье** существующее незарезервированное пространство `$NS_UNRES`:
     - `curl -sS -o "$WORK/unres.json" -w "%{http_code}" -H "Authorization: Bearer $ADMIN_TOKEN" "$API_BASE/compose/namespace/$NS_UNRES/module/"`
       → печатает **ровно `403`**, а в файле `meta.code == "namespace_not_licensed"`;
     - `namespace_list` под другим обычным пользователем (без `license.read`)
       не показывает это пространство в списке навигации; админ лицензии видит
       его в таблице слотов с бейджем «Не покрыто»;
   - попытка назначить третий слот через `PUT /system/license/namespaces/<ns3>` с
     `{"reserved":true}` интерактивным админом → HTTP **409** с
     `meta.code == "namespace_quota_exceeded"`; попытка `POST /system/license/activate`
     того же файла повторно → HTTP **200** и **число строк истории не выросло**
     (`GET .../license/activations` показывает те же записи);
   - снять слот вручную у второго пространства и сразу (без перезапуска сервера,
     сразу после HTTP 200 ответа `PUT`) повторить чтение его модулей тем же
     токеном → уже **HTTP 403** `namespace_not_licensed` (доказано FR-042 о
     синхронном обновлении снимка); вернуть слот — доступ сразу восстановлен;
   - **пересоздание контейнера сервера в `host` режиме**:
     `docker compose ... up -d --force-recreate server` → после healthcheck
     лицензия остаётся `valid`, слоты те же, бизнес-операции работают без
     перевыпуска (SC-003, вторая половина).

### 4.3. Сценарий E2E-2 — строгая привязка к контейнеру и rebind `revision+1`
Для проверки защиты от копирования на одной физической машине без второго железа:
1. Выпустить лицензию в режиме `container` (`source` — доступный источник
   контейнерного ID на этом стенде, например `container-cgroup-id` или
   `container-id-env` с переданным полным 64-hex ID контейнера через env
   контейнера сервера — если cgroup внутри скрыт, используем `container-id-env`
   с явно заданным `LICENSE_CONTAINER_ID` = реальный текущий ID контейнера из
   `docker inspect`, подставляемым в env контейнера через `up -d`):
   - активировать на одном слоте (одно пространство), убедиться `state == "valid"`;
2. Пересоздать контейнер сервера с **новым** идентификатором:
   - для `container-cgroup-id` — `up -d --force-recreate server` создаёт новый
     контейнер с новым ID сам;
   - для `container-id-env` — перед `up -d` поменять `LICENSE_CONTAINER_ID` в
     локальном `.env` стенда на новый сгенерированный 64-hex (имитация нового ID
     экземпляра контейнера) и сделать `up -d server`;
3. После запуска `GET .../system/license/status` показывает
   `state == "binding_mismatch"` (или `binding_unavailable` если источник
   отсутствует — тест ожидает именно mismatch при смене читаемого значения), а
   чтение записей зарезервированного пространства — **HTTP 403** (не льготный
   режим!);
4. На сервере заново сформировать код запроса (он теперь содержит новый хеш), у
   вендора выполнить перевыпуск:
   `"$WORK/license-tool" issue --key "$PRIV" --kid "$KID" --previous "@$WORK/container-v1.lic" --request "@$WORK/req-container-v2.txt" --out "$WORK/container-v2.lic"` —
   инструмент автоматически ставит `revision = prev+1`, сохраняет `serial` и
   `licenseId`;
5. Активировать `container-v2.lic` через UI **без** включения изменения выбора
   слотов (`namespaceIDs` не передаётся):
   - активация успешна, `state == "valid"`;
   - прежнее пространство сразу снова доступно **без ручного переназначения слота**
     и его `Enabled` не менялся; строк в истории стало на одну больше (записана
     новая ревизия);
   - попытка повторно установить старый файл `container-v1.lic` (`revision < maxRevision`) →
     в `precheck` поля ровно `valid == false`, `canActivate == false`,
     `code == "license_revision_rollback"`; в `POST /system/license/activate`
     со старым файлом — HTTP **409** с `meta.code == "license_revision_rollback"`;
     после обеих неуспешных попыток активной остаётся `container-v2` и пространство
     продолжает работать.

### 4.4. Сценарий E2E-3 — истечение срока за минуты, баннер и сохранность
1. Замерить базовые числа в пространстве (через `record/report` или список
   записей): количество записей в тестовом модуле `COUNT0`, флаг `Enabled` (`true`).
2. Выпустить `expires` токен тем же `--previous` (или на тот же `licenseId` с
   повышенной `revision` — через `--previous` всегда так и происходит) с
   параметрами:
   `--expires-at "$(date -u -d '+3 minutes' +%Y-%m-%dT%H:%M:%SZ)" --grace-hours 0`
   (`--previous` не принимает явно заданный `--serial`, но принимает `--expires-at`
   и `--grace-hours` — `revision` сам становится `prev+1`, `notBefore` становится
   текущим временем выпуска). Активировать → состояние сразу `valid`, пространство
   работает.
3. Подождать наступления `expiresAt` (около 3 минут):
   - в `enforce` бизнес-запрос к записи пространства начинает возвращать
     **HTTP 403** с `meta.code == "license_expired"` (проверка по времени в
     `Evaluate` — с задержкой не более запроса после момента истечения, не
     более чем через 60 с); UI баннер/страница лицензии показывают `expired` не
     позднее чем через 60 с;
   - `POST /agents/enroll` с `AGENT_SHARED_SECRET` старым способом по-прежнему
     выдаёт `access_token` (контракт enroll не сломан!), но попытка этого
     агентского токена обновить запись (`UpdateValues` через REST
     `POST /compose/namespace/.../record/...`) получает **HTTP 403**, а не ложный
     HTTP 200 успех;
   - данные не удалены (после переключения в `warn` или `off` временно число
     записей = `COUNT0`), `Enabled` остался `true`, слот остался назначен.
4. Перевыпустить продление тем же `--previous` с `--expires-at` через +30 дней
   и `--grace-hours 24` → активировать → операции сразу работают, слоты и
   `Enabled` и число записей идентичны исходным (`COUNT0`).
5. Для живой проверки баннера `grace` выпускается ещё один токен с
   `--expires-at` через 2 минуты и `--grace-hours 1`:
   - через ~2 минуты статус `state == "grace"`, баннер в compose и карточка в
     админке показывают льготный период и дату `graceUntil`, но операции
     **продолжают работать**; точный переход `grace → expired` через час без
     ожидания проверен unit-тестом с фейковыми часами (раздел 1.2).

### 4.5. Сценарий E2E-4 — прямой вызов агента и защита permit (P3)
На обновлённом агенте (с поддержкой `pnp-agent-sdk` permit и probe):
1. При выключенном `AGENT_LICENSE_REQUIRED` на агенте нажать в админке на вкладке
   «Агенты» кнопку «Проверить разрешения»:
   - ответ показывает `status == "ok"` и `leaseSupport == "supported"` (проба
     сработала благодаря `ForceVerify` и совпадающему секрету);
   - затем специально задать на агенте **другой** `AGENT_SHARED_SECRET` (на время
     отдельной проверки в его env) и повторить пробу → ответ показывает
     `status == "secret_or_time_mismatch"`, `code == "signature"`, а поле
     `lastProbeStatus` в таблице тоже отражает расхождение. Вернуть правильный
     секрет (`up -d` агента) → проба снова `ok`. **В этом сценарии проверяется
     также невозможность SSRF**: `POST /system/license/agents/probe-lease` с
     `{"handle":"calc-evm","baseURL":"http://169.254.169.254/"}` возвращает
     HTTP **400** без исходящего запроса.
2. Включить на агенте `AGENT_LICENSE_REQUIRED=true` (при том же общем секрете,
   что у сервера) и `up -d` агента. На сервере лицензии теперь быть валидной
   (или режим `off` для первой части проверки — permit всё равно ставится в
   `off` на известный адрес по контракту `agent-permit.md` 7.1, но для проверки
   лицензии используем `enforce` + валидную лицензию с грантом этого агента).
   - Убедиться: штатный вызов через платформу (запуск цепочки с узлом этого
     агента или ИИ-инструмента, либо обычный `http` узел встроенной цепочки на
     адрес агента) проходит (ответ 200/успех Envelope).
   - Прямой вызов мимо платформы с хоста/из сети стенда на контейнер агента:
     ```bash
     # AGENT_DIRECT_URL — базовый URL агента с портом, доступным для проверки
     curl -sS -o "$WORK/direct-no-lease.json" -w "%{http_code}\n" \
       -H 'Content-Type: application/json' \
       -d '{"operation":"evm","namespaceID":"1"}' \
       "$AGENT_DIRECT_URL/jobs"
     ```
     → напечатанный HTTP статус **403**, тело `{"error":"license_lease_required"}`,
     счётчик задач `GET $AGENT_DIRECT_URL/jobs` (или внутренняя статистика
     тестового обработчика) **не вырос**.
   - Повтор одного и того же реального permit заголовка дважды напрямую на тот
     же путь и с тем же телом: при перехвате заголовка из первого запроса
     (например тестом, который забирает заголовок из HTTP-сервера-прокси перед
     агентом или в интеграционном тесте) — второй запрос получает HTTP **403** с
     `"reason":"replay"`. (Ручной тест с `curl` дважды тем же сохранённым
     заголовком из диагностики/тестового harness достаточен.)
   - Запрос с валидным permit на `namespaceID=A`, но изменённым телом на
     `namespaceID=B` → HTTP **403** (`reason:"body"` или `reason:"namespace"`)
     и задача не запущена.
   - Старый агент (образ старой версии без проверки permit) с
     `AGENT_LICENSE_REQUIRED` не заданным продолжает работать через платформу
     без ошибок при активной лицензии, а на странице «Агенты» его endpoint
     помечен `leaseSupport = "unsupported"` или `"unknown"` (не выдаётся за
     защищённый).

### 4.6. Сценарий E2E-5 — права RBAC, сервисный токен и `warn` режим
1. Пользователь **без** права `license.read`:
   - `GET .../system/license/status` → HTTP 200, `permissions.read == false`,
     в JSON нет ключа `details`;
   - в меню админки пункт «Лицензия» не отображается (после входа этим пользователем);
   - `GET .../system/license/fingerprints` → HTTP **403**; прямой `POST
     .../system/license/activate` → HTTP **403**;
   - попытка привязать слот `PUT .../license/namespaces/...` → HTTP **403**.
2. Токен агента от `POST $API_BASE/agents/enroll` с заголовком `X-Agent-Secret`
   (полученный `access_token`):
   - успешно получен (контракт enroll не изменён — SC/FR-032);
   - `POST .../system/license/activate` с этим Bearer → HTTP **403** и тело с
     `meta.code == "license_interactive_user_required"` (доказано, что даже
     `super-admin` bypass роль `corteza-service` не позволяет активировать
     лицензию по API);
   - `PUT .../license/namespaces/...` с этим Bearer → HTTP **403** с тем же кодом.
3. В `warn` режиме при истёкшей лицензии и снятых слотах все операции в
   пространствах и запуски агентов выполняются (не блокируются), статус показывает
   `mode == "warn"`, `denyCode == ""`, `observedCode` указывает на потенциальную
   причину блокировки, баннер показывает текст режима наблюдения.

### 4.7. Браузерная проверка UI и i18n (обязательный живой проход)
Инструментально через chrome-devtools MCP (или вручную с сохранением скриншотов
вне репозитория):
- переключить язык пользователя на русский и английский: на `/system/license`
  все заголовки, вкладки, кнопки, бейджи состояний и тексты ошибок переключаются
  между RU и EN; в DOM **нет** строк вида `licensePage.`/`licenseErrors.` и
  `license.banner` сырыми ключами;
- в консоли браузера за весь проход нет ошибок `Message compilation error`,
  `String.prototype.*`, uncaught promise rejections или ошибок рендера Vue;
- модал активации и модал подтверждения снятия слота открываются через Bootstrap
  Modal, клик по «Отмена» закрывает без backdrop в DOM, повторное открытие
  работает (нет «залипшего» modal после двух циклов open/close);
- в compose страница нелицензированного пространства (прямой переход по URL)
  показывает понятный экран `license.blocked.*` без бесконечного лоадера, а
  блоки ПТО при скачивании ВОР отправляют URL с `namespaceID` (видно в Network
  panel браузера).

---

## 5. Проверки внешних репозиториев агентов (этап P3)

Выполняются в отдельных репозиториях `pnp-*` (не в монорепе), каждый со своим
циклом PR → тег SDK → бамп зависимостей → тег агента:

1. `pnp-agent-sdk` (из корня его репозитория):
   ```bash
   go test ./...
   go test -race .
   grep -n 'replace' go.mod && echo "FAIL: replace in go.mod" || echo "no replace OK"
   ```
   Ожидается: все тесты зелёные, `replace` в `go.mod` нет. Тесты проверяют все
   `lease` векторы из локальной копии `testdata/license_contract_vectors.json`,
   матрицу маршрутов `sdk.Service` (включая GET-alias с `operation != ""`,
   `MountRoot` со статикой/`/metrics` и кастомные GET routes в `MountAPI`),
   `AGENT_LICENSE_REQUIRED` парсинг (`yes` → отказ старта `Listen`), работу
   probe при `Required=false` (`ForceVerify`), `Meta` поля `licenseLease` и
   `Client.Request` исправления ложного HTTP 200.
2. В каждом из обновлённых агентов (`pnp-cmdb`, `pnp-invest`, `pnp-pto`, а также
   SDK-only агентов, которым повышена версия SDK для выпуска образа):
   - `go.mod` содержит `require github.com/madnikulin50/pnp-agent-sdk v<выпущенный semver>`
     и **не содержит** `replace`; рядом нет закоммиченного `go.work` с локальными
     путями;
   - `go test ./...` зелёный в каждом репозитории;
   - добавлены тесты роутера конкретного агента: при `AGENT_LICENSE_REQUIRED=true`
     перечисленные в `agent-permit.md` 6.3 маршруты без permit дают 403 и не
     вызывают бизнес-handler (проверяется вызовом через `httptest`), а
     перечисленные открытые маршруты (`/health`, `/status`, `worker-results`,
     чтение jobs, SPA/метрики) продолжают отвечать без permit;
   - релиз образа выполняется по штатному процессу: пуш тега `vX.Y.Z` → workflow
     `release.yml` публикует `docker.io/madnikulin50/pnp-<agent>:X.Y.Z` (проверка
     `docker manifest inspect docker.io/madnikulin50/pnp-<agent>:X.Y.Z` или
     `docker pull` на стенде). Минимальные версии фиксируются в
     `docs/agents/compatibility.md` **после** реальной публикации тегов, а не
     предполагаемых номеров.

---

## 6. Завершение проверки и очистка

1. Остановить и удалить изолированный стенд **вместе с его собственными томами**:
   `docker compose -p lowcode-lic-e2e ... down -v` (флаг `-v` применяется только к
   этому изолированному project name `lowcode-lic-e2e`, никогда к общим проектам!).
2. Удалить временные каталоги:
   - удалить временный каталог ключей безопасно (только непустой путь под `/tmp`):
     ```bash
     if [ -n "${WORK:-}" ] && [ -d "$WORK" ] && [ "${WORK#/tmp/lowcode-license-}" != "$WORK" ]; then
       rm -rf -- "$WORK"
     fi
     ```
   - удалить созданный рабочий каталог `docker-conf/test14/data/license-e2e-work`
     (или иной созданный для сборки контекст), включая лежащие там приватные
     ключи тестового вендора.
3. Проверить отсутствие случайных файлов в репозитории и внешних клонах:
   - в монорепе `git status --short`: только запланированные файлы реализации фичи
     и `specs/010-namespace-agent-licensing/`; **нет** `license-tool` бинарников,
     `.lic`/`.pem`/`.jsonl` ключей/ledger, временных сборочных каталогов;
   - `.specify/feature.json` не изменён нами (по-прежнему указывает на каталог
     той фичи, чей это был указатель до начала нашей работы — проверка
     `git diff .specify/feature.json` пуст, поскольку файл gitignored: сравнить
     содержимое с сохранённым на старте значением; наши скрипты вызывались с
     `SPECIFY_FEATURE_NO_PERSIST=1`);
   - внешние репозитории: `git status --short` чистый вне запланированных
     коммитов/PR, `go.mod` без `replace`.

## Критерий завершённости валидации
Фича считается проверенной по плану, когда:
- все автоматические гейты раздела 1 зелёные (`make codegen` без посторонних
  изменений, целевые тесты + `-race`, полный `go test ./...` в `server/`,
  `yarn build:dev && yarn test` в `client3/lib/js`, `yarn build` в обоих webapp);
- офлайн-сценарии раздела 2 проходят целиком;
- на изолированном стенде проходят E2E-1..E2E-5 и живой UI/i18n проход раздела 4,
  а SC-001..SC-009 подтверждены указанными измерениями (0 дошедших сетевых
  вызовов к заблокированному агенту, точные HTTP статусы и `meta.code`, сохранение
  `Enabled`/слотов/записей, ровно 1 победитель гонки последнего слота);
- для P3 опубликованы и проверены на опубликованных образах версии SDK/агентов,
  а `docs/agents/compatibility.md` и `AGENTS.md` обновлены фактическими версиями.

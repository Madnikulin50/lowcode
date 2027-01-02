# Contract: Схема YAML-конфигурации `archguard`

**Feature**: `007-architecture-guard` | **Связанные документы**: [data-model.md](../data-model.md), [baseline-format.md](baseline-format.md), [route-policies.md](route-policies.md)

## 1. Файловая организация в репозитории

```text
architecture/
├── arch-guard.yaml               # главный конфиг (version, moduleRoots, excludeDirs, jsAliases, includes)
├── route-policies.yaml           # секция routes: политики REST-маршрутов (см. route-policies.md)
├── module-policies.yaml          # секция modulePolicies (матрица локальных модулей и platformModule) + excludedModules
├── rules/
│   ├── core-go.yaml              # слои/срезы/циклы/AST вызовы store, граф срезов server/
│   ├── agents-modules.yaml       # модульные правила (module-deps, правила для не-platform модулей, переносимость)
│   ├── web-vue.yaml              # правила client3 (vue-sfc-ban, js-forbidden-import)
│   ├── constitution.yaml         # секреты/крипто, Mutating, MCP-аннотации, aiagent options, secret-file-hygiene
│   └── i18n-codegen.yaml         # i18n ключи/YAML/${ и codegen реестр + codegen-drift (manual-only)
└── agent-profile/
    └── arch-guard.yaml           # самодостаточный конфиг для корня отдельного репозитория pnp-<agent>
architecture/templates/           # не требуется — шаблон лежит в agent-profile/
```

В `architecture/arch-guard.yaml`:
```yaml
version: 1
moduleRoots: ["server", "extra", "agents"]
excludeDirs: [".git", "vendor", "node_modules", "dist", "cdist", ".vite", "manual", "projectFilesBackup", "testdata"]
jsAliases:
  # Реальные алиасы заполняются на этапе реализации по vite.config.js/jsconfig.json пакетов
  - prefix: "@/"              # per-app алиас пример (точная структура — массив правил с targetPrefix, см. ниже)
    targetPrefix: "client3/web/compose/src/"
includes:
  - module-policies.yaml
  - rules/core-go.yaml
  - rules/agents-modules.yaml
  - rules/web-vue.yaml
  - rules/constitution.yaml
  - rules/i18n-codegen.yaml
  - route-policies.yaml
```
(Форма `jsAliases` — единообразный список объектов `JsAlias`: `{ prefix: string, targetPrefix: string }` (не map, чтобы избежать коллизий и обеспечить `KnownFields`). Применение `JsAlias`: если строка импорта начинается с `prefix`, целевой путь = `targetPrefix` + остаток строки импорта. Для относительных `./`/`../` алиасы не применяются. Побеждает самый длинный совпавший `prefix`; два правила с одинаковым `prefix` и разным `targetPrefix` — ошибка конфигурации.)

**Правила слияния файлов `includes`**:
- Каждый файл `includes` разрешается относительно каталога файла, в котором объявлен `includes` (для главного — каталог `architecture/`, поэтому пути выше `module-policies.yaml` — все относительно `architecture/`!). Цепочечные `includes` внутри included-файлов допускаются (разрешаются относительно каталога того файла, где написан `includes`), но цикл в графе включений — ошибка `config error` (`exit 2`). Выход resolved-пути за пределы `root` (`filepath.Rel` начинается с `..`) — ошибка `config error`.
- Поля верхнего уровня в included-файлах:
  - Разрешены и объединяются (append в порядке обхода `includes`): `sliceSets`, `rules`, `profiles`, `modulePolicies`, `excludedModules`, `jsAliases` (для `jsAliases` проверка конфликтов одинаковых `prefix` действует и на объединённый список).
  - Секция `routes` допускается только в **одном** файле (предполагается `route-policies.yaml`): если `routes` задан более чем в одном подключённом файле — ошибка конфигурации (`exit 2`, «секция routes должна быть определена только в одном файле»), чтобы правила маршрутов не размазывались и не дублировались. В главном файле `routes` не задаётся (только через `includes`); если задан в главном и ни в одном included — допустимо.
  - Поля `version`, `moduleRoots`, `excludeDirs` задаются **только** в главном файле `arch-guard.yaml` — их присутствие в included-файле даёт `config error` (`exit 2`, явное сообщение «поле X допускается только в главном конфиге»).
  - Отсутствие в `version` файла `version` — допустимо у included-файлов (только главный обязан иметь `version: 1`). Чтобы `yaml.Decoder.KnownFields(true)` не ругался на разный набор допустимых ключей главного и included-файлов: используется одна структура `configFileDoc` со всеми этими полями (все `omitempty`/опциональные указатели `*int` для `version`), а правило «поле `version`/`moduleRoots`/`excludeDirs` в included-файле не разрешено» проверяется кодом валидации после декодирования (проверка по non-nil указателю для `moduleRoots` — в Go для срезов `nil` vs непустой: если `moduleRoots` в included задан пустым списком `[]` — `KnownFields` декодирует пустой не-nil slice? В yaml.v3 пустой `[]` даёт `[]string{}` не-nil, а `null` даёт `nil` — проще проверять присутствие ключа через вторичный разбор в `map[string]yaml.Node` для проверки запрещённых в included ключах! Дёшево и 100% надёжно: сначала `yaml.Unmarshal` в `yaml.Node`/map ключей верхнего уровня для проверки запрещённых в included ключей, затем `Decoder.KnownFields(true)` в структуру — два прохода по маленькому файлу конфигурации стоят микросекунды и дают железную проверку).

## 2. Общая схема файла (документ верхнего уровня)

Допустимые ключи верхнего уровня (любой другой ключ — `config error` через `KnownFields`):
`version`, `moduleRoots`, `excludeDirs`, `excludedModules`, `modulePolicies`, `jsAliases`, `sliceSets`, `rules`, `profiles`, `routes`, `includes`.

- `excludedModules` элемент: `{ module: "server/pkg/goqu", reason: "..." }` — проверка `module` без ведущего `/` и без `..`, `reason` непустой. Модуль из `excludedModules` **не** проверяется правилами `module-deps` и учётом вложенных модулей в `modulePolicies`, но его пакеты **не** перестают быть локальными пакетами? Нет: если модуль явно исключён, его `go.mod` не обязан иметь политику, а его файлы относятся к своему `go.mod` (не к родительскому модулю!). В нашем стартовом конфиге все 5 реальных модулей описаны в `modulePolicies` (никаких исключённых модулей не требуется: `server`, `server/pkg/goqu`, `server/pkg/gval`, `extra/server-discovery`, `extra/tools/json-to-csv` — все 5 в `modulePolicies` с корректными `allowLocalModuleDeps`, что мы уже измерили и для которых нужен пустой baseline!). `excludedModules` существует для будущих модулей (например, сторонний клон или шаблон примера в `testdata` — хотя `testdata` и так в `excludeDirs`? `testdata` не входит в `excludeDirs` по умолчанию? Проверим: в `server/pkg/archguard/testdata/` мы размещаем фикстурные мини-модули с `go.mod` для тестов движка! Если наш `WalkDir` сканирует `server/` и не исключает `testdata`, то фикстурные `go.mod` внутри `testdata` попадут в общий скан репозитория и их файлы нарушат правила слоёв/секретов! **Критично важно**: добавить `"testdata"` в дефолтный `excludeDirs`! В Go каталог `testdata` специально игнорируется самим Go toolchain (`go build ./...` его пропускает), поэтому игнорировать `testdata` при сканировании — абсолютно правильно и согласуется с семантикой Go! Добавляем `"testdata"` в список `excludeDirs` по умолчанию и в конфиг репозитория — и наши фикстурные `go.mod`/`ToolDef`/секреты в `testdata` никогда не попадут в прогон репозитория, а тесты движка передают их явно через `--root <путь к фикстуре>` или напрямую в функции движка с `excludeDirs` без `testdata`!). Отличная находка — иначе тестовые фикстуры движка ломали бы реальный репозиторий!

## 3. Глоб-шаблоны (`glob`) — формальная грамматика и примеры

Применимый язык шаблонов (одинаков для `sources`, `excludeSources`, `include`/`exclude` срезов, `importGlobs` и т.д.):

1. **Поддерживаемые конструкции**:
   - `*` — ноль или более символов, **кроме** `/`;
   - `?` — ровно один символ, **кроме** `/`;
   - `[abc]`, `[a-z]`, `[!abc]` — класс символов внутри одного сегмента (`!` в начале — отрицание, экранируется в regex `\`/`]` внутри класса);
   - `**` — **только как отдельный сегмент пути** (между `/` или на краю паттерна): означает «ноль или более сегментов пути».
     - `server/pkg/**` матчит путь `server/pkg` (если это путь пакета) и любой путь `server/pkg/...` (но **не** `server/pkgfoo`).
     - `**/rest/**` матчит `rest/a.go` (ноль сегментов до `rest`) и `server/compose/rest/a.go` и т.п.
     - `a/**/b` матчит `a/b` и `a/x/y/b`.
     - Паттерн `a**b` (две звезды внутри сегмента) — **ошибка конфигурации** (`config error` с текстом «`**` допускается только как отдельный сегмент пути»), чтобы не было размытых регулярных выражений с `.*` внутри слов! Исключение — `importGlobs` по строке импорта (где `/` тоже разделитель — там `**` также только отдельный сегмент, а обычные `*`/`?` работают в пределах сегмента; если нужно запретить `github.com/foo/*` по подпакетам — `github.com/foo/*` матчит только прямой пакет, а `github.com/foo/**` — все подпакеты и сам пакет. Это точно и приятно: `github.com/madnikulin50/lowcode/server/**` не поймает `server2`!).
   - `{a,b,c}` — альтернативы (brace expansion **до** компиляции glob): поддерживается вложенность до 2 уровней, общий лимит раскрытия **не более 64** вариантов на один исходный шаблон (превышение — `config error`). Числовые диапазоны `{1..10}` **не поддерживаются** — `{1..10}` рассматривается как два литеральных варианта `1..10`? Нет — чтобы не путать, `{` без запятой внутри скобки считается обычным литеральным символом? Лучше строго: если в шаблоне есть `{`, но нет запятой в соответствующей скобке — ошибка конфигурации «ожидается запятая в {a,b}». Незакрытая `{` — ошибка конфигурации.
   - Экранирование `\` в glob **не поддерживается** (пути POSIX без `\`; обратный слэш в шаблоне — ошибка конфигурации «используйте / вместо \ в glob»).
2. **Префикс `./` в `include`/`exclude` срезов**: для срезов (`slice.include`/`slice.exclude`), чьи паттерны начинаются с `./`, путь кандидата вычисляется **относительно каталога `go.mod` модуля, которому принадлежит кандидатский пакет/файл** (например `./internal/api` или `./internal/**` — для пакета `agents/pto/internal/api` в модуле `agents/pto` относительный путь `internal/api`, а для модуля `server` пакет `server/internal/foo` дал бы `internal/foo`). Это делает срезы переносимыми в `architecture/agent-profile/arch-guard.yaml` без знания имени репозитория. Без `./` пути матчатся относительно `root` (относительный путь пакета или файла от `root`).
3. **Сопоставление путей**:
   - Пути нормализуются в POSIX (`/` разделители, `path.Clean`, удаление ведущего `./` перед матчингом).
   - Поля `sources`/`excludeSources` и `unit: file` срезов матчатся к **пути файла** (например `server/compose/rest/record.go`).
   - Срезы с `unit: package` (по умолчанию) матчатся к **пути каталога пакета** (`server/compose/rest`), поэтому паттерн `server/pkg/**` матчит и сам пакет `server/pkg`, и подпакет `server/pkg/auth` (так как его путь `server/pkg/auth` входит под `server/pkg/**`).
   - `importGlobs` (для `forbidden-import`) матчатся к **строке импорта** (`github.com/madnikulin50/lowcode/server/store`), `targetPackageGlobs` — к **локальному пути пакета цели относительно `root`** (`server/store`), заполняется только если импорт локально разрешился (если локально не разрешился — `targetPackageGlobs` не срабатывает, работает только `importGlobs` по строке импорта).
4. **Валидация при загрузке**: каждый шаблон после brace-expansion и проверки `**` транслируется в `*regexp.Regexp` с якорями `^` и `$` (один раз при загрузке конфига). Ошибка компиляции класса символов `[` и т.п. оборачивается в `config error` с указанием `rule.id` и поля.

## 4. Структура `sliceSets` и `profiles`

```yaml
sliceSets:
  - name: server-components
    unit: package                # package | file (по умолчанию package)
    missingScopePolicy: warn     # error | warn | optional (по умолчанию warn)
    slices:
      - name: compose
        include: ["server/compose/**"]
        exclude: []
      - name: system
        include: ["server/system/**"]
  - name: portable-agent-layers
    unit: package
    missingScopePolicy: optional
    slices:
      - name: api
        include: ["./internal/api/**", "./cmd/**"]

profiles:
  - name: core-go
    ruleIDs: []                  # необязательно; перечисление явных id (проверяются на существование)
    tags: ["core-go"]            # необязательно; объединение правил по ruleIDs И tags (OR)
  - name: agents-go
    tags: ["agents-go"]
  - name: constitution
    tags: ["constitution"]
  - name: code-owners-strict    # пример профиля только с ruleIDs
    ruleIDs: ["mutating-tool", "secret-crypto-only"]
```
Валидация профиля:
- `name` непустое, уникальное; хотя бы одно из `ruleIDs` или `tags` непусто.
- Каждый `ruleIDs[i]` должен существовать среди `rules[].id` (иначе `config error` — защита от опечатки, отключающей правило).
- Если по `tags` или `ruleIDs` профиль после загрузки разрешается в **пустое множество правил** — `config error` (`профиль <name> не содержит ни одного существующего правила` — профиль никогда не должен молча быть пустым!).

## 5. Структура `Rule` в YAML (точный список ключей)

Ключи объекта правила (проверяются строго — `KnownFields(true)`):
`id`, `title`, `description`, `type`, `mode`, `profile` (необязательное поле одиночного профиля правила? У нас профили задаются через секцию `profiles` с `tags`/`ruleIDs` — чтобы не было двух разных способов указать принадлежность к профилю с возможным рассинхроном, в `Rule` оставим **только `tags`** (список тегов), а принадлежность к профилю вычисляется через секцию `profiles`! Тогда `Rule` не содержит поля `profile`, а в отчёте поле `profile` для каждого правила — вычисляется как список имён профилей, включающих это правило (`profiles []string` в отчёте, отсортированные по алфавиту!). Это устраняет дублирование источника правды: правило объявляет свои `tags`, а профили группируют теги/ID в одном месте. В `data-model.md` поле `Rule.profile` трактуем как вычисляемый список имён профилей в отчёте, в YAML `Rule` поле `profile` запрещено (неизвестное поле). Укажем это явно в `data-model.md` — сделаем маленький `Edit` там после записи контрактов для 100% синхронности).
Итак ключи `Rule` в YAML: `id`, `title`, `description`, `type`, `mode`, `tags`, `enabled`, `excludeFromDefaultRun`, `sources`, `excludeSources`, `includeTests`, `includeGenerated`, `allow`, `strict`, `missingScopePolicy`, `message`, `hint`, `reference`, `params`.

- `allow` элементы — строго `{ match: string, reason: string }` (оба непустые, `reason` проверяется `strings.TrimSpace(reason) != ""`).
- `params` — единый объект всех опциональных полей из таблицы §6 ниже. При валидации вызывается `params.checkForType(ruleType)`:
  - проверяет заполненность обязательных для этого типа полей;
  - проверяет, что **никакие чужие поля `params`** не заполнены (у каждого типа в коде задан whitelist допустимых имён полей `params` для этого типа; поле `params` с non-empty значением вне whitelist — `config error: правило <id> типа <type> содержит недопустимое поле params.<field>`). Это даёт строгость `KnownFields` даже внутри плоского общего `params` и простую сериализацию в Go.

## 6. Таблица полей `params` (допустимые поля и обязательность для каждого `type`)

Перечислены только ключи `params` — для каждого типа указаны допустимые ключи (`*` — обязателен, остальные перечисленные опциональны с дефолтами; любой другой ключ `params` → `config error`):

| `type` | Допустимые ключи `params` (по умолчанию — опциональные) | Примечания |
|---|---|---|
| `forbidden-import` | `importGlobs` ([]string), `targetPackageGlobs` ([]string) — хотя бы один из двух списков непустой; `exceptImportGlobs` ([]string, опционально — если строка импорта `importPath` матчит хотя бы один шаблон из `exceptImportGlobs`, импорт **не** считается нарушением даже при совпадении `importGlobs`; полезно для разрешения общего `pnp-agent-sdk` среди прочих `pnp-*` модулей) | `sources` * обязателен (glob путей файлов). Срабатывает по ИЛИ `importGlobs` и `targetPackageGlobs`, но порождает **ровно одну** находку на один импорт файла. `allow.match` — glob относительного пути файла импортёра. |
| `forbidden-dependency` | `sliceSet` string *, `fromSlices` []string * (непустой), `toSlices` []string * (непустой) | `sources` не требуется (источники определяются срезами `fromSlices`), но если указан — сужает файлы внутри `fromSlices` дополнительно. `allow.match` — строка `<fromSlice>-><toSlice>` (проверяется существование имён срезов в `sliceSet`). Отпечаток: `subject` = путь файла импортёра, `targetKey` = строка импорта цели |
| `allowed-imports` | `allowLocal` ([]string *, непустой список glob локальных путей пакетов относительно `root`, разрешённых в качестве цели), `allowExternal` (*bool, дефолт `true` при `nil` — разрешать ли внешние и stdlib импорты; при проверке заполненности `params` поле `*bool` считается незаполненным только при `nil`) | `sources` * обязателен. Локальный импорт (разрешился в пакет внутри локального модуля репо) разрешён **только** если локальный путь целевого пакета матчит хотя бы один `allowLocal` или `allow[].match`; любой иной локальный пакет запрещён (даже если он не входит ни в один срез — дыры «неклассифицированного нового пакета» нет). Внешний импорт разрешён при `allowExternal` = `true`/не задан, иначе запрещён. `allow.match` — glob локального пути целевого пакета. `targetKey` = строка импорта `importPath`. |
| `module-deps` | пустой `{}` (ключи `params` не допускаются) | Политика целиком берётся из `modulePolicies` (признак `platformModule`, матрица `allowLocalModuleDeps`) и `excludedModules`. Непустой `allow` запрещён (`config error`). `sources` не задаётся. `mode` принудительно `blocking`, `disallowBaseline: true` (`--update-baseline` никогда не пишет строки этого правила, а при наличии его находок в полном прогоне `--update-baseline` отказывается перезаписывать файл с `exit 1`). Тип-синглтон. Проверяются три вида нарушений (каждое — с отдельным точным `message`/`hint` в коде): (1) `platformModule == false` у модуля (не описан в `modulePolicies` или явно `false`) и в его `go.mod` есть `replace` директивы (`AllReplaces` непусто — любые `replace` по норме `AGENTS.md` «Репозитории агентов») → `subject` = `<moduleRelDir>/go.mod`, `targetKey` = `gomod-replace:<oldModulePath>`; (2) модуль с `platformModule == false` импортирует пакет модуля `server` (по локальному разрешению импорта в модуль `server` или строке импорта `.../lowcode/server`) → `subject` = путь `.go` файла, `targetKey` = `server-import:<importPath>`; (3) нарушение `allowLocalModuleDeps` (для модуля `M` с записью в `modulePolicies` импорт пакета другого локального модуля `N` разрешён только при `N.module` в `M.allowLocalModuleDeps`; для модуля `M` без записи в `modulePolicies` — `platformModule` считается `false`, импорт пакета любого другого локального модуля запрещён) → `subject` = путь `.go` файла, `targetKey` = `<importPath>` (`count` = 1). Для модулей с `platformModule == true` `replace` и импорт `server` (у `extra/*` `server` входит в `allowLocalModuleDeps`) разрешены в рамках их матрицы. Для модуля с записью `platformModule == false` в `modulePolicies` его `allowLocalModuleDeps` может явно разрешать импорт конкретного локального SDK-модуля, но запрет импорта `server` и запрет `replace` для него сохраняются. |
| `no-slice-cycles` | `sliceSet` string * | `sources` необязателен (берутся пакеты срезов `sliceSet`). `allow.match` — `<sliceFrom>-><sliceTo>`; такое ребро исключается из графа срезов перед поиском SCC/циклов. |
| `go-ast-call` | `calls` []string * (элемент вида `"<pkgSuffix>:<funcRegex>"`, парсится по **последнему** `:` или первому? Regex функции не содержит `:` если не использовать символьный класс `[:...]` — разделять по **первому** `:` слева: `strings.Index(s, ":")` — путь пакета в Go не содержит `:`, поэтому первый `:` — надёжный разделитель; левая часть `pkgSuffix` матчится как суффикс `importPath` с границей `/` (`importPath == pkgSuffix || strings.HasSuffix(importPath, "/"+pkgSuffix)`), правая часть — regex имени функции, компилируется при загрузке) | `sources` * обязателен. Находит `CallExpr` где `Fun` — `SelectorExpr{X: Ident}` с `Ident` = локальному имени импорта пакета (с учётом `ImportSpec.Name` алиаса; если имя не задано — `path.Base(importPath)`), либо при dot-import (`ImportSpec.Name == "."` для этого пакета) `Fun` — голый `Ident` с именем функции. `allow.match` — glob пути файла. `targetKey` = `path.Base(matchedImportPath) + "." + FuncName` (нормализованное имя пакета — последний сегмент пути пакета, например `store`, плюс имя функции, даже если локальный алиас был `st` — тогда `targetKey` не меняется при переименовании алиаса импорта в файле! Отлично: используем `path.Base(importPath)` в `targetKey`, а не локальный алиас!). |
| `mutating-tool` | `typePackage` string * (например `github.com/madnikulin50/lowcode/server/pkg/chat`), `typeName` string (default `ToolDef`), `nameField` string (default `Name`), `flagField` string (default `Mutating`), `namePatterns` []string * (regex), `exactNames` []string (опционально — точные имена, объединяются с `namePatterns` по ИЛИ) | Тип правила неизменно: `mode` принудительно проверяется/должен быть `blocking` (если в YAML указан `mode: advisory` для `mutating-tool` — разрешаем `advisory` как осознанную временную настройку? Конституция VII NON-NEGOTIABLE — `mode` у `mutating-tool` обязан быть `blocking`, иначе `config error`! Да, это сильно и правильно. Аналогично у `mcp-readonly-annotation-truth` и `i18n-no-dollar-brace` режим принудительно `blocking` — если указан `advisory` → `config error`). Внутренне тип помечен `disallowBaseline = true`. `allow.match` — точное имя инструмента/format-строки или glob по нему (с обязательным `reason` — единственное место исключений, видимое в YAML). `sources` * (`server/**/*.go` в боевом конфиге — плюс сами файлы пакета `pkg/chat` на всякий случай). |
| `mcp-tool-annotations` | пустой `{}` (проверяет каждый `mcp.NewTool("...", opts...)` на наличие явной аннотации) | `sources` * (`server/compose/mcp/**/*.go`, `includeTests: false`, `includeGenerated: false`). `disallowBaseline: false` — стартовые существующие инструменты без аннотаций попадают в baseline по имени инструмента, новые инструменты без аннотации блокируются сразу. `targetKey` = имя инструмента из первого аргумента `mcp.NewTool` (строковый литерал, а для не-литерального выражения — каноническая печать AST через `format.Node`, стабильная к переносам строк); `count` = кратность такого имени в этом файле. |
| `mcp-readonly-annotation-truth` | `namePatterns` []string *, `exactNames` []string (та же структура полей, что в `mutating-tool` — копируются из тех же значений в `constitution.yaml`, чтобы паттерны совпадали; общие YAML anchor? `yaml.v3` поддерживает YAML anchors `&mutNames` / `*mutNames`! Да — `yaml.v3` разрешает anchors/aliases при декодировании в структуры (anchors на срезы `[]string` работают: `namePatterns: &mutPatterns [...]` и ссылка `namePatterns: *mutPatterns` — но `*mutPatterns` это YAML alias, а в срезе `params` нужен `[]string` — YAML alias скалярного среза при декодировании в `[]string` работает штатно в yaml.v3! Использование YAML-anchors внутри одного файла `constitution.yaml` гарантирует одинаковые regex списки у `mutating-tool` и `mcp-readonly-annotation-truth` без ручного копирования). | Всегда `mode: blocking` и `disallowBaseline: true` (оба принудительны на уровне валидации типа). Проверяет: у `mcp.NewTool` с мутирующим именем нет аргумента `mcp.WithReadOnlyHintAnnotation` с литералом `true` (а также `mcp.WithToolAnnotation(mcp.ToolAnnotation{ReadOnlyHint: ptr(true)})` — если используется общий `WithToolAnnotation` — поддержим и простую форму `WithToolAnnotation` с полем `ReadOnlyHint: ...` если легко через AST: обработаем основной путь `WithReadOnlyHintAnnotation(true)` + прямой литерал `mcp.ToolAnnotation{ReadOnlyHint: ...}` где значение `true`/выражение указывающее на true — на старте аннотаций 0, достаточно основного пути + отслеживание `WithReadOnlyHintAnnotation`). |
| `aiagent-needsconfirm-options` | `packageSuffix` string (по умолчанию `"pkg/aiagent"` — пакет, где объявлена `Options`), `typeName` string (по умолчанию `"Options"`) | Режим старта `advisory` (`disallowBaseline: false`, но в baseline не пишется по правилу `mode == advisory`). `allow.match` — glob пути файла (для отключения предупреждения на документированном read-only вызове). Проверяет литералы `Options{...}` с полем `Tools` (непустым или любым заданным полем `Tools`): `NeedsConfirm` либо отсутствует (`needs-confirm-nil`), либо ссылается на `DefaultNeedsConfirm` (селектор `...DefaultNeedsConfirm` или `Ident` `DefaultNeedsConfirm` внутри самого пакета `aiagent` → `needs-confirm-default`). |
| `vue-sfc-ban` | `tagGlobs` []string (glob по lowercase имени тега, например `["b-*"]` — хотя бы одно из `tagGlobs`/`scriptPatterns`/`importBans` должно быть непустым), `scriptPatterns` []{ `key` string, `pattern` string (regex) } (проверяются по `codeMask` `<script>`), `importBans` []string (точные строки импортируемых пакетов — например `["vuex", "bootstrap-vue"]` — проверяются по литералам импорта) | `sources` * (`client3/**/src/**/*.vue` и `.js`/`.ts` при необходимости — но `<template>` есть только у `.vue`, а `scriptPatterns`/`importBans` применяются и к `.vue` `<script>`, и к обычным `.js`/`.ts` файлам, если их путь входит в `sources` — единая логика: для `.vue` template-правила по `<template>`, script-правила по `<script>`; для `.js`/`.ts` script-правила по всему файлу, `tagGlobs` игнорируется). `targetKey` = `tag:<lowercaseTag>` для тегов, `<scriptPattern.key>` для script-паттерна (проверка уникальности `key` в `scriptPatterns` правила при валидации, формат `key`: `^[a-z0-9:-]+$` — чтобы не пересечься с префиксами `tag:` и `import:`), `import:<pkg>` для `importBans`. |
| `js-forbidden-import` | `targetFileGlobs` ([]string *, непустой список glob путей локальных файлов цели относительно `root` — для правила «`lib` не зависит от `web`» задаётся `["client3/web/**"]`), `otherAppOnly` (bool, опционально, default `false`) | Ключи `params` строго `targetFileGlobs` и `otherAppOnly`. При `otherAppOnly: true` срабатывание дополнительно требует, чтобы файловый сегмент webapp у импортёра (`sourceApp` из `^client3/web/([^/]+)/` в `file`) и у цели (`targetApp` из того же шаблона в `targetRelPath`) оба были непусты и различались (`sourceApp != targetApp`) — так проверяется запрет импорта чужого `src` между webapp без ложных срабатываний на импорты внутри своего webapp. Строки импорта извлекаются из литералов по контексту импорта и резолвятся через относительные пути `./`/`../` от каталога файла и `jsAliases`; затем ищется реальный существующий файл цели по порядку дополнений `["", ".vue", ".js", ".ts", ".tsx", ".json", "/index.vue", "/index.js", "/index.ts"]`. Нерезолвящиеся во внутренний файл репо импорты считаются внешними пакетами (`vue`, `axios` и т.п.) и этим правилом не проверяются. `allow.match` — glob пути файла импортёра. `targetKey` = относительный путь найденного файла цели от `root`. |
| `i18n-yaml-valid` | `ruRoot` string (default `locale/ru`), `enRoot` string (default `locale/en`) | Использует оба корня `ruRoot`/`enRoot` (не `sources` — сканирует все `.yaml`/`.yml` внутри них рекурсивно, игнорируя `excludeDirs`). `mode` принудительно `blocking`, `disallowBaseline: true`, `allow` запрещён (непустой `allow` → `config error`). |
| `i18n-key-parity` | `ruRoot` string (default `locale/ru`), `enRoot` string (default `locale/en`) | `mode` по умолчанию `blocking` (разрешён и `advisory` если команда захочет временно смягчить — тогда baseline не пишется). `disallowBaseline: false` — стартовые 32 расхождения пойдут в baseline, новые ключи в одном языке блокируются! `allow` запрещён (`disallowAllow` — используйте `baseline` или добавьте перевод!). Использует `ruRoot`/`enRoot`. |
| `i18n-no-dollar-brace` | `ruRoot` string (default `locale/ru`), `enRoot` string (default `locale/en`) | `mode` принудительно `blocking`, `disallowBaseline: true`, `allow` запрещён. Сканирует оба языка (`subject` = путь файла относительно `root`, например `locale/ru/...` — тогда новые нарушения видны сразу и `inDiff` матчится по точному пути файла!). |
| `codegen-gen-file-registry` | `generatedRoot` string (default `server`), `generatedFilePatterns` []string * (непустой список glob **относительно `root`**, например `server/*/types/resources.gen.go`), `handGeneratedAllow` []{ `path` string (glob относительно `root`), `reason` string (непустой) } (опциональный список, проверяется `reason` непустой у каждого), `pairedYamlRequiredPatterns` []string (glob относительно `root` тех `*_handler.gen.go`, для которых обязателен парный `.yaml` — опционально) | `mode` `blocking` (валидация типа), `disallowBaseline: true`, `allow` запрещён (исключения только в `handGeneratedAllow` или `generatedFilePatterns` в конфиге!). Найденные файлы — все `*.gen.go` внутри `generatedRoot` (вне `excludeDirs`/`vendor`). Сначала проверяется `handGeneratedAllow`: если путь файла матчит хотя бы один `handGeneratedAllow.path` — файл пропускается (он ручной по реестру). Иначе он обязан матчить хотя бы один `generatedFilePatterns` — иначе `unregistered-gen-file`. Дополнительно, если путь файла матчит любой из `pairedYamlRequiredPatterns` — проверяется существование файла с тем же путём, где суффикс `.gen.go` заменён на `.yaml` (для `foo_handler.gen.go` → `foo_handler.yaml` — простое `strings.TrimSuffix(p, ".gen.go") + ".yaml"`! Точное и очевидное правило!). Если `pairedYaml` отсутствует — `missing-paired-yaml`. |
| `codegen-drift` | `moduleDir` string (default `server`), `makeDir` string (default `server/codegen`), `makeTarget` string (default `server`), `checkPaths` []string * (непустой список путей/каталогов **относительно `moduleDir`** — 12 элементов как в `server/Makefile`), `timeoutSec` int (default `180`, должен быть ≥ 1) | `disallowBaseline: true` (дрейф исправляется только `make codegen`, никогда baseline); требует `excludeFromDefaultRun: true` в YAML правила (иначе `config error`: правило `codegen-drift` обязано иметь `excludeFromDefaultRun: true`, чтобы случайно не запускаться в быстром контуре). `sources` не используется. Запускается при выборе через `--rule codegen-drift` или `--profile <профиль, включающий его>`. |
| `tracked-secret-files` | `extraFileGlobs` []string (дополнительные glob имени файла — сопоставляются с базовым именем файла или с путём? Сопоставляются с **базовым именем** файла `filepath.Base(path)`, кроме паттернов, содержащих `/` — те сопоставляются с полным путём относительно `root` — описано однозначно), `excludeFileGlobs` []string (дополнительные glob исключений — такое же правило: без `/` — по имени файла, с `/` — по пути относительно `root`) | Сканирует список отслеживаемых и неигнорируемых новых файлов через локальный `git ls-files --cached --others --exclude-standard -z` в `root` (если `root` — git work tree: так ловятся и уже добавленные в git `.env`, и новые untracked `.env`, которые попадут в git при `git add .`, но игнорируемые `.gitignore` файлы не сканируются — их git не закоммитит; индекс и staging при этом только читаются, `git add` никогда не вызывается). Если `root` не git work tree (фикстурный тест вне git) — использует все файлы, найденные обходом в `root` вне `excludeDirs`. Всегда исключаются `vendor/` и встроенные шаблоны имён `.env.example`, `.env.dist`, `.env.sample`, `.env.tpl` и расширения `.pub` и шаблоны по умолчанию `**/testdata/**` (пути с сегментом `testdata`) — можно расширять `excludeFileGlobs`. `mode` `blocking`, `disallowBaseline: false` (стартовые 5 отслеживаемых `.env` идут в baseline, новые блокируются!). `targetKey` = `tracked-secret-file`, `subject` = относительный путь файла, `line` = 0, содержимое файла **никогда не читается**. |
| `rbac-route-policy` | пустой `{}` (ключи `params` не допускаются — манифест маршрутов хранится в секции `routes`) | Непустой `allow` запрещён (`config error` — маршруты классифицируются в секции `routes`). `disallowBaseline` у типа `false` (для `targetKey = unclassified`), но конкретные критические виды нарушений маршрута (`private-policy-without-token-mw`, `public-policy-with-token-mw`, `unknown-access-ref`, `ambiguous-policy`, `duplicate-route-mw-conflict`) выставляют `Finding.NeverBaseline = true` и потому никогда не подавляются и не записываются в baseline. `mode` принудительно `blocking`. |

## 7. Дефолты полей `Rule` и перекрёстная валидация

- `enabled` — в Go используем `*bool` в сыром struct для декодирования или поле `Disabled bool` в YAML? В YAML ключ `enabled` с умолчанием `true` проще сделать через указатель `Enabled *bool` (`nil` → `true`). Указываем: `enabled` — необязательный `*bool`, по умолчанию `true`. (Пользователь пишет `enabled: false` — декодируется в указатель на false, корректно отличается от отсутствия поля.)
- `includeTests` и `includeGenerated` — обычные `bool` (`false` по умолчанию — исключая тесты и `.gen.go` в импорт-правилах; в `secret-crypto-only` автор явно ставит `includeTests: true, includeGenerated: true`; в `codegen-gen-file-registry` `includeGenerated` не используется, т.к. правило само сканирует `*.gen.go`).
- `excludeFromDefaultRun: true` допускается только в сочетании с типом, для которого `disallowBaseline == true` (все стартовые manual-правила, включая `codegen-drift`, удовлетворяют этому — ошибка `config error` иначе, чтобы при `--update-baseline` не терять строки незапущенного правила). Такое правило запускается только по явному `--rule`, матчащему его `id`, либо через `--profile` с явным перечислением его `id` в `ruleIDs` профиля.
- `mode` пустой строкой в YAML → приводится к `"blocking"` перед валидацией. Значения отличные от `blocking`/`advisory` (после приведения пустого) — `config error`.
- `strict` и `missingScopePolicy` взаимодействие: эффективная политика пустого `sources` при полном прогоне: если `missingScopePolicy != ""` — она имеет приоритет (`optional`/`warn`/`error`); иначе если `strict: true` — `error`; иначе — `warn` (по FR-011 на полном прогоне выводится предупреждение). Поведение `warn` не блокирует без `--strict`; `error` даёт `exit 2`. Для правил, где `sources` не используется (`module-deps`, `no-slice-cycles`, i18n-правила, `codegen-*`, `rbac-route-policy`, `tracked-secret-files`), проверка пустого `sources` не применяется (за исключением `no-slice-cycles` — для него пустое множество срезов или срез с `include`, не совпавшим ни с одним пакетом: применяется `missingScopePolicy` среза!). Для `codegen-gen-file-registry` проверка «мёртвых паттернов» особая: каждый `generatedFilePatterns` паттерн, который не совпал **ни с одним** реально существующим `.gen.go` файлом — даёт предупреждение `dead-pattern` (не блокирует без `--strict`, но сообщает, что паттерн устарел после удаления генератора — это не мешает старту, т.к. все стартовые паттерны покрывают существующие файлы). Для `handGeneratedAllow` запись, не совпавшая ни с одним файлом — тоже `warning` (`stale-hand-allow`: «ручное исключение указывает на несуществующий файл — удалите из конфига»). Очень помогает держать реестр чистым!

## 8. Пример полного правила (контрактный образец для тестов)

```yaml
sliceSets:
  - name: server-components
    unit: package
    missingScopePolicy: warn
    slices:
      - name: compose
        include: ["server/compose/**"]
      - name: system
        include: ["server/system/**"]

rules:
  - id: go-rest-no-store-import
    title: REST-хендлер не импортирует store напрямую
    description: Слой rest обращается к данным через сервисный слой (service), а не к store/DAL.
    type: forbidden-import
    mode: blocking
    tags: ["core-go", "layers"]
    sources:
      - "server/anomaly/rest/**/*.go"
      - "server/automation/rest/**/*.go"
      - "server/compose/rest/**/*.go"
      - "server/discovery/rest/**/*.go"
      - "server/federation/rest/**/*.go"
      - "server/system/rest/**/*.go"
    excludeSources: []
    includeTests: false
    includeGenerated: false
    params:
      targetPackageGlobs: ["server/store", "server/store/adapters/**"]
    allow: []
    strict: true
    message: "Пакет {file} импортирует пакет хранения {target}: слой REST должен вызывать сервисный слой, а не обращаться к store напрямую."
    hint: "Перенесите обращение к хранилищу в сервисный метод (server/<domain>/service) и вызовите его из хендлера. Для тестов поднимайте sqlite store внутри *_test.go (они исключены из правила)."
    reference: "constitution.md#III, AGENTS.md (слои rest/service/store)"

  - id: secret-crypto-only
    title: Шифрование только через pkg/secrets
    description: Реализация AES-GCM и симметричная криптография сосредоточены в server/pkg/secrets.
    type: forbidden-import
    mode: blocking
    tags: ["constitution"]
    sources: ["server/**/*.go"]
    includeTests: true
    includeGenerated: true
    params:
      importGlobs: ["crypto/aes", "crypto/cipher"]
    allow:
      - match: "server/pkg/secrets/**"
        reason: "pkg/secrets — единственный пакет, реализующий AES-256-GCM по принципу IV конституции."
    message: "Файл {file} напрямую импортирует {target} вне pkg/secrets."
    hint: "Используйте функции Encrypt*/Decrypt* из server/pkg/secrets с соответствующим AAD. Собственное шифрование и fallback в plaintext запрещены принципом IV конституции."
    reference: "constitution.md#IV"
```
Для `go-rest-no-store-import` и `go-rest-no-store-calls` используются стандартные `includeTests: false` и `includeGenerated: false` (пять найденных файлов — рукописные prod-файлы, сгенерированные хендлеры и тесты не попадают под проверку и не раздувают baseline).

Заметка о семантике `sources` glob на каталоги REST: `server/*/rest/**/*.go` матчит файлы и прямо в `server/compose/rest/record.go`? Проверим по нашему сегментному правилу `**`: паттерн разбивается на сегменты `["server", "*", "rest", "**", "*.go"]` — сегмент `rest` соединяется с `**` (ноль или более сегментов), затем `*.go`: `server/compose/rest/record.go` = `server` + `compose` (`*`) + `rest` + (ноль сегментов `**`) + `record.go` (`*.go`) → **матчит**! Отлично — паттерн `server/*/rest/**/*.go` накрывает и файлы верхнего уровня `rest/*.go`, и подпапки `rest/handlers/*.go` (если не исключены `*.gen.go`). Чисто и проверено логикой сегментов.

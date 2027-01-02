# Data Model: Архитектурный контроль (ArchUnit-подход)

**Feature**: `007-architecture-guard` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

Данные фичи живут в файлах git (YAML-конфигурация, YAML манифест маршрутов, текстовый baseline, генерируемые JSON/SARIF отчёты) и в памяти процесса при прогоне. Таблиц БД, ORM-сущностей, REST API и UI-моделей нет (по выбранному варианту Q2).

---

## 1. Конфигурация (декларативные YAML-файлы под git)

### 1.1 `Config` (главный файл `architecture/arch-guard.yaml` + объединённый результат `includes`)

| Поле | Тип | Обязательность / по умолчанию | Правила валидации |
|---|---|---|---|
| `version` | `int` | Обязательно (`1`) | Поддерживается только `version == 1`; иное → ошибка конфигурации (exit `2`). |
| `moduleRoots` | `[]string` | По умолчанию `["server", "extra", "agents"]` | Относительные пути от `root` без `..` и без ведущего `/`; каждый путь нормализуется через `path.Clean`. Отсутствующий каталог корня допустим (см. `missingScopePolicy`). |
| `excludeDirs` | `[]string` | По умолчанию `[".git", "vendor", "node_modules", "dist", "cdist", ".vite", "manual", "projectFilesBackup", "testdata"]` | Имена или относительные пути каталогов, полностью исключаемые из всех обходов. Проверяются до чтения файлов — `WalkDir` вызывает `filepath.SkipDir`. Каталог `testdata` входит в дефолтный список (как и в самом Go toolchain): это защищает фикстурные мини-репозитории и `go.mod` внутри `server/pkg/archguard/testdata` от попадания в скан реального дерева, а тесты движка передают фикстуры явно через `root` фикстуры. |
| `excludedModules` | `[]ModuleExclusion` | `[]` | Каждая запись `{ module: "<rel dir>", reason: "<непустая строка>" }`. Не дублирует `modulePolicies` (один модуль не может быть одновременно в обоих — ошибка конфигурации). |
| `modulePolicies` | `[]ModulePolicy` | `[]` | См. ниже; `module` (относительный путь каталога с `go.mod`) уникален в списке. |
| `includes` | `[]string` | Только в главном файле; список путей относительно каталога главного конфига | Не допускаются циклические `includes` (обнаружение цикла по стеку активного чтения → exit `2`), `..` не должен выводить путь за пределы `root` (проверка через `filepath.Rel(root, resolved)` без префикса `..`). Каждый подключаемый файл читается с `KnownFields(true)`. Секции `sliceSets`, `rules`, `profiles`, `routes`, `modulePolicies`, `moduleRoots` (если переопределяется осознанно — только `modulePolicies`/`routes`/`sliceSets`/`rules`/`profiles` объединяются из `includes`, скалярные поля `version`/`moduleRoots`/`excludeDirs` задаются только в главном файле, и их повторное задание в included-файле — ошибка конфигурации, чтобы не гадать, кто перезаписал кого). |
| `sliceSets` | `map[string]SliceSet` (в YAML — список `{ name, description, slices }` с проверкой уникальности `name`) | `[]` | `name` уникален глобально среди всех файлов. |
| `rules` | `[]Rule` | `[]` (непустой итоговый список обязателен) | `id` уникален глобально. `type` обязан быть одним из 19 поддерживаемых типов: `forbidden-import`, `forbidden-dependency`, `allowed-imports`, `module-deps`, `no-slice-cycles`, `go-ast-call`, `mutating-tool`, `mcp-tool-annotations`, `mcp-readonly-annotation-truth`, `aiagent-needsconfirm-options`, `vue-sfc-ban`, `js-forbidden-import`, `i18n-yaml-valid`, `i18n-key-parity`, `i18n-no-dollar-brace`, `codegen-gen-file-registry`, `codegen-drift`, `tracked-secret-files`, `rbac-route-policy`. Типы-синглтоны (не более одного правила данного типа в итоговом конфиге, иначе `config error`): `module-deps`, `i18n-yaml-valid`, `i18n-key-parity`, `i18n-no-dollar-brace`, `codegen-gen-file-registry`, `codegen-drift`, `tracked-secret-files`, `rbac-route-policy`. Неизвестный `type` → exit `2`. |
| `profiles` | `[]Profile` | Стандартные профили создаются в конфиге репо | `name` уникален; ссылается на существующие `ruleIDs` или `tags` (несуществующий `ruleID` в профиле → ошибка конфигурации exit `2`, чтобы опечатка в профиле не отключила правила). |
| `routes` | `RoutePolicies` | Заполняется в `route-policies.yaml` | См. `contracts/route-policies.md` и `RoutePolicy` ниже. |
| `jsAliases` | `map[string][]string` или список `{ prefix, targetGlobs }` | `{}` | Префикс импорта (например `@/`, `corteza-webapp-compose/`) → относительный каталог(и) в репо. Для webapp без общего префикса используются per-app алиасы, заданные явно (не пересекаются неоднозначно — при двух разных алиасах с одинаковым префиксом для одного файла выбирается самый длинный префикс, при равной длине — ошибка конфигурации). |

### 1.2 `ModulePolicy`

| Поле | Тип | Описание / валидация |
|---|---|---|
| `module` | `string` | Относительный от `root` путь каталога, содержащего `go.mod` (например `server`, `server/pkg/goqu`, `extra/server-discovery`). Ключ уникальности. |
| `platformModule` | `bool` | `true` — модуль платформы или штатный серверный потребитель (`extra/*`), для него не применяются безусловные запреты агентов на `replace`/импорт `server`, но применяется проверка `allowLocalModuleDeps`. `false` (по умолчанию для неизвестных модулей не нужна запись — действует авто-политика агента) — агентский/автономный модуль. |
| `allowLocalModuleDeps` | `[]string` | Список `module` (путей каталогов `go.mod`), пакеты которых разрешено импортировать из этого модуля (кроме пакетов самого модуля). При отсутствии в списке — импорт пакета из любого другого локального `go.mod` блокируется правилом `module-deps`. |

### 1.3 `SliceSet` и `Slice`

**`SliceSet`**:
- `name` (`string`, уникальный ID набора, например `server-components`);
- `unit` (`"package"` | `"file"`, по умолчанию `"package"`) — единица сопоставления: `package` матчит путь пакета (директорию относительно `root`, например `server/compose/service`); `file` матчит относительный путь файла;
- `missingScopePolicy` (`"error"` | `"warn"` | `"optional"`, по умолчанию `"warn"` для `sliceSets`, `"error"` для `strict: true` правил): поведение, если ни один срез в наборе или ни один пакет/файл не совпал в полном прогоне. Для переносимых/выносимых наборов допустимо `optional` (тогда пустой набор вообще не пишет warning — используется для профилей агентов, чтобы отсутствие `agents/` было нормой);
- `slices` (`[]Slice`, непустой список для активного `SliceSet`).

**`Slice`**:
- `name` (`string`, уникален внутри `sliceSet`);
- `include` (`[]string`, непустой список glob-паттернов путей пакета или файла — согласно `sliceSet.unit`; поддерживается префикс `./` в значении «путь пакета относительно каталога его `go.mod» — для переносимых профилей агентов);
- `exclude` (`[]string`, список glob-паттернов — вычитается из `include`, позволяет точно отделить файлы/подпакеты вроде `server/pkg/**` без `server/pkg/vendor` и т.п.).

**Правило непересечения срезов (Validation Rule)**:
- Внутри одного `sliceSet` ни один реально существующий в области правил пакет (для `unit: package`) или файл (для `unit: file`) **не может одновременно принадлежать двум разным срезам** этого набора.
- Проверяется на полном индексе пакетов/файлов при каждом прогоне: если пакет `P` попал в `include` срезов `A` и `B` (и не исключён `exclude` ни одного) — выводится ошибка конфигурации (exit `2`) с указанием `sliceSet`, пакета `P` и списка срезов `[A, B]` (отсортированы). Это исключает неявные приоритеты и «кто раньше в YAML — тот и главный».
- Находиться вне всех срезов набора — допустимо (пакет просто не участвует в правилах, адресованных этим срезам); но для `allowed-imports` срезы-цели играют роль **явного разрешения** (см. ниже — локальный пакет вне `allowLocal` всегда запрещён, поэтому новые пакеты не проскакивают мимо allowlist).

---

## 2. Правило (`Rule`) — общие поля и `params` по типам

### 2.1 Общие поля `Rule` (проверяются для всех правил; неизвестные поля YAML отвергаются `KnownFields(true)`)

| Поле | Тип | По умолчанию | Валидация |
|---|---|---|---|
| `id` | `string` | — (обязательно) | `^[a-z0-9][a-z0-9-]*$` (kebab-case, стабильный ID — попадает в baseline и SARIF `ruleId`, поэтому менять ID существующего правила = пересоздать его baseline). |
| `title` | `string` | — (обязательно) | Непустое название на русском (короткое — для заголовков групп отчёта и SARIF `shortDescription`). |
| `description` | `string` | `""` | Подробное описание на русском. |
| `type` | `string` | — (обязательно) | Из закрытого перечисления типов проверок (см. ниже). |
| `mode` | `"blocking"` \| `"advisory"` | `"blocking"` | Только два значения. |
| `tags` | `[]string` | `[]` | Список строковых тегов правила. Принадлежность к профилям **не хранится в YAML правила отдельным полем `profile`** (ключ `profile` в YAML правила запрещён): профили задаются централизованно в секции `profiles` через `ruleIDs`/`tags`, а список имён профилей, включающих правило, вычисляется на этапе загрузки и выводится в отчёт `RuleInfo.profiles` (`[]string`, отсортированный). |
| `enabled` | `bool` | `true` | `false` — правило полностью отключено в конфиге (не загружается в активный набор; отличается от `advisory` тем, что даже не вычисляется). При `--list-rules` неактивные не показываются, в `config` валидации участвуют в проверке уникальности `id`. |
| `excludeFromDefaultRun` | `bool` | `false` | Для тяжёлых ручных правил (`codegen-drift`): правило исполняется только если выбрано явно через `--rule` или указано в явно запрошенном `--profile` (например профиль `codegen-drift`). В отчёте попадает в `skippedRules` со счётчиком. | Для правил с `excludeFromDefaultRun: true` принудительно действует `disallowBaseline = true` (такое правило в YAML обязано не порождать baseline-строк; в валидации конфига проверяется, что у него `mode` допускает проверку и оно не конфликтует с непустым `allow` на baseline). Явно запускается только через `--rule <id>` или `--profile` с явным `id` в `ruleIDs`. |
| `sources` | `[]string` | Зависит от типа (обязательно для файловых/импортных) | Glob-шаблоны **относительного пути файла** от `root` (например `server/*/rest/**/*.go` — либо конкретные префиксы `server/anomaly/rest/**` и т.д., т.к. наш glob `**` работает и с одним уровнем, но явное `server/**/rest/**` понятнее; никаких brace-расширений `{a,b}` — пишутся отдельными элементами списка, либо поддерживаем brace-expansion на этапе парсинга списка паттернов? Чтобы не путать пользователя привычкой `{vue,js}`, добавим явную поддержку brace expansion `{a,b,c}` простой рекурсивной функцией на 20 строк до компиляции glob — тогда `client3/**/src/**/*.{vue,js,ts}` работает как ожидает разработчик, а в документации будет написано, что поддерживаются `{a,b}` и `**`!). |
| `excludeSources` | `[]string` | `[]` | Glob-шаблоны относительного пути файла, исключаемые из `sources` (например `**/*.spec.js`). |
| `includeTests` | `bool` | `false` | Если `false`, файлы `*_test.go`, `*_test.js`, `*.spec.js`, `*.test.js`, `*.spec.ts`, `*.test.ts`, а также пути с сегментами `/testdata/`, `/__tests__/`, `/tests/`? Внимание: сегмент `/tests/` для JS (`client3/web/.../tests/`) и Go (`server/tests/...` — для серверных пакетов `server/tests` является integration-пакетами, которые тоже имеют смысл учитывать в правилах секретов!). Поэтому правило `includeTests: false` исключает **только тестовые файлы по имени** (`_test.go`, `.spec.js`, `.test.js`, `.spec.ts`, `.test.ts`) и сегмент `/testdata/`, а каталоги `/tests/` целиком не исключает автоматически (для этого есть явный `excludeSources`, если нужен)! Точно и предсказуемо. |
| `includeGenerated` | `bool` | `false` | Если `false`, файлы с именем, оканчивающимся на `.gen.go` (и `.gen.ts`/`.gen.js`, если встретятся), пропускаются правилом. Правила `codegen-*` и `secret-crypto-only` выставляют `includeGenerated: true` (у них по умолчанию `true` для `codegen-*` типов). |
| `allow` | `[]AllowEntry` | `[]` | Каждый элемент `{ match: "<string>", reason: "<string>" }` — семантика `match` зависит от `type` (ниже), но `reason` **обязателен непустой** для каждого элемента `allow` (ошибка конфигурации exit `2` при пустом `reason` — нельзя молча протолкнуть исключение без причины!). |
| `strict` | `bool` | `false` | Если `true` и при полном сборе правило с `sources` не нашло ни одного файла-источника — ошибка конфигурации exit `2` (иначе — запись в `warnings`/`deadSelectors`, не блокирующая без `--strict`). |
| `missingScopePolicy` | `string` | `""` (значит `strict` решает) | Переопределяет поведение пустого `sources` для этого правила: `optional` (ничего не писать), `warn` (только warning), `error` (exit `2` при полном сборе). Полезно для правил, ориентированных на агентские каталоги вне монорепы (`missingScopePolicy: optional`). |
| `message` | `string` | — (обязательно) | Человекочитаемое «почему это запрещено» на русском. Поддерживает плейсхолдеры шаблона движка (`{target}` — импорт/цель, `{file}` — относительный путь, `{subject}` — субъект), подставляемые движком только в текст сообщения (не в отпечаток!). |
| `hint` | `string` | — (обязательно для `blocking`, желательно для `advisory`) | Конкретное действие «как исправить» (с плейсхолдером `{target}` / `{file}`). Обязательность проверяется на загрузке (exit `2` при пустом `message`/`hint` у `blocking`-правила — гарантия SC-004!). |
| `reference` | `string` | — (обязательно) | Ссылка на источник нормы (например `constitution.md#IV` / `AGENTS.md#...` / `docs/arch-guard.md#<rule>`). Непустая — гарантия FR-001/SC-004. |
| `params` | `map/struct` (типизированная структура под каждый `type`) | — | Валидируются обязательные поля конкретного `type` (ниже), неизвестные поля внутри `params` тоже отвергаются — достигается тем, что `Rule.Params` в Go объявляется единой структурой `RuleParams` со всеми опциональными полями всех типов + метод `Validate(ruleType string) error`, проверяющий, что заполнены именно допустимые поля для данного `type` и не заполнены чужие (например, если у `i18n-key-parity` вдруг указан `importGlobs` — ошибка конфигурации «поле importGlobs не применимо к типу i18n-key-parity»). Это надёжнее, чем `yaml.Node` с разбором вручную, и работает с `KnownFields(true)`! |

### 2.2 Специфика `params` и `allow` по типам правил

Нормативный и исчерпывающий перечень допустимых ключей `params` (с отметками обязательности и валидацией неизвестных полей `params` под конкретный `type`) задан в таблице §6 [contracts/config-schema.md](contracts/config-schema.md). Ниже — логический смысл параметров, семантика `allow.match` и нормализованный `targetKey` для baseline (совпадает с §5 [contracts/baseline-format.md](contracts/baseline-format.md)). Любой ключ `params`, не разрешённый для данного `type` в `config-schema.md`, при загрузке отклоняется как `config error`.

| `type` | Смысл ключей `params` (нормативные имена — в `config-schema.md` §6) | Семантика `allow[].match` (`reason` всегда обязателен непустой) | `targetKey` в отпечатке и `disallowBaseline` |
|---|---|---|---|
| `forbidden-import` | `importGlobs` (glob строки импорта) и/или `targetPackageGlobs` (glob локального пути пакета цели от `root`), хотя бы один список непуст (совпадение по ИЛИ, одна находка на импорт); `exceptImportGlobs` — опциональный список glob по строке импорта: совпадение с ними **отменяет** нарушение | Glob относительного пути `.go` файла импортёра (разрешённый файл-импортёр) | Строка импорта `importPath`. `disallowBaseline` — по нормативному списку `baselinePolicy` ниже (`false` для обычных слоёв, `true` для стартового `secret-crypto-only`). |
| `forbidden-dependency` | `sliceSet`, `fromSlices`, `toSlices` (имена срезов одного `sliceSet`) | Строка `<fromSlice>-><toSlice>` (проверяется существование срезов в `sliceSet`) | Строка импорта `importPath` (`subject` = путь файла импортёра). `disallowBaseline: false` |
| `allowed-imports` | `allowLocal` (glob локальных путей пакетов цели, разрешённых как зависимость), `allowExternal` (`*bool`, default `true` при `nil` — разрешать внешние/stdlib импорты, ограничивая только локальные пакеты репо) | Glob по локальному пути целевого пакета (дополнительное точечное разрешение сверх `allowLocal`) | Строка импорта `importPath`. `disallowBaseline: false` |
| `module-deps` | `params` пустой `{}` — вся политика берётся из секции `modulePolicies` и признака `ModulePolicy.platformModule` | Запрещён непустой `allow` (`config error` — политика задаётся только в `modulePolicies`) | Проверяет три вида границ `go.mod` модуля `M` и строит `targetKey` и специфическое сообщение по виду: (1) `replace` в `go.mod` модуля с `platformModule == false` (в т.ч. модуля без записи в `modulePolicies` — по умолчанию считается агентским): `subject` = `<M.RelDir>/go.mod`, `targetKey` = `gomod-replace:<oldModulePath>` (проверяет `AllReplaces` — любые `replace` директивы по норме `AGENTS.md` «Репозитории агентов»); (2) импорт агентским модулем (`platformModule == false`) пакета модуля `server` (по строке импорта или разрешённому локальному модулю цели): `subject` = путь `.go` файла, `targetKey` = `server-import:<importPath>`; (3) нарушение матрицы `allowLocalModuleDeps` (для модулей из `modulePolicies` импорт пакета другого локального модуля `N` разрешён только при наличии `N.module` в `M.allowLocalModuleDeps`, для неописанного модуля с `platformModule == false` импорт из любого другого локального модуля запрещён): `subject` = путь `.go` файла, `targetKey` = `<importPath>` (`count` = 1 в Go-файле). У всего типа `mode` принудительно `blocking` и `disallowBaseline: true` (межмодульная топология меняется только явным изменением `modulePolicies`, никогда через baseline). |
| `no-slice-cycles` | `sliceSet` | Строка `<sliceFrom>-><sliceTo>` — разрешённое ребро, исключаемое из графа срезов до поиска циклических рёбер | `subject` = имя среза-источника ребра `A`, `targetKey` = имя среза-цели ребра `B` (циклическое ребро `A→B`, т.е. существует путь `B ↝ A` в графе без учёта самого ребра; `count` = 1). `disallowBaseline: false` (но `allow` с `reason` предпочтительнее для осмысленных legacy-рёбер). |
| `go-ast-call` | `calls` — список строк `<pkgSuffix>:<funcRegex>` (разделитель — первый `:`, путь пакета `:` не содержит; `pkgSuffix` матчится по границе сегмента импорта, `funcRegex` — regex по имени функции) | Glob относительного пути файла (документированные исключения конкретных файлов) | `path.Base(importPath) + "." + FuncName` (например `store.CreateAnomalyRule` — не зависит от локального алиаса `st`); `count` = число вызовов в этом файле. `disallowBaseline: false` (легаси вызовы `store.*` в 4 файлах идут в точечный baseline, новый вызов с новым именем или новым `count` блокируется!). |
| `mutating-tool` | `typePackage`, `typeName` (default `ToolDef`), `nameField` (default `Name`), `flagField` (default `Mutating`), `namePatterns` (regex), `exactNames` | Точное имя или format-строка инструмента / glob по ней — только осознанное исключение в YAML с `reason` | Извлечённое `Name` или format-строка `Sprintf` (для сложного динамического выражения с маркерами мутации — `format.Node` текст). `mode` принудительно `blocking`, `disallowBaseline: true`. |
| `mcp-tool-annotations` | `params` пустой `{}` | Glob по пути файла (если нужен точечный `allow` — обычно не требуется) | Имя инструмента `mcp.NewTool` (строковый литерал или `format.Node` для не-литерального выражения). `disallowBaseline: false` (существующие безаннотационные инструменты — в baseline; новые блокируются). |
| `mcp-readonly-annotation-truth` | `namePatterns`, `exactNames` (те же паттерны мутирующих имён) | Непустой `allow` запрещён (`config error`) | Имя инструмента `mcp.NewTool`. `mode` принудительно `blocking`, `disallowBaseline: true`. |
| `aiagent-needsconfirm-options` | `packageSuffix` (default `"pkg/aiagent"`), `typeName` (default `"Options"`) | Glob пути файла — отключить предупреждение на документированном read-only вызове | `needs-confirm-nil` или `needs-confirm-default`. Режим `advisory` — в baseline не участвует (`disallowBaseline: false` по механике, но `advisory` не пишется в baseline всегда). |
| `vue-sfc-ban` | `tagGlobs` (glob lowercase тега, напр. `b-*`), `scriptPatterns` (`{key, pattern}` — ключ `key` формата `^[a-z0-9:-]+$` уникален внутри правила, `pattern` regex по `codeMask`), `importBans` (строки запрещённых пакетов импорта, напр. `vuex`); хотя бы один из трёх списков непуст | Glob относительного пути файла | `tag:<lowercaseTag>`, `<scriptPattern.key>` или `import:<pkg>`; `count` = число вхождений в этом файле. `disallowBaseline: false` (4 `<b-button>` в 3 файлах в малом baseline, новые блокируются). |
| `js-forbidden-import` | `targetFileGlobs` — непустой список glob путей локальных файлов цели от `root` (после резолвинга импорта и поиска реального существующего файла `.vue`/`.js`/`.ts`/.../`index.*`), и опциональный `otherAppOnly` (`bool` — при `true` правило срабатывает только при разных сегментах `client3/web/<app>/` у файла импортёра и цели) | Glob пути файла импортёра | Относительный путь импортируемого локального файла цели от `root` (без привязки к написанию `../` в строке импорта — перенос файла меняет путь, а изменение строки импорта на эквивалентный путь — нет). `disallowBaseline: false` (для правил с выбранным режимом `blocking`). |
| `i18n-yaml-valid` | `ruRoot` (default `locale/ru`), `enRoot` (default `locale/en`) | Непустой `allow` запрещён (`config error`) | `yaml-parse` (одна на синтаксически битый файл) или `duplicate-key:<keyPath>`. `mode` принудительно `blocking`, `disallowBaseline: true`. |
| `i18n-key-parity` | `ruRoot` (default `locale/ru`), `enRoot` (default `locale/en`) | Непустой `allow` запрещён (точечные легаси-исключения — только строками baseline по конкретному ключу, видимыми в PR diff) | `missing-in-en:<keyPath>`, `missing-in-ru:<keyPath>`, `shape-mismatch:<keyPath>`, либо при отсутствии файла целиком в одном языке — одна строка `missing-file-in-en`/`missing-file-in-ru` (листовые ключи этого отсутствующего файла по отдельности не генерируются). `disallowBaseline: false` (32 существующих расхождения ключа в baseline, новые ключи в одном языке блокируются). |
| `i18n-no-dollar-brace` | `ruRoot` (default `locale/ru`), `enRoot` (default `locale/en`) | Непустой `allow` запрещён (`config error`) | `dollar-literal:<keyPath>` (одна на узел значения перевода; `Line`/`Column` узла — в полях отчёта, не в отпечатке). `mode` принудительно `blocking`, `disallowBaseline: true`. |
| `codegen-gen-file-registry` | `generatedRoot` (default `server`), `generatedFilePatterns` (непустой список glob относительно `root`), `handGeneratedAllow` (`{path, reason}`), `pairedYamlRequiredPatterns` (glob относительно `root`, для которых обязателен `<path без .gen.go>.yaml`) | Непустой `allow` запрещён (исключения — только в `handGeneratedAllow` и `generatedFilePatterns` в YAML конфига) | `unregistered-gen-file` или `missing-paired-yaml` (`subject` = путь `.gen.go` файла). `mode` принудительно `blocking`, `disallowBaseline: true`. |
| `codegen-drift` | `moduleDir` (default `server`), `makeDir` (default `server/codegen`), `makeTarget` (default `server`), `checkPaths` (непустой список путей относительно `moduleDir`), `timeoutSec` (default `180`, ≥1) | Непустой `allow` запрещён | `drift:modified` / `drift:added` / `drift:removed` (`subject` = относительный путь файла, `line` — первая различающаяся строка либо `0` для added/removed). В конфиге обязан иметь `excludeFromDefaultRun: true`; `disallowBaseline: true` (дрейф кода исправляется только регенерацией `make codegen`, никогда baseline). |
| `tracked-secret-files` | `extraFileGlobs` ([]string — дополнительные шаблоны по имени файла без `/` или по пути с `/`), `excludeFileGlobs` ([]string — дополнительные исключения с тем же правилом `/`) | Непустой `allow` запрещён (допустимые шаблоны/тестовые ключи задаются через `excludeFileGlobs` или стартовый baseline на конкретный файл) | `tracked-secret-file` (`subject` = относительный путь файла, `line` = 0; содержимое файла не читается никогда). `disallowBaseline: false` — стартовые 5 исторических `.env` идут в baseline, любой новый `.env` вне baseline блокируется! |
| `rbac-route-policy` | `params` пустой `{}` (манифест маршрутов — в секции `routes` конфига) | Непустой `allow` запрещён (маршруты классифицируются в секции `routes` YAML) | По видам находок из `route-policies.md` §4: `unclassified` (`disallowBaseline: false` — старый неописанный долг в baseline), а для `private-policy-without-token-mw`, `public-policy-with-token-mw`, `unknown-access-ref:<ref>`, `ambiguous-policy:<len>`, `duplicate-route-mw-conflict` выставляется `Finding.NeverBaseline = true` (никогда не подавляются baseline!). `mode` принудительно `blocking`. |

#### Единое правило определения `disallowBaseline` (нормативное — единый источник истины в коде)

Чтобы в YAML не плодить отдельный булев флаг `disallowBaseline`, который можно забыть выставить, признак хранения правила вычисляется централизованно функцией `archguard.baselinePolicy(rule Rule) (disallowBaseline bool, disallowAllow bool)` с явным покрытием тестами:

- **`disallowBaseline = true` всегда для типов**: `module-deps`, `mutating-tool`, `mcp-readonly-annotation-truth`, `i18n-yaml-valid`, `i18n-no-dollar-brace`, `codegen-gen-file-registry`, `codegen-drift`.
- **`disallowBaseline = true` для конкретных ID правил стартового конфига** (проверяется по списку `id` в одном месте `neverBaselineRuleIDs` в `baselinePolicy` — механизм один, без влияния на другие правила общих типов): `secret-crypto-only` (`forbidden-import` по `crypto/aes`/`crypto/cipher`) и `platform-no-agents-imports` (`forbidden-import` в `server/**` на импорт путей модулей агентов — стартовый долг 0, норма `AGENTS.md` «платформа собирается и тестируется без каталога агентов»). Оба имеют подтверждённый нулевой стартовый долг, поэтому любое их нарушение чинится кодом, а не легализуется baseline. Отдельные YAML-правила типа `forbidden-import` с ID `agent-no-server-import` в стартовом конфиге не создаются — изоляция агентских модулей от `server` обеспечивается веткой (2) правила-синглтона `module-deps`, чтобы не дублировать одну и ту же проверку двумя правилами. Тип `module-deps` входит в список типов с `disallowBaseline = true` выше — его матрица и изоляция модулей никогда не пишутся в baseline.
- **Все остальные типы**: `disallowBaseline = false` (используют общий baseline, если `mode == "blocking"`). При этом правило `rbac-route-policy` имеет `disallowBaseline = false` на уровне типа, но ставит `Finding.NeverBaseline = true` конкретным критическим находкам (поэтому они никогда не пишутся и не подавляются baseline).
- Дополнительные жёсткие проверки `allow` в валидации конфига (`disallowAllow = true` — непустой `allow` → `config error`) для типов: `i18n-yaml-valid`, `i18n-key-parity`, `i18n-no-dollar-brace`, `codegen-gen-file-registry`, `codegen-drift`, `tracked-secret-files`, `mcp-readonly-annotation-truth`, `module-deps`, `rbac-route-policy` (у `module-deps` исключения только в `modulePolicies`, у `rbac-route-policy` — в `routes`, у codegen — в `generatedFilePatterns`/`handGeneratedAllow`). Все эти правила и списки фиксируются в автотесте `TestBaselinePolicyAndAllowPolicyInvariants` — никакого расхождения между текстом и кодом.

## 3. Модульное представление в памяти (Runtime Index — не сериализуется)

### 3.1 `GoModule`

| Поле | Тип | Смысл |
|---|---|---|
| `Dir` | `string` | Абсолютный путь каталога модуля (clean). |
| `RelDir` | `string` | Путь относительно `root` (для `--external-root` — относительный к этому внешнему корню с маркером в `ExternalRoot`), например `server` или `server/pkg/goqu`. Уникальный ключ модуля в `ModuleContext` (в рамках одного дерева `RelDir` уникален — ведь это каталог `go.mod`). |
| `ModulePath` | `string` | Строка из `module` директивы `go.mod` (`github.com/madnikulin50/lowcode/server` или `github.com/madnikulin50/json-to-csv`). |
| `LocalReplaces` | `map[string]string` | Карта `oldModulePath → абсолютный локальный каталог replaceTargetDir` для `replace`, где правая часть — локальный путь. |
| `AllReplaces` | `map[string]bool` | Все `oldModulePath`, у которых есть `replace` (нужен для правила `agent-no-local-replace` — запрещены и локальные `replace`, и любые другие локальные подмены? В `AGENTS.md` написано «`replace` в закоммиченном go.mod запрещены» — речь о `replace` директивах в `go.mod` вообще! Не только локальных: если агент сделает `replace github.com/foo => github.com/bar v1.0.0` — это тоже `replace` в `go.mod`. В автономном профиле агентов проверяем **наличие любой `replace` директивы в `go.mod`** (`AllReplaces` непуст — кроме явного `allow` в конфиге с `reason`, если есть крайне редкое исключение владельца). Это соответствует букве `AGENTS.md:122` лучше, чем только локальные `replace`! А в монорепе для `platformModule` `replace` разрешены). |
| `PackageDirs` | `map[string]bool` | Множество директорий пакетов этого модуля (абсолютные пути директорий, содержащих хотя бы один `.go` файл и **не** являющихся корнем вложенного `go.mod` и не находящихся под `vendor`/`node_modules`). |

### 3.2 `ModuleContext` и `PackageInfo`

**`ModuleContext`** (строится один раз на прогон):
- `Modules map[string]*GoModule` (ключ — `RelDir` или абсолютный `Dir`);
- `Packages map[string]*PackageInfo` (ключ — относительный путь каталога пакета от `root` в POSIX-слэшах, например `server/compose/service`; пакеты вне `root` от `--external-root` получают нормализованный ключ относительно своего внешнего корня с маркером во внутренней структуре, но не пишутся в baseline);
- `FilesByModule` — список индексов `.go` файлов (пути, module key).

**`PackageInfo`**:
- `RelDir` (`string`) — путь пакета относительно `root` (`server/pkg/llmpool`);
- `AbsDir` (`string`);
- `ModuleRelDir` (`string`) — ключ модуля-владельца (`server`); пакет принадлежит модулю с **самым длинным** `RelDir` среди модулей, являющихся его предком (при этом директория `server/pkg/goqu` — уже сама модуль, её пакеты принадлежат модулю `server/pkg/goqu`, а не `server`! Вложенные модули не включаются в `PackageDirs` родителя — проверено и в Go toolchain так же);
- `GoFiles []string`, `ProdGoFiles []string`, `TestGoFiles []string` (абсолютные/относительные пути файлов);
- `Imports map[string][]ImportOccurrence` — отображение строки импорта (`ImportPath`) в срез вхождений (`ImportOccurrence{ File string, Line int, Col int, LocalName string, IsBlank bool, IsDot bool }`); хранится отдельно для prod-файлов и тестовых файлов (или `IsTest bool` в `ImportOccurrence` — проще: `ImportOccurrence.IsTest bool`, а правило фильтрует по `includeTests`).

**Разрешение импорта `ResolveLocalPackage(importPath, fromPkg) (targetRelDir string, targetModuleRelDir string, ok bool)`**:
1. Проверяем `importPath` относительно `fromPkg.Module` (`ModulePath` и его `LocalReplaces` по алгоритму R-04 шаги 1–2).
2. Проверяем остальные `GoModule` по `ModulePath` (шаг 3).
3. Полученную абсолютную директорию цели переводим в относительную от `root` (`targetRelDir`) и находим для неё модуль-владельца (самый длинный предок среди модулей) → `targetModuleRelDir`. Если директория цели лежит вне всех известных модулей (например `import` вёл в каталог `vendor/...` — мы не разрешаем vendor как локальный модульный пакет, vendor пропускаем) — `ok = false` для локального модуля, но для правил `importGlobs` строка импорта всё равно доступна.

---

## 4. Находка (`Finding`) и жизненный цикл её статуса

### 4.1 Структура `Finding` (Go) и JSON-сериализация

| Поле (JSON ключ) | Тип | Обязательность | Описание |
|---|---|---|---|
| `ruleId` | `string` | всегда | ID правила из конфига |
| `title` | `string` | всегда | Название правила из `title` (для удобства чтения JSON и SARIF без лишнего lookup, хотя `rules` тоже дублируются в SARIF `driver.rules`) |
| `mode` | `string` | всегда | `"blocking"` или `"advisory"` (режим правила из конфига) |
| `file` | `string` | всегда | Относительный путь файла от `root` (`""` — только для не-файловых находок? Для `rbac-route-policy` указываем условный виртуальный путь? Лучше отдельные поля: `file` для файловых находок (для маршрута можно указывать `""`), и `subject` — канонический субъект baseline (для файла совпадает с `file`, для маршрута — `METHOD /full/path`). Чтобы не путать: в JSON всегда есть `file` (пустая строка допустима только для типа маршрутов, для всех остальных типов `file` непустой) и `subject` (всегда непустой). В `cli.md` задокументируем. |
| `line` | `int` | всегда (0 если нет) | Номер строки (1-based; `0` если не применимо — например `missing-file-in-en` или `drift:removed`); берётся из `token.Pos` через `fset.Position(pos).Line` или `yaml.Node.Line`. |
| `column` | `int` | всегда (0 если нет) | Колонка (1-based; `0` если нет). |
| `subject` | `string` | всегда | Поле субъекта отпечатка baseline (не содержит `\t` и `\n`). |
| `target` | `string` | всегда | Человекочитаемая цель нарушения для подстановки в `{target}` сообщения и вывода (импортируемый пакет, ключ i18n без префикса вида `missing-in-en:`, имя тега, имя инструмента и т.д.). |
| `targetKey` | `string` | всегда | Нормализованный ключ цели для baseline (без экранирования `escapeField` — экранирование применяется только при сериализации строки baseline). Кратность повторов хранится отдельно в 4-м поле `<count>` строки baseline и вычисляется раннером группировкой находок по `(ruleId, subject, targetKey)`. |
| `baselined` | `bool` | всегда | `true` — относится к покрытой baseline части вхождений (подавлено). `false` — либо новое вхождение сверх лимита baseline, либо `advisory` находка. |
| `status` | `string` | всегда | Одно из: `"new-blocking"` (новая `blocking` находка, блокирует — кроме случая `inDiff:false` в `changed`/`staged`, где `status` = `"outside-diff"`), `"baselined"` (подавлена baseline), `"advisory"` (предупреждение режима `advisory`), `"outside-diff"` (новое `blocking` нарушение, найденное вне diff в локальном `changed`/`staged` — не блокирует в этом локальном режиме, но печатается в отдельном информационном блоке и сохраняется в JSON!). В `--strict` правило `outside-diff` не блокирует (оно не проверено по области diff — оставляем только блокировку `new-blocking` и `advisory`/`stale` по `--strict`), а `advisory`/`stale` становятся причиной exit `1` (при этом `status` в JSON остаётся исходным `"advisory"`, а итоговый `exitCode` в `summary` = `1` — прозрачно!). |
| `inDiff` | `bool` | всегда | Относится ли находка к файлам diff текущего режима (`true` в `full` и `ci` всегда? Нет: `inDiff` показывает фактическое попадание в вычисленное множество изменённых файлов `F` для `changed`/`staged`/`ci`; в `full` ставится `true` для всех, т.к. область охвата — всё дерево). Для маршрутов `inDiff` = `true`, если в `F` есть триггерные REST/app/config файлы. |
| `message` | `string` | всегда | Итоговое сообщение на русском (с подставленными `{target}`/`{file}`) — не содержит секретов |
| `hint` | `string` | всегда (непустой для blocking) | Рекомендация исправления на русском |
| `reference` | `string` | всегда | Ссылка на источник нормы |
| (внутреннее поле Go `NeverBaseline bool`, `json:"-"`) | `bool` | внутреннее | Точечный запрет baseline для конкретной находки (используется правилом `rbac-route-policy` и подобными: например `unclassified` маршрут можно держать в baseline как старый долг, а `private-without-token-mw` / `unknown-access-ref` нельзя). Срабатывает в паре с `disallowBaseline`: в baseline подавляются только находки, где и `disallowBaseline` правила `false`, и `f.NeverBaseline == false`; в baseline запись производится только для групп ключей, целиком состоящих из таких находок. |

### 4.2 Жизненный цикл находки (State Machine)

```
Проверка правила порождает Finding (mode из конфига)
│
├─ mode == "advisory" ─────────────────────────────► status = "advisory" (baselined=false)
│                                                    • не пишется в baseline никогда
│                                                    • влияет на exit=1 только при --strict
│
└─ mode == "blocking":
     группируется с другими находками по key = (ruleId, subject, targetKey)
     если disallowBaseline у правила (по baselinePolicy выше) или у находки NeverBaseline → группа не базелайнится:
        • status = "new-blocking" (если в области режима; иначе "outside-diff")
        • при --update-baseline НЕ записывается (и поскольку эти правила имеют стартовый долг 0 —
          их находки = сразу ошибка итога update-baseline? Важное уточнение: если при вызове
          `--update-baseline` какое-либо `disallowBaseline: true` правило дало нарушения —
          обновление baseline ОБЯЗАНО ПАДАТЬ с exit `1` (или `2`?) и НЕ перезаписывать baseline,
          чтобы нельзя было молча сгенерировать файл на фоне красного дерева! Да — `--update-baseline`
          на красном дереве (есть `newBlocking` у `disallowBaseline` правил) завершается кодом `1`
          без записи файла, сообщая «сначала исправьте N нарушений небазелируемых правил: ...».
          Это гарантирует, что baseline никогда не создаётся поверх реальных дыр подтверждения/секретов!)
     иначе (обычное baseline-совместимое правило):
        • curCount(key) = число находок группы, baseCount(key) = разрешённая кратность из baseline
        • если curCount <= baseCount → все curCount находок: status="baselined", baselined=true
        • если curCount > baseCount:
            - первые baseCount находок (по сортировке line, col) → status="baselined", baselined=true
            - оставшиеся (curCount - baseCount) → status="new-blocking" (baselined=false),
              затем применяется область режима: для changed/staged при inDiff==false → status="outside-diff"

Baseline-строка, для которой baseCount > curCount (остаток лимита baseline, которому не хватило текущих нарушений):
   → не порождает Finding; попадает в список StaleBaselineEntry { Key, ExcessCount, WithinScope bool }
   → в режиме full (или ci информационно) выводится предупреждение; влияет на exit=1 только при --strict.
```

---

## 5. Запись baseline (`Baseline`) — формат с отдельным полем кратности

Кратность хранится отдельным четвёртым полем записи, а не суффиксом внутри ключа цели:

- Строка данных — **4 поля, разделённые одним символом табуляции `\t`**:
  `<ruleID>\t<subject>\t<targetKey>\t<count>`
- Поля `ruleID`, `subject`, `targetKey` не содержат `\t`, `\r`, `\n` (валидируется при записи и чтении; если в пользовательском `keyPath` перевода вдруг встретится табуляция — при нормализации `targetKey` в движке заменяется на пробел или `\t` экранируется последовательностью `\\t`, а `\\` → `\\\\`: проще применять к трём текстовым полям одну функцию `escapeField(s)` = `strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n").Replace(s)` и обратную `unescapeField` при чтении — 10 строк кода и 100% надёжность для любых ключей, включая внезапные пробелы/табы в YAML-ключах!). В `contracts/baseline-format.md` опишем точно `escapeField`/`unescapeField` с примерами. (Коллизия лишней строки при чтении `strings.Split(line, "\t")` с `len(parts) != 4` — ошибка формата baseline exit `2` с указанием номера строки файла.)
- `<count>` — целое положительное число (`^[1-9][0-9]*$`, `strconv.Atoi` ≥ 1); всегда записывается явно (например `1` — тогда все строки однородны по формату и diff при смене кратности `1 → 2` выглядит как изменение последнего поля `1` → `2` без замены хвоста строки: чётко, однородно, парсится без регулярных выражений!). Проверка: строка выглядит как
  `vue-sfc-ban<TAB>client3/web/compose/src/views/Namespace/Edit.vue<TAB>tag:b-button<TAB>2`
  Очень читаемо, однородно, без магических суффиксов!
- Чтение: пропускаются пустые строки и строки, начинающиеся с `#` (комментарии; ведущий блок `#`-строк запоминается как `Header` и переносится при перезаписи; `#`-комментарии в середине данных допускаются на чтение, но при перезаписи переносятся только ведущие — чтобы не дублировать). Повторяющиеся строки с одинаковым `(ruleID, subject, targetKey)` в одном файле baseline — **ошибка формата** (`duplicate baseline key` exit `2`), а не суммирование — так человек сразу видит, что файл испорчен ручным редактированием или склейкой merge-конфликта. Это сильная защита!
- Порядок хранения при записи: строки данных отсортированы лексикографически (`sort.Strings`) по сформированной строке (или по ключу `(ruleId, subject, targetKey)` — `sort.Strings` по всей строке даёт тот же порядок, так как префиксы разделены `\t` и при равном префиксе отличается только число `count` — уникальный ключ и так единственная строка). Завершающий `\n` в конце файла обязателен (как в POSIX text file).
- Дедупликация/инвариант записи: строки пишутся только для тех ключей, где `curCount > 0` и правило **не** имеет `disallowBaseline` и не имеет `mode == "advisory"`.

---

## 6. Наблюдаемый маршрут (`ObservedRoute`) и политика маршрутов (`RoutePolicies`)

### 6.1 `ObservedRoute` (собирается доменным тестом через `chi.Walk`)

| Поле | Тип | Описание |
|---|---|---|
| `Domain` | `string` | Имя доменного роутера/монтирования: `system`, `compose`, `automation`, `anomaly`, `federation`, `discovery` (по источнику `MountRoutes` вызова). |
| `Method` | `string` | HTTP-метод в верхнем регистре (`GET`, `POST`, ...; для `r.Handle`/`Mount` chi `Walk` выдаёт конкретные методы — нормализуем `strings.ToUpper`). |
| `Route` | `string` | Паттерн маршрута от `chi.Walk` (с `{param}` плейсхолдерами, вложенные префиксы `r.Route`/`r.Group` chi `Walk` уже склеивает в полный pattern внутри переданного `Mount`). |
| `FullPath` | `string` | Путь с префиксом монтирования в реальном приложении (как он выглядит в `router.go`/`server/app` — для `Mount` домена в тесте сразу монтируем под тот же префикс, что в `server/app/servers.go` либо `r.Mount("/"+domain, ...)`? Важно: чтобы `subject` маршрута совпадал с тем, что видит разработчик в URL (`/system/vault/items` или `/vault/items`?) — проверить по `server/app/servers.go` на задаче, как `MountRoutes` монтируются в сервер (с префиксом `/api` или поддоменами/префиксами компонентов). В тесте `arch_routes_test.go` строится роутер точно по той же схеме монтирования (или `FullPath` = `<mountPrefix>` + `Route` с явным полем `mountPrefix` в коде теста, совпадающем с `app` — задокументировано в `route-policies.md`). |
| `HasTokenValidator` | `bool` | Найден middleware с `HttpTokenValidator` в имени функции (`runtime.FuncForPC`) среди `middlewares` в `chi.Walk` (для псевдо-маршрута из `extraRoutes` с `expectTokenValidator` — значение `*expectTokenValidator`). |
| `MWChecked` | `bool` | Признак того, что наличие/отсутствие `HttpTokenValidator` известно и проверяется (`true` у всех реальных `chi.Walk` маршрутов; у псевдо-маршрута из `extraRoutes` равен `expectTokenValidator != nil`). |
| `TokenMWCount` | `int` | Сколько раз встретился — информационно для диагностики. |

Дополнительные вспомогательные структуры данных: `ToolMeta` (`Name string`, `Mutating bool`) — нейтральный вид инструмента без импорта `pkg/chat` в `pkg/archguard` (используется доменными `*_test.go` через конвертацию из `chat.ToolDef` в `archguard.EvaluateToolMeta`); `RouteReport` — JSON-конверт обмена между подпроцессом `go test` маршрутов и CLI: `schemaVersion` (`"1.0"`), `findings` (`[]Finding`), `staleBaseline` (`[]StaleEntry` — рассчитанный тестом маршрутов по полному обходу роутера), `warnings` (`[]Warning`).

### 6.2 `RoutePolicies` (секция `routes` в `route-policies.yaml`)

- `prefixPolicies`: список `RoutePolicyRule`:
  - `match` (`string`, обязательно) — префикс пути или glob по `FullPath` (матчится от начала пути; если не содержит `*`, трактуется как префикс с границей сегмента: `match: "/system/vault"` матчит `/system/vault` и `/system/vault/...`, но **не** `/system/vault2` — стандартная безопасная семантика префикса пути с границей `/`! Опишем это явно в контракте — иначе `match: "/system/vault"` случайно накрыл бы `/system/vaultsomething`).
  - `methods` (`[]string`, опционально) — HTTP-методы в верхнем регистре (пусто = все методы).
  - `policy` (`"rbac"` | `"auth-token"` | `"public"`, обязательно).
  - `reason` (`string`, обязательно непустой для всех политик).
  - `protectedBy` (`string`, обязательно непустой если `policy == "public"` — описание реального механизма защиты публичного маршрута; для `rbac`/`auth-token` игнорируется/не задаётся — иначе ошибка валидации «protectedBy указывается только для public»).
  - `accessRef` (`string`, опционально для `rbac` — имя метода `Can...` или ресурс/операция; проверяется на существование в реестре RBAC).
- `routes`: список точечных переопределений `{ method, path, policy, reason, protectedBy?, accessRef? }`:
  - `method` в верхнем регистре или `*`; `path` — точный `FullPath` (с `{param}` как в chi).
  - Приоритет над всеми `prefixPolicies`. Если в `routes` два элемента с одинаковой парой `(method, path)` — ошибка конфигурации exit `2`.
- `extraRoutes`: список дополнительных маршрутов, не попадающих под `chi.Walk` монтированных доменных `MountRoutes` (монтируются отдельно в `server/app`, например `/agents/enroll` — проверяются при реализации): формат как `routes` + `domain` (по умолчанию `app`). Считаются существующими в манифесте, но их присутствие в роутере проверяется тестом по возможности (если маршрут из `extraRoutes` реально обнаружен в `chi.Walk` полного роутера `app` — сверяется и с `ObservedRoute`; если не обнаружен — помечается `extraRouteOnly` и проверяется только манифестная часть, без падения «маршрут не найден» для тех случаев, где он монтируется только при спец-конфиге сервера; детали монтирования фиксируются на задаче по `server/app`).
- Разрешение политики для `ObservedRoute`:
  1. Точное совпадение в `routes` (`method == "*" || method == r.Method` и `path == r.FullPath`); при нескольких `method: "*"` и конкретном методе на одну пару — конкретный метод выигрывает над `"*"`, два конкретных одинаковых запрещены на валидации.
  2. Иначе среди `prefixPolicies`, которые матчат `FullPath` (с границей `/`) и `methods`, выбирается запись с самой длинной строкой `match` (самое специфичное правило).
  3. При равной длине `match` у двух матчащих записей — ошибка конфигурации exit `2` (неоднозначный манифест).
  4. Если политика не найдена — маршрут «неклассифицирован» (`Finding` с `targetKey = "unclassified"`, сравнивается с общим `arch-guard-baseline.txt` по ключу `subject = "<Domain> <METHOD> <FullPath>"` (домен в `subject` исключает коллизии одинаковых путей разных доменов при монтировании без префикса — но если мы монтируем с префиксом домена, `FullPath` и так уникален; включение `Domain` в `subject` делает ключ ещё надёжнее против пересечений `/health` разных доменов!). Зафиксируем `subject = Domain + " " + METHOD + " " + FullPath`).

---

## 7. Сводка отчёта (`Summary`) и ошибки конфигурации

- **`Summary`** (все числовые счётчики целые, ≥0):
  - `rulesTotal`, `rulesEvaluated`, `rulesSkippedManual` — по активным правилам с учётом `--profile`/`--tag`/`--rule` (но `--update-baseline` игнорирует фильтры и считает по всем);
  - `filesScannedGo` (число обработанных `.go` файлов индекса), `modulesFound` (число найденных `go.mod`), `modulesExternalRoot` (число модулей из `--external-root` — информационно);
  - `newBlocking` (число `Finding` со `status == "new-blocking"`, учитывая все вхождения сверх кратности baseline);
  - `outsideDiff` (число `status == "outside-diff"`);
  - `baselined` (число подавленных вхождений `status == "baselined"`);
  - `advisory` (число `status == "advisory"`);
  - `staleBaseline` (`int` и `*int` в JSON? В JSON опишем поле `staleBaseline` как число — `0` если не вычислялось? Лучше `staleBaselineComputed bool` рядом или `staleBaseline *int` (`null` в JSON, когда в режиме не вычислялось — в `changed`/`staged` считаем его в пределах проверенного scope, так что всегда целое, а в `ci` — глобально. Чтобы не плодить `null` там, где есть число: `staleBaseline` — всегда целое число по области расчёта, а `staleScope` строка `"full"` | `"changed-scope"` — понятно и без `null`!);
  - `deadSelectors` (число правил, попавших в предупреждения `deadSelectors` — не `strict` ошибки, в `strict` ошибки уже ушли в `exit 2`);
  - `warnings` (число элементов в массиве `warnings`);
  - `exitCode` (`0` или `1` — в JSON успешно сформированного отчёта; при ошибке конфигурации exit `2` JSON не формируется, ошибка пишется в stderr (и в `--json` файл? Нет — при exit `2` ни JSON отчёта о находках, ни baseline не перезаписываются, чтобы не затереть предыдущий валидный отчёт пустышкой! Описываем это в `reports-format.md` — CI-шаг, читающий JSON, при exit `2` смотрит stderr. Или формируем JSON с `"error": "..."`? Нет — не перезаписывать файл отчёта при exit `2` безопаснее и понятнее).
- **`Report`** (JSON структура верхнего уровня):
  - `schemaVersion` (`"1.0"`), `mode` (`full|ci|changed|staged`), `strict` (`bool`), `baselinePath` (путь относительно `root`);
  - `summary` (`Summary` без `durationMs` — см. требование побайтовой идентичности);
  - `rules`: список `{ id, title, mode, profile, tags }` всех правил, по которым вошло хотя бы одно срабатывание в `findings`? Или всех активных оценённых правил? Для SARIF нужны правила, присутствующие в `results` + для Code Scanning желательно иметь описания всех проверяемых правил — кладём в `rules` все оценённые (`rulesEvaluated`) в отсортированном по `id` порядке (детерминировано и информативно).
  - `findings`: все `Finding` вне зависимости от `status` (`new-blocking`, `baselined`, `advisory`, `outside-diff`), отсортированные строго по `(ruleId, subject, targetKey, line, column, file)` — детерминизм гарантирован. (Пользователь, читающий JSON, легко фильтрует по `status`; консольный вывод печатает по умолчанию только `new-blocking`, `advisory` и сводки — не валит на человека 200 строк подавленного baseline, но по флагу `--show-baselined` может показать и их! Добавим полезный флаг `--show-baselined` (по умолчанию `false`) — ревьюеру иногда нужно увидеть, какие именно старые нарушения подавлены.)
  - `staleBaseline`: список `{ ruleId, subject, targetKey, excessCount, keyLine (не храним — не нужно) }` отсортированный по `(ruleId, subject, targetKey)`.
  - `warnings`: список структурированных предупреждений `{ kind: "dead-selector"|"unlisted-module-policy"|"skipped-scope"|..., ruleId?: string, message: string }` (отсортированы по `(kind, ruleId, message)`).
  - `skippedRules`: список ID правил с `excludeFromDefaultRun: true`, пропущенных в этом запуске (отсортированы).

---

## 8. Инварианты целостности (проверяются в unit-тестах)

1. Каждая строка baseline соответствует `ruleId`, который либо существует в текущем конфиге, либо даёт **предупреждение `unknown-baseline-rule`** при чтении (не падает с exit `2` — иначе после удаления устаревшего правила из YAML нельзя будет прогнать `--update-baseline`! Подумаем: при чтении строка с неизвестным `ruleID` — сохраняется ли она? При обычном прогоне: `unknown-baseline-rule` → warning и считается `staleBaseline` кандидатом (его `curCount` = 0, `baseCount` = count → попадёт в `staleBaseline` и удалится при следующем `--update-baseline`!). Это идеальное самоочищение от удалённых правил — никакой ручной чистки «висячих» правил не нужно!). А на синтаксис строки (`4` поля, `count >= 1`, `ruleId` непустой) требование строгое — ошибка формата exit `2` (защита от merge-мусора `<<<<<<< HEAD` — отдельная проверка: если в файле есть строка, начинающаяся с `<<<<<<<`, `=======`, `>>>>>>>`, — выдаётся явная ошибка «в файле baseline незакрытый merge-конфликт» с номером строки и exit `2`!).
2. `--update-baseline` никогда не включает в новый baseline: (а) находки `advisory`; (б) находки правил с `disallowBaseline: true` и находки с `finding.NeverBaseline == true` (а также при наличии хотя бы одной такой находки среди запущенных не-manual `blocking` правил отказывается перезаписывать файл и возвращает `exit 1`); (в) ничего при наличии хотя бы одного `new-blocking` у `disallowBaseline: true` правил — прогон падает с exit `1` без записи; (г) ничего при exit `2` (ошибка конфигурации/CI).
3. Порядок операций записи: сначала полный сбор всех правил, проверка отсутствия ошибок и отсутствия `newBlocking` в `disallowBaseline`-правилах; затем формирование полного нового содержимого в памяти; запись во временный файл `<baseline>.tmp.<pid>` в том же каталоге; `fsync` (опционально — достаточно `Close` + `os.Rename` в пределах одной ФС — `Rename` атомарен в POSIX, после `Rename` временного файла не остаётся; при ошибке до `Rename` выполняется `defer os.Remove(tmpName)`).
4. Движок не пишет ни одного файла в `--root` (кроме явно запрошенных путей `--baseline` при `--update-baseline`, `--json <file>` и `--sarif <file>`, причём если `--json` или `--sarif` указывает на файл внутри `.git` или на `scripts/arch-guard-baseline.txt` одновременно с `--update-baseline` — проверка защиты от случайной перезаписи baseline JSON'ом! Проверим: если `--update-baseline` и `--json` указывают на один и тот же `filepath.Clean` путь — ошибка использования exit `2`. И `--json`/`--sarif` внутри `.git/` — тоже ошибка exit `2`. Мелочь, а бережёт индекс git!).

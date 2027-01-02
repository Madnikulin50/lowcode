# Contract: Интерфейс командной строки `archguard` и интеграция с `verify-ai.sh`

**Feature**: `007-architecture-guard`

## 1. Точки входа

- Go-бинарь: пакет `server/cmd/archguard` (`go build -o archguard ./cmd/archguard` из каталога `server/` по заполненному module cache). Исполняемый файл самодостаточен и не требует исходников `server/` рядом с собой при запуске (для всех правил, кроме `codegen-drift`, и кроме встроенного запуска теста маршрутов `go test ./app`, см. §4).
- Wrapper-скрипт репозитория: `scripts/arch-guard.sh` (сборка/кэш бинаря + вызов).
- Интеграция в общий гейт: `scripts/verify-ai.sh` (секция `check_arch`).
- Цели корневого `Makefile`: `arch.check`, `arch.check.changed`, `arch.check.ci`, `arch.check.full`, `arch.check.codegen`, `arch.test`, `arch.baseline`, `arch.rules`.

## 2. Синтаксис командной строки бинаря `archguard`

Плоский интерфейс без обязательной подкоманды (как `go vet`): одна команда — проверка с флагами.

```text
archguard [flags]

Обязательных позиционных аргументов нет. Передача позиционного аргумента — ошибка использования (exit 2).

Flags:
  --root <dir>               Корень проверяемого дерева (по умолчанию: поиск вверх от текущего каталога
                             ближайшего каталога с арх-guard.yaml или .git; fallback — текущий каталог).
  --config <path>            Путь к главному YAML-конфигу (по умолчанию <root>/architecture/arch-guard.yaml;
                             относительный путь разрешается от --root).
  --baseline <path>          Путь к файлу baseline (по умолчанию <root>/scripts/arch-guard-baseline.txt;
                             относительный путь разрешается от --root).
  --mode <full|ci|changed|staged>
                             Область отчёта/блокировки (по умолчанию changed).
  --rule <glob>              Повторяемый флаг: ограничить запуск правилами, чей id матчит glob.
  --tag <tag>                Повторяемый флаг: только правила, имеющие тег (AND между несколькими --tag?
                             НЕТ: OR — правило подходит, если имеет хотя бы один из указанных тегов;
                             явно документируется и тестируется).
  --profile <name>           Повторяемый флаг: запустить правила указанных профилей (OR между несколькими
                             --profile, а также OR внутри профиля между его ruleIDs и tags).
                             Если заданы одновременно --profile и --tag, применяется пересечение (AND)
                             между группами разных видов фильтров, а OR внутри одного вида.
  --external-root <dir>      Повторяемый флаг: дополнительный каталог на диске (вне --root), в котором
                             ищутся go.mod и проверяются модули агентов (самостоятельная изоляция).
                             С --update-baseline НЕСОВМЕСТИМ (exit 2). Подробности — §5.
  --strict                   Сделать advisory и staleBaseline/deadSelectors блокирующими для exit кода 1
                             (не меняет baseline и mode правил).
  --show-baselined           Включить находки со status="baselined" в консольный вывод (в JSON они и так есть).
  --json <path|->            Записать JSON-отчёт в файл или в stdout ("-").
  --sarif <path>             Записать SARIF 2.1.0 в файл (символ "-" допускается — в stdout, но тогда
                             несовместимо с --json -: два потока в один stdout запрещены → exit 2).
  --update-baseline          Полностью пересчитать и атомарно перезаписать файл baseline (только локально,
                             только полным контуром без фильтров; см. §3 ограничения).
  --list-rules               Вывести активные (после применения фильтров --rule/--tag/--profile) правила
                             в таблице "id\tmode\tprofile\texcludeFromDefaultRun\ttitle" и завершиться 0
                             (правила не исполняются, baseline не читается и не пишется).
  --workers <N>              Число параллельных воркеров обработки файлов (по умолчанию runtime.GOMAXPROCS(0));
                             N < 1 — ошибка использования (exit 2). Вывод не зависит от N.
  -h, --help                 Справка по флагам (exit 0).
```

### Коды возврата

| Код | Смысл | Гарантии по файлам |
|---|---|---|
| `0` | Проверка выполнена; новых блокирующих нарушений в области проверки нет (и при `--strict` нет advisory/stale/не-strict deadSelectors); либо запрошены `--list-rules`/`--help`. | baseline не изменён. JSON/SARIF записаны (если запрошены и не `--list-rules`). |
| `1` | Проверка выполнена и найдены блокирующие нарушения (или сработал `--strict`); ИЛИ запрошен `--update-baseline`, но найдены нарушения правил с `disallowBaseline: true`, которые нельзя легализовать baseline. | При обычном прогоне baseline не изменён, JSON/SARIF **записаны** до выхода с `1`. При `--update-baseline` с `disallowBaseline` нарушениями baseline **не перезаписывается**. |
| `2` | Ошибка использования флагов, ошибка конфигурации (YAML синтаксис, неизвестное поле `KnownFields`, дубль `id`, пустой `message`/`hint`/`reference`/`reason`, невалидный glob/regex, пересечение срезов одного `sliceSet` на одном пакете, цикл `includes`, конфликт полей `params` для типа, невалидная политика маршрутов), синтаксическая ошибка/merge-конфликт в файле baseline, дублирующийся ключ в baseline, попытка `--update-baseline` в CI (`CI` непусто и не `"0"`/`"false"`, либо `GITHUB_ACTIONS` непусто), попытка `--update-baseline` вместе с `--rule`/`--tag`/`--profile`/`--external-root`/`--strict`/`--json`/`--sarif`, невалидное сочетание `--json -` и `--sarif -` (или `--json -` без перевода консольного вывода в stderr), путь `--json`/`--sarif` внутри `.git/` или совпадающий с путём `--baseline`, ошибка чтения файловой системы/git или таймаут обязательного подпроцесса. | baseline **никогда** не изменяется; существующие файлы `--json`/`--sarif` **не перезаписываются** (запись отчётов начинается только после того, как все проверки и сборы данных, способные дать exit `2`, завершены успешно — включая подпроцессы). |

Сообщения об ошибках `exit 2` печатаются в stderr с префиксом:
- `archguard: usage error: <текст на русском>` — флаги/сочетания;
- `archguard: config error: <файл>:<строка если известна>: <текст на русском с ruleID/полем>` — конфигурация;
- `archguard: baseline error: <путь>:<строка>: <текст на русском>` — файл baseline;
- `archguard: io error: <текст>` — окружение/подпроцессы (включая stderr подпроцесса при его ошибке компиляции, если это сбой сборки теста маршрутов, а не провал `TestArch`).

## 3. Правила `--update-baseline` (полный контракт)

1. Запрещён в CI: функция `isCI(getenv)` возвращает `true`, если `GITHUB_ACTIONS` непусто ИЛИ `CI` задана и после `strings.ToLower(strings.TrimSpace(v))` не входит в `{"", "0", "false"}`.
2. Несовместим с `--rule`, `--tag`, `--profile`, `--external-root`. Вызов с любым из них → `exit 2`.
3. Внутренне выполняет сбор **в режиме полного контура** (`--mode full` — независимо от переданного `--mode`) для **всех активных не-manual правил** (`enabled != false` и `excludeFromDefaultRun == false`), без фильтрации по diff. Правила с `excludeFromDefaultRun: true` в `--update-baseline` не запускаются.
4. Перед записью проверяет наличие любых находок у запущенных `blocking` правил, где запрещён baseline — то есть у правил с `disallowBaseline == true` (определяется централизованно по `baselinePolicy` — `data-model.md` §2.2) **или** у конкретных находок с `finding.NeverBaseline == true`. Если такие находки есть — печатает их список и завершается с `exit 1`, **не трогая существующий файл baseline**.
5. Иначе формирует новый baseline:
   - сохраняет начальный блок строк, начинающихся с `#` (до первой строки данных) из старого файла; если старого файла нет или шапки не было — записывает стандартную шапку из 3 строк:
     ```text
     # Arch guard baseline — известные блокирующие нарушения, не считающиеся новыми.
     # Не редактируйте вручную без необходимости: пересчёт делается через make arch.baseline.
     # Формат (4 поля через TAB): <ruleID>\t<subject>\t<targetKey>\t<count>
     ```
   - добавляет строки данных (формат из `baseline-format.md`) для каждого ключа `(ruleID, subject, targetKey)` с `curCount > 0` среди правил `mode == "blocking"` и `disallowBaseline == false`, сортирует строки данных `sort.Strings`, записывает каждую с `\n`;
   - считает разницу по отпечаткам старого и нового содержимого (для множества ключей: сколько новых ключей появилось `addedKeys`, сколько удалилось `removedKeys`, плюс сколько ключей изменило `count` `countChanged` — печатает в строке `baseline updated: totalKeys=<T> addedKeys=<A> removedKeys=<R> countChanged=<C> totalFindings=<F>` и первые ≤20 изменённых ключей списком для наглядности);
   - записывает атомарно: `<baseline>.tmp.<pid>` в том же каталоге → `Close` → `os.Rename(tmp, target)`.
6. При успешном `--update-baseline` возвращает **`0`** (даже если в baseline только что записаны легаси-нарушения — в этом смысл команды; вместе с тем `advisory` в baseline не записываются). При `--json` в режиме `--update-baseline` файл JSON отчёта не обязателен к записи (если `--json` передан — записывается со сводкой нового состояния: `baselined` = все новые строки, `newBlocking` = 0 для записанных правил — но лучше простое правило: при `--update-baseline` опции `--json`/`--sarif` **не поддерживаются и дают usage error `exit 2`** — так невозможно получить двусмысленный JSON «только что обновлённого baseline»! Принимаем это простое запрещение и документируем в списке несовместимых флагов). Перечисленные запреты сочетаний (`--rule`, `--tag`, `--profile`, `--external-root`, `--strict`, `--json`, `--sarif` вместе с `--update-baseline`) валидируются сразу при разборе флагов до чтения дерева и дают `usage error` (`exit 2`).

## 4. Проверка маршрутов (`rbac-route-policy`) — как CLI и `go test` используют один движок и один baseline

- Библиотечная функция `archguard.CheckRoutes(observed []ObservedRoute, cfg *Config, bl *Baseline) (RouteCheckResult, error)` в `pkg/archguard` выполняет всю логику (политики маршрутов, middleware, `accessRef`, сравнение с baseline, разметка `Finding.Status` с учётом `mode`).
- Исполняемый тест `server/app/arch_routes_test.go` (`TestArchRoutePolicy`):
  1. Строит `chi.NewRouter()`, содержит явную таблицу доменов (`domain` и `mountPrefix`, соответствующую схеме `server/app/servers.go:119-131` — без переменного env `ApiBaseUrl`, чтобы пути не зависели от окружения). Для каждого элемента таблицы создаётся отдельный локальный `chi.NewRouter()`, домен монтируется на него (`r.Route(mountPrefix, fn)` при непустом `mountPrefix`, иначе `r.Group(fn)`), обходится собственным `chi.Walk`, а `Domain` и `FullPath` берутся из таблицы и напрямую из `chi.Walk` (`FullPath = route` из локального `Walk`, без повторного склеивания `mountPrefix` — точные правила и проверка на удвоение в `route-policies.md` §6). Состав доменов и префиксов:
     - `system` (`mountPrefix: "/system"`, `systemRest.MountRoutes()`), `compose` (`"/compose"`, `composeRest.MountRoutes()`), `automation` (`"/automation"`, `automationRest.MountRoutes()`), `anomaly` (`""` — пустой `mountPrefix`, `anomalyRest.MountRoutes()`), `discovery` (`"/discovery"`, `discoveryRest.MountRoutes(options.DiscoveryOpt{Enabled: true})` — на пробнике монтирование с `options.DiscoveryOpt{}` прошло без паники и дало 6 маршрутов с `HttpTokenValidator` scope `discovery`), `federation` (`"/federation"`, `federationRest.MountRoutes(options.LimitOpt{})` — на пробнике дало 25+ маршрутов, включая публичную группу `NodeHandshake` без `HttpTokenValidator`).
     - `subject` каждого маршрута = `Domain + " " + Method + " " + FullPath`. Маршруты вне доменных `MountRoutes` (например `POST /agents/enroll`, монтируемый только при непустом `AGENT_SHARED_SECRET` — поэтому в обычном тестовом процессе `chi.Walk` его не видит, что закреплено существующим `TestMountAgentEnrollNotMountedWithoutSecret`) описываются в `extraRoutes` манифеста с точным `source` и `protectedBy` (`X-Agent-Secret`, подтверждено существующим `TestMountAgentEnrollRejectsWrongSecret`) — см. `route-policies.md` §3.3.
  2. Обходит роутер `chi.Walk`, собирает `[]ObservedRoute` с `FullPath` = маршрут от `chi.Walk` (начинается с `/system/...` и т.д.) и `HasTokenValidator` по наличию `"HttpTokenValidator"` в `runtime.FuncForPC(reflect.ValueOf(mw).Pointer()).Name()`.
  3. Загружает `Config` и `Baseline` из `--root` репозитория (корень определяется подъёмом от рабочей директории теста `server/app` → `../..`), вызывает `archguard.CheckRoutes` в полном режиме.
  4. Если задана env-переменная `ARCHGUARD_ROUTE_REPORT=<путь>` — записывает в этот путь (создавая с `0644` во временный файл + rename) JSON-объект `RouteReport` (`{ "summary": { "newBlocking": N, "advisory": M, ... }, "findings": [...все Finding из CheckRoutes...] }`) **всегда перед завершением теста** (при любых findings).
  5. Если `CheckRoutes` вернул ошибку конфигурации — вызывает `t.Fatalf("route config error: %v", err)` (это отличие сбоя конфигурации от нарушения маршрутов; при вызове из CLI проверяется наличие файла `ARCHGUARD_ROUTE_REPORT`: если файла нет и `go test` упал — CLI классифицирует как ошибку инфраструктуры/конфигурации `exit 2` с выводом stderr теста; если JSON-отчёт есть — читает находки штатно).
  6. Если в результате есть `newBlocking > 0` (или `advisory` при `--strict` — CLI передаёт env `ARCHGUARD_STRICT=1`, тест тогда учитывает strict в `CheckRoutes` тоже, передавая параметр `strict bool` в `CheckRoutes`!) — вызывает `t.Errorf` с кратким списком (до 30 строк) нарушений и подсказкой `make arch.check`. При `go test ./...` (обычном режиме без env `ARCHGUARD_ROUTE_REPORT`) тест сам читает конфиг и baseline и падает ровно на тех же новых нарушениях маршрутов — включая попадание в `make test.unit` через `./app/...`.

- Бинарь `archguard` в режимах, где нужны маршруты (`--mode full`/`ci` всегда; в `changed`/`staged` — только если в изменённых файлах есть триггеры: `server/` + путь содержит `/rest/` или начинается с `server/app/`, либо изменён `architecture/route-policies.yaml` или `architecture/arch-guard.yaml` или любой `architecture/rules/**`):
  - если маршруты запускаются — вызывает `go test -count=1 -timeout 120s -run '^TestArchRoutePolicy$' ./app` в каталоге `<root>/server` с env `ARCHGUARD_ROUTE_REPORT=<tmpFile>`, `ARCHGUARD_STRICT=<0|1>` и `GOFLAGS=-mod=mod` (не трогая глобальный `GOFLAGS` пользователя — передаём в дочерний env; модули — из заполненного module cache, с `GOPROXY=off`); при `--mode changed`/`staged` дополнительно передаёт в тест через env `ARCHGUARD_CHANGED_FILES=<временный файл со списком путей>` список изменённых файлов (чтобы `CheckRoutes` проставил корректные `inDiff`/`outside-diff` в том же режиме! Либо проще: `CheckRoutes` получает `mode` и `changedFiles []string` через env/параметр — передадим `ARCHGUARD_MODE` и `ARCHGUARD_CHANGED_FILES` в env теста, чтобы тест воспроизводил точно ту же область, что и CLI, а находки из JSON имели уже финальные `status`! Тогда CLI вообще не пересчитывает статусы маршрутных `Finding` — берёт их из JSON как есть и объединяет со статическими находками для общего отчёта! Это устраняет двойную классификацию в `changed` режиме.);
  - если `go test` прошёл с `0` и JSON существует — берёт findings (там будут `baselined` и `advisory` записи) и сводки;
  - если `go test` упал, но JSON существует и валиден по `schemaVersion: "1.0"` — берёт findings (это `exit 1` случай `CheckRoutes`, нашёл новые нарушения);
  - если `go test` упал и валидного JSON **нет** — это сбой сборки пакета `./app` или ошибка конфигурации в тесте → CLI возвращает **`exit 2`** с последними 30 строками вывода `go test` в stderr (ошибка компиляции сервера — не «архитектурное нарушение», а инфраструктурный сбой, и не должен давать ложный `newBlocking`! В `verify-ai.sh` сборку сервера и так проверяет `check_go` отдельно).
- В доменном режиме `--list-rules` или если активные маршрутные правила отфильтрованы флагами `--rule`/`--tag`/`--profile` и среди оставшихся нет `rbac-route-policy` правил — подпроцесс `go test` для маршрутов **не вызывается** (маршрутные findings отсутствуют).

## 5. Семантика `--mode` для статических правил (финальная таблица)

Все статические правила собираются на полном целевом контуре `--root` (не режутся по diff на сборе — иначе потеряются циклы/граф/пары i18n). Различие только в классификации новых `blocking` находок:

| `mode` | Множество изменённых файлов `F` | `new-blocking` (блокирует, `exit 1`) | `outside-diff` (информационно, не блокирует) | `staleBaseline` расчёт | `deadSelectors` (не-strict) |
|---|---|---|---|---|---|
| `full` | Все файлы контура (`inDiff=true` у всех) | Все `blocking` находки сверх лимита baseline и все `disallowBaseline` находки (у которых `baselined=false`) | Нет (пустой список) | По всему baseline файла | Считаются (предупреждения; с `strict:true` правилом — ошибка `exit 2`) |
| `ci` | Файлы из `git diff --name-only --diff-filter=ACMR <base>...HEAD` (`base` = `git merge-base HEAD origin/HEAD`, fallback `git rev-parse HEAD~1`, fallback пустой — если git недоступен/без базы в `ci`, весь список файлов считается `F`) + `git diff --name-only` (на случай локального `ci` поверх незакоммиченных правок — полезно при ручном `make arch.check.ci`!) | Все новые `blocking` находки по всему дереву (независимо от `inDiff` — baseline уже подавляет старые; `inDiff` сохраняется как информационное поле в JSON!) | Пустой | По всему baseline файла (вывод информационный) | Считаются как в `full` |
| `changed` | `git diff --cached --name-only --diff-filter=ACMR` + `git diff --name-only --diff-filter=ACMR` + `git ls-files --others --exclude-standard` (исключая `excludeDirs` и `vendor`/`node_modules`) | Новые `blocking` находки, у которых `inDiff == true` (или `disallowBaseline` без файлового субъекта? У всех `disallowBaseline` есть `subject` — либо файл, либо `subject` для `module-deps`... `module-deps` у агентов с `disallowBaseline` имеет `subject` = путь файла! У `module` правил субъект — файл или `go.mod` модуля: для находок `module-deps` по `replace` `subject` = `<moduleRelDir>/go.mod` — реальный относительный путь файла `go.mod`, значит всегда проверяем `F[subject]`! Для `no-slice-cycles` если `subject` не файл — `inDiff` правила = `true`, если среди `F` есть `.go` файл в пакете, чей пакет входит в один из срезов цикла: реализуется функцией `scopeMatch(ruleType, finding, F, moduleIndex)` — для циклов срезов `inDiff` считается по пакетам цикла (движок добавляет в `Finding` служебное не-JSON поле `RelatedFiles []string` — список конкретных `.go` файлов-рёбер цикла, и `inDiff` вычисляется по пересечению `RelatedFiles` с `F`! Удобно и точно: у `Finding` есть экспортируемое поле `RelatedFiles` с тегом `json:"-"` — хранит координаты причинных файлов для scope-проверки, не засоряя JSON!)) | Новые `blocking` находки с `inDiff == false` (выводятся отдельной секцией «вне текущего diff, не блокируют локально» и в JSON с `status: "outside-diff"`) | Считается только по записям baseline, относящимся к проверенным/изменённым путям (`subject` в `F` или `RelatedFiles`∩`F` ≠ ∅) | В режимах `changed`/`staged` пустой `sources` проверяется только на уровне индекса конфига (не выдаёт глобальных предупреждений о файлах вне diff; warning выводится, если селектор не нашёл файлы вообще во всём дереве — индекс файлов всё равно полный, так что точность полная!). |
| `staged` | `git diff --cached --name-only --diff-filter=ACMR` | Как `changed`, но `F` — только staged | Как `changed` | Как `changed` (по `F` staged) | Как `changed` |

Для `--external-root <dir>`:
- Разрешены только с `--mode full` (если передан `--mode` отличный от `full` и не `--default` — запретить? Сделаем проще и безопаснее: `--external-root` **автоматически** проверяет файлы во внешних корнях в полном объёме, как `full` для этих модулей, а статические правила внутри `--root` работают в указанном `--mode`; в JSON и консоли находки по файлам `--external-root` выводятся с полем `externalRoot: "<dir>"` и `status` рассчитывается по правилам для внешних модулей: для правил агентских модулей (правила с тегом `agents-go` — `module-deps`, `agent-no-server-code`, `agent-no-other-agent-modules` из переносимого профиля, `no-slice-cycles` по срезам этого модуля) они блокируют при коде `1`, **но никогда не записываются в baseline** (при `--update-baseline` и `--external-root` сразу `exit 2`). Чтобы внешние baseline-несовместимые находки не смешивались с обычными внутренними, помечаем их `external: true` в JSON — добавим поле `external bool` (`json:"external,omitempty"`) в `Finding` — в JSON отсутствует/`false` для обычных файлов `root` и `true` для файлов из `--external-root`).

## 6. Строка `ARCHGUARD_SUMMARY` и поведение потоков stdout/stderr

- При `--json -` (JSON идёт в stdout): **весь** человекочитаемый консольный вывод, прогресс, сводка и строка `ARCHGUARD_SUMMARY` печатаются **в stderr**. В stdout пишется **только** валидный JSON (заканчивающийся `\n`).
- При `--sarif -` (без `--json -`): SARIF идёт в stdout, человекочитаемый вывод и `ARCHGUARD_SUMMARY` — в stderr.
- В остальных случаях (без `-` в `--json`/`--sarif`): человекочитаемый вывод и строка `ARCHGUARD_SUMMARY` — в stdout; диагностические ошибки (`exit 2` и stderr подпроцессов) — в stderr.
- Строка сводки строго однострочная, ключи фиксированы и идут в одном порядке (regex парсинга `^ARCHGUARD_SUMMARY `):
  ```text
  ARCHGUARD_SUMMARY exit=<0|1> newBlocking=<N> outsideDiff=<N> baselined=<N> advisory=<N> staleBaseline=<N> deadSelectors=<N> rules=<N> filesGo=<N> modules=<N>
  ```
  - `exit` в строке — код, который бинарь вернёт (`0` или `1`; при `exit 2` строка `ARCHGUARD_SUMMARY` **не** печатается — вместо неё stderr содержит `archguard: ... error: ...`).

## 7. Формат консольного вывода (по умолчанию)

1. Заголовок: `=== Arch guard (mode=<mode>, root=<rel или abs>, strict=<bool>) ===`
2. Для каждой группы новых блокирующих нарушений (сгруппированы по `ruleID`, порядок групп по алфавиту `ruleID`):
   ```text
   [BLOCK] go-rest-no-store-import — REST-хендлер не должен импортировать store напрямую (профиль: core-go, конституция/AGENTS: ...)
     почему: <message правила>
     как исправить: <hint правила>
       • server/anomaly/rest/finding.go:85 → github.com/madnikulin50/lowcode/server/store
       • server/compose/rest/record.go:28 → ... (новых: 1, кратность в файле: было 1, стало 2)
     ... ещё <K> мест по этому правилу (полный список в --json)
   ```
   - Для находок с ростом кратности в строке выводится пояснение `(кратность выросла: было <baseCount>, стало <curCount>)` в заголовке или суффиксе группы файла — движок при построении вывода знает для группы `curCount` и `baseCount`.
   - Лимит строк примеров на группу: **20** (константа движка, не настраивается в v1, указана в доке; после 20 печатается `... ещё K (полный список в JSON-отчёте)`). В JSON попадают **все** вхождения без обрезки. Для `disallowBaseline` правил при `--update-baseline` лимит тот же (20 на группу).
3. Блок `advisory` (если `advisory > 0` или есть предупреждения) — отдельной секцией `[ADVISORY]` (аналогичный компактный формат, до 10 примеров на правило + счётчик) — не смешивается с `[BLOCK]` визуально, чтобы разработчик сразу отличал «надо чинить сейчас» от «замечания по конвенции».
4. Блок `outside-diff` (если >0 в `changed`/`staged`) — секция `[OUTSIDE-DIFF]` с явной пометкой «не блокирует в локальном режиме».
5. Предупреждения (`deadSelectors`, `unlisted-module-policy`, `staleBaseline` — до 10 примеров `staleBaseline` строк вида `<ruleID> <subject> <targetKey> excess=<N>` с советом «запустите `make arch.baseline`, чтобы убрать погашенный долг»).
6. Блок пропущенных ручных правил `skipped (manual-only): codegen-drift (запуск: make arch.check.codegen)` (если есть).
7. Итоговая сводка одной строкой человекочитаемо: `Итог: новых блокирующих: X, вне diff: Y, в baseline: Z, advisory: A, устаревших записей baseline: S, проверено модулей: M, Go-файлов: F (время: Ts — время только в консоли, не в JSON/SARIF!)`, затем строка `ARCHGUARD_SUMMARY ...`.

## 8. Контракт `scripts/arch-guard.sh` (wrapper)

- Синтаксис:
  ```text
  scripts/arch-guard.sh [--mode full|ci|changed|staged | --ci | --full | --changed | --staged]
                        [--update-baseline] [--strict] [--show-baselined]
                        [--rule <id>]... [--tag <t>]... [--profile <p>]... [--external-root <dir>]...
                        [--json <path|->] [--sarif <path>] [--list-rules] [--workers <N>]
                        [--config <path>] [--baseline <path>] [--root <dir>]
  ```
  Все остальные аргументы после `--` передаются бинарю как есть (для тестов и будущих расширений); неизвестный аргумент без `--` — сообщение в stderr и exit `2`.
- Поведение:
  - `set -uo pipefail` (без `set -e`, чтобы аккуратно перехватывать коды `1` и `2` бинаря и не умирать молча на ошибке сборки).
  - Определение `ROOT` (если не передан `--root`): `cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd`.
  - Сборка бинаря (не требуется при `--help`, если wrapper пропускает `--help` напрямую к сборке — пусть всегда собирает, это быстро на тёплом кэше, но при `--help` можно просто собрать — норм):
    - `hashInput`: содержимое `server/go.mod`, `server/cmd/archguard/main.go` и всех не тестовых `*.go` файлов в `server/pkg/archguard/` (отсортированный список имён + их содержимое хешируется одним потоком `sha256sum` или `shasum -a 256` — wrapper определяет доступную команду `SHA_CMD`).
    - Каталог кэша: `CACHE_DIR="${TMPDIR:-/tmp}/arch-guard-bin-${UID:-$(id -u)}"`, `mkdir -p "$CACHE_DIR"` (`chmod 700` не требуется, каталог общий на пользователя с правами `umask` — файл бинаря исполняемый). Цель: `$CACHE_DIR/archguard-$hash`.
    - Если `$CACHE_DIR/archguard-$hash` существует и исполняемый (`-x`) — используется сразу (0 с сборки).
    - Иначе собирается во временный файл `$CACHE_DIR/.build.$$.tmp` через:
      `( cd "$ROOT/server" && CGO_ENABLED=0 go build -trimpath -o "$tmpBin" ./cmd/archguard )`
      затем `chmod 0755 "$tmpBin" && mv -f "$tmpBin" "$targetBin"`. Ловушка `trap 'rm -f "$tmpBin"' EXIT` удаляет недособранный файл при ошибке/сигнале. При ошибке сборки wrapper печатает вывод `go build` в stderr и завершается с кодом `2` (не `1`, чтобы `verify-ai.sh` отличал сбой сборки движка от реальных нарушений — точно передаёт `exit 2`!).
  - Передаёт выбранные флаги бинарю с явными `--root "$ROOT"` (если пользователь не переопределил свой `--root` — тогда его значение используется для сборки относительно `ROOT` скрипта, но передаётся пользовательский `--root` бинарю — лучше: сборка всегда из кода скрипта `$SCRIPT_REPO_ROOT/server`, а `--root` по умолчанию равен `$SCRIPT_REPO_ROOT` либо переопределён пользователем).
  - Завершается ровно тем кодом, который вернул бинарь (`0`, `1` или `2`).

## 9. Интеграция с `scripts/verify-ai.sh` (точные правила изменения)

Чтобы не ломать существующую логику `ai-guard`:
- Существующий `BASELINE_FILE` (`scripts/ai-guard-baseline.txt`), функции `norm_vet`, `test_problems`, логика `UPDATE_BASELINE` и аварийный флаг `SKIP_AI_GUARD=1` **не меняются**.
- В `check_go()` сохраняем список пакетов, для которых запускался `go test`, в глобальный массив `GO_TESTED_PKGS_LIST` (добавляется `local ...` → после `go test` пакета дописывается в глобальный массив `GO_TESTED_PKGS=()` объявленный рядом с `FAILED=()` и сбрасываемый в начале `run_once()` вместе с `FAILED=(); WARNED=()` — чтобы `--watch` при повторном `run_once` не накапливал старые пакеты! Обязательно проверить сброс в `run_once`).
- Добавляется функция `check_arch()` и вызов `check_arch` в `run_once()` после `check_lib` внутри `if [ "$MODE" != "hygiene" ]`.
- `check_arch()` получает исходный `$files` (`collect_files`) и `STRICT`:
  - `SKIP_ARCH_GUARD=1` вне CI → `note` и `return 0`; в CI — `warn` (или `note`) о том, что флаг игнорируется, и продолжение проверки.
  - Вызов `scripts/arch-guard.sh --mode <маппинг>` (плюс `--strict`, если `STRICT=1` в `verify-ai.sh` — да: повторяет заявленную семантику `--strict` «сделать предупреждения блокирующими» и для арх-контроля! В `docs/arch-guard.md` это отражаем: `--strict` в `verify-ai.sh` пробрасывается и в `archguard`). Флаг `UPDATE_BASELINE` из `verify-ai.sh` **не передаётся** в `arch-guard.sh` (см. R-03).
  - При `rc == 0` → `ok "arch-guard: новых архитектурных нарушений нет"`. При `rc == 1` → `fail "arch-guard: найдены новые архитектурные нарушения (вывод выше)"`. При любом другом `rc` → `fail "arch-guard: ошибка конфигурации/окружения (код $rc, вывод выше)"`.
  - Запуск доменных `TestArch` тестов (контракты, не покрываемые статикой движка):
    - Собирается список целевых пар `пакет → regex` по триггерам в `$files` (или для всех при `MODE == ci || MODE == full`):
      1. `./app` + `^TestArchRoutePolicy$` — триггер: изменён файл под `server/` с `/rest/` в пути, `server/app/`, `architecture/` (любой файл в `architecture/`), `scripts/arch-guard-baseline.txt`.
      2. `./compose/service` и `./automation/service` + `^TestArch.*ToolMutating` — триггер: `server/.*chat.*\.go$`, `server/compose/service/toolkits\.go$`, `architecture/`, `scripts/arch-guard-baseline.txt`, `server/pkg/chat/tool\.go$`, `server/pkg/aiagent/calls\.go$`.
      3. Пакет(и) контракта секретов (`./compose/rest` и/или `./compose/service` — финальный список фиксируется в задаче реализации по месту файла) + `^TestArch.*Secret` — триггер: `server/compose/rest/.*(record|secret).*\.go$`, `server/compose/service/.*record.*\.go$`, `server/compose/dalutils/.*\.go$`, `server/pkg/secrets/.*\.go$` или сам тест-файл.
    - **Дедупликация против `check_go`**: для каждого `pkg` проверяется, запускался ли этот пакет в `check_go` (`printf '%s\n' "${GO_TESTED_PKGS[@]}" | grep -qxF "$pkg"`):
      - Если пакет уже полностью прогонялся в `check_go` и не падал (или упал только по тестам, которые попали в `ai-guard-baseline.txt` — но тогда мог ли упасть наш `TestArch` и быть случайно записанным в `ai-guard-baseline.txt`? Проверка: убеждаемся grep'ом при внедрении, что в `scripts/ai-guard-baseline.txt` **нет ни одной строки `TestArch`** — добавим это условие в проверку интеграционного теста/чек-лист задачи; и если пакет уже прошёл в `check_go` без `TestArch` падений — наш `TestArch` в нём точно прошёл! Тогда повторно его не запускаем). Если пакет запускался и упал — проверяем `log` `check_go` на предмет наличия `TestArch` в строках `--- FAIL:`: если среди упавших тестов пакета есть `TestArch` — `check_go` уже записал его в `fail` (новый тест не в `ai-guard-baseline`), значит повторно не запускаем (он уже учтён!). Если пакет не запускался в `check_go` — `check_arch` запускает его сам (`go test -count=1 -timeout 180s -run "$regex" "$pkg"`), и при коде `!= 0` вызывает `fail "arch-guard: контрактный тест $pkg ($regex) упал"` с выводом `tail -n 50` лога через `indent` (содержимое файла лога читается до выхода из функции — `$LOG_DIR` ещё жив, `trap` сработает только при выходе скрипта).
- В шапке-комментарии `scripts/verify-ai.sh` (строки 1–27, описание режимов и гейтов) и в `sed -n '3,27p' "$0"` (строка 84 — печать `--help`! Внимание: `sed` диапазон строк жёстко зашит `3,27p` — при добавлении строк в шапку комментария надо **обязательно синхронно поправить диапазон `sed`** в обработчике `-h|--help`, иначе `--help` начнёт обрезаться или печатать код! Это классическая ловушка в этом скрипте — вынесем явно в задачи и проверим `./scripts/verify-ai.sh --help` после правки!). Добавим в шапку строки про `SKIP_ARCH_GUARD=1` (только локально) и `arch-guard-baseline.txt` (обновляется через `make arch.baseline`, не через `verify-ai.sh --update-baseline`).

## 10. Контракт корневого `Makefile` и `.github/workflows/ai-guard.yml`

- `Makefile` (с учётом того, что параллельная спека 006 тоже правит `Makefile` — при реализации перечитывать актуальный файл, править только `.PHONY` строку и добавлять свой блок в конец/рядом с `verify*`, не откатывая чужие изменения):
  - `.PHONY`: дописать к существующей строке или отдельной строкой `.PHONY: arch.check arch.check.changed arch.check.ci arch.check.full arch.check.codegen arch.test arch.baseline arch.rules` (GNU make поддерживает несколько `.PHONY:` объявлений — отдельная строка не трогает чужую строку 2 и исключает merge-конфликт!).
  - Команды целей используют `@scripts/arch-guard.sh ...` (относительный путь, т.к. make запускается из корня), а `arch.test` — `cd server && go test -count=1 ./pkg/archguard && go test -count=1 -run '^TestArch' ./app ./compose/service ./automation/service` (+ пакет секретного контракта по итогам размещения — указывается полным списком пакетов в реализации; каждая команда через `&&` или отдельными строками make — отдельными строками с `@` и явным `cd`, как принято в проекте).
  - Существующие цели `verify*` не меняются по названиям; `make verify` продолжает вызывать `scripts/verify-ai.sh --changed`, который теперь сам включает `arch-guard`.
- `.github/workflows/ai-guard.yml`:
  - В `guard-changed` не добавляем новых job (используется уже существующий `Run AI guard` → `scripts/verify-ai.sh --ci`, `fetch-depth: 0` и `setup-go` уже настроены; арх-гейт собирается offline по module cache (в CI перед сборкой `go mod download`; vendor с 2026-12 не отслеживается в git)).
  - В `guard-periodic` добавляется отдельный шаг после `Run AI guard --hygiene` (до или после `Server unit tests` — логично сразу после `Hygiene`):
    ```yaml
      - name: "Arch guard (full tree)"
        run: scripts/arch-guard.sh --mode full --sarif /tmp/arch-guard.sarif
      - name: "Upload arch-guard SARIF on failure"
        if: failure()
        uses: actions/upload-artifact@v4
        with:
          name: arch-guard-sarif
          path: /tmp/arch-guard.sarif
          if-no-files-found: ignore
  ```
  - Кодовая проверка YAML синтаксиса workflow (`python3 -c "import yaml; yaml.safe_load(...)"`) входит в верификацию задачи.

# Contract: Форматы отчётов `archguard` (консоль, JSON, SARIF 2.1.0)

**Feature**: `007-architecture-guard` | **Связанные документы**: [cli.md](cli.md), [baseline-format.md](baseline-format.md)

Общие правила:
- Язык человекочитаемых полей (`message`, `hint`, `title`, текст `warnings`) — русский (принцип I конституции). Идентификаторы (`ruleId`, `status`, `mode`, ключи JSON) — английские (как в шаблонах/моделях проекта).
- В JSON и SARIF **не выводятся** время старта, текущая дата, длительность прогона (`durationMs`), абсолютные временные пути `/tmp/...` (в т.ч. путь к временному файлу отчёта маршрутов и сам `--root` не включается как абсолютный путь в машиночитаемые сравниваемые массивы — для поля `root` в JSON не выводим его вовсе либо выводим `"."` — не включаем поле `root` в JSON, чтобы переносимые прогоны в разных каталогах давали одинаковый JSON!). Побайтовая идентичность файлов проверяется между двумя прогонами в одной и той же среде с разным `--workers` (1 и 8) — и должна выполняться 100%.

## 1. JSON-отчёт (`--json <path|->`)

Сериализуется функцией `json.MarshalIndent(report, "", "  ")` из **конкретных Go-структур** (не `map[string]any`, чтобы порядок ключей был фиксирован порядком полей struct) + один завершающий байт `'\n'`. HTML-экранирование символов `<`, `>`, `&` в `json.MarshalIndent` по умолчанию включено — чтобы не путать читателей и сохранить детерминизм, оставляем стандартное поведение `encoding/json` (и тесты сравнивают через `bytes.Equal` файлов от двух прогонов — сравнение остаётся валидным, а чтение по JSON не зависит от экранирования).

### 1.1 Корневой объект

| JSON поле | Go-тип | Всегда присутствует? | Описание |
|---|---|---|---|
| `schemaVersion` | `string` | Да | Строка `"1.0"` (фиксированная константа; будущие несовместимые изменения увеличивают её по semver-подобному правилу `major.minor`, минорные добавления необязательных полей — `minor`). |
| `mode` | `string` | Да | Эффективный режим области: `full`, `ci`, `changed` или `staged`. |
| `strict` | `bool` | Да | Передан ли `--strict`. |
| `updateBaseline` | `bool` | Да | В обычном отчёте всегда `false` (при `--update-baseline` JSON-отчёт по контракту `cli.md` не создаётся — `exit 2` на сочетание флагов, поэтому поле можно не сериализовывать вовсе: оставляем **без** поля `updateBaseline` в JSON для простоты схемы — исключено из схемы!). Итоговый набор верхних ключей: `schemaVersion`, `mode`, `strict`, `baselinePath`, `summary`, `rules`, `findings`, `staleBaseline`, `warnings`, `skippedRules`. |
| `baselinePath` | `string` | Да | Путь baseline относительно `--root` в POSIX-слэшах (например `scripts/arch-guard-baseline.txt`); если `--baseline` указан файлом вне `--root` — базовое имя файла (не абсолютный путь, чтобы детерминизм не зависел от окружения). |
| `summary` | `Summary` (object) | Да | Счётчики (ниже). Всегда вычисляются **одной общей функцией `computeSummary`** по финальным объединённым спискам `findings` (статических правил + маршрутов из `RouteReport`), `staleBaseline` и `warnings` после их дедупликации/слияния — ни CLI, ни тесты не складывают счётчики частей вручную. `exitCode` также вычисляется из этого итогового `summary` (и флага `strict`), и процесс завершается тем же кодом, который записан в `summary.exitCode`. |
| `rules` | `[]RuleInfo` | Да (не `null` — инициализируется пустым срезом `[]`, если правил нет, но активных правил всегда > 0 из-за валидации конфига) | Оценённые правила (те, которые реально участвовали в этом прогоне — включая `codegen-drift`, если он явно выбран, и **не включая** `skippedRules`), отсортированные по `id`. |
| `findings` | `[]Finding` | Да (пустой срез `[]`, не `null`) | Все находки прогона со всеми статусами (`new-blocking`, `outside-diff`, `baselined`, `advisory`), отсортированные детерминированно (ниже). |
| `staleBaseline` | `[]StaleEntry` | Да (пустой срез `[]`, не `null`) | Записи baseline с избыточным лимитом в области расчёта `staleBaseline`, отсортированные по `(ruleId, subject, targetKey)`. |
| `warnings` | `[]Warning` | Да (пустой срез `[]`, не `null`) | Предупреждения (`dead-selector`, `unlisted-module-policy`, `unknown-baseline-rule`, `dead-pattern`, `stale-hand-allow`, `parse-skip`), отсортированные по `(kind, ruleId, message)`. |
| `skippedRules` | `[]string` | Да (пустой срез `[]`, не `null`) | ID правил с `excludeFromDefaultRun: true`, не запущенных в этом прогоне (не выбранных явно через `--rule`/`--profile`), отсортированные `sort.Strings`. |

### 1.2 `Summary`

Все поля `int` (≥0), кроме `exitCode` (`int` — `0` или `1`), всегда присутствуют:

| JSON поле | Смысл |
|---|---|
| `rulesTotal` | Общее число активных (`enabled != false`) правил в конфиге (до фильтров `--rule`/`--tag`/`--profile` и до `excludeFromDefaultRun`). |
| `rulesEvaluated` | Число правил, реально исполненных в этом прогоне (`len(rules)`). |
| `rulesSkippedManual` | Число правил с `excludeFromDefaultRun: true`, пропущенных (`len(skippedRules)` — учитывая: если `--rule`/`--tag`/`--profile` вообще переданы и не выбрали правило, считается ли оно `skippedManual`? Нет — `skippedRules` содержит только те `excludeFromDefaultRun: true` правила, которые **не были выбраны явно**, а правила, просто не попавшие под явные фильтры `--rule`, не считаются «пропущенными manual» — они не `skippedRules`, поэтому определяется точно: `skippedRules` = правила с `excludeFromDefaultRun == true` И `enabled == true`, для которых **не выполняется условие явного выбора** (не запрошен `--rule`, матчащий его `id`, и не запрошен `--profile`, содержащий его `id` явно в `ruleIDs` или через его тег!). Чтобы не гадать с тегами — простое однозначное правило: правило `excludeFromDefaultRun: true` запускается **только** если: (а) передан хотя бы один `--rule`, матчащий его `id`, ИЛИ (б) передан `--profile`, в `ruleIDs` которого явно перечислен его `id` (попадание только через тег не запускает manual-правило — явность для тяжёлого `make` важнее!). Иначе правило попадает в `skippedRules`. Если при этом его `id` не попадает под другие фильтры — оно всё равно не запускается (пересечение явных выборов применяется к обычным правилам, а для manual-правил — должно пройти и условие явного выбора, и общие фильтры, если они заданы — описано просто в коде одной функцией `shouldRunManualRule(r, filters)`). |
| `filesGo` | Число уникальных `.go` файлов, прочитанных индексом в `root` (вне `excludeDirs`/`vendor`/`testdata`), включая `*_test.go` и `.gen.go` (это общий индекс файлов для вычисления `sources`/модулей). |
| `modulesFound` | Число найденных `go.mod` внутри `root` (`moduleRoots`, вне `excludeDirs`/`vendor`). Не включает модули `--external-root` — для них отдельное поле `modulesExternal`. |
| `modulesExternal` | Число найденных `go.mod` во внешних корнях `--external-root` (`0` в стандартных прогонах). |
| `newBlocking` | Число элементов `findings` с `status == "new-blocking"` (учитывает каждое отдельное вхождение-экземпляр `Finding`). |
| `outsideDiff` | Число элементов `findings` с `status == "outside-diff"`. |
| `baselined` | Число элементов `findings` с `status == "baselined"`. |
| `advisory` | Число элементов `findings` с `status == "advisory"`. |
| `staleBaseline` | Число элементов массива `staleBaseline` (число ключей с избыточным `count`). |
| `deadSelectors` | Число элементов `warnings` с `kind == "dead-selector"`. |
| `exitCode` | Итоговый код возврата процесса (`0` или `1`) — в JSON, записанном до выхода из процесса, стоит ровно тот код, с которым процесс завершится. |

### 1.3 `RuleInfo`

Объект (ключи в порядке объявления Go struct): `id` (`string`), `title` (`string`), `mode` (`string`: `"blocking"`/`"advisory"`), `profiles` (`[]string` — имена всех профилей из секции `profiles`, чьё условие `ruleIDs`/`tags` включает это правило, отсортированные `sort.Strings`, пустой список = `[]` не `null`), `tags` (`[]string` — теги правила в порядке их списка в YAML или отсортированные? Для детерминизма отсортированные копии `tags`, `[]` если пусто).

### 1.4 `Finding` (JSON)

| JSON поле | Тип | Описание и ограничения |
|---|---|---|
| `ruleId` | `string` | ID правила |
| `title` | `string` | Заголовок правила из конфига |
| `mode` | `string` | `"blocking"` или `"advisory"` |
| `file` | `string` | Относительный путь файла от `root` (`server/...`, `client3/...`, `locale/...`); для находок маршрутов, не привязанных к одному файлу, — пустая строка `""` (или путь `server/app/servers.go`? Оставляем `""` и описываем: для `rbac-route-policy` при неклассифицированном маршруте `file = ""`, субъект в `subject` содержит полную координату `Domain METHOD /path`; в SARIF для `file == ""` используется `logicalLocations`, см. ниже). Для `--external-root` находок — путь относительно внешнего корня (как он передан в `--external-root`? Чтобы не было двусмысленности в JSON при чтении путей: для файлов `--external-root` поле `file` хранит путь относительно `root` **с префиксом** относительного перехода? Нет — не выводим `../` пути: для `--external-root` поле `file` = `filepath.ToSlash(relToThatExternalRoot)`, поле `externalRoot` (`string`, omitempty — путь, как передан пользователем в `--external-root`, нормализованный без trailing slash) содержит корень! И `external: true`. В baseline эти `Finding` никогда не пишутся.) |
| `line` | `int` | Номер строки (1-based) или `0`, если неприменимо |
| `column` | `int` | Номер колонки (1-based) или `0` |
| `subject` | `string` | Субъект ключа baseline (уже **unescaped** — читаемый человеком вид, совпадает с содержимым поля после `unescapeField` в baseline!). Удобно: JSON содержит обычный текст без обратных слэшей экранирования. |
| `target` | `string` | Человекочитаемая цель/объект нарушения (для импорта = `importPath`, для SFC = имя тега/паттерна, для инструмента = имя инструмента; может быть более информативным, чем `targetKey` — например, для `i18n-key-parity` `targetKey` = `missing-in-en:prompt.label`, а `target` = `prompt.label` — удобно для подстановки в `{target}` сообщения шаблона!). |
| `targetKey` | `string` | Точный ключ цели для baseline (без `escapeField` и без `count` — необработанный нормализованный ключ) |
| `baselined` | `bool` | `true` тогда и только тогда, когда `status == "baselined"` |
| `status` | `string` | Одно из `"new-blocking"`, `"outside-diff"`, `"baselined"`, `"advisory"` |
| `inDiff` | `bool` | Фактический признак попадания в `F` режима (в `full` всегда `true`; в `ci` — вычисленный по `merge-base`; в `changed`/`staged` — по локальному набору изменений). |
| `external` | `bool` (omitempty) | `true` только для находок по файлам вне `--root`, пришедшим из `--external-root` |
| `externalRoot` | `string` (omitempty) | Значение корня из `--external-root`, если `external == true` |
| `message` | `string` | Итоговое сообщение на русском (подстановка `{target}`, `{file}`, `{subject}` выполнена движком — в JSON уже готовый текст) |
| `hint` | `string` | Итоговая подсказка исправления на русском |
| `reference` | `string` | Источник нормы из правила |

Порядок сортировки массива `findings`:
`sort.Slice` по сравнению последовательно ключей:
`ruleId` → `subject` → `targetKey` → `line` → `column` → `file` → `status` (строковое лексикографическое сравнение `<` Go, целочисленное для `line`/`column`). Две находки с полностью одинаковыми `(ruleId, subject, targetKey, line, column, file, status)` невозможны (для одного вхождения AST/YAML у него уникальная позиция, а если правило породило дубль на одну позицию — движок перед сравнением с baseline **дедуплицирует** идентичные `(ruleId, subject, targetKey, line, column, file)` находки одного и того же правила в пределах одного источника (файла)! Это предохраняет от двойного учёта, если AST-обход встретил литерал дважды из-за ошибки walker'а — дедупликация по точной координате `(ruleId, file, line, column, targetKey)` обязательна до расчёта `curCount`! Указываем это правило дедупликации явно — одна строка кода, спасающая от каскадных фейлов тестов кратности).

### 1.5 `StaleEntry` и `Warning`

- `StaleEntry`: `{ "ruleId": string, "subject": string, "targetKey": string, "excessCount": int (>0), "baselinedCount": int (>0), "currentCount": int (>=0) }` — дополнительные поля `baselinedCount` и `currentCount` делают отчёт о «мёртвом» baseline прозрачным («разрешено 2, найдено сейчас 1 — лишняя кратность 1») — включим их сразу в схему. Сортировка по `(ruleId, subject, targetKey)`.
- `Warning`: `{ "kind": string, "ruleId": string (omitempty), "message": string }`. Значения `kind` из фиксированного набора: `dead-selector`, `unlisted-module-policy`, `unknown-baseline-rule`, `dead-pattern`, `stale-hand-allow`, `parse-skip`. Сортировка по `(kind, ruleId, message)`.

### 1.6 Пример фрагмента JSON (иллюстрация)

```json
{
  "schemaVersion": "1.0",
  "mode": "full",
  "strict": false,
  "baselinePath": "scripts/arch-guard-baseline.txt",
  "summary": {
    "rulesTotal": 24,
    "rulesEvaluated": 23,
    "rulesSkippedManual": 1,
    "filesGo": 4200,
    "modulesFound": 5,
    "modulesExternal": 0,
    "newBlocking": 1,
    "outsideDiff": 0,
    "baselined": 210,
    "advisory": 3,
    "staleBaseline": 0,
    "deadSelectors": 0,
    "exitCode": 1
  },
  "rules": [
    { "id": "go-rest-no-store-import", "title": "...", "mode": "blocking", "profiles": ["core-go"], "tags": ["core-go", "layers"] }
  ],
  "findings": [
    {
      "ruleId": "go-rest-no-store-import",
      "title": "...",
      "mode": "blocking",
      "file": "server/system/rest/new_handler.go",
      "line": 14,
      "column": 2,
      "subject": "server/system/rest/new_handler.go",
      "target": "github.com/madnikulin50/lowcode/server/store",
      "targetKey": "github.com/madnikulin50/lowcode/server/store",
      "baselined": false,
      "status": "new-blocking",
      "inDiff": true,
      "message": "...",
      "hint": "...",
      "reference": "..."
    }
  ],
  "staleBaseline": [],
  "warnings": [],
  "skippedRules": ["codegen-drift"]
}
```
(Числа в примере — иллюстрация схемы, не обещание конкретных `filesGo`/`rulesTotal` в продакшене.)

## 2. SARIF 2.1.0 (`--sarif <path>`)

Генерируется из тех же данных, что и JSON-отчёт, сериализуется `json.MarshalIndent` через структуры + завершающий `\n`.

Структура:
```json
{
  "$schema": "https://json.schemastore.org/sarif-2.1.0.json",
  "version": "2.1.0",
  "runs": [
    {
      "tool": {
        "driver": {
          "name": "archguard",
          "version": "1.0.0",
          "informationUri": "https://github.com/madnikulin50/lowcode/blob/main/docs/arch-guard.md",
          "rules": [ ... ]
        }
      },
      "results": [ ... ]
    }
  ]
}
```
- **Нет `$schema` расхождений**: строка `version` строго `"2.1.0"`, `informationUri` — фиксированная строка (детерминизм; ссылка на документацию в репозитории).
- **`tool.driver.rules`** — массив всех оценённых правил из `rules` отчёта (они уже отсортированы по `id`, порядок стабилен), а у каждого элемента `results[]` заполняются оба поля: `ruleId` (ID правила) и `ruleIndex` (целочисленный индекс этой правила в массиве `tool.driver.rules`, включая индекс `0` — сериализуется всегда без `omitempty`). Это гарантирует, что `ruleId == rules[ruleIndex].id` для каждого результата (обязательное согласованное условие SARIF 2.1.0). Если правило встретилось только в `staleBaseline` и не вошло в `rules` (например `unknown-baseline-rule`), оно в `results` не попадает и в `tool.driver.rules` не добавляется.
- Каждый элемент `tool.driver.rules[]` (SARIF `reportingDescriptor`):
  - `id` = `RuleInfo.id`;
  - `name` = короткое имя правила (ID допустим — `name` в SARIF обязан быть camelCase/PascalCase валидным именем? В SARIF рекомендация `name` — имя без пробелов: используем `id` как безопасную строку без пробелов, она подходит под `name` (`^[A-Za-z_][A-Za-z0-9_]*$`? Наш `id` содержит дефисы `-` — рекомендация SARIF на `name` не строгая regex-валидация в большинстве валидаторов, но чтобы быть 100% корректными по спеке, `name` формируем из `id` заменой `-` на `_` или убираем `name` (поле `name` в `reportingDescriptor` **необязательно** в SARIF 2.1.0 — достаточно `id` и `shortDescription`!). Не включаем опциональное `name` вовсе — исключены любые вопросы валидаторов!);
  - `shortDescription` = `{ "text": rule.title }` (непустой);
  - `fullDescription` = `{ "text": rule.description }` (включается, если `description` непустой — через `omitempty` структуры-обёртки);
  - `help` = `{ "text": rule.message + "\n\nКак исправить: " + rule.hint }` (непустой всегда — и `message`, и `hint` валидированы на непустоту);
  - `properties` = `{ "tags": [...], "mode": rule.mode, "reference": rule.reference, "profiles": [...] }` (словарь tags отсортирован; порядок ключей map в Go json детерминирован по алфавиту).
- **`results[]`** — какие `Finding` попадают:
  - Не включаются `status == "baselined"` (подавленный легаси-долг не должен засорять Code Scanning/SARIF предупреждениями) и не включаются `warnings` конфигурации (это не находки кода).
  - Включаются `status` ∈ `{ "new-blocking", "advisory", "outside-diff" }` в **том же отсортированном порядке**, что и в `findings` JSON (то есть фильтруем уже отсортированный массив — сортировка SARIF сохраняется автоматически!).
- **Поля элемента `result`**:
  - `ruleId` = `f.RuleID`, `ruleIndex` = индекс `f.RuleID` в `driver.rules` (`int`, указатель не нужен — всегда есть и `0` валидный индекс, поэтому указываем всегда без `omitempty`);
  - `level`:
    - `"error"` — для `f.Status == "new-blocking"` (и `f.Mode == "blocking"`);
    - `"warning"` — для `f.Status == "advisory"` или `f.Status == "outside-diff"`;
  - `kind`:
    - `"fail"` — для `f.Status == "new-blocking"`;
    - `"review"` — для `f.Status == "advisory"`;
    - `"open"` — для `f.Status == "outside-diff"` (допустимое значение SARIF `result.kind`);
  - `message` = `{ "text": f.Message + "\nКак исправить: " + f.Hint }` (непустой);
  - `partialFingerprints` = `{ "archguard/v1": "<hex>" }`, где `<hex>` = нижний регистр hex SHA-256 от строки `f.RuleID + "\x00" + f.Subject + "\x00" + f.TargetKey` (байтовая строка через `sha256.Sum256([]byte(...))`, `hex.EncodeToString` — стабилен при сдвиге номеров строк, что помогает GitHub не плодить дубли алертов при сдвиге строк в файле! Отметим: при нескольких вхождениях одного `(ruleId, subject, targetKey)` в одном файле `partialFingerprints` совпадёт у нескольких результатов — для различения их в `partialFingerprints` добавим только если их несколько? Не стоит: GitHub в `partialFingerprints` ожидает стабильный хеш места; добавление номера строки ухудшит устойчивость при сдвиге. Оставляем хеш по ключу без строки — он лучше, чем дефолтный GitHub хеш по строке, а если два результата в одном файле имеют один fingerprint — GitHub сопоставит их как два алерта одной группы. Нормально и задокументировано).
  - `locations` — массив из **одного** элемента:
    - если `f.File != ""` (файловая находка — включая внешние, но для внешних `--external-root` в CI их нет, локально путь относительно внешнего корня может не существовать в репо — для `f.External == true` используем `logicalLocations` вместо `physicalLocation`, чтобы GitHub не искал несуществующий путь в репо):
      `{ "physicalLocation": { "artifactLocation": { "uri": f.File, "uriBaseId": "SRCROOT" }, "region": ... } }` (поле `uriBaseId: "SRCROOT"` без описания `originalUriBaseIds` допустимо? В SARIF если указан `uriBaseId`, рекомендуется описать `originalUriBaseIds` — проще **не передавать `uriBaseId`** вовсе: SARIF 2.1.0 позволяет относительный `uri` в `artifactLocation` без `uriBaseId`, и GitHub Code Scanning сам разрешает его относительно корня репозитория! Чтобы не требовать `file://` абсолютные URL, указываем просто `{ "uri": "server/..." }` — стандартная практика для repo-relative SARIF, GitHub отлично понимает относительные пути без `uriBaseId`.)
      - Поле `region` (указатель `*SarifRegion` с `omitempty`): создаётся **только если `f.Line > 0`** — внутри `{ "startLine": f.Line }` плюс `"startColumn": f.Column`, только если `f.Column > 0` (поле `endLine` не ставим — не нужно). Это гарантирует отсутствие невалидного `startLine: 0`.
    - если `f.File == ""` или `f.External == true`:
      `{ "logicalLocations": [ { "fullyQualifiedName": f.Subject, "name": f.Target } ] }` (SARIF `location.logicalLocations` — валидный массив `logicalLocation` объектов с `fullyQualifiedName`/`name`).
- Проверка SARIF на задачах верификации: парсинг сгенерированного SARIF обратно в `map[string]any` + проверка инвариантов в автотесте (`version == "2.1.0"`, у каждого `result` есть `ruleId` и валидный `ruleIndex`, `level` из допустимых значений, нигде нет `startLine <= 0`, `locations` непустой массив).

## 3. Поведение записи при ошибках и совместные запросы `--json` и `--sarif`

- Если указаны одновременно `--json out.json` и `--sarif out.sarif` (два файла) — оба файла формируются и атомарно записываются после успешного завершения сбора (не бывает ситуации «JSON записался, а SARIF нет из-за ошибки прав» без явного указания: запись двух файлов выполняется последовательно через временные файлы; если не удалось создать/записать второй — выводится ошибка в stderr и процесс завершается кодом `2` (первый файл мог уже переименоваться — допустимая ситуация частичной записи отчётов при полном диске, главное — baseline никогда не страдает и проверка уже завершена, поэтому при ошибке записи отчёта код завершения = `2` вместо `1`? Важно: если проверка нашла нарушения (`exit 1`), но запись запрошенного отчёта не удалась — возвращать `2` честнее, т.к. нарушена явная инструкция пользователя записать отчёт; но в CI `verify-ai.sh` `--json`/`--sarif` не передаются — он читает консольный вывод, поэтому на работу `verify-ai.sh` это не влияет. Опишем: ошибка записи запрошенного файла `--json`/`--sarif` приводит к `exit 2` с ошибкой в stderr, baseline при этом не тронут).
- При `--mode changed` и отсутствии изменений в дереве (`F` пусто): проверка не падает — сбор статический всё равно полный, новые находки получают `status: "outside-diff"`, `newBlocking = 0`, `exitCode = 0` (если нет ошибок конфигурации и строгих пустых селекторов — ошибки конфигурации и `strict: true` пустые селекторы проверяются на полном индексе и всегда дают `exit 2`, даже если `F` пусто! Это важно: пустой diff в PR, изменившем только README, не должен отключать проверку валидности самого конфига). При полностью пустом `F` и неизменном baseline консоль выводит дружелюбную строку «изменённых файлов в выборке нет (проверка полного индекса выполнена, новых блокирующих нарушений нет; находок вне diff: N)».

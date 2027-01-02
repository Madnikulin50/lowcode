# Quickstart & приёмочная проверка: Архитектурный контроль (`archguard`)

**Feature**: `007-architecture-guard` | **Plan**: [plan.md](plan.md) | **Контракты**: [contracts/cli.md](contracts/cli.md), [contracts/baseline-format.md](contracts/baseline-format.md), [contracts/config-schema.md](contracts/config-schema.md), [contracts/route-policies.md](contracts/route-policies.md), [contracts/reports-format.md](contracts/reports-format.md)

Этот документ описывает сценарии ручной и автоматической проверки реализованной фичи end-to-end. Все команды выполняются из корня монорепозитория (`lowcode/`) и работают **без сети, без поднятых БД, Kafka, ClickHouse, Ollama и стендов** (исполняемые тесты используют sqlite in-memory, `chi.NewRouter()` и stdlib).

> **Осторожно с рабочим деревом**: в сценариях ниже тестовые нарушения вносятся во **временные копии** файлов (через создание временного файла и гарантированное удаление в `trap`) либо во временные каталоги — никаких `git checkout --`, `git reset` или `git clean`, чтобы не задеть параллельные правки других задач (в том числе спеки 006). Если проверяете в основном дереве — выполняйте блоки целиком в одном bash-вызове с `trap ... EXIT`.

## 0. Предусловия

- Установлен Go (версия из `server/go.mod` / локальная 1.27, совместимая с проектом) и `git`, `bash`, `make`, `python3` (только для вспомогательной проверки YAML/JSON в сценариях, движку не нужен).
- модульный кэш Go заполнен (`go mod download` выполнен хотя бы раз; с 2026-12 `server/vendor` не отслеживается в git — сборка идёт по `go.sum`).
- Перед началом сценариев зафиксируйте исходный статус дерева (сравним после проверки, чтобы убедиться в отсутствии побочек):
  ```bash
  git status --porcelain > /tmp/archguard-before.status
  ```
  (Учтите, что параллельный процесс может вносить свои изменения в это время — при сравнении ориентируйтесь на файлы фичи.)

## 1. Сборка бинаря и список правил (базовая проверка CLI)

```bash
cd server
CGO_ENABLED=0 go build -trimpath -o /tmp/archguard-bin ./cmd/archguard
cd ..
/tmp/archguard-bin --help >/tmp/archguard-help.txt 2>&1   # exit 0
grep -q -- "--update-baseline" /tmp/archguard-help.txt    # справка содержит ключевые флаги

/tmp/archguard-bin --root . --list-rules > /tmp/arch-rules.txt
echo "exit=$?"
head -15 /tmp/arch-rules.txt
wc -l /tmp/arch-rules.txt
```

**Ожидаемый результат**:
- сборка проходит offline (по заполненному module cache) и не меняет `server/go.mod` и `server/go.sum` (`git status --porcelain server/go.mod server/go.sum` пусто);
- `--list-rules` завершается кодом `0` и выводит строки `id<TAB>mode<TAB>profiles...` активных правил (не менее 20 правил стартового набора: правила слоёв, модулей, циклов, AST `Mutating`/store, MCP аннотаций, Vue, i18n, codegen-реестра, секрет-файлов, `rbac-route-policy`, и в списке с пометкой manual — `codegen-drift` только при `--profile codegen-drift` или явном `--rule`).

## 2. Полный прогон на текущем дереве без правок бизнес-кода (SC-002, SC-003, SC-006)

```bash
time make arch.check.full
echo "exit=$?"
```

**Ожидаемый результат**:
- команда завершается с `exit=0` (код `make` = 0) на неизменённом дереве с закоммиченным `scripts/arch-guard-baseline.txt`;
- в консоли видна итоговая сводка и последняя строка формата:
  `ARCHGUARD_SUMMARY exit=0 newBlocking=0 outsideDiff=0 ... baselined=<N> ... rules=<N> ... modules=<N>` — ровно в заданном порядке полей (`contracts/cli.md` §6);
- в строке сводки указано фактическое число обнаруженных модулей (`modulesFound` — для текущего монорепы без агентов это 5: `server`, `server/pkg/goqu`, `server/pkg/gval`, `extra/server-discovery`, `extra/tools/json-to-csv`; если агентские `go.mod` вновь появятся в дереве — движок найдёт их и применит к ним строгую политику автономных модулей);
- статический полный прогон выполняется за ≤30 с (по спеке SC-003 — ожидаем значительно меньше, единицы секунд на тёплом кэше ОС).

Дополнительно проверяем JSON-режим и отсутствие смешения потоков:
```bash
/tmp/archguard-bin --root . --mode full --json /tmp/arch-full.json --sarif /tmp/arch-full.sarif
echo "exit=$?"
python3 - <<'EOF'
import json
j = json.load(open("/tmp/arch-full.json"))
s = json.load(open("/tmp/arch-full.sarif"))
assert j["schemaVersion"] == "1.0"
assert j["summary"]["newBlocking"] == 0 and j["summary"]["exitCode"] == 0
assert s["version"] == "2.1.0" and len(s["runs"]) == 1
for r in s["runs"][0]["results"]:
    assert "ruleId" in r and "ruleIndex" in r and r["level"] in ("error", "warning")
    for loc in r.get("locations", []):
        reg = loc.get("physicalLocation", {}).get("region")
        if reg is not None:
            assert reg.get("startLine", 1) >= 1
print("JSON + SARIF schema checks OK; findings:", len(j["findings"]))
EOF
```

## 3. Негативные сценарии: новые нарушения детектируются во всех ключевых типах правил (SC-001, SC-004, US1, US4)

Каждый подсценарий создаёт временный файл нарушения (новый путь, отсутствующий в baseline), запускает проверку с `--json` во временный файл, проверяет наличие ожидаемого `ruleId` со `status == "new-blocking"`, присутствие всех 5 обязательных элементов в сообщении (ID правила, файл и строка — для строки проверяем поле `line` или `subject` маршрута, `target`/`targetKey`, `message`, `hint`) и затем удаляет файл. Выполняется одним блоком с `trap` для гарантированной очистки.

Сценарии для проверки (обязательный минимум приёмки):
1. **`go-pkg-no-domain-deps`**: новый файл `server/pkg/archguard_tmp_probe/bad.go` (создать каталог и удалить в `trap`) с `package archguard_tmp_probe` и `import _ "github.com/madnikulin50/lowcode/server/compose/types"` → правило блокирует, в отчёте `file` = этот путь, `targetKey` = путь импорта, `hint` непустой.
2. **`go-rest-no-store-import` + защита от маскировки в существующем «грязном» файле**:
   - Новый файл `server/system/rest/arch_probe_tmp.go` с импортом `store` → блокируется `go-rest-no-store-import` (`exit 1`).
   - **Проверка «нового нарушения в уже baseline-нутом файле»**: берём существующий `server/anomaly/rest/rule.go` (уже есть в baseline по импорту `store`), во временную копию? Нет — в самом файле через временный маркер не правим безопасно; вместо правки чужого файла проверяем через **тестовый сценарий `go test ./pkg/archguard`** (там фикстурные копии в `t.TempDir()` покрывают оба случая: добавление нового `import` в существующий baseline-нутый файл и добавление нового вызова `store.Create*` в файл `anomaly/rest/rule.go`, где импорт `store` уже разрешён baseline, но новый `targetKey` вызова `store.NewAnomalyProbeCall` — `go-rest-no-store-calls` ловит!). На реальном дереве демонстрируем CLI-флагом: временный патч через `cp` бэкапа в `mktemp` + `trap 'cp "$bak" server/anomaly/rest/rule.go' EXIT` — безопасно восстанавливает байты исходного файла даже при Ctrl-C. Добавляем в файл строку вызова в существующей функции (или тестовый файл-обёртку не подходит, т.к. `*_test.go` исключён — добавляем новую экспортируемую функцию `func ArchProbeTmp(ctx context.Context) error { _, err := store.LookupAnomalyRuleByID(ctx, anomalyService.DefaultStore, 999999999); return err }` в конец `rule.go` — компиляция этого пакета даже не нужна для AST-правила, но функция синтаксически валидна) → проверка падает именно на `go-rest-no-store-calls` (новый вызов `store.LookupAnomalyRuleByID` с новой кратностью в этом файле!), хотя импорт `store` в этом файле числится в baseline! Восстановление проверяется `cmp "$bak" file`.
3. **`secret-crypto-only` (без baseline, срабатывает даже в `*_test.go` и `*.gen.go`)**: временный файл `server/compose/service/arch_crypto_probe_test.go` с импортом `"crypto/aes"` → блокируется (`go test`-проверка и CLI `--mode full` оба дают `exit 1` на этот файл). Файл удаляется `trap`.
4. **`mutating-tool` (`disallowBaseline`)**: временный файл `server/compose/service/arch_mut_probe.go` с литералом `chat.ToolDef{Name: "delete_arch_probe", Handler: ...}` без `Mutating: true` → блокируется. Дополнительно проверяем защиту baseline: попытка `archguard --update-baseline` (с `CI=` явно очищенным в локальном тесте!) **отказывается перезаписывать** существующий baseline (`exit 1`, `cmp` baseline до и после показывает, что файл не изменился!).
5. **`mcp-tool-annotations` + `mcp-readonly-annotation-truth`**: временный файл в `server/compose/mcp/handlers/` с `mcp.NewTool("create_arch_probe", mcp.WithDescription("x"))` → `mcp-tool-annotations` даёт новое нарушение (вне baseline). А вариант с `mcp.WithReadOnlyHintAnnotation(true)` на имени `"delete_arch_probe"` → даёт `mcp-readonly-annotation-truth` с `NeverBaseline` (не гасится baseline).
6. **`vue-sfc-ban`**: временный файл `client3/web/compose/src/views/ArchProbeTmp.vue` с `<template><div><b-button>Ok</b-button></div></template><script setup></script>` и закомментированным `<!-- <b-input/> -->` → блокируется **ровно одна** находка по `tag:b-button` (`baselined == false`), комментированный `b-input` **не** порождает находку. И проверка кратности: во временную копию существующего `client3/web/compose/src/views/Namespace/Edit.vue` (с бэкапом и `cmp` восстановления в `trap`) добавить второй/третий `<b-button>` — кратность в `Edit.vue` превышает baseline → новый `<b-button>` блокируется, хотя файл уже в baseline!
7. **`i18n-key-parity` и `i18n-no-dollar-brace`**: временный ключ `archProbeTmpKey: "Проверка"` добавляется в существующий `locale/ru/corteza-webapp-compose/general.yaml` (бэкап + `trap` восстановление!) — даже если файл уже содержит старые расхождения ключей в baseline, **новый ключ** даёт `i18n-key-parity` `missing-in-en:...` (`exit 1`). Замена временного значения на строку с `${recordID}` в кавычках — даёт `i18n-no-dollar-brace` с точным `line`. А комментарий `# пример ${recordID}` в yaml — **не** даёт срабатывания.
8. **`codegen-gen-file-registry`**: временный файл `server/compose/types/arch_probe.gen.go` → блокируется с указанием принципа III (`disallowBaseline` — в baseline не записывается).
9. **`tracked-secret-files`**: временный файл `.env` с содержимым `DUMMY=1` (тестовый литерал, не секрет) — проверяется механизм `tracked-secret-files`: в не-git папке или в git через `git add --intent-to-add`? Чтобы не трогать индекс git пользователя (`git add` меняет staging!), тест правила `tracked-secret-files` выполняется в **временной копии с `git init` и `git add`** внутри `t.TempDir()` (автоматический интеграционный тест) — в quickstart не трогаем staging основного репозитория вообще! Проверяем лишь, что на текущем дереве стартовые 5 исторических `.env` числятся в baseline (`grep -c 'tracked-secret-file' scripts/arch-guard-baseline.txt` = 5) и отсутствуют среди `newBlocking`.
10. **`rbac-route-policy`**:
    - Прогон `cd server && go test -count=1 -run '^TestArchRoutePolicy$' ./app` на текущем дереве — зелёный (`ok`).
    - Негативный тест на фикстурном наборе `ObservedRoute` в автотестах (`pkg/archguard`) проверяет:
      (а) маршрут с политикой `rbac` без `HttpTokenValidator` в цепочке middleware → `private-policy-without-token-mw` (`NeverBaseline`) — не гасится baseline;
      (б) маршрут `public` в манифесте, но с `HttpTokenValidator` → `public-policy-with-token-mw`;
      (в) `accessRef: "CanNonexistentMethod123"` → `unknown-access-ref:...` (`NeverBaseline`);
      (г) новый маршрут вне `route-policies.yaml` и вне baseline → `unclassified`.
    - И живой тест влияния изменения `router.go` на реальный роутер (в изолированной копии/через фикстурный тест — чтобы не трогать `router.go` основного дерева вручную): автоматический сценарий в `server/app/arch_routes_test.go` не мутирует `router.go`, а проверяет синтетические/фикстурные маршруты; проверка «если hand-written `Mount*Routes` вынести за пределы защищённой группы, `HasTokenValidator` станет false» выполняется автоматическим тестом на фикстурном `chi.Router` в `pkg/archguard` или в тесте хелпера обхода (функция сбора `[]ObservedRoute` с `chi.Walk` выносится в экспортируемую или общую тестовую функцию и тестируется на маленьком chi-роутере с двумя группами — с `r.Use` и без: хелпер обязан верно определить `HasTokenValidator` в обеих группах! Это проверяет сам детектор middleware без риска править `router.go`).

## 4. Baseline: ratchet, мёртвые записи и детерминизм (SC-005, FR-012, US2)

Выполняется в изолированной копии файлов или на копии baseline в `/tmp` (через `--baseline /tmp/arch-bl.txt --config <копия конфига>`), не трогая основной `scripts/arch-guard-baseline.txt`:

1. **Детерминизм записи**: две копии baseline пересчитываются командой `--update-baseline` (при `env -u CI -u GITHUB_ACTIONS`) на одном дереве с `--workers 1` и `--workers 8` — файлы побайтово одинаковы (`cmp file1 file2` → 0), и повторный прогон не меняет их (`git diff --no-index` пустой).
2. **Детерминизм JSON/SARIF**: два обычных прогона (`--mode full`) с разным `--workers` дают побайтово идентичные файлы `--json` и `--sarif` (`cmp`).
3. **Запрет `--update-baseline` в CI**:
   ```bash
   CI=true /tmp/archguard-bin --root . --update-baseline ; echo "rc=$?"   # ожидаем rc=2, файл baseline не изменён
   GITHUB_ACTIONS=true /tmp/archguard-bin --root . --update-baseline ; echo "rc=$?" # rc=2
   ```
   И запрет сочетаний: `--update-baseline --rule vue-sfc-ban` → `rc=2`; `--update-baseline --json /tmp/x.json` → `rc=2`.
4. **Мёртвые записи (`staleBaseline`)**: в копии baseline удаляют один существующий запрещённый импорт из тестового дерева (на фикстуре `pkg/archguard/testdata/...`) или удаляют одну строку-ключ из копии дерева → обычный прогон `--mode full` показывает `staleBaseline` > 0 (warning, `exit` остаётся `0` без `--strict`, и становится `1` с `--strict`), а `--update-baseline` удаляет эту мёртвую строку и печатает `removedKeys` ≥ 1.
5. **Осиротевший `ruleID` и битый baseline**:
   - Строка с несуществующим `no-such-rule-id-xyz` → `warnings` содержит `unknown-baseline-rule` (не `exit 2`!), `--update-baseline` удаляет её.
   - Строка с 3 полями вместо 4, лидирующим нулём в `count` (`01`), дублем ключа или маркером `<<<<<<< HEAD` → каждый случай даёт `exit 2` с `archguard: baseline error:` и не перезаписывает файл.
6. **`--mode changed` и `outside-diff`**: на фикстурном временном git-репозитории (созданном в `/tmp` через `git init`, commit базовой версии с baseline, затем правка без обновления baseline) в режиме `--mode changed` проверяются только находки в изменённых файлах: нарушение, добавленное в **неизменённый** файл, имеет `status == "outside-diff"`, `inDiff == false` и не влияет на `exit` (`0`), но присутствует в JSON и видно в консольной секции `[OUTSIDE-DIFF]`; в режиме `--mode ci` тот же случай блокируется (`exit 1`). Настоящий `go test ./pkg/archguard` покрывает этот сценарий автоматически без ручного `git init` вне `t.TempDir()`.

## 5. Защита рабочего дерева при `codegen-drift` (SC-007, принцип III)

Выполняется в **полной временной копии** дерева (не в основном рабочем каталоге!):

```bash
TMP=$(mktemp -d /tmp/arch-codegen-test.XXXXXX)
trap 'rm -rf "$TMP"' EXIT
# Копируем git-файлы во временный каталог; зависимости берём из module cache хоста
# (vendor больше не в git — при холодном кэше один раз с сетью: (cd server && go mod download)):
git archive HEAD | tar -x -C "$TMP"
export GOPROXY=off
# Переносим в копию собранный бинарь и собранный каталог architecture/ + новые пакеты движка при необходимости
# (в реальном сценарии после реализации фича уже в дереве — на приёмке после коммита или копированием untracked):
cp -r architecture "$TMP/" 2>/dev/null || true
cp -r scripts/arch-guard* "$TMP/scripts/" 2>/dev/null || true
cp -r server/pkg/archguard "$TMP/server/pkg/" 2>/dev/null || true
cp -r server/cmd/archguard "$TMP/server/cmd/" 2>/dev/null || true

cd "$TMP"
git init -q . && git add -A >/dev/null 2>&1 && git -c user.email=t@t -c user.name=t commit -qm base
# Вносим НЕЗАКОММИЧЕННЫЕ правки, которые make codegen.check в рабочем дереве бы перезаписал:
printf '\n// user uncommitted edit\n' >> server/compose/types/namespace.go
echo "untracked" > server/untracked_probe.txt
git status --porcelain > /tmp/before-drift.status
sha_before=$(sha256sum server/compose/types/namespace.go | cut -d' ' -f1)

go run -C "$TMP/server" ./cmd/archguard --root "$TMP" --rule codegen-drift > /tmp/drift.out 2>&1 || true
# (либо вызов скрипта: scripts/arch-guard.sh --rule codegen-drift)

sha_after=$(sha256sum server/compose/types/namespace.go | cut -d' ' -f1)
git status --porcelain > /tmp/after-drift.status
test "$sha_before" = "$sha_after" && diff -u /tmp/before-drift.status /tmp/after-drift.status
echo "working tree untouched: rc=$?"
```
**Ожидаемый результат**: sha256 изменённого пользователем файла до и после прогона совпадает, вывод `git status --porcelain` внутри временной копии до и после **полностью идентичен** (`diff` пустой — даже каталог `server/codegen/.gengo-tmp` в оригинале не создавался и untracked-файлы не добавились); результат дрейфа корректно показывается в отчёте (при наличии незакоммиченной правки в сгенерированном файле — `drift:modified`, при правке не-сгенерированного `namespace.go` — нарушений от неё нет, либо честный список реальных diff в сгенерированных файлах).
Дополнительно проверяется, что `~/go/bin` (`ls -la ~/go/bin` по mtime или `stat`) не получил перезаписанного `corteza-json-tpl-exec` от нашего прогона (бинарь собирается во временный `GOPATH` копии).

## 6. Проверка в `verify-ai.sh`, `Makefile` и `go test` (US3, принцип II)

```bash
# 1) Штатный go test пакета движка и доменных контрактов:
cd server
go test -race -count=1 ./pkg/archguard
go test -count=1 -run '^TestArch' ./app ./compose/service ./automation/service
go test -count=1 ./pkg/secrets
cd ..

# 2) Штатные цели Makefile:
make arch.rules
make arch.check.ci

# 3) Общий гейт verify-ai.sh (режим changed и ci) и его справка:
./scripts/verify-ai.sh --help | grep -i "arch"
./scripts/verify-ai.sh --changed
./scripts/verify-ai.sh --hygiene    # не запускает арх-правила — exit 0, если гигиена чистая
```

**Ожидаемый результат**:
- `go test -race` зелёный (нет гонок данных);
- `verify-ai.sh --help` содержит актуальные строки описания арх-гейта (не обрезан старым диапазоном `sed '3,27p'` — строка `SKIP_ARCH_GUARD=1` и `arch-guard-baseline.txt` видна в выводе);
- `verify-ai.sh --hygiene` **не** выводит секцию `==> Arch` (режим `hygiene` оставлен чисто гигиеническим);
- при наличии временного нарушения в новом `.vue` или `.go` файле в рабочем дереве (с гарантированным удалением через `trap`):
  - `./scripts/verify-ai.sh --changed` падает с итоговым кодом `1`, в его выводе есть `==> Arch` и строка `[FAIL] arch-guard: найдены новые архитектурные нарушения`, а список нарушений напечатан до конца;
  - `SKIP_ARCH_GUARD=1 ./scripts/verify-ai.sh --changed` локально пропускает арх-гейт с пояснением `[--]` и не падает по архитектуре;
  - `CI=true SKIP_ARCH_GUARD=1 ./scripts/arch-guard.sh --mode changed` **не** пропускает проверку из-за `SKIP_ARCH_GUARD` (wrapper/бинарь сами этот флаг вообще не читают — `SKIP_ARCH_GUARD` читается только в `verify-ai.sh`, поэтому при прямом вызове `arch-guard.sh` или в CI с `CI=true` нарушение по-прежнему падает! Проверяем именно это — надёжнее, чем просто проверка env внутри бинаря).
- Валидация изменённого workflow YAML:
  ```bash
  python3 -c "import yaml; yaml.safe_load(open('.github/workflows/ai-guard.yml')); print('ai-guard.yml YAML OK')"
  ```

## 7. Проверка переносимого профиля агентов (`architecture/agent-profile/arch-guard.yaml`) и `--external-root`

Проверяется автоматическим тестом `pkg/archguard` (`TestArchAgentProfilePortable`) и вручную на временном каталоге (не требует соседних реальных репозиториев `pnp-*`):

1. Создаётся изолированный временный каталог `AG=/tmp/arch-agent-standalone-...` (вне монорепы):
   - `go.mod` с `module github.com/madnikulin50/pnp-demo` и `go 1.24` (без `vendor` — движок для статики vendor не требует);
   - `main.go` с пустым импортом `fmt` — чистый модуль;
   - копируется `architecture/agent-profile/arch-guard.yaml` в `AG/arch-guard.yaml` (если профиль ссылается на `includes` — каталог профиля копируется целиком внутрь `AG`, сохраняя относительную структуру, но **без** каких-либо путей к монорепе; `arch-guard.yaml` профиля спроектирован либо самодостаточным одним файлом без `includes`, либо с локальными `includes` внутри своего каталога — в `quickstart` проверяем копирование всего каталога `agent-profile/` целиком, это строже и проще).
2. Запуск из каталога `AG`:
   - `/tmp/archguard-bin --root "$AG" --config "$AG/arch-guard.yaml" --baseline "$AG/baseline.txt" --mode full` → `exit 0` (при пустом стартовом baseline профиля; если профиль содержит стартовый baseline для шаблонных правил — используется его путь по умолчанию внутри `AG` и он копируется вместе с профилем).
3. Мутации фикстурного агента (по очереди — каждая отдельно даёт `exit 1` с понятным ID правила):
   - добавить в `main.go` импорт `"github.com/madnikulin50/lowcode/server/pkg/secrets"` → блокируется правилом изоляции агента от сервера (даже без скачивания этого модуля и без наличия соседней монорепы на диске!);
   - дописать в `go.mod` строку `replace github.com/madnikulin50/pnp-agent-sdk => ../pnp-agent-sdk` → блокируется правилом запрета `replace` в закоммиченном `go.mod` (норма свежего `AGENTS.md` «Репозитории агентов»);
   - добавить импорт `"github.com/madnikulin50/pnp-backup/internal/agent"` (чужой внутренний модуль агента) → блокируется правилом запрета импорта чужих `pnp-*` модулей (кроме `pnp-agent-sdk` и явно разрешённых в конфиге).
4. Проверка `--external-root` без записи в baseline монорепы:
   - При вызове из монорепы с `--external-root "$AG"` и мутацией в `$AG` — находки по файлам `$AG` имеют в JSON `"external": true` и `externalRoot`, процесс возвращает `1`, а `git diff scripts/arch-guard-baseline.txt` пустой; попытка добавить к этому `--update-baseline` возвращает `2`.

## 8. Проверка синхронизации документации и отсутствия побочек (принципы I, III, VIII)

- Все новые `.md` в `specs/007-architecture-guard/` и `docs/arch-guard.md` написаны на русском языке (идентификаторы/команды/код — английские).
- `AGENTS.md` содержит актуальное описание арх-контроля и команд `make arch.*` и исправленные точечные строки про `Mutating` (не содержит ложного утверждения о несуществующем `AllChatToolDefs()`/`chat_tools.go` в затронутом абзаце, при этом чужие параллельные правки путей `pnp-*` в `AGENTS.md` **сохранены нетронутыми** — проверяется визуально по `git diff AGENTS.md` / `git log`).
- `.specify/memory/constitution.md` **не изменён** (`git diff .specify/memory/constitution.md` пусто).
- `server/go.mod`, `server/go.sum` и `package.json` клиентских пакетов **не изменены** (нет новых зависимостей; `server/vendor` с 2026-12 не отслеживается в git).
- Проверка `git status` на предмет случайно сгенерированных файлов после всех прогонов: не осталось временных `*.tmp`, каталогов `server/codegen/.gengo-tmp` в основном дереве, новых `.env` или `.gen.go` пробников в репозитории.

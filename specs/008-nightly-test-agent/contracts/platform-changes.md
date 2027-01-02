# Contract: точечные изменения в монорепе `lowcode` и порядок git-работы

Область правок в `lowcode` строго ограничена четырьмя группами, описанными ниже. Всё остальное — внешний репозиторий `pnp-testguard`. Изменения не требуют codegen, не меняют схему БД платформы, не трогают `server/vendor` и не трогают `client3`.

## 1. Проверенное текущее состояние git `lowcode` (на момент планирования 2026-12-19)

- Локальная ветка `main` содержит коммиты выноса агентов в отдельные репозитории (`c9b31c556 Remove agents from the monorepo`, `d71cb6b37 Update docs for external agent repositories`, `cda8bb158 …`) и дополнительный коммит `0e5aa522b Point to IDE debugging configs in agent repositories` — на `2026-12-20` опережает `origin/main` на **5 коммитов** (в момент реализации перепроверить `git rev-parse main` и `git rev-list --count origin/main..main`). Tracked рабочее дерево чистое (untracked — только папки спецификаций параллельных сессий `specs/007-*`…`011-*`, включая нашу `specs/008-nightly-test-agent/`). `AGENTS.md` уже содержит раздел «Репозитории агентов (specs/006-agents-external-repos…)» (около строки 97) с таблицей 13 репозиториев и правилом модулей `github.com/madnikulin50/pnp-*`.
- Из-за того, что локальный `main` уже впереди `origin/main` на коммиты удаления `agents/`, **нельзя** базировать ветку фичи на устаревшем `origin/main` (там `agents/` ещё есть, и `AGENTS.md` конфликтует): базовый ref для нашей ветки — **текущий локальный `main` HEAD** (проверить `git rev-parse main` и `git status` в момент начала реализации; если другие агенты сделают новые коммиты — взять свежий чистый `main` HEAD).
- Правило безопасности рабочего дерева пользователя: мы **не** переключаем ветку в основном рабочем каталоге `/home/maxim/work/lowcode` и не трогаем untracked папки чужих спек. Для серверных правок `lowcode` создаём **отдельный `git worktree`** на новой ветке от текущего `main`:
  - Перед `git worktree add` (это git-mutating операция, создающая ветку и метаданные в репо пользователя — по правилу подтверждения рискованных/внешних действий убедиться, что пользователь дал добро на начало реализации; сама постановка плана сейчас веток не создаёт!):
    `git worktree add /home/maxim/work/lowcode-testguard-worktree -b 008-nightly-test-agent main` (проверить, что ветка `008-nightly-test-agent` ещё не существует: `git branch --list 008-nightly-test-agent` — если существует, выбрать свободное имя по согласованию, не перезаписывать чужую ветку!).
  - Все правки кода/тестов `lowcode` и `AGENTS.md` выполняются **внутри** `/home/maxim/work/lowcode-testguard-worktree` и коммитятся туда отдельными аккуратными коммитами (или остаются в рабочем дереве worktree для ревью пользователем — вопрос коммита по политике пользователя; в плане и задачах указываем проверки, коммит не выполняем без явного разрешения пользователя — разработчик/агент проверяет зелёные тесты и оставляет `git status` чистым по смыслу, сообщая пользователю список изменённых файлов; коммиты `specs/008-*` артефактов тоже не делаем без просьбы!).
  - При обновлении `AGENTS.md` в этом worktree (базированном на свежем `main`, включающем коммит 006 с таблицей репо) мы просто редактируем актуальный файл worktree — он уже содержит раздел 006! Никакой конфликтной перезаписи файла из кэша старого `AGENTS.md` не будет: читать `AGENTS.md` в worktree заново прямо перед `Edit`.

## 2. Изменение 1 — потолок `max_output_tokens` structured вызовов AI-шлюза

**Файл**: `server/compose/rest/ai_responses.go` (сейчас строки 226–232 — перед правкой открыть свежие строки блока расчёта `outputCap` внутри `if schemaRaw := aiResponsesSchema(&req); schemaRaw != "" {`).

Сейчас там:
```go
outputCap := int64(4096)
if strings.HasPrefix(req.Text.Format.Name, "inzh_three_composer") {
    outputCap = 8192
}
if req.MaxOutputTokens > 0 && req.MaxOutputTokens < outputCap {
    outputCap = req.MaxOutputTokens
}
```
Заменить вычисление вызовом чистой функции `outputCap := aiResponsesOutputCap(req)` (размещается в том же файле рядом с `aiResponsesRequest` или рядом с `aiResponsesHandler`, пакет `rest`). Общий потолок вынести в константу рядом (unexported):

```go
const aiResponsesExtendedOutputCap int64 = 12288

func aiResponsesOutputCap(req *aiResponsesRequest) int64 {
    if req == nil {
        return 4096
    }
    base := int64(4096)
    if strings.HasPrefix(req.Text.Format.Name, "inzh_three_composer") {
        base = 8192
    }
    if req.MaxOutputTokens <= 0 {
        return base
    }
    // Existing inzh_* callers (PTO) send large max_output_tokens (e.g. 64000)
    // relying on the server-side role caps; keep that behaviour unchanged.
    if strings.HasPrefix(req.Text.Format.Name, "inzh_") {
        return min(req.MaxOutputTokens, base)
    }
    return min(req.MaxOutputTokens, aiResponsesExtendedOutputCap)
}
```
(Встроенная `min` для `int64` доступна с Go 1.21; `server/go.mod` требует Go `1.26.0` — компилируется. Комментарии в коде — по языку файла, минимальные и по делу; смысл правки фиксируется также в `AGENTS.md`.)

**Тест**: новый файл `server/compose/rest/ai_responses_test.go` (пакет `rest`, только stdlib `testing` — не запускает HTTP сервер, не трогает глобальный `aiResponsesSem` и пул, не читает env!). Табличные кейсы `t.Run`:
- `nil` req → `4096`.
- generic (`name: "testguard_unit_file"`): `MaxOutputTokens: 0` → `4096`; `-1` → `4096`; `1024` → `1024`; `4096` → `4096`; `8192` → `8192`; `12288` → `12288`; `64000` → `12288`; `1000000` → `12288`; пустое `name` (`""`) + `8192` → `8192` (не `inzh_`).
- legacy ПТО (сохранение прежних потолков!):
  - `name: "inzh_three_reader"`, `MaxOutputTokens: 64000` → `4096`;
  - `name: "inzh_three_reviewer"`, `MaxOutputTokens: 64000` → `4096`;
  - `name: "inzh_missing_references"` (другой `inzh_` формат), `MaxOutputTokens: 64000` → `4096`;
  - `name: "inzh_three_composer"`, `MaxOutputTokens: 64000` → `8192`;
  - `name: "inzh_three_composer"`, `MaxOutputTokens: 6000` → `6000` (понижение сохраняется);
  - `name: "inzh_three_reader"`, `MaxOutputTokens: 0` → `4096`;
  - `name: "inzh_three_composer"`, `MaxOutputTokens: 0` → `8192`;
  - `name: "inzh"` (ровно короткий префикс без `_`? `"inzh"` не начинается с `"inzh_"` — считается generic: `inzh` + 64000 → `12288` — укажем тест, чтобы документировать точную семантику префикса `inzh_`).

Проверка отсутствия регресса ПТО: отдельно проверяем, что `inzh_three_reader` с `MaxOutputTokens: 8192` даёт `4096` (раньше код давал 4096 — совпадает 100% со старым поведением). Вообще для всех входов с `inzh_` старое выражение давало `base`, если `MaxOutputTokens > base`, и `MaxOutputTokens`, если `0 < MaxOutputTokens < base`, и `base` при `<=0` — наша функция даёт **побайтово то же значение** для каждого возможного `MaxOutputTokens` (доказать можно даже property-тестом в `ai_responses_test.go` циклом по `v` в диапазоне `-100..70000` с шагом 137 на трёх форматах (`inzh_three_reader`, `inzh_three_composer`, `inzh_other`) сравнивая с эталонной старой формулой записанной прямо в тесте как `legacyRef`! 510 итераций мгновенно доказывают полную эквивалентность для всех `inzh_*`!). Включить этот property-цикл в тест — сильное доказательство обратной совместимости!

## 3. Изменение 2 — поля `maxPromptBytes` и `numCtx` в `ServerStatus` пула LLM

**Файлы**:
- `server/pkg/llmpool/types.go` — структура `ServerStatus` (около строк 143–156; найти `type ServerStatus struct`). Прочитать её точные существующие поля и теги. Добавить два экспортируемых поля с JSON тегами **без** `omitempty`:
  - `MaxPromptBytes int `json:"maxPromptBytes"`` (тип `int` — совпадает с `ServerSnapshot.MaxPromptBytes` в `types.go:82`);
  - `NumCtx int `json:"numCtx"`` (тип `int` — совпадает с `ServerSnapshot.NumCtx` в `types.go:83`).
  Размещаем рядом с `InFlight`/`MaxInFlight` (по смыслу лимитов сервера), не меняя ни порядок, ни типы существующих полей.
- `server/pkg/llmpool/pool.go` — метод `Status()` (около строк 211–247, который собирает `[]ServerStatus` из snapshot серверов): при заполнении `ServerStatus` из `ServerSnapshot` добавить копирование `MaxPromptBytes: s.MaxPromptBytes` и `NumCtx: s.NumCtx` (точное имя переменной цикла `s`/`srv` сверить по коду `pool.go` — внутри `Status()` читается `p.snap.Load()` или текущий snapshot — аккуратно использовать то же значение snapshot сервера, из которого берутся `InFlight`/`MaxInFlight`, чтобы поля относились к одному и тому же серверу!). Если `Status()` строит список из `snap.Servers` и индексирует по `server.Handle` — добавить поля в тот же литерал структуры `ServerStatus{...}`.
- **Тест**: в существующем `server/pkg/llmpool/pool_test.go` (или новом `server/pkg/llmpool/status_fields_test.go` в пакете `llmpool`, чтобы не трогать большие чужие тесты — **лучше новый маленький файл `server/pkg/llmpool/status_fields_test.go`**, меньше риска коллизий с параллельными правками!). Написать тест, который создаёт `Pool`/`New…` (по образцу существующих тестов в `pool_test.go` — открыть начало `pool_test.go` и использовать тот же конструктор/способ подмены snapshot, что используется в существующих unit-тестах пакета: например `pool_test.go:151` устанавливает `snap.Servers[0].MaxPromptBytes = 100 * 1024` — найти в `pool_test.go` хелпер создания тестового пула и установить `MaxPromptBytes = 123456` и `NumCtx = 45056` у тестового сервера snapshot, вызвать `p.Status()`, проверить:
  - в `st.Servers[0]` поля `MaxPromptBytes == 123456` и `NumCtx == 45056`;
  - `json.Marshal(st.Servers[0])` → `json.Unmarshal` в `map[string]any` — ключи `"maxPromptBytes"` и `"numCtx"` **присутствуют** со значениями `float64(123456)` и `float64(45056)`; и отдельный кейс с `MaxPromptBytes: 0, NumCtx: 0` — ключи всё равно **присутствуют** (`0`), что и позволяет внешнему агенту отличить новый сервер от старого без этих полей!).

## 4. Изменение 3 — регистрация сервиса `testguard` в `service.call` и настройка таймаута узла

**Файлы и правки**:

1. `server/compose/rest/rulechain_agent_nodes.go`:
   - В `agentNodeTypes()` у узла `Type: "service.call"` заменить `nf("service", "enum", "Service", req, opts("cmdb", "backup", "invest"))` на `opts("cmdb", "backup", "invest", "testguard")`.
   - В том же `ConfigFields` `service.call` после `nf("async", ...)` (или рядом с `url`) добавить необязательное поле конфигурации таймаута узла: `nf("timeoutSec", "number", "Timeout seconds", help("HTTP timeout to the agent, default 30s (max 600s)"))` — проверить сигнатуру конструктора `nf` и варианты аргументов `req`/`tmpl`/`help(...)` в этом файле (`nf(name, type, label string, flags ...interface{})` или конкретная сигнатура — прочитать определение `func nf(` в этом же файле или `rulechain_*.go` и использовать существующий стиль вызова, например `nf("timeoutSec", "number", "Timeout (sec)", def(30), help("…"))` — если `def`/`help` есть в этом файле — используем те же вспомогательные функции, которые уже вызываются строкой выше `nf("async", "bool", "Async job", def(true))`! В строке 21 выше видно `nf("url", "string", "Agent URL override", tmpl, help(...))` — значит `tmpl` и `help(...)` валидны для `nf`; добавляем `nf("timeoutSec", "number", "Timeout sec", def(30))` — сверить, что `def` принимает `int` (вызов `def(true)` показывает интерфейсный параметр — компилируется)).
   - В `fetchLiveAgentNodeTypes()` список `urls := []string{...}` дополнить третьим элементом `strings.TrimRight(envOr("TESTGUARD_AGENT_URL", ""), "/")` — существующий цикл ниже уже делает `if base == "" { continue }`, поэтому при незаданном `TESTGUARD_AGENT_URL` лишних сетевых запросов нет (200 мс timeout клиента опроса тоже остаётся без изменений — пустые URL пропускаются).
2. `server/pkg/rulesgo/component_exec.go`:
   - В `defaultAgentURL(service string)` в `switch strings.ToLower(strings.TrimSpace(service))` добавить ветку:
     `case "testguard": return envOr("TESTGUARD_AGENT_URL", "http://localhost:8110/api")`
   - В структуру `cfg` внутри `Execute` (строки 52–57: поля `Service`, `Operation`, `URL`, `Async`, `Ingest`) добавить поле `TimeoutSec int `json:"timeoutSec"`` и рядом в расчёте клиента (строка 139 сейчас `client := &http.Client{Timeout: 30 * time.Second}`) заменить на:
     `timeout := 30 * time.Second; if cfg.TimeoutSec > 0 && cfg.TimeoutSec <= 600 { timeout = time.Duration(cfg.TimeoutSec) * time.Second }; client := &http.Client{Timeout: timeout}`.
     Поведение по умолчанию (`timeoutSec` отсутствует/0/отрицательный/>600) — **ровно прежние 30 секунд** (обратная совместимость 100% для всех существующих цепочек!). Максимальный потолок 600 с не даёт задать бесконечный таймаут. (В `node.Config` цепочек мы будем передавать `timeoutSec: 120` числом JSON — `json.Unmarshal` в `int` корректно парсит число `120`.)
   - Проверить функцию валидации цепочек `ValidateChain` (`rulesgo` — где валидируются `enum` поля `service` по каталогу и `number` поля): так как мы добавили `"testguard"` в `opts` каталога и зарегистрировали `timeoutSec` в `ConfigFields` каталога `service.call`, проверка `rulesgo.ValidateChain` цепочки с `node.Config { service: "testguard", operation: "run_now", url: "…", timeoutSec: 120 }` обязана пройти без ошибок неизвестного поля/значения enum — написать unit-тест на это!
3. Тесты:
   - `server/pkg/rulesgo/component_exec_test.go` (или новый `component_exec_testguard_test.go` в том же пакете `rulesgo` — новый файл удобнее и изолированнее): тесты через `httptest.NewServer`, возвращающий управляемые ответы, и подмену глобального реестра/исполнителя `r.Get("service.call")` (в `component_exec_test.go:19` есть образец получения `r.Get("service.call")` — прочитать существующий `component_exec_test.go` и использовать тот же способ построения `ChainNode`/`ExecutionContext`):
     - `defaultAgentURL("testguard")` без env → `"http://localhost:8110/api"`; с `t.Setenv("TESTGUARD_AGENT_URL", "http://my-agent:8110/api")` → возвращает env значение (сравнение `strings.TrimRight` — проверить хвост слэша в `defaultAgentURL` — она возвращает строку env как есть; `Execute` делает `strings.TrimRight(base, "/")` в `:79` — безопасно!).
     - Выполнение узла `service.call` с `Config` `{"service":"testguard","operation":"run_now","url": <httptest URL + "/api">, "sourceRecordID": "{{recordID}}", "token": …}` (проверить, что URL в config добавляет `/jobs` в `Execute` — в `component_exec.go:128` `url := base + "/jobs"` — если мы в тесте передаём `cfg.URL = srv.URL + "/api"`, запрос пойдёт на `srv.URL + "/api/jobs"` — мок `httptest` проверяет путь запроса `r.URL.Path == "/api/jobs"`, заголовок `Authorization: Bearer <token>` (когда token передан), и тело JSON содержит наши `operation`, `sourceRecordID` и т.д.).
     - Таймаут по умолчанию остаётся 30 с (проверить без ожидания 30 с нельзя — проверяем функцию расчёта? Вынести маленькую чистую функцию `componentExecTimeout(cfgTimeoutSec int) time.Duration` возвращающую `30*time.Second` или кламп `1..600` сек — вызывать её в `Execute` и в unit-тесте проверить `0→30s`, `-5→30s`, `120→120s`, `600→600s`, `601→30s` — тест за 0.001 с без сна!).
     - Таймаут `timeoutSec: 1` при мок-сервере, задерживающем ответ на 2 с: вызов падает по таймауту примерно за 1 с (тест с реальной паузой ~1 с — допустимо один такой тест, но можно не спать 1 с в unit-тестах используя чистую функцию `componentExecTimeout` — достаточно чистой функции теста и одного контекстного теста через мок `RoundTripper`, который смотрит `req.Context().Deadline()`: фейковый `http.RoundTripper` не используется напрямую, т.к. `http.Client` создаётся внутри `Execute` — оставим тест чистой функции `componentExecTimeout`, он полностью покрывает логику выбора таймаута без сна и сети!).
   - Тест каталога/валидатора цепочки: проверить, что `service.call` допускает `service: "testguard"` и `timeoutSec: 120` (в `compose/rest` или `rulesgo` — по месту существующих тестов `ValidateChain`/`rulechain` catalog: найти тест, проверяющий `agentNodeTypes` или `MountRuleChainAdminRoutes` каталог — добавить маленький тест в новый файл `server/compose/rest/rulechain_testguard_node_test.go` в пакете `rest`, проверяющий, что в `agentNodeTypes()` у `service.call` в опциях `service` присутствует `testguard`, и в `ConfigFields` есть `timeoutSec`, и при подмене `TESTGUARD_AGENT_URL` (через `t.Setenv`) если в коде функция `agentNodeTypes` вызывает `fetchLiveAgentNodeTypes` или она вызывается снаружи — проверить, как вызывается `fetchLiveAgentNodeTypes` в коде `rulechain_admin.go` — функция на 116 строк, прочитать кто её вызывает и сделать unit-тест на неё с локальным `httptest` сервером `/meta`, заданным через `t.Setenv("TESTGUARD_AGENT_URL", srv.URL)`, убедившись, что `fetchLiveAgentNodeTypes()` запросил `<srv.URL>/meta` и включил его `components`! Внимание: `fetchLiveAgentNodeTypes` запрашивает `base + "/meta"` — поэтому если `t.Setenv("TESTGUARD_AGENT_URL", srv.URL)` то мок должен отдавать на пути `/meta`, а в реальном конфиге `TESTGUARD_AGENT_URL` оканчивается на `/api` → `<base>/meta` = `/api/meta` — согласуется идеально!).

## 5. Изменение 5 — исправление `Access.UnmarshalJSON` в `pkg/rbac` (иначе выдача RBAC прав через REST/UI молча превращается в удаление правил)

Это исправление обязательно для нашей фичи: роли `testguard-viewer`/`testguard-operator`/`testguard-config-admin`/`testguard-publisher` и негативные проверки RBAC публикации (`403` до Vault reveal) требуют рабочей штатной выдачи прав через платформу (без SQL правок таблиц RBAC — принцип IV/VII конституции). При чтении кода и последующей эмпирической проверке `go run` на настоящем типе `rbac.Rule` из модуля `server` обнаружен и подтверждён реальный баг сериализации в текущем `lowcode`:

- В `server/pkg/rbac/rule.go` поле объявлено с тегом `json:"access,string"` типом `Access`, а в `server/pkg/rbac/permissions.go` метод `UnmarshalJSON` написан как `switch string(data) { case "allow": *a = Allow; case "deny": *a = Deny; default: *a = Inherit }` (сравнивает сырые байты с строкой **без кавычек**, а `MarshalJSON` пишет `"allow"` **с кавычками**).
- Эмпирический запуск на настоящем типе показал: `json.Unmarshal` тела `{"access":"allow"}` в структуру с полем типа `Rule` вызывает `UnmarshalJSON` с `data =` байтами `"allow"` (с двойными кавычками) → попадает в `default` → возвращает `Access = Inherit` (`-1`) и `err = nil`! Даже `json.Marshal` → `json.Unmarshal` round-trip даёт `allow` → `inherit` (строка маршала `{"access":"allow"}` проверена запуском).
- Последствие в платформе: штатный REST `PATCH /system/permissions/{roleID}/rules` (`server/system/rest/permissions.go:62-68` → `ctrl.ac.Grant`) с JSON, который формирует клиент платформы (`client3/web/admin/src/mixins/permissionHelpers.js:82` передаёт `access: 'allow'`, `client3/lib/js/src/api-clients/system.ts:4086` `cfg.data = { rules }` PATCH-ом) и форма `PermissionsUpdate.Fill` (`request/permissions.go:332-333` единственный путь разбора `Rules` — `json.NewDecoder(req.Body).Decode(r)`), декодирует каждое правило как `Inherit`. А `Inherit` в `pkg/rbac` — это маркер **удаления** правила (`CloneRulesByRoleID` в `service.go:500-506` ставит `rule.Access = Inherit`, комментарий `// Make sure to remove existing rules`; `merge` в `ruleset_utils.go` ставит `Access` и `dirty`). То есть выдача права `allow` через REST/UI сейчас **молча сбрасывает существующее правило вместо выдачи**! Поэтому никаких скриптов выдачи RBAC до этого серверного фикса запускать нельзя, а выдача RBAC в обход сервера SQL-запросами в БД платформы нами запрещена.

**Точная правка**:
- Файл `server/pkg/rbac/permissions.go` — добавить импорты stdlib `fmt`, `strconv`, `strings` (сейчас у файла импортов нет — `go.mod`/`go.sum`/`vendor` не меняются!) и заменить тело `func (a *Access) UnmarshalJSON(data []byte) error` на следующее (логика и round-trip проверены эмпирическим запуском `go run` перед записью этого контракта: `{"access":"allow"}` → `1` Allow, `"deny"` → `0` Deny, `"inherit"` → `-1` Inherit, `"bogus"`/`"yes"` → ошибка `err != nil`, round-trip `json.Marshal` → `json.Unmarshal` даёт `Allow`):

```go
func (a *Access) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		unq, err := strconv.Unquote(s)
		if err != nil {
			return fmt.Errorf("invalid access string: %w", err)
		}
		s = unq
	}
	switch s {
	case "allow", "1":
		*a = Allow
	case "deny", "0":
		*a = Deny
	case "inherit":
		*a = Inherit
	default:
		return fmt.Errorf("invalid access value: %q", string(data))
	}
	return nil
}
```

  (Тег `json:"access,string"` в `rule.go` остаётся **неизменным** — с нашим `strconv.Unquote` поведение проверено: `,string` передаёт в `UnmarshalJSON` закавыченную строку `"allow"`, которую `Unquote` превращает в `allow`; а если в будущем тег уберут — `data` уже будет закавыченной строкой JSON, `Unquote` тоже корректно снимет кавычки; для нестрокового `"1"`/`"0"` после `,string` `data` равен `1`/`0` без кавычек — тоже покрыто!). Возврат `error` на неизвестное значение вместо молчаливого `Inherit` — важная защита от тихого удаления прав при опечатке. Поведение явного `{"access":"inherit"}` (штатное удаление правила через `PermissionsUpdate`) сохранено полностью. Существующие тесты `pkg/rbac` не ожидают молчаливый `Inherit` от строк (проверено grep `ruleset_utils_test.go` — там только имена ключей map).

- Новый тест `server/pkg/rbac/access_json_test.go` (пакет `rbac`, только stdlib `encoding/json`, `strings`, `testing`):
  1. `TestAccessUnmarshalJSON` — табличные случаи через настоящий тип `Rule` (`json.Unmarshal` в `Rule`): `{"access":"allow"}` → `Allow`, `{"access":"deny"}` → `Deny`, `{"access":"inherit"}` → `Inherit`, `{"access":1}` → `Allow` и `{"access":0}` → `Deny` (проверено эмпирическим прогоном: при `,string` `UnmarshalJSON` получает `1`/`0` без кавычек). Невалидные `{"access":"yes"}`, `{"access":""}`, `{"access":true}`, `{"access":"{}"}` → `err != nil`.
  2. `TestRuleAccessJSONRoundTrip` — цикл по `Allow`, `Deny`, `Inherit`: `json.Marshal(Rule{RoleID: 7, Resource: "corteza::compose:record/1/2/*", Operation: "update", Access: a})` → сериализованная строка содержит `"access":"allow"` (для Allow, без двойных кавычек!) → `json.Unmarshal` обратно в `Rule` → `got.Access == a` и `err == nil`.
  3. `TestPermissionsUpdateJSONDecode` — декодируется структура формы REST запроса `{ Rules rbac.RuleSet `json:"rules"` }` из тела `{"rules":[{"resource":"corteza::compose:record/123/456/*","operation":"update","access":"allow"},{"resource":"corteza::compose:module/123/456","operation":"record.create","access":"allow"}]}` — оба `r.Access == Allow` (доказывает, что теперь `PATCH /system/permissions/{roleID}/rules` реально выдаёт `allow`, а не удаляет правила!). И тест, что явная передача `access:"inherit"` по-прежнему даёт `Inherit` (механизм удаления правила не сломан).
  4. Проверка, что существующие тесты пакета `go test ./pkg/rbac/...` проходят.

---

## 6. Изменение 4 — обновление `AGENTS.md` (принцип VIII) и согласованность конституции

Выполняется **в том же worktree и том же изменении `lowcode`**, что правки сервера (принцип VIII: обновление `AGENTS.md` вместе с изменением поведения). Перед редактированием прочитать текущий `AGENTS.md` в worktree заново и делать точечные замены `Edit` по точным строкам:

1. Раздел «Tech stack» (строка 5):
   - Было: `- **Default model**: \`deepseek-v2\` (set in \`server/compose/service/chat.go\`)`
   - Заменить на проверенную фактическую строку: `- **Default model**: \`qwen3:8b\` (role \`compose.chat\` → env \`CHAT_MODEL\` → \`qwen3:8b\`, resolved in \`server/pkg/chat/settings.go\`; pooled/schema clients require literal model names from the pool, not role aliases)`. Проверить `server/compose/service/chat.go` наличие отдельного переопределения модели при инициализации чата перед записью: grep `deepseek` по `server/compose/service` ранее не нашёл `deepseek` (`deepseek` остался только в `client_test.go` и `ai_settings_test.go` — значит код сервиса чата действительно не ставит `deepseek-v2`); чтобы быть на 100% честными, в задаче открыть строки `ResolveModel`/инициализации модели в `server/compose/service/chat.go` и указать точную ссылку на функцию настроек в скобках (`server/pkg/chat/settings.go`).
   - Строку конституции `.specify/memory/constitution.md:75` («модель по умолчанию `deepseek-v2`») **не редактируем** (поправка конституции — только отдельной командой `speckit-constitution` по решению владельца). В `AGENTS.md` рядом или в разделе LLM pool коротко упомянуть, что фактический дефолт кода `qwen3:8b` (`CHAT_MODEL`), не упоминая конституцию критически.
2. Раздел LLM pool (строка 22, пункт `REST`):
   - Заменить фразу `В POST /compose/ai/responses добавлено поле llm_server, ошибки маппятся в ...` на фактическое:
     `В POST /compose/ai/responses входное поле llm_server НЕ поддерживается (выбор сервера только через пул и model; llm_server возвращается в поле ответа фактическим handle сервера). Для schema-вызовов потолок max_output_tokens вычисляется aiResponsesOutputCap: форматы inzh_* сохраняют прежние потолки (4096; inzh_three_composer — 8192) даже при max_output_tokens=64000 (совместимость с ПТО), остальные format.name могут запрашивать max_output_tokens до 12288 (при <=0 — 4096). Ошибки маппятся в ai_pool_exhausted/model_unavailable (503), model_capability_mismatch/prompt_context_exceeded (400) (при этом предварительная оценка переполнения окна в llmpool также возвращает CapabilityError → model_capability_mismatch с описанием context в message); семафор AI_RESPONSES_CONCURRENCY без явного env масштабируется под сумму MaxInFlight здоровых серверов. GET /compose/ai/status возвращает concurrency, pool (в pool.servers[] включены maxPromptBytes и numCtx — можно считать эффективное окно и бюджет промпта без RBAC на /system/llm/servers) и models.`
   - Добавить упоминание, что `GET /compose/ai/status` теперь включает `maxPromptBytes`/`numCtx` в `pool.servers[]` (уже вставлено в текст выше — не дублировать).
3. Таблица в разделе «Репозитории агентов» (после строки `pnp-compose-faris`):
   - Добавить строку: `| pnp-testguard | новый агент (в монорепе не размещался) | pnp-testguard |` (модуль `github.com/madnikulin50/pnp-testguard` — можно дописать в колонку «Было в монорепе»: `новый внешний агент (без выноса из монорепы)` — честно отражает, что в колонке «Было в монорепе» он новый). И в правило таблицы/текст под таблицей ничего не ломаем.
4. Новый раздел сразу после блока «Репозитории агентов» (перед `## Kafka ingest`):
   `## Ночной тест-агент (pnp-testguard, specs/008-nightly-test-agent)` — краткие ~15–20 буллетов на русском по образцу остальных разделов `AGENTS.md`:
   - Репозиторий `github.com/madnikulin50/pnp-testguard` (Go-модуль `github.com/madnikulin50/pnp-testguard`, порт `:8110`, образ `pnp-testguard`), пространство Compose `/ns/testguard` (10 модулей, стандартные блоки, ресурсные переводы ru/en через штатный Compose REST `PATCH .../translation` (`DefaultResourceTranslation.Upsert` с перезагрузкой `locale.Global()`, неразрушительный для чужих ключей)).
   - Очередь/состояние в PostgreSQL схема `testguard` по `TESTGUARD_PG_DSN` (аренды, `FOR UPDATE SKIP LOCKED`, сессионный advisory leader lock, идемпотентность слотов `schedule_dedup_key`, блокировка «репо+ветка» частичным индексом на `run_scopes`). In-memory fallback запрещён: нет БД → readiness 503. Конфигурация `repositories`/`scopes`/`policies` редактируется только штатным Compose REST; результаты зеркалятся через transactional outbox.
   - Песочница — собственный клиент Docker Engine API на stdlib (unix socket или `DOCKER_HOST` tcp только с TLS), named volumes и tar-потоки (не bind-mount `/tmp` — snap-Docker не видит `/tmp`; `no-new-privileges` по умолчанию off — ломает `exec` на snap-Docker), non-root `10001`, `CapDrop:ALL`, `ReadonlyRootfs`, лимиты `Memory`/`NanoCpus`/`PidsLimit` проверяются `ContainerInspect` и `tg-probe` (проверка отсутствия default route и закрытого egress; `none` или per-attempt `Internal:true` сеть). Снимки подготовленного `/work` — неизменные `work.tar` (снимки строятся с online install только без секретов и `EnableICC:false`, тесты — строго offline без сети и без секретов). Ночные прогоны не делают pull образов: runner-образы заранее собираются/загружаются по `runners/images.lock.json` (без `:latest`). Reaper трогает только ресурсы с label `io.pnp-testguard.managed=true` и истёкшим `ttl`/мёртвой арендой.
   - Цели по умолчанию — публичные `Madnikulin50/lowcode` и `pnp-*` (анонимный git HTTPS работает; GitHub GraphQL на аккаунте ограничен trade-controls — Draft PR через REST `POST /repos/{o}/{r}/pulls`). LLM только через `/compose/ai/responses` schema-вызовы с `model` literal (`structured=true` из `/compose/ai/status`), бюджеты токенов резервируются в PG, при отсутствии/невалидности `usage` — консервативная оценка (`estimated_usage`). Генерация идёт только **после** фазы регрессии существующих тестов всех контуров; порции кандидатов проверяются совместным прогоном контура и сохраняются неизменными `patch_bundles` (проверка `git apply` round-trip побайтово); при отказе бюджета/LLM утренний отчёт о существующих поломках сохраняется.
   - Публикация во внешний git — **никогда** автоматически: только явная операция `publish_patch` с `confirmed=true`, персональным токеном обычного пользователя (`kind=''`, `NormalUser`, не сервисный), проверкой прав через `userClient` (`canUpdateRecord` на записи `scope_results` и `canReadRecord` + `publish_enabled=true` из `values` записи цели `repositories`, прочитанной под `userClient` — без права `canUpdateModule` на схему модуля; `publish_enabled` ставит только роль администратора конфигурации) и reveal Vault его токеном (или явный `bot_env`). Токен никогда не хранится в PG/argv/URL/логах. Коммит через git plumbing (`commit-tree`, сообщение по CONTRIBUTING) в ветку `nightly-tests/…` (запрет `main`/`base` и force-push); при ушедшем `main` по умолчанию `abort` (`base_moved`), явный режим `pin_original` пушит от проверенного исходного `baseCommitSha`. Draft PR — через GitHub REST.
   - Для кнопок `RuleChain` все 5 интерактивных операций агента (`run_now`, `retry_failed`, `cancel_run`, `check_target`, `publish_patch`) — `Sync` через `SyncBackend.Call` (при успехе возвращают Go `string` summary — он verbatim отдаётся в зелёный balloon `RuleChainBase.formatSuccess`; при ошибке возвращают `nil, fmt.Errorf("%s: %s", code, safeMsg)` — SDK `SyncBackend` отдаёт **HTTP 500** `{"error":...}` (`pnp-agent-sdk/http.go:80-84`), `component_exec` передаёт тело через `truncateHTTPBody` ≤500 байт, `engine` ставит `result.Error` и `pageblock/trigger` отдаёт HTTP 200 `{"response":{success:false,error:...}}`, красный balloon показывает его; поэтому `safeMsg` одной строкой без `"` и `\` и `len(code+": "+safeMsg) <= 440` байт — текст никогда не обрезается). В `component_exec` добавлен необязательный `timeoutSec` (по умолчанию прежние 30 с, максимум 600 с) и `service` enum/`defaultAgentURL` знают `testguard` (`TESTGUARD_AGENT_URL`, по умолчанию `http://localhost:8110/api`). Страницы: 10 видимых списочных/дашбордных без `page.moduleID` + 10 скрытых карточек записей с `page.moduleID` и `visible:false` (ровно одна страница с `moduleID` на модуль, по паттерну `listPage`/`sourceCard` из `pnp-backup`), `RuleChain.options.label` в JSON блока русский литерал (платформа ресурсно не переводит его), остальные названия/поля/страницы/заголовки блоков/метки метрик/`Content` переведены ru/en через `PATCH .../translation`.
   - Правки RBAC и очереди: права `canUpdateRecord`/`canReadRecord` берутся из `GET .../record/{id}` через `userClient` (`update`/`read` на ресурсе `corteza::compose:record/<ns>/<mod>/*` — не зависят от `ownedBy=ServiceUser` зеркал при модульных правилах без owned-ограничения; в `record.value.read` полях нужно право, иначе сервер вырезает значения из `values` — `record.go:3243-3250`); `canCreateRecord` — `record.create` на ресурсе модуля. В `pkg/rbac` исправлен `Access.UnmarshalJSON` (раньше `access:"allow"` молча декодировался в `Inherit` и удалял правило через `PATCH /system/permissions/{roleID}/rules` — теперь `allow` работает и round-trip `Marshal`/`Unmarshal` согласован, неизвестные строки дают ошибку). Скрипт `compose/grant-rbac.mjs` вызывается только явно админом с `APPLY_RBAC=1` (по умолчанию dry-run печать), никогда из `apply.mjs`. Подробности — `specs/008-nightly-test-agent/contracts/rbac-audit-secrets.md` и контракты `provisioning-ui.md` / `provisioning-pages-i18n.md` / `provisioning-rbac-smoke.md`.
   - Профили и покрытие v1: покрытие в % измеряется для `go` (`-coverprofile`) и `node_compose` (встроенный Node coverage); для mocha/vitest и stable Rust честно `unavailable` (манифесты/lock-файлы репо не меняются). Новые тесты создаются только новыми файлами `nightly_testguard_*` (для Rust — суффиксные `#[cfg(test)]` модули без изменения исходного префикса файла), без правки production и существующих тестов. Подробности — `specs/008-nightly-test-agent/`.

## 7. Что НЕ меняется и обязательные проверки перед завершением серверной части

- Не меняются: `client3/**`, `locale/**`, `server/pkg/locale/**` (новых yaml ключей UI не добавляем), `server/codegen/**`, `server/store/**`, `server/*/rest/*.yaml` (генерируемые REST не трогаем), `server/vendor/**`, `agents/**` (каталога уже нет после 006), `.specify/memory/constitution.md`, палитра `AllChatToolDefs()` и MCP handlers. `make codegen` / `make codegen-legacy` **не запускаются**. `go mod tidy` / `go get` в `server` **не запускаются** — новых импортов сверх stdlib в изменяемых файлах нет (`strings`, `time`, `encoding/json`, `net/http`, `testing`, `math` и т.п.).
- После правок в worktree выполнить стандартные проверки проекта (в `lowcode-testguard-worktree`):
  - `cd server && go build ./cmd/corteza`
  - Целевые тесты изменённых пакетов: `cd server && go test -count=1 ./compose/rest/... ./pkg/llmpool/... ./pkg/rulesgo/... ./pkg/rbac/...`
  - Полный прогон тестов сервера по конституции II: `cd server && go test -count=1 ./...` (без флага сокрытия падений). Если какие-то **несвязанные** тесты падают и на чистом базовом `main` — проверить их на базовом ref (в отдельной проверке или зафиксировать вывод до правок в начале работы!), по правилу конституции II («несвязанные красные тесты чинить не нужно, но о них сообщается явно») явно перечислить их в финальном отчёте реализации с доказательством, что они падали до наших правок. Наши четыре изменённых пакета (`compose/rest`, `pkg/llmpool`, `pkg/rulesgo`, `pkg/rbac`) обязаны быть 100% зелёными.
  - Проверка `go vet ./compose/rest/... ./pkg/llmpool/... ./pkg/rulesgo/... ./pkg/rbac/...` — зелёный.
  - Проверка `git status --short` и `git diff --stat` в worktree: в списке изменений **только** перечисленные в этом контракте файлы сервера и `AGENTS.md` (никаких `.gen.go` дублей `DalSchemaAlteration.go`, никаких сгенерированных побочек, никаких изменений `vendor` или `go.mod`/`go.sum`!).
  - `git diff --check` (проверка пробелов/конфликт-маркеров) — пусто.
- Коммиты (только если пользователь явно попросил коммитить): отдельные логические коммиты или один аккуратный коммит серверной части по `CONTRIBUTING.md` / конституции V — например subject `Expose pool limits and raise test schema output cap` (проверить длину ≤ 50 символов — эта строка 47 символов, imperative, без точки в конце!), тело отделено пустой строкой, переносы строк ≤ 72 символов, объясняет «что и почему» (внешним агентам генерации тестов нужен лимит вывода до 12288 без изменения потолков ПТО и значения `maxPromptBytes`/`numCtx` из статуса пула; регистрация handle testguard и настройка timeoutSec нужны для rule chains операций агента). Точную длину subject и ширину тела проверяет задача коммита (тест/скрипт проверки длины строк `awk 'length($0)>72'`).

## 8. Замечания про параллельные spec-сессии в основном дереве

В основном каталоге `/home/maxim/work/lowcode` параллельно открыты другие спецификации (`007`, `009`, `010`). Общий файл `.specify/feature.json` они могут перезаписывать на свою папку — это **не страшно и не влияет** на нашу работу при условии, что все скрипты spec-kit и скиллы для нашей фичи вызываются с явным указанием папки:
- Для скриптов `bash` (например `setup-tasks.sh`, `check-prerequisites.sh`): передавать env `SPECIFY_FEATURE_DIRECTORY=/home/maxim/work/lowcode/specs/008-nightly-test-agent` и `SPECIFY_FEATURE_NO_PERSIST=1` (переменная `SPECIFY_FEATURE_DIRECTORY` — приоритет №1 в `common.sh:get_feature_paths`, а `SPECIFY_FEATURE_NO_PERSIST=1` гарантирует, что скрипт не перезапишет общий `.specify/feature.json` чужой сессии!). Проверено чтением `common.sh:163-205` — эти две переменные реально поддерживаются версией specify 1.4.5 в проекте.
- В аргументах скиллов (`/skill:speckit-tasks`, `/skill:speckit-analyze`) прямо указывать путь `specs/008-nightly-test-agent/spec.md` и `specs/008-nightly-test-agent/plan.md` и просить работать строго с папкой `specs/008-nightly-test-agent/` (не полагаться на `.specify/feature.json`).
- Сам файл `.specify/feature.json` после наших шагов оставлять в покое или возвращать на `specs/008-nightly-test-agent` только в нашем шаге без гонок — с `NO_PERSIST=1` мы вообще перестаём его трогать. В финальном сообщении пользователю явно перечислить пути файлов `specs/008-nightly-test-agent/*` и указать, что для следующих команд нужно указывать эту папку, если `.specify/feature.json` уже переключён параллельной сессией на `009`/`010`.

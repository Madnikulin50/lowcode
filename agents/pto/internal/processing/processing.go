// Package processing — порт processing_control.py, processing_limits.py,
// batch_policy.py, agent_status.py.
package processing

import (
	"sync"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Phases — порт PHASES.
var Phases = []string{"intake", "extraction", "inventory", "extractor-a", "independent-b", "compare-b", "handoff", "vor-agent", "vor-calculation", "chief"}

// Labels — порт LABELS.
var Labels = map[string]string{"reader": "Читатель", "composer": "Составитель ВОР", "reviewer": "Проверяющий",
	"intake": "Приём файлов", "extraction": "Подготовка документов", "inventory": "Опись",
	"extractor-a": "Чтение A", "independent-b": "Независимое чтение B", "compare-b": "Сверка",
	"handoff": "Передача в ВОР", "vor-agent": "Составление ВОР", "vor-calculation": "Составление ВОР",
	"chief": "Проверка главного инженера"}

// Dependencies — порт DEPENDENCIES.
var Dependencies = map[string][]string{
	"inventory": {}, "extractor-a": {"inventory"}, "independent-b": {"inventory"},
	"compare-b": {"extractor-a", "independent-b"}, "handoff": {"compare-b"},
	"vor-agent": {"handoff"}, "chief": {"vor-agent"},
}

// ProcessingStopped — порт ProcessingStopped.
type ProcessingStopped struct{}

func (e *ProcessingStopped) Error() string { return "processing_stopped" }

// Guard — порт guard.
func Guard(job pyx.M) {
	if cb, ok := job["_control"].(func() error); ok && cb != nil {
		if err := cb(); err != nil {
			panic(err)
		}
	}
}

// Progress — порт progress.
func Progress(job pyx.M, phase, state, summary string, resumePhase any) {
	if cb, ok := job["_progress"].(func(phase, state, summary string, resumePhase any)); ok && cb != nil {
		s := summary
		if s == "" {
			s = Labels[phase]
			if s == "" {
				s = phase
			}
		}
		cb(phase, state, s, resumePhase)
	}
}

// ReusablePhases — порт reusable_phases (ветка three-role и простая ветка без
// batch-политик; расширенные ветки — по мере появления политик в манифестах).
func ReusablePhases(parent, child pyx.M, calls []pyx.M, validations map[string]pyx.M, outcome any) map[string]bool {
	resume := pyx.GetM(child, "resume")
	target := pyx.GetS(resume, "phase")
	if pyx.GetS(pyx.GetM(parent, "kit"), "id") != pyx.GetS(pyx.GetM(child, "kit"), "id") {
		panic("resume_kit_mismatch")
	}
	if pyx.Get(parent, "threeAgentPolicy") != nil || pyx.Get(child, "threeAgentPolicy") != nil {
		return ThreeRoleReusableCalls(parent, child, calls)
	}
	if canonjson.MustCanonical(pyx.Get(parent, "methodology")) != canonjson.MustCanonical(pyx.Get(child, "methodology")) {
		panic("resume_methodology_mismatch")
	}
	if canonjson.MustCanonical(pyx.Get(parent, "files")) != canonjson.MustCanonical(pyx.Get(child, "files")) ||
		pyx.GetB(resume, "inputsChanged") {
		return map[string]bool{}
	}
	if pyx.Get(parent, "batchProcessing") != nil {
		// Расширенная батч-ветка зависит от batch/light_inventory/compact модулей;
		// для манифестов без них работает упрощённое правило ниже.
		if canonjson.MustCanonical(pyx.Get(parent, "batchProcessing")) != canonjson.MustCanonical(pyx.Get(child, "batchProcessing")) {
			return map[string]bool{}
		}
	}
	if pyx.Get(parent, "compactResponsesPolicy") != nil || pyx.Get(child, "compactResponsesPolicy") != nil {
		if canonjson.MustCanonical(pyx.Get(parent, "compactResponsesPolicy")) != canonjson.MustCanonical(pyx.Get(child, "compactResponsesPolicy")) {
			return map[string]bool{}
		}
	}
	if target == "" || !contains(Phases, target) {
		panic("resume_phase_invalid")
	}
	invalid := map[string]bool{target: true}
	if canonjson.MustCanonical(pyx.Get(parent, "calculationChainsPolicy")) != canonjson.MustCanonical(pyx.Get(child, "calculationChainsPolicy")) {
		invalid["vor-agent"] = true
	}
	if canonjson.MustCanonical(pyx.Get(parent, "quantityOnlyPolicy")) != canonjson.MustCanonical(pyx.Get(child, "quantityOnlyPolicy")) {
		invalid["vor-agent"] = true
		invalid["vor-calculation"] = true
	}
	if target == "intake" || target == "extraction" {
		invalid["inventory"] = true
	}
	if target == "vor-calculation" {
		if pyx.Get(child, "parameterRecalculation") != nil {
			invalid["chief"] = true
		} else {
			invalid["vor-agent"] = true
		}
	}
	for phase, deps := range Dependencies {
		for _, dep := range deps {
			if invalid[dep] {
				invalid[phase] = true
			}
		}
	}
	sameAnswers := canonjson.MustCanonical(pyx.Get(parent, "clarifications")) == canonjson.MustCanonical(pyx.Get(child, "clarifications"))
	result := map[string]bool{}
	byPhase := map[string]pyx.M{}
	for _, cm := range calls {
		byPhase[pyx.GetS(cm, "phase")] = cm
	}
	outcomeMap, _ := outcome.(pyx.M)
	for phase, deps := range Dependencies {
		ok := true
		for _, dep := range deps {
			if !result[dep] {
				ok = false
			}
		}
		if !ok {
			continue
		}
		call := byPhase[phase]
		if call == nil {
			continue
		}
		var checked pyx.M
		if validations != nil {
			checked = validations[phase]
		}
		var artifactSHA string
		if pyx.Get(call, "artifact_json") != nil {
			artifactSHA = canonjson.MustSha256(pyx.Get(call, "artifact_json"))
		}
		verified := artifactSHA != "" && checked != nil && pyx.GetB(checked, "passed") && pyx.GetS(checked, "artifactSha256") == artifactSHA
		if !invalid[phase] && pyx.GetS(call, "state") == "completed" && verified {
			result[phase] = true
		} else if (invalid[phase] || phase == target) && !invalid[phase] || (phase == target && invalid[phase]) {
			// python: elif (phase not in invalid or phase==target) and same_answers and not outcome and not checked ...
			if (invalid[phase] == (phase != target)) && sameAnswers && outcomeMap == nil && checked == nil &&
				(pyx.GetS(call, "state") == "completed" || pyx.GetS(call, "state") == "received") &&
				(pyx.Get(call, "artifact_json") != nil || pyx.Get(call, "raw_output_json") != nil) {
				result[phase] = true
			}
		}
	}
	if pyx.Get(parent, "quantityOnlyPolicy") != nil || pyx.Get(child, "quantityOnlyPolicy") != nil {
		if canonjson.MustCanonical(pyx.Get(parent, "quantityOnlyPolicy")) != canonjson.MustCanonical(pyx.Get(child, "quantityOnlyPolicy")) {
			for p := range result {
				first := p
				if i := indexOf(first, '.'); i >= 0 {
					first = first[:i]
				}
				if first == "vor-agent" || first == "vor-calculation" || first == "chief" {
					delete(result, p)
				}
			}
		}
	}
	return result
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func indexOf(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// ThreeRoleReusableCalls — hook для three_agent_execution.reusable_calls
// (назначается пакетом three, чтобы избежать цикла импортов).
var ThreeRoleReusableCalls = func(parent, child pyx.M, calls []pyx.M) map[string]bool {
	return map[string]bool{}
}

// ReuseAudit — порт reuse_audit.
func ReuseAudit(parent, child pyx.M, calls []pyx.M, validations map[string]pyx.M, outcome any) pyx.M {
	kept := ReusablePhases(parent, child, calls, validations, outcome)
	ignored := map[string]bool{"jobId": true, "kit": true, "resume": true, "clarifications": true}
	changes := pyx.M{}
	keys := map[string]bool{}
	for k := range parent {
		keys[k] = true
	}
	for k := range child {
		keys[k] = true
	}
	for k := range keys {
		if ignored[k] {
			continue
		}
		if canonjson.MustCanonical(pyx.Get(parent, k)) != canonjson.MustCanonical(pyx.Get(child, k)) {
			changes[k] = pyx.M{"beforeSha256": canonjson.MustSha256(pyx.Get(parent, k)), "afterSha256": canonjson.MustSha256(pyx.Get(child, k))}
		}
	}
	changedKinds := changedAnswerKinds(parent, child)
	paid := []string{}
	for _, cm := range calls {
		state := pyx.GetS(cm, "state")
		if state == "completed" || state == "received" || state == "failed" {
			if pyx.Get(cm, "artifact_json") != nil || pyx.Get(cm, "raw_output_json") != nil {
				paid = append(paid, pyx.GetS(cm, "phase"))
			}
		}
	}
	keptList := []string{}
	for p := range kept {
		keptList = append(keptList, p)
	}
	sortStrings(keptList)
	excluded := []string{}
	for _, p := range paid {
		if !kept[p] {
			excluded = append(excluded, p)
		}
	}
	sortStrings(excluded)
	return pyx.M{"changedFields": changes, "changedAnswerKinds": changedKinds,
		"answerInvalidationRoots": answerInvalidationRoots(parent, child),
		"reusedPhases":            keptList, "excludedPaidPhases": excluded,
		"diagnosticOnly": true, "aiCalls": 0}
}

func changedAnswerKinds(parent, child pyx.M) []string {
	out := []string{}
	for _, qm := range changedAnswers(parent, child) {
		out = append(out, pyx.GetS(pyx.GetM(qm, "impact"), "kind"))
	}
	return out
}

func changedAnswers(parent, child pyx.M) []pyx.M {
	// Порт clarifications.changed_answers: ответы child, отсутствующие или
	// изменившиеся в parent.
	out := []pyx.M{}
	seen := map[string]pyx.M{}
	for _, a := range pyx.GetL(parent, "clarifications") {
		if am, ok := a.(pyx.M); ok {
			seen[pyx.GetS(am, "id")+":"+pyx.GetS(am, "revision")] = am
		}
	}
	for _, a := range pyx.GetL(child, "clarifications") {
		am, ok := a.(pyx.M)
		if !ok {
			continue
		}
		k := pyx.GetS(am, "id") + ":" + pyx.GetS(am, "revision")
		if old, ok := seen[k]; !ok || canonjson.MustCanonical(old) != canonjson.MustCanonical(am) {
			out = append(out, am)
		}
	}
	return out
}

// answerInvalidationRoots — порт clarifications.invalidation_roots.
func answerInvalidationRoots(parent, child pyx.M) []string {
	// Роли/корни инвалидации по изменённым ответам: упрощённо — question ids
	// изменённых ответов (полная семантика clarifications.py — этап восстановления).
	out := []string{}
	for _, a := range changedAnswers(parent, child) {
		out = append(out, pyx.GetS(a, "id"))
	}
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ---- processing_limits ----

const (
	MaxPages                = 100
	MaxPDFBytes             = 48 * 1024 * 1024
	MaxImageBytes           = 48 * 1024 * 1024
	MaxOutputTokens         = 64000
	MaxReaderOutputTokens   = 128000
	MaxComposerOutputTokens = 128000
	ResponseTimeoutSeconds  = 600
)

// ProcessingLimit — порт ProcessingLimit.
type ProcessingLimit struct {
	Code       string
	Notice     pyx.M
	Phase      string
	Diagnostic pyx.M
	provider   any
}

func (e *ProcessingLimit) Error() string { return e.Code }

// NewLimit — конструктор.
func NewLimit(code string, actual, limit any, phase string) *ProcessingLimit {
	return &ProcessingLimit{Code: code, Notice: LimitNotice(code, actual, limit, phase), Phase: phase}
}

// LimitNotice — порт limit_notice (сокращённый набор определений;
// полный словарь REASONS openai_errors — при подключении платформенного LLM).
func LimitNotice(code string, actual, limit any, phase string) pyx.M {
	definitions := map[string][3]any{
		"executor_pilot_page_limit":       {"Количество страниц", int64(MaxPages), "стр."},
		"preflight_page_count_limit":      {"Количество страниц", int64(MaxPages), "стр."},
		"executor_pilot_pdf_limit":        {"Объём подготовленных PDF", int64(48), "МиБ"},
		"executor_pilot_image_limit":      {"Объём изображений страниц", int64(48), "МиБ"},
		"executor_pilot_image_page_limit": {"Объём изображения одного листа", int64(12), "МиБ"},
		"executor_context_size_limit":     {"Объём данных для агента", int64(2), "МиБ"},
		"openai_response_size_limit":      {"Объём ответа сервиса ИИ", int64(4), "МиБ"},
		"openai_output_token_limit":       {"Бюджет ответа агента", int64(MaxOutputTokens), "токенов"},
		"openai_timeout_unknown":          {"Время ожидания ответа", int64(ResponseTimeoutSeconds), "сек."},
		"pilot_page_count_limit":          {"Количество страниц при подготовке", int64(MaxPages), "стр."},
		"pilot_original_size_limit":       {"Объём исходного файла", int64(128), "МиБ"},
		"pilot_document_size_limit":       {"Объём документа", int64(128), "МиБ"},
		"pilot_unpacked_size_limit":       {"Объём распакованных документов", int64(512), "МиБ"},
		"pilot_document_count_limit":      {"Количество документов", int64(250), "шт."},
		"archive_entry_limit":             {"Количество файлов в архиве", int64(250), "шт."},
		"archive_depth_limit":             {"Вложенность архивов", int64(3), "уровня"},
		"pilot_page_text_limit":           {"Объём текста одного листа", int64(200000), "символов"},
		"pilot_page_pdf_size_limit":       {"Объём PDF одного листа", int64(16), "МиБ"},
	}
	definition, ok := definitions[code]
	if !ok {
		return pyx.M{"code": code, "title": code, "message": code, "action": "",
			"limit": limit, "actual": actual, "unit": "", "phase": phase}
	}
	maximum := definition[1]
	if limit != nil {
		maximum = limit
	}
	return pyx.M{"code": code, "title": definition[0], "message": definition[0],
		"action": "Разделите комплект на меньшие части.", "limit": maximum,
		"actual": actual, "unit": definition[2], "phase": phase}
}

var _ = contracts.NewBlock

// ---- batch_policy ----

// partTextBudget — бюджет canonical-стоимости страниц одной части.
// Canonical страницы включает nativeText: 384 КБ референса ≈ 100k токенов —
// не влезает в окно локальной модели (fail-fast prompt_truncated). 48 КБ ≈
// 15–20k токенов: с инструкциями и правилами остаётся запас на генерацию.
const partTextBudget = 48 * 1024

// BatchPolicy — порт batch_policy.POLICY.
//
// Версия 2026.12-01.1: pagesPerPart 20 → 5. Локальные модели платформы
// (окно 16–32k токенов) физически не вмещают 20-страничную часть
// (промпт 90–150 КБ): модель отвечала про усечённый контекст, и валидация
// контракта останавливала обработку. Часть из 5 страниц ≈ 50 КБ ≈ 13k
// токенов вместе с правилами — помещается с запасом.
var BatchPolicy = pyx.M{"version": "INZH-PAGE-BATCHES-2026.12-05.1", "pagesPerPart": int64(5), "maxPages": int64(500), "mode": "semantic"}

// BatchEnabled — порт batch_policy.enabled.
func BatchEnabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "batchProcessing")
	if value == nil {
		return false
	}
	if canonjson.MustCanonical(value) != canonjson.MustCanonical(BatchPolicy) || pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") != "ОКН" {
		panic(contracts.NewBlock("batch_policy_unsupported"))
	}
	return true
}

// Part — порт part dict.
type Part struct {
	ID         string
	Index      int
	PageIDs    []string
	SourceRefs pyx.L
}

// Parts — порт batch_policy.parts.
func Parts(prepared pyx.M, imageSizes map[string]int64) []Part {
	groups := []pyx.L{}
	current := pyx.L{}
	size := 0
	pdfBytes := int64(0)
	imageBytes := int64(0)
	semantic := pyx.GetS(BatchPolicy, "mode") == "semantic"
	for _, pageAny := range pyx.GetL(prepared, "pages") {
		page := pageAny.(pyx.M)
		cost := len(canonjson.MustCanonical(page))
		var imageSize int64
		if imageSizes != nil {
			imageSize = imageSizes[pyx.GetS(page, "pagePdfSha256")]
		}
		// Семантическая граница: страница начинает новый раздел — новая часть,
		// даже если лимит страниц не исчерпан (часть = законченный смысловой блок).
		sectionBreak := semantic && len(current) > 0 && sectionHeading(page) != ""
		if len(current) > 0 && (sectionBreak ||
			len(current) >= int(pyx.Num(pyx.Get(BatchPolicy, "pagesPerPart"))) ||
			size+cost > partTextBudget ||
			pdfBytes+pyx.Num(pyx.Get(page, "pagePdfBytes")) > 24*1024*1024 ||
			imageBytes+imageSize > 32*1024*1024 ||
			pyx.GetS(current[len(current)-1].(pyx.M), "documentId") != pyx.GetS(page, "documentId")) {
			groups = append(groups, current)
			current = pyx.L{}
			size = 0
			pdfBytes = 0
			imageBytes = 0
		}
		current = append(current, page)
		size += cost
		pdfBytes += pyx.Num(pyx.Get(page, "pagePdfBytes"))
		imageBytes += imageSize
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	result := []Part{}
	for n, pages := range groups {
		ids := []string{}
		refs := pyx.L{}
		for _, p := range pages {
			pm := p.(pyx.M)
			ids = append(ids, pyx.GetS(pm, "id"))
			refs = append(refs, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page")})
		}
		result = append(result, Part{ID: sprintf("p%04d", n+1), Index: n + 1, PageIDs: ids, SourceRefs: refs})
	}
	return result
}

func sprintf(format string, args ...any) string {
	return fmtSprintf(format, args...)
}

// CallKey — порт call_key.
func CallKey(phase, partID string) string { return phase + "." + partID }

// LogicalPhase — порт logical_phase.
func LogicalPhase(key string) string {
	if i := indexOf(key, '.'); i >= 0 {
		return key[:i]
	}
	return key
}

// Unique — порт unique.
func Unique(items pyx.L) pyx.L {
	bySHA := map[string]any{}
	for _, item := range items {
		bySHA[canonjson.MustSha256(item)] = item
	}
	keys := []string{}
	for k := range bySHA {
		keys = append(keys, k)
	}
	sortStrings(keys)
	out := pyx.L{}
	for _, k := range keys {
		out = append(out, bySHA[k])
	}
	return out
}

// ---- agent_status ----

var (
	statusLock   sync.Mutex
	statusActive = map[string]pyx.M{}
	statusLast   = map[string]pyx.M{}
)

// Activity — контекстный менеджер активности агента (порт activity).
// Возвращает функцию завершения: defer FinishActivity(agentID, err).
func Activity(job pyx.M, manifest pyx.M, agentID, stage, phase string) func(err any) {
	record := pyx.M{"kitId": pyx.Get(pyx.GetM(manifest, "kit"), "id"), "runId": pyx.Get(job, "id"),
		"stage": stage, "phase": phase, "status": "running", "startedAt": nowISO(),
		"finishedAt": nil, "errorCode": ""}
	statusLock.Lock()
	statusActive[agentID] = record
	statusLock.Unlock()
	return func(err any) {
		statusLock.Lock()
		defer statusLock.Unlock()
		if err != nil {
			code := "error"
			if rb, ok := err.(*contracts.RuleBlock); ok {
				code = rb.Code
			} else if e, ok := err.(error); ok {
				code = e.Error()
			}
			statusLast[agentID] = pyx.M{"kitId": record["kitId"], "runId": record["runId"], "stage": stage,
				"phase": phase, "status": "failed", "startedAt": record["startedAt"], "finishedAt": nowISO(), "errorCode": code}
		} else {
			statusLast[agentID] = pyx.M{"kitId": record["kitId"], "runId": record["runId"], "stage": stage,
				"phase": phase, "status": "returned", "startedAt": record["startedAt"], "finishedAt": nowISO(), "errorCode": ""}
		}
		if statusActive[agentID] != nil {
			delete(statusActive, agentID)
		}
	}
}

// Snapshot — порт agent_status.snapshot (упрощённо, без env-моделей).
func Snapshot(threeRoles bool) pyx.M {
	agents := pyx.L{}
	models := map[string]any{"intake": nil, "extraction": nil, "pricing": nil, "estimation": nil}
	if threeRoles {
		models["reader"] = ModelFor("reader")
		models["composer"] = ModelFor("composer")
		models["reviewer"] = ModelFor("reviewer")
	}
	statusLock.Lock()
	defer statusLock.Unlock()
	for id, model := range models {
		agents = append(agents, pyx.M{"id": id, "configured": true, "enabled": false,
			"model": model, "active": statusActive[id], "last": statusLast[id]})
	}
	return pyx.M{"protocol": "INZH-AGENT-STATUS-1", "agents": agents}
}

// ModelFor — hook для provider_io.model_for (назначается пакетом three).
var ModelFor = func(role string) string { return "" }

func nowISO() string { return "2026-01-01T00:00:00Z" }

func fmtSprintf(format string, args ...any) string {
	// Мини-fmt для p%04d.
	if format == "p%04d" && len(args) == 1 {
		n, _ := args[0].(int)
		digits := "0000"
		s := itoa(n)
		if len(s) >= 4 {
			return "p" + s
		}
		return "p" + digits[:4-len(s)] + s
	}
	return format
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	if neg {
		out = "-" + out
	}
	return out
}

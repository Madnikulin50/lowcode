// Порт three_agent_execution.py: policy, enabled, RoleExecutor.call.
package three

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/completion"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/geometry"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// rb — конструктор RuleBlock.
func rb(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

// Phases — порт PHASES.
var Phases = map[string]string{"reader": "reader", "composer": "composer", "reviewer": "reviewer"}

// Names — порт NAMES.
var Names = map[string]string{"reader": "Читатель", "composer": "Составитель ВОР", "reviewer": "Проверяющий"}

// MaxRequestBytes — порт MAX_REQUEST_BYTES.
const MaxRequestBytes = 70 * 1024 * 1024

// PromptBytesBudget — целевой потолок полного промпта (system + user) под
// окно локальной Ollama (по умолчанию 45056 токенов с резервом под вывод 8192
// токена композитора).
var PromptBytesBudget = 88 * 1024

// ReaderReviewerPromptBytesBudget — потолок для читателя и ревьюера: шлюз
// ограничивает их вывод 4096 токенами, а закреплённые rules + шаблоны расчёта
// занимают ~60 КБ ещё до данных строк и страниц доказательств.
var ReaderReviewerPromptBytesBudget = 104 * 1024

func promptBytesBudget(role string) int {
	if role == "reader" || role == "reviewer" {
		if PromptBytesBudget < 88*1024 {
			return PromptBytesBudget
		}
		return ReaderReviewerPromptBytesBudget
	}
	return PromptBytesBudget
}

// ThreeRoleMethodology — порт three_role_methodology (engineering rules).
var methodologyCache pyx.M

func loadMethodology() pyx.M {
	if methodologyCache != nil {
		return methodologyCache
	}
	raw, err := assetsRead("methodology/engineering-three-roles.json")
	if err != nil {
		panic(err)
	}
	v, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(err)
	}
	m := v.(pyx.M)
	payload := pyx.M{}
	for k, val := range m {
		if k != "bundleSha256" {
			payload[k] = val
		}
	}
	if canonjson.MustSha256(payload) != pyx.GetS(m, "bundleSha256") {
		panic(rb("three_role_methodology_hash_mismatch"))
	}
	contract := LoadContract()
	if pyx.GetS(contract, "methodologyVersion") != pyx.GetS(m, "version") ||
		pyx.GetS(contract, "methodologySha256") != pyx.GetS(m, "bundleSha256") {
		panic(rb("three_role_methodology_hash_mismatch"))
	}
	methodologyCache = m
	return m
}

// ThreeRolePin — порт three_role_methodology.pin.
func ThreeRolePin() pyx.M {
	c := LoadContract()
	ids := []string{}
	for _, r := range pyx.GetL(c, "engineeringRules") {
		ids = append(ids, pyx.GetS(r.(pyx.M), "id"))
	}
	return pyx.M{"version": pyx.GetS(c, "methodologyVersion"), "bundleSha256": pyx.GetS(c, "methodologySha256"), "ruleIds": toAnyList(ids)}
}

// ThreeRoleRegistry — порт three_role_methodology.registry_for_manifest.
func ThreeRoleRegistry(manifest pyx.M) (pyx.M, error) {
	c := LoadContract()
	pin := ThreeRolePin()
	if !canonEqualM(pyx.GetM(pyx.GetM(manifest, "methodology"), "ruleSet"), pin) {
		return nil, rb("three_role_methodology_pin_invalid")
	}
	rules := pyx.L{}
	for _, r := range pyx.GetL(c, "engineeringRules") {
		rm := pyx.DeepCopyM(r)
		rm["scope"] = "ОКН"
		rules = append(rules, rm)
	}
	return pyx.M{"version": pyx.GetS(c, "methodologyVersion"), "bundleSha256": pyx.GetS(c, "methodologySha256"),
		"supportedScopes": pyx.L{"ОКН"}, "rules": rules,
		"executionContract": pyx.M{"version": pyx.GetS(c, "methodologyVersion")}, "resources": pyx.L{},
		"sourceWarnings": pyx.L{}, "oknPolicy": pyx.DeepCopy(pyx.Get(c, "calculationPolicy"))}, nil
}

// RoleRules — порт three_role_methodology.role_rules.
func RoleRules(role string, manifest pyx.M) pyx.L {
	if _, err := ThreeRoleRegistry(manifest); err != nil {
		panic(err)
	}
	out := pyx.L{}
	pqEnabled := vor.Enabled(manifest)
	rule := loadProjectQuantityRule()
	for _, r := range pyx.GetL(LoadContract(), "engineeringRules") {
		rm := r.(pyx.M)
		inRole := false
		for _, ro := range pyx.GetL(rm, "roles") {
			if pyx.Str(ro) == role {
				inRole = true
			}
		}
		if !inRole {
			continue
		}
		if pqEnabled && pyx.GetS(rm, "id") == pyx.GetS(rule, "id") {
			out = append(out, pyx.DeepCopy(rule))
		} else {
			out = append(out, pyx.M{"id": pyx.Get(rm, "id"), "title": pyx.Get(rm, "title"), "text": pyx.Get(rm, "text")})
		}
	}
	return out
}

func loadProjectQuantityRule() pyx.M {
	raw, err := assetsRead("config/project-quantity-rule.json")
	if err != nil {
		panic(err)
	}
	v, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(err)
	}
	return v.(pyx.M)
}

// Policy — порт three_agent_execution.policy.
func Policy() pyx.M {
	c := LoadContract()
	return pyx.M{"version": pyx.GetS(c, "version"), "contractSha256": Digest(c), "mode": "quantities_only"}
}

// Enabled — порт three_agent_execution.enabled.
func Enabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "threeAgentPolicy")
	if value == nil {
		return false
	}
	vor.Enabled(manifest)
	vor.AccountingEnabled(manifest)
	if canonjson.MustCanonical(value) != canonjson.MustCanonical(Policy()) || pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") != "ОКН" {
		panic(rb("three_agent_policy_invalid"))
	}
	registry, err := rules.RegistryForManifest(manifest)
	if err != nil {
		panic(err)
	}
	c := LoadContract()
	if pyx.GetS(registry, "version") != pyx.GetS(c, "methodologyVersion") || pyx.GetS(registry, "bundleSha256") != pyx.GetS(c, "methodologySha256") {
		panic(rb("three_agent_methodology_mismatch"))
	}
	return true
}

// ReusableCalls — порт three_agent_execution.reusable_calls.
func ReusableCalls(parent, child pyx.M, calls []pyx.M) map[string]bool {
	if canonjson.MustCanonical(pyx.Get(parent, "threeAgentPolicy")) != canonjson.MustCanonical(pyx.Get(child, "threeAgentPolicy")) {
		panic("three_agent_paid_migration_required")
	}
	Enabled(parent)
	Enabled(child)
	ignored := map[string]bool{"jobId": true, "resume": true, "kit": true, "threeAgentLaunch": true,
		"reanalysis": true, "threeAgentSavedRecovery": true}
	filter := func(m pyx.M) pyx.M {
		out := pyx.M{}
		for k, v := range m {
			if !ignored[k] {
				out[k] = v
			}
		}
		return out
	}
	if canonjson.MustCanonical(filter(parent)) != canonjson.MustCanonical(filter(child)) {
		panic("three_agent_resume_dependency_plan_required")
	}
	for _, k := range []string{"id", "discipline", "title", "projectId"} {
		if canonjson.MustCanonical(pyx.Get(pyx.GetM(parent, "kit"), k)) != canonjson.MustCanonical(pyx.Get(pyx.GetM(child, "kit"), k)) {
			panic("three_agent_resume_scope_changed")
		}
	}
	out := map[string]bool{}
	resumePhase := pyx.GetS(pyx.GetM(child, "resume"), "phase")
	for _, callAny := range calls {
		call := callAny
		raw := pyx.GetM(call, "raw_output_json")
		metadata := pyx.GetM(call, "response_json")
		maximum := pyx.Get(metadata, "maxOutputTokens")
		if maximum == nil {
			maximum = pyx.Get(pyx.GetM(metadata, "contextAudit"), "requestMaxOutputTokens")
		}
		phase := pyx.GetS(call, "phase")
		role := phase
		if i := strings.Index(phase, ".three."); i >= 0 {
			role = phase[:i]
		}
		ceiling := int64(0)
		switch role {
		case "reader":
			ceiling = processing.MaxReaderOutputTokens
		case "composer":
			ceiling = processing.MaxComposerOutputTokens
		default:
			out[phase] = strings.Contains(phase, ".three.") &&
				(pyx.GetS(call, "state") == "received" || pyx.GetS(call, "state") == "completed") &&
				(pyx.Get(call, "artifact_json") != nil || raw != nil)
			continue
		}
		if ceiling > 0 && strings.Contains(phase, ".three.") && resumePhase == role &&
			pyx.Get(child, "threeAgentSavedRecovery") == nil &&
			pyx.GetS(call, "state") == "received" && pyx.Get(call, "artifact_json") == nil &&
			pyx.GetS(raw, "status") == "incomplete" && pyx.GetS(raw, "incompleteReason") == "max_output_tokens" &&
			pyx.Num(maximum) > 0 && pyx.Num(maximum) < ceiling {
			continue
		}
		if strings.Contains(phase, ".three.") &&
			(pyx.GetS(call, "state") == "received" || pyx.GetS(call, "state") == "completed") &&
			(pyx.Get(call, "artifact_json") != nil || raw != nil) {
			out[phase] = true
		}
	}
	return out
}

// Transport — транспорт вызова модели (порт provider_io transport).
// Реализация по умолчанию — платформенный AI-рантайм (этап 6); в тестах подменяется.
type Transport func(body pyx.M) (pyx.M, error)

// Queue — интерфейс очереди, используемый RoleExecutor (порт Queue).
type Queue interface {
	AgentCalls(job pyx.M) []pyx.M
	ReserveAgentCall(job pyx.M, phase, digest, model, stage string) (pyx.M, bool, error)
	ReceiveAgentResponse(job pyx.M, phase string, output, response pyx.M, duration int) error
	FinishAgentCall(job pyx.M, phase, state string, artifact, response pyx.M, duration int, code string) error
	RecordAgentContext(job pyx.M, phase string, receipt pyx.M) error
	PreparedBlob(job pyx.M, inputSHA, pageID string) ([]byte, error)
}

// RoleExecutor — порт RoleExecutor (базовый путь: без pageReading/autonomy/
// normative/compact/background; расширения — по политикам манифеста).
type RoleExecutor struct {
	Queue      Queue
	Job        pyx.M
	Manifest   pyx.M
	Prepared   pyx.M
	Transport  Transport
	ReplayOnly bool

	// mu — защита ленивых кэшей страниц при параллельном чтении частей.
	mu sync.Mutex

	Pages map[pyx.RefKey]pyx.M

	// ReferencePartID — порт reference_part_id (по умолчанию global).
	ReferencePartID string
	// ReadingPages — порт reading_pages (кэш bounded page aids).
	ReadingPages map[pyx.RefKey]pyx.M
	// AutonomyVectorEvidence — порт autonomy_vector_evidence (кэш векторных
	// свидетельств родителя для continuation).
	AutonomyVectorEvidence map[pyx.RefKey]pyx.M
	// GeometryInputSha256 — порт geometry_input_sha256.
	GeometryInputSha256 string
	// RetainedGeometry — порт retained_geometry (родительский отчёт с ключом).
	RetainedGeometry *[2]any
	// LocalGeometryReports — порт local_geometry_reports.
	LocalGeometryReports map[string]pyx.M
	// LocalAuditPages — порт local_audit_pages.
	LocalAuditPages map[pyx.RefKey]pyx.M
	// ReferenceSearchInstructions — порт reference_search_instructions.
	ReferenceSearchInstructions string
	// ReferenceFormulaInstructions — порт reference_formula_instructions.
	ReferenceFormulaInstructions string
}

// NewRoleExecutor — конструктор.
func NewRoleExecutor(q Queue, job pyx.M, manifest pyx.M, prepared pyx.M, transport Transport, replayOnly bool) *RoleExecutor {
	re := &RoleExecutor{Queue: q, Job: job, Manifest: manifest, Prepared: prepared, Transport: transport, ReplayOnly: replayOnly}
	re.Pages = map[pyx.RefKey]pyx.M{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm, _ := p.(pyx.M)
		if pm != nil {
			re.Pages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
		}
	}
	return re
}

// GeometryContext — порт geometry_context(): векторные свидетельства страниц
// для reader (autonomy). Бюджет 450000 байт, усечение paths пополам.
func (e *RoleExecutor) GeometryContext(refs pyx.L) pyx.L {
	result := pyx.L{}
	budget := 450000
	for _, refAny := range refs {
		ref := refAny.(pyx.M)
		processing.Guard(e.Job)
		key := pyx.RefKey{FileID: pyx.GetS(ref, "fileId"), Page: pyx.Num(pyx.Get(ref, "page"))}
		page := e.Pages[key]
		if page == nil {
			continue
		}
		var evidence pyx.M
		func() {
			defer func() { _ = recover() }()
			raw, err := e.Queue.PreparedBlob(e.Job, pyx.GetS(e.Prepared, "inputSha256"), pyx.GetS(page, "id"))
			if err != nil {
				return
			}
			vectorPage, err := geometry.VectorPage(raw, page)
			if err != nil {
				return
			}
			evidence = GeometryEvidence(vectorPage)
		}()
		if evidence == nil || len(pyx.GetL(evidence, "paths")) == 0 {
			continue
		}
		limit := budget
		if limit > 80000 {
			limit = 80000
		}
		for len(canonjson.MustCanonical(evidence)) > limit && len(pyx.GetL(evidence, "paths")) > 0 {
			paths := pyx.GetL(evidence, "paths")
			oldCount := len(paths)
			evidence["paths"] = paths[:oldCount/2]
			indices := pyx.L{}
			for _, p := range pyx.GetL(evidence, "paths") {
				indices = append(indices, pyx.Get(p.(pyx.M), "pathIndex"))
			}
			evidence["pathIndices"] = indices
			evidence["omittedPaths"] = pyx.Num(pyx.Get(evidence, "omittedPaths")) + int64(oldCount-len(indices))
			words := pyx.GetL(evidence, "words")
			if len(words) > 600 {
				evidence["words"] = words[:600]
			}
		}
		size := len(canonjson.MustCanonical(evidence))
		if len(pyx.GetL(evidence, "paths")) > 0 && size <= budget {
			evidence = geometry.Wire(evidence).(pyx.M)
			if e.AutonomyVectorEvidence == nil {
				e.AutonomyVectorEvidence = map[pyx.RefKey]pyx.M{}
			}
			e.AutonomyVectorEvidence[pyx.RefKey{FileID: pyx.GetS(evidence, "fileId"), Page: pyx.Num(pyx.Get(evidence, "page"))}] = evidence
			result = append(result, evidence)
			budget -= size
		}
	}
	return result
}

// GeometryMeasurement — порт geometry_measurement(): программный обмер вне
// provider data; только точные профили источников.
func (e *RoleExecutor) GeometryMeasurement(coverage pyx.L, entities []pyx.M, rows []pyx.M) pyx.M {
	plans := geometry.GeometryProfiles()
	selected := map[string]bool{}
	for _, p := range plans {
		selected[pyx.GetS(p.(pyx.M), "pagePdfSha256")] = true
	}
	refs := []pyx.M{}
	for _, c := range coverage {
		cm, _ := c.(pyx.M)
		if cm != nil && (pyx.GetS(cm, "status") == "read" || pyx.GetS(cm, "status") == "no_work" ||
			pyx.GetS(cm, "status") == "unreadable") {
			refs = append(refs, cm)
		}
	}
	pageKeys := pyx.L{}
	for _, r := range refs {
		k := pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}
		var sha any
		if page := e.Pages[k]; page != nil {
			sha = pyx.Get(page, "pagePdfSha256")
		}
		pageKeys = append(pageKeys, pyx.L{k.FileID, k.Page, sha})
	}
	cacheKey := Digest(pyx.L{geometry.Version, plans, refs, entities, rows, pageKeys})
	e.GeometryInputSha256 = cacheKey
	if e.LocalGeometryReports == nil {
		e.LocalGeometryReports = map[string]pyx.M{}
	}
	if e.RetainedGeometry != nil && pyx.Str((*e.RetainedGeometry)[0]) == cacheKey {
		e.LocalGeometryReports[cacheKey] = pyx.DeepCopyM((*e.RetainedGeometry)[1].(pyx.M))
	}
	if e.LocalGeometryReports[cacheKey] == nil {
		records := []geometry.GeometryPageRecord{}
		for _, ref := range refs {
			processing.Guard(e.Job)
			k := pyx.RefKey{FileID: pyx.GetS(ref, "fileId"), Page: pyx.Num(pyx.Get(ref, "page"))}
			page := e.Pages[k]
			if page == nil {
				continue
			}
			var raw []byte
			if selected[pyx.GetS(page, "pagePdfSha256")] {
				data, err := e.Queue.PreparedBlob(e.Job, pyx.GetS(e.Prepared, "inputSha256"), pyx.GetS(page, "id"))
				if err != nil {
					panic(err)
				}
				raw = data
			}
			records = append(records, geometry.GeometryPageRecord{Raw: raw, Prepared: page})
		}
		report := geometry.BuildReport(records, entities, rows, plans)
		e.LocalGeometryReports = map[string]pyx.M{cacheKey: report}
	}
	return pyx.DeepCopyM(e.LocalGeometryReports[cacheKey])
}

// LocalSourceEvidence — порт local_source_evidence(): полные локальные aids
// для coverage-аудита; никогда не в provider data.
func (e *RoleExecutor) LocalSourceEvidence(refs pyx.L) pyx.L {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.LocalAuditPages == nil {
		e.LocalAuditPages = map[pyx.RefKey]pyx.M{}
	}
	result := pyx.L{}
	for _, refAny := range refs {
		ref := refAny.(pyx.M)
		key := pyx.RefKey{FileID: pyx.GetS(ref, "fileId"), Page: pyx.Num(pyx.Get(ref, "page"))}
		if _, ok := e.LocalAuditPages[key]; !ok {
			processing.Guard(e.Job)
			page := e.Pages[key]
			if page == nil {
				panic(rb("three_agent_original_page_unknown"))
			}
			raw, err := e.Queue.PreparedBlob(e.Job, pyx.GetS(e.Prepared, "inputSha256"), pyx.GetS(page, "id"))
			if err != nil {
				panic(err)
			}
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != pyx.GetS(page, "pagePdfSha256") {
				panic(rb("page_blob_hash_mismatch"))
			}
			e.LocalAuditPages[key] = prep.ExtractReadingPage(raw, page, true)
		}
		result = append(result, e.LocalAuditPages[key])
	}
	return result
}

// PageEvidence — порт page_evidence(): bounded подсказки страниц с кэшем.
func (e *RoleExecutor) PageEvidence(refs pyx.L) pyx.L {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ReadingPages == nil {
		e.ReadingPages = map[pyx.RefKey]pyx.M{}
	}
	result := pyx.L{}
	for _, refAny := range refs {
		ref := refAny.(pyx.M)
		key := pyx.RefKey{FileID: pyx.GetS(ref, "fileId"), Page: pyx.Num(pyx.Get(ref, "page"))}
		if _, ok := e.ReadingPages[key]; !ok {
			processing.Guard(e.Job)
			page := e.Pages[key]
			if page == nil {
				panic(rb("three_agent_original_page_unknown"))
			}
			raw, err := e.Queue.PreparedBlob(e.Job, pyx.GetS(e.Prepared, "inputSha256"), pyx.GetS(page, "id"))
			if err != nil {
				panic(err)
			}
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != pyx.GetS(page, "pagePdfSha256") {
				panic(rb("page_blob_hash_mismatch"))
			}
			var aid pyx.M
			func() {
				defer func() {
					if r := recover(); r != nil {
						err := rb("page_reading_failed")
						panic(referenceDiagnostic(err, pyx.M{"fileId": key.FileID, "page": key.Page,
							"errorType": "panic", "newModelCallStarted": false}))
					}
				}()
				aid = prep.BoundedPage(prep.CachedReadingPage(raw, page, ""), key.FileID, key.Page, 24000)
				tbl := append(prep.NumberedTableEvidenceLines(raw), prep.CartogramLegendEvidenceLines(raw)...)
				if len(tbl) > 0 {
					aid["nativeLines"] = append(tbl, pyx.GetL(aid, "nativeLines")...)
				}
			}()
			e.ReadingPages[key] = aid
		}
		result = append(result, e.ReadingPages[key])
	}
	return result
}

// RequireSavedCall — порт require_saved_call.
func (e *RoleExecutor) RequireSavedCall(role, partID string) pyx.M {
	if !e.ReplayOnly {
		return nil
	}
	key := Phases[role] + ".three." + partID
	var saved pyx.M
	for _, c := range e.Queue.AgentCalls(e.Job) {
		if pyx.GetS(c, "phase") == key {
			saved = c
			break
		}
	}
	if saved == nil {
		panic(referenceDiagnostic(rb("three_agent_saved_work_missing"), pyx.M{"role": role,
			"partId": partID, "callKey": key, "replayOnly": true, "newCallStarted": false}))
	}
	if (pyx.GetS(saved, "state") != "completed" && pyx.GetS(saved, "state") != "received") || pyx.Get(saved, "raw_output_json") == nil {
		panic(rb("three_agent_saved_response_not_confirmed"))
	}
	return saved
}

var nonRefRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)

// ProviderSchema — порт provider_schema (Structured Outputs subset).
func ProviderSchema(role string, manifest pyx.M) pyx.M {
	canonical := ResponseSchema(role)
	// Политические расширения схемы — через hook (quantity accounting и др.).
	canonical = applySchemaExtensions(canonical, role, manifest)
	definitions := pyx.GetM(canonical, "$defs")
	contract := LoadContract()
	var profile pyx.M
	for _, r := range pyx.GetL(contract, "roles") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "id") == role {
			profile = rm
		}
	}
	root := pyx.DeepCopyM(pyx.GetM(definitions, pyx.GetS(profile, "responseDefinition")))
	wanted := map[string]bool{}
	unsupported := map[string]bool{"allOf": true, "not": true, "if": true, "then": true, "else": true,
		"dependentRequired": true, "dependentSchemas": true, "minLength": true, "maxLength": true, "$schema": true}
	var lower func(value any) any
	lower = func(value any) any {
		if l, ok := value.([]any); ok {
			out := pyx.L{}
			for _, v := range l {
				out = append(out, lower(v))
			}
			return out
		}
		m, ok := value.(pyx.M)
		if !ok {
			return value
		}
		out := pyx.M{}
		if ref, ok := m["$ref"].(string); ok {
			parts := strings.Split(ref, "/")
			wanted[parts[len(parts)-1]] = true
		}
		for k, v := range m {
			if unsupported[k] && k != "$ref" {
				continue
			}
			out[k] = lower(v)
		}
		if c, ok := m["const"]; ok {
			delete(out, "const")
			out["enum"] = pyx.L{c}
			if _, ok := out["type"]; !ok {
				if _, isStr := c.(string); isStr {
					out["type"] = "string"
				} else {
					out["type"] = "boolean"
				}
			}
		}
		if pyx.GetS(out, "type") == "array" {
			if _, ok := out["items"]; !ok {
				out["items"] = pyx.M{"type": "string"}
			}
		}
		if pyx.GetS(out, "type") == "object" {
			if props, ok := out["properties"].(pyx.M); ok {
				// Python: list(properties) в порядке вставки; Go map порядок не
				// хранит — детерминированная сортировка (required семантически
				// неупорядочен, отпечаток запроса стабилен).
				keys := []string{}
				for k := range props {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				required := pyx.L{}
				for _, k := range keys {
					required = append(required, k)
				}
				out["required"] = required
			}
		}
		return out
	}
	if role == "composer" || role == "reviewer" {
		// Все правила проверяет детерминированный движок (CheckRow,
		// NumericReviewResult, SourceChecks), а RecoverRuleCheckCoverage
		// заполняет отчёт (у ревьюера — pass, если все rowChecks/entityChecks
		// прошли, иначе needs_review). Без maxItems=0 локальная модель тратила
		// весь лимит вывода на эссе в ruleChecks вместо rows/rowChecks.
		if props := pyx.GetM(pyx.GetM(root, "properties"), "outputs"); props != nil {
			if outProps := pyx.GetM(props, "properties"); outProps != nil {
				outProps["ruleChecks"] = pyx.M{"type": "array", "maxItems": int64(0), "items": pyx.M{"type": "string"}}
			}
		}
	}
	root = lower(root).(pyx.M)
	sent := pyx.M{}
	for lenDiff(wanted, sent) {
		missing := []string{}
		for k := range wanted {
			if _, ok := sent[k]; !ok {
				missing = append(missing, k)
			}
		}
		sort.Strings(missing)
		name := missing[0]
		sent[name] = lower(pyx.Get(definitions, name))
	}
	root["$defs"] = sent
	return root
}

func lenDiff(wanted map[string]bool, sent pyx.M) bool {
	for k := range wanted {
		if _, ok := sent[k]; !ok {
			return true
		}
	}
	return false
}

// responseMetadata — порт provider_io.response_metadata.
func responseMetadata(data pyx.M, model string) pyx.M {
	result := pyx.M{"model": pyx.Get(data, "model"), "service_tier": pyx.Get(data, "service_tier")}
	if result["model"] == nil {
		result["model"] = model
	}
	if result["service_tier"] == nil {
		result["service_tier"] = "default"
	}
	if id, ok := data["id"].(string); ok {
		result["id"] = id
	}
	if usage, ok := data["usage"].(pyx.M); ok {
		result["usage"] = usage
	}
	calls := 0
	searches := 0
	for _, item := range pyx.GetL(data, "output") {
		im, _ := item.(pyx.M)
		if im != nil && pyx.GetS(im, "type") == "web_search_call" {
			calls++
			action := pyx.GetM(im, "action")
			if pyx.GetS(action, "type") == "search" {
				searches++
			}
		}
	}
	if calls > 0 {
		result["toolUsage"] = pyx.M{"webToolCalls": calls, "webSearchCalls": searches}
	}
	return result
}

// Call — порт RoleExecutor.call (базовый путь без факультативных политик).
func (e *RoleExecutor) Call(role, partID string, scopePages pyx.L, originalPages pyx.L, data pyx.M) (pyx.M, pyx.M) {
	phase := Phases[role]
	key := phase + ".three." + partID
	saved := e.RequireSavedCall(role, partID)
	// Дедупликация оригиналов: каждая страница один раз.
	origDedup := map[pyx.RefKey]pyx.M{}
	for _, r := range originalPages {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
		origDedup[k] = pyx.M{"fileId": pyx.Get(rm, "fileId"), "page": pyx.Get(rm, "page"), "region": nil}
	}
	originals := pyx.L{}
	for _, r := range origDedup {
		originals = append(originals, r)
	}
	sortRefs(originals)
	roleRules := RoleRules(role, e.Manifest)
	projectQuantities := vor.Enabled(e.Manifest)
	if projectQuantities && (role == "composer" || role == "reviewer") {
		data = pyx.DeepCopyM(data)
		data["projectQuantityRegister"] = vor.Register(pyx.GetL(data, "entities"))
	}
	context := pyx.M{"contractVersion": pyx.GetS(Policy(), "version"), "policy": Policy(), "role": role,
		"partId": partID, "scopePages": scopePages, "originalPages": originals, "rules": roleRules, "data": data}
	if prep.PageReadingEnabled(e.Manifest) {
		aids := e.PageEvidence(originals)
		if role != "reader" {
			// Читатель цитирует sourceTokens — ему нужны полные боксы;
			// composer/reviewer работают по тексту, боксы им не нужны и
			// съедают окно (вызов reviewer'а упирался в num_ctx).
			aids = CompactPageEvidence(aids)
		}
		// Окно платформы OLLAMA_NUM_CTX=45056: резерв под вывод 8192 токена у
		// композитора и 4096 у читателя/ревьюера (потолок шлюза ai_responses).
		// Полный запрос (system + rules + data + pageEvidence) держим в ролевом
		// бюджете, иначе Ollama 0.40 без --context-shift отклоняет вызов 400
		// "prompt is longer than the context length".
		ctxBytes := len(canonjson.MustCanonical(context))
		available := promptBytesBudget(role) - ctxBytes - len(Instructions(role)) - 4096
		if len(aids) > 0 && available < len(aids)*512 {
			dataSizes := []string{}
			if dm, ok := context["data"].(pyx.M); ok {
				for k, v := range dm {
					dataSizes = append(dataSizes, fmt.Sprintf("%s=%d", k, len(canonjson.MustCanonical(v))))
				}
			}
			sort.Strings(dataSizes)
			log.Printf("context_size_limit role=%s part=%s budget=%d ctx=%d rules=%d data=%d instr=%d available=%d aids=%d keys=%s",
				role, partID, promptBytesBudget(role), ctxBytes, len(canonjson.MustCanonical(context["rules"])),
				len(canonjson.MustCanonical(context["data"])), len(Instructions(role)), available, len(aids), strings.Join(dataSizes, ","))
			panic(processing.NewLimit("executor_context_size_limit", nil, nil, phase))
		}
		// Потолок 32 КБ/страницу (40 КБ для одиночной), но суммарно pageEvidence
		// не превышает available: BoundedPage оставляет табличные пары и числовые
		// строки, а остаток честно учитывает в omittedNativeLines.
		limit := 32000
		if len(aids) == 1 {
			limit = 40000
		}
		if len(aids) > 0 {
			if per := available / len(aids); per < limit {
				limit = per
			}
		}
		evidence := pyx.L{}
		for i, a := range aids {
			ref := originals[i].(pyx.M)
			evidence = append(evidence, prep.BoundedPage(a.(pyx.M), pyx.GetS(ref, "fileId"), pyx.Num(pyx.Get(ref, "page")), limit))
		}
		context["pageEvidence"] = evidence
	}
	exclusiveChainInputs := role == "composer" && ChainInputsEnabled(e.Manifest)
	if exclusiveChainInputs {
		context["composerChainInputsPolicy"] = pyx.DeepCopy(ChainInputsPolicy)
	}
	autonomous := AutonomyEnabled(e.Manifest)
	if autonomous {
		context["oknAutonomyPolicy"] = pyx.DeepCopy(AutonomyPolicy)
		if role == "reader" {
			context["geometryEvidence"] = e.GeometryContext(originals)
		}
	}
	normative := NormativeEnabled(e.Manifest)
	var chosenNormative pyx.M
	if normative {
		if saved := pyx.GetM(data, "normativeSources"); saved != nil {
			chosenNormative = saved
		} else {
			chosenNormative = NormativeSelection(e.Manifest, role, toMList(pyx.GetL(data, "entities")))
		}
		context["normativeSources"] = chosenNormative
	}
	conciseSpecification := role == "composer" && ConciseSpecificationEnabled(e.Manifest)
	if conciseSpecification {
		context["conciseSpecificationPolicy"] = pyx.DeepCopy(ConciseSpecificationPolicy)
	}
	snapshot := Digest(context)
	context["inputSnapshotSha256"] = snapshot
	validationContext := pyx.M{"inputSnapshotSha256": snapshot, "partId": partID, "scopePages": scopePages,
		"knownPages": pyx.L{}, "originalPages": originals,
		"requiredRuleIds": ruleIDs(roleRules), "entities": pyx.GetL(data, "entities"),
		"rows": pyx.GetL(data, "rows"), "rowContextHashes": pyx.Get(data, "rowContextHashes"),
		"parameterAnswers": pyx.Get(data, "parameterAnswers"), "webSourceUrls": pyx.L{}}
	if validationContext["rowContextHashes"] == nil {
		validationContext["rowContextHashes"] = pyx.M{}
	}
	if validationContext["parameterAnswers"] == nil {
		validationContext["parameterAnswers"] = pyx.L{}
	}
	if conciseSpecification {
		validationContext["conciseSpecificationPolicy"] = pyx.DeepCopy(ConciseSpecificationPolicy)
	}
	if normative {
		validationContext["normativeSources"] = chosenNormative
	}
	if pe := pyx.Get(context, "pageEvidence"); pe != nil {
		validationContext["pageEvidence"] = pe
	}
	if autonomous {
		validationContext["oknAutonomyPolicy"] = pyx.DeepCopy(AutonomyPolicy)
		if ge := pyx.Get(context, "geometryEvidence"); ge != nil {
			validationContext["geometryEvidence"] = ge
		} else {
			validationContext["geometryEvidence"] = pyx.L{}
		}
		if q := pyx.Get(data, "questionsForResolution"); q != nil {
			validationContext["questionsForResolution"] = q
		} else {
			validationContext["questionsForResolution"] = pyx.L{}
		}
		if m := pyx.Get(data, "autonomousMeasurements"); m != nil {
			validationContext["autonomousMeasurements"] = m
		} else {
			validationContext["autonomousMeasurements"] = pyx.L{}
		}
	}
	for k := range e.Pages {
		validationContext["knownPages"] = append(pyx.GetL(validationContext, "knownPages"),
			pyx.M{"fileId": k.FileID, "page": k.Page, "region": nil})
	}
	if projectQuantities {
		validationContext["projectQuantityPolicy"] = pyx.DeepCopy(vor.POLICY)
	}
	if vor.AccountingEnabled(e.Manifest) {
		validationContext["quantityAccountingPolicy"] = pyx.DeepCopy(vor.QuantityAccountingPolicy)
		if pqc := pyx.Get(data, "projectQuantityDecisionContext"); pqc != nil {
			validationContext["projectQuantityDecisionContext"] = pqc
		} else {
			validationContext["projectQuantityDecisionContext"] = pyx.L{}
		}
	}
	if role == "reader" {
		validationContext["readerContextSourceRefs"] = ReaderContextSources(data)
	}
	if inventory.Enabled(e.Manifest) {
		validationContext["sourceInventoryPolicy"] = pyx.DeepCopy(inventory.Policy)
	}
	sectionEnabled, ancillaryEnabled := vor.CoordinationPolicies(e.Manifest)
	coordinated := (role == "composer" || role == "reviewer") && (sectionEnabled || ancillaryEnabled)
	if coordinated {
		if sectionEnabled {
			context["sectionCoordinationPolicy"] = pyx.DeepCopy(vor.SectionPolicy)
			validationContext["sectionCoordinationPolicy"] = pyx.DeepCopy(vor.SectionPolicy)
		}
		if ancillaryEnabled {
			context["ancillaryReviewPolicy"] = pyx.DeepCopy(vor.AncillaryPolicy)
			validationContext["ancillaryReviewPolicy"] = pyx.DeepCopy(vor.AncillaryPolicy)
		}
		delete(context, "inputSnapshotSha256")
		snapshot = Digest(context)
		context["inputSnapshotSha256"] = snapshot
		validationContext["inputSnapshotSha256"] = snapshot
		if aux := pyx.Get(data, "coordinationAuxiliary"); aux != nil {
			validationContext["coordinationAuxiliary"] = aux
		} else {
			validationContext["coordinationAuxiliary"] = pyx.M{}
		}
	}
	completing := completion.Enabled(e.Manifest)
	if completing {
		context["calculationCompletionPolicy"] = pyx.DeepCopy(completion.Policy)
		delete(context, "inputSnapshotSha256")
		snapshot = Digest(context)
		context["inputSnapshotSha256"] = snapshot
		validationContext["inputSnapshotSha256"] = snapshot
	}
	validationContext["findings"] = pyx.Get(data, "findings")
	if validationContext["findings"] == nil {
		validationContext["findings"] = pyx.L{}
	}
	contentText := canonjson.MustCanonical(context)
	if len(contentText) > 2*1024*1024 {
		panic(processing.NewLimit("executor_context_size_limit", nil, nil, phase))
	}
	if len(originals) > processing.MaxPages {
		panic(processing.NewLimit("executor_pilot_page_limit", nil, nil, phase))
	}
	// Доставка оригиналов: страницы без изображений (базовый путь).
	delivery := pyx.L{}
	for _, refAny := range originals {
		processing.Guard(e.Job)
		ref := refAny.(pyx.M)
		page := e.Pages[pyx.RefKey{FileID: pyx.GetS(ref, "fileId"), Page: pyx.Num(pyx.Get(ref, "page"))}]
		if page == nil {
			panic(rb("three_agent_original_page_unknown"))
		}
		receipt := pyx.M{"fileId": pyx.Get(ref, "fileId"), "page": pyx.Get(ref, "page"), "region": nil,
			"pagePdfSha256": pyx.Get(page, "pagePdfSha256")}
		delivery = append(delivery, receipt)
	}
	content := pyx.L{pyx.M{"type": "input_text", "text": contentText}}
	for _, r := range delivery {
		content = append(content, pyx.M{"type": "input_text", "text": canonjson.MustCanonical(r)})
	}
	body := pyx.M{"model": ModelFor(phase), "store": false, "max_output_tokens": int64(processing.MaxOutputTokens),
		"input": pyx.L{
			pyx.M{"role": "system", "content": Instructions(role)},
			pyx.M{"role": "user", "content": content}},
		"text": pyx.M{"format": pyx.M{"type": "json_schema", "name": "inzh_three_" + role, "strict": true,
			"schema": ProviderSchema(role, e.Manifest)}}}
	if exclusiveChainInputs {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + ChainInputsInstructions
	}
	if normative {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + NormativeInstructions
	}
	if autonomous {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + AutonomyInstructions
	}
	if completing {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + completion.Instructions
	}
	if coordinated {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + vor.CoordinationInstructions
	}
	if projectQuantities {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + vor.ProjectQuantityInstructions
	}
	if vor.AccountingEnabled(e.Manifest) {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + vor.AccountingInstructions
	}
	if conciseSpecification {
		pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + ConciseSpecificationInstructions
	}
	if role == "composer" {
		if qp := pyx.GetM(data, "repairPlan"); qp != nil && len(pyx.GetL(qp, "questionReview")) > 0 {
			pyx.GetL(body, "input")[0].(pyx.M)["content"] = pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content") + vor.RemarkReviewInstructions
		}
	}
	var compactSources map[string]any
	if CompactEnabled(e.Manifest) {
		compactSources = CompactReplyContract(body, context, phase)
	}
	var existing pyx.M
	for _, c := range e.Queue.AgentCalls(e.Job) {
		if pyx.GetS(c, "phase") == key {
			existing = c
			break
		}
	}
	configureOutputBudget(body, role, existing)
	digest := Digest(body)
	requestBytes := len(canonjson.MustCanonical(body))
	if requestBytes > MaxRequestBytes {
		panic(processing.NewLimit("executor_context_size_limit", nil, nil, phase))
	}
	if role == "reviewer" {
		if hook, ok := e.Job["_reviewer_request_preflight"].(func(pyx.M)); ok {
			scopePairs := pyx.L{}
			for _, r := range scopePages {
				if rm, ok := r.(pyx.M); ok {
					scopePairs = append(scopePairs, pyx.L{pyx.Get(rm, "fileId"), pyx.Get(rm, "page")})
				}
			}
			hook(pyx.M{"partId": partID, "rowIds": stringsToAnyIface(rowIDsOf(toMList(pyx.GetL(data, "rows")))),
				"scopePages": scopePairs, "contextBytes": int64(len(contentText)),
				"requestBytes": int64(requestBytes), "originalPages": int64(len(originals))})
			panic(&RequestPrepared{})
		}
	}
	processing.Guard(e.Job)
	var record pyx.M
	fresh := false
	if e.ReplayOnly {
		record = saved
	} else {
		record, fresh, _ = e.Queue.ReserveAgentCall(e.Job, key, digest, pyx.GetS(body, "model"), Names[role])
	}
	if !fresh && pyx.GetS(record, "request_sha256") != digest {
		// Платформенная адаптация: восстановленный из JSONB контекст может
		// отличаться канонической формой чисел (612 vs 612.0) — дайджест
		// расходится при идентичном содержании. Оплаченный ответ уже прошёл
		// валидацию — переиспользуем его вместо бесконечного перезапроса
		// (иначе каждый claim сбрасывал запись и гонял платный вызов заново,
		// каскадно инвалидируя composer/reviewer весь прогон).
		completedReuse := pyx.GetS(record, "state") == "completed" && pyx.GetM(record, "raw_output_json") != nil
		if !completedReuse {
			if resetter, ok := e.Queue.(interface {
				ResetAgentCall(job pyx.M, phase string) error
			}); ok {
				if rerr := resetter.ResetAgentCall(e.Job, key); rerr == nil {
					record, fresh, _ = e.Queue.ReserveAgentCall(e.Job, key, digest, pyx.GetS(body, "model"), Names[role])
				}
			}
			if !fresh && pyx.GetS(record, "request_sha256") != digest {
				err := rb("three_agent_paid_request_mismatch")
				panic(err)
			}
		}
	}
	metrics := pyx.M{"threeAgentContract": Policy(), "model": pyx.Get(body, "model"), "requestSha256": digest,
		"requestBytes": int64(requestBytes), "contextBytes": int64(len(contentText)),
		"imageCount": int64(len(delivery)), "imageBytes": int64(0), "originalDelivery": delivery,
		"maxOutputTokens": pyx.Get(body, "max_output_tokens"), "compactSourceCount": int64(len(compactSources))}
	if normative {
		metrics["normativeSelectionSha256"] = pyx.Get(chosenNormative, "selectionSha256")
	}
	if autonomous && role == "reader" {
		digests := pyx.L{}
		for _, e := range pyx.GetL(context, "geometryEvidence") {
			em := e.(pyx.M)
			digests = append(digests, pyx.M{"fileId": pyx.Get(em, "fileId"), "page": pyx.Get(em, "page"), "sha256": Digest(em)})
		}
		metrics["geometryPageDigests"] = digests
	}
	if role == "reviewer" {
		if cp := pyx.Get(data, "contextPacking"); cp != nil {
			metrics["reviewerContextPacking"] = pyx.DeepCopy(cp)
		}
	}
	if role == "reviewer" {
		if plan := pyx.Get(data, "engineeringEvidencePlan"); plan != nil {
			metrics["engineeringEvidenceRequest"] = pyx.M{"plan": pyx.DeepCopy(plan),
				"relatedRows":   pyx.DeepCopy(pyx.Get(data, "relatedObjectRows")),
				"originalPages": pyx.DeepCopy(originals)}
		}
	}
	var output pyx.M
	duration := 0
	if fresh {
		if rac, ok := e.Queue.(interface {
			RecordContext(job pyx.M, phase string, receipt pyx.M) error
		}); ok {
			_ = rac
		}
		if rc, ok := e.Queue.(QueueRecorder); ok {
			rc.RecordContext(e.Job, key, pyx.M{"input": pyx.M{"requestHash": digest}, "contract": Policy(),
				"role": role, "context": context, "delivery": delivery,
				"requestMaxOutputTokens": pyx.Get(body, "max_output_tokens"),
				"requestText":            contentText,
				"deliveryTexts":          deliveryTexts(content)})
		}
		started := time.Now()
		processing.Progress(e.Job, phase, "running", Names[role]+" · "+partID, nil)
		finishActivity := processing.Activity(e.Job, e.Manifest, phase, Names[role], phase)
		var response pyx.M
		var err error
		retriedEmpty := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					finishActivity(r)
					panic(r)
				}
				finishActivity(nil)
			}()
			response, err = e.Transport(body)
			// Дегенеративный режим модели: мгновенный пустой ответ (EOF на
			// парсе через ~30с). Один ретрай прямо в вызове.
			if err == nil && !retriedEmpty {
				retriedEmpty = true
				empty := len(pyx.GetL(response, "output")) > 0
				for _, itAny := range pyx.GetL(response, "output") {
					it, _ := itAny.(pyx.M)
					if it == nil {
						continue
					}
					for _, partAny := range pyx.GetL(it, "content") {
						part, _ := partAny.(pyx.M)
						if part != nil && pyx.GetS(part, "text") != "" {
							empty = false
							break
						}
					}
				}
				if empty {
					log.Printf("empty model response — retry once")
					response, err = e.Transport(body)
				}
			}
		}()
		if err != nil {
			code := "openai_response_unknown"
			if rbErr, ok := err.(*contracts.RuleBlock); ok {
				code = rbErr.Code
			}
			state := "failed"
			if strings.Contains(code, "unknown") {
				state = "unknown"
			}
			_ = e.Queue.FinishAgentCall(e.Job, key, state, nil, metrics, int(time.Since(started).Milliseconds()), code)
			panic(err)
		}
		envelope := response
		texts := []string{}
		for _, item := range pyx.GetL(envelope, "output") {
			im, _ := item.(pyx.M)
			if im == nil || pyx.GetS(im, "type") != "message" {
				continue
			}
			for _, p := range pyx.GetL(im, "content") {
				pm, _ := p.(pyx.M)
				if pm == nil || pyx.GetS(pm, "type") != "output_text" {
					continue
				}
				if text, ok := pm["text"].(string); ok {
					texts = append(texts, text)
				}
			}
		}
		text := ""
		if len(texts) == 1 {
			text = texts[0]
		}
		incompleteReason := pyx.Get(pyx.GetM(envelope, "incomplete_details"), "reason")
		output = pyx.M{"rawResponse": response, "status": pyx.Get(envelope, "status"),
			"textCount": int64(len(texts)), "text": text, "incompleteReason": incompleteReason,
			"internetReceipt": pyx.M{"checkedAt": nil, "calls": pyx.L{}, "citations": pyx.L{}}}
		duration = int(time.Since(started).Milliseconds())
		for k, v := range responseMetadata(envelope, pyx.GetS(body, "model")) {
			metrics[k] = v
		}
		_ = e.Queue.ReceiveAgentResponse(e.Job, key, output, metrics, duration)
	} else {
		raw := pyx.GetM(record, "raw_output_json")
		metrics = pyx.M{"maxOutputTokens": pyx.Get(body, "max_output_tokens")}
		for k, v := range pyx.GetM(record, "response_json") {
			metrics[k] = v
		}
		duration = int(pyx.Num(pyx.Get(record, "duration_ms")))
		if raw == nil {
			panic(rb("three_agent_saved_response_not_confirmed"))
		}
		output = pyx.M{"rawResponse": pyx.Get(raw, "rawResponse"), "status": pyx.Get(raw, "status"),
			"textCount": pyx.Get(raw, "textCount"), "text": pyx.Get(raw, "text"),
			"incompleteReason": pyx.Get(raw, "incompleteReason"),
			"internetReceipt":  pyx.Get(raw, "internetReceipt")}
		if output["internetReceipt"] == nil {
			output["internetReceipt"] = pyx.M{"checkedAt": nil, "calls": pyx.L{}, "citations": pyx.L{}}
		}
	}
	var compactM pyx.M
	if compactSources != nil {
		compactM = pyx.M{}
		for k, v := range compactSources {
			compactM[k] = v
		}
	}
	return e.acceptReplayGuard(role, partID, key, data, validationContext, compactM, record, output, metrics,
		duration, fresh, digest, snapshot, func() (pyx.M, pyx.M) {
			return e.Call(role, partID, scopePages, originalPages, data)
		})
}

// QueueRecorder — опциональный интерфейс записи контекста.
type QueueRecorder interface {
	RecordContext(job pyx.M, phase string, receipt pyx.M) error
}

func deliveryTexts(content pyx.L) []string {
	out := []string{}
	for i, part := range content {
		pm, _ := part.(pyx.M)
		if pm == nil || i == 0 {
			continue
		}
		if pyx.GetS(pm, "type") == "input_text" {
			if t, ok := pm["text"].(string); ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// acceptReplayGuard — платформенная защита от «отравленного» реплея: если
// сохранённый ответ больше не проходит разбор/валидацию (ответ был обрезан,
// правила валидации эволюционировали), запись сбрасывается и вызов
// выполняется заново один раз. Локальная модель — повтор бесплатен; в
// референсе (платные вызовы) здесь была жёсткая остановка.
func (e *RoleExecutor) acceptReplayGuard(role, partID, key string, data, validationContext, compactSources, record, output, metrics pyx.M,
	duration int, fresh bool, digest, snapshot string, retry func() (pyx.M, pyx.M)) (res pyx.M, rec pyx.M) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if fresh {
			panic(r)
		}
		if _, stopped := r.(*processing.ProcessingStopped); stopped {
			panic(r)
		}
		resetter, ok := e.Queue.(interface {
			ResetAgentCall(job pyx.M, phase string) error
		})
		if !ok {
			panic(r)
		}
		if err := resetter.ResetAgentCall(e.Job, key); err != nil {
			panic(r)
		}
		res, rec = retry()
	}()
	return e.AcceptOutput(role, partID, key, data, validationContext, compactSources, record, output, metrics, duration, fresh, digest, snapshot)
}

// NormalizeWire — разбор compact-ссылок, детерминированные recovery и
// строгая валидация ответа роли. Выделено из AcceptOutput: офлайн-проверка
// сохранённых ответов (journal-фикстуры) гоняет тот же код, что и боевой
// путь, — новые классы ошибок ловятся тестами, а не ночными прогонами.
// Паникует ContractError/RuleBlock с кодом нарушения.
func NormalizeWire(role string, wire, validationContext, compactSources, data, manifest, metrics pyx.M) pyx.M {
	if len(compactSources) > 0 {
		wire = ExpandSources(wire, compactSources).(pyx.M)
	}
	var recovery pyx.M

	wire, recovery = RecoverFileIDPrefixes(wire, validationContext)
	if recovery != nil {
		metrics["fileIdPrefixRecovery"] = recovery
	}
	wire, recovery = RecoverReaderOperationIntents(role, wire, validationContext)
	if recovery != nil {
		metrics["readerOperationIntents"] = recovery
	}
	if role == "composer" {
		wire, recovery = NormalizeChainInputs(wire, manifest, toMList(pyx.GetL(data, "entities")))
		if recovery != nil {
			metrics["composerChainInputRecovery"] = recovery
		}
		if normalized := NormalizeMeasuredFormulas(wire, manifest); len(normalized) > 0 {
			metrics["measuredFormulaAliases"] = normalized
		}
		wire, recovery = RecoverInvalidCalculationChains(role, wire, manifest)
		if recovery != nil {
			metrics["invalidChainRecovery"] = recovery
		}
	}
	wire, recovery = PublishingReply(role, wire, validationContext)
	if recovery != nil {
		metrics["conciseSpecificationPublishing"] = recovery
	}
	wire, recovery = RecoverSnapshotEcho(wire, validationContext, metrics)
	if recovery != nil {
		metrics["snapshotEchoRecovery"] = recovery
	}
	wire, recovery = RecoverPartIdEcho(wire, validationContext)
	if recovery != nil {
		metrics["partIdEchoRecovery"] = recovery
	}
	wire, recovery = RecoverSpacedFileIDs(wire)
	if recovery != nil {
		metrics["spacedFileIdsRecovery"] = recovery
	}
	wire, recovery = RecoverReaderEnvelope(role, wire, validationContext, data)
	if recovery != nil {
		metrics["readerEnvelopeRecovery"] = recovery
	}
	wire, recovery = RecoverReviewCheckReasons(role, wire)
	if recovery != nil {
		metrics["reviewCheckReasonsRecovery"] = recovery
	}
	wire, recovery = RecoverReviewerForeignRefs(role, wire, validationContext)
	if recovery != nil {
		metrics["reviewerForeignRefsRecovery"] = recovery
	}
	wire, recovery = RecoverConstraintApprovalFlags(role, wire)
	if recovery != nil {
		metrics["constraintApprovalRecovery"] = recovery
	}
	wire, recovery = RecoverReviewerPageReadStatus(role, wire)
	if recovery != nil {
		metrics["reviewerPageReadRecovery"] = recovery
	}
	wire, recovery = RecoverReviewerQuestionEchoes(role, wire, data)
	if recovery != nil {
		metrics["reviewerQuestionEchoRecovery"] = recovery
	}
	wire, recovery = RecoverEmptyRequiredStrings(wire)
	if recovery != nil {
		metrics["emptyStringsRecovery"] = recovery
	}
	wire, recovery = RecoverUnknownRowRefs(wire, validationContext)
	if recovery != nil {
		metrics["unknownRowRefsRecovery"] = recovery
	}
	wire, recovery = RecoverReaderOriginalRefs(wire, validationContext)
	if recovery != nil {
		metrics["readerOriginalRefsRecovery"] = recovery
	}
	wire, recovery = RecoverDuplicateDocuments(wire, data)
	if recovery != nil {
		metrics["duplicateDocumentsRecovery"] = recovery
	}
	wire, recovery = RecoverCoverageToScope(wire, validationContext)
	if recovery != nil {
		metrics["coverageScopeRecovery"] = recovery
	}
	wire, recovery = RecoverQuestionBindings(wire, validationContext)
	if recovery != nil {
		metrics["questionBindingsRecovery"] = recovery
	}
	wire, recovery = RecoverCoverageScope(wire, validationContext)
	if recovery != nil {
		metrics["coverageScopeRecovery"] = recovery
	}
	wire, recovery = RecoverQuestionRequiredStrings(wire)
	if recovery != nil {
		metrics["questionStringsRecovery"] = recovery
	}
	wire, recovery = RecoverDegenerateUnknowns(wire)
	if recovery != nil {
		metrics["degenerateUnknownsRecovery"] = recovery
	}
	wire, recovery = RecoverUnknownRequiredFields(role, wire)
	if recovery != nil {
		metrics["unknownRequiredFieldsRecovery"] = recovery
	}
	wire, recovery = RecoverFindingCheckCoverage(wire, validationContext)
	if recovery != nil {
		metrics["findingCheckCoverageRecovery"] = recovery
	}
	wire, recovery = RecoverRowEntityFields(wire, validationContext)
	if recovery != nil {
		metrics["rowEntityFieldsRecovery"] = recovery
	}
	wire, recovery = RecoverRowEntityIds(wire, validationContext)
	if recovery != nil {
		metrics["rowEntityIdsRecovery"] = recovery
	}
	wire, recovery = RecoverEntityCheckRequiredFields(wire)
	if recovery != nil {
		metrics["entityCheckFieldsRecovery"] = recovery
	}
	wire, recovery = RecoverRowCheckCoverage(wire, validationContext)
	if recovery != nil {
		metrics["rowCheckCoverageRecovery"] = recovery
	}
	wire, recovery = RecoverDuplicateEntityFields(wire)
	if recovery != nil {
		metrics["duplicateEntityFieldsRecovery"] = recovery
	}
	wire, recovery = RecoverRowInputs(wire)
	if recovery != nil {
		metrics["rowInputsRecovery"] = recovery
	}
	wire, recovery = RecoverRowReferences(wire)
	if recovery != nil {
		metrics["rowReferencesRecovery"] = recovery
	}
	wire, recovery = RecoverRowRuleRefs(wire, validationContext)
	if recovery != nil {
		metrics["rowRuleRefsRecovery"] = recovery
	}
	wire, recovery = RecoverRowCustomFormula(wire)
	if recovery != nil {
		metrics["rowCustomFormulaRecovery"] = recovery
	}
	wire, recovery = RecoverFormulaResearch(wire)
	if recovery != nil {
		metrics["formulaResearchRecovery"] = recovery
	}
	wire, recovery = RecoverEntityChecks(wire, validationContext)
	if recovery != nil {
		metrics["entityChecksRecovery"] = recovery
	}
	wire, recovery = RecoverDuplicateRuleChecks(wire)
	if recovery != nil {
		metrics["duplicateRuleChecksRecovery"] = recovery
	}
	wire, recovery = RecoverRuleCheckCoverage(wire, validationContext)
	if recovery != nil {
		metrics["ruleCheckCoverageRecovery"] = recovery
	}
	if role == "reviewer" {
		validationContext = pyx.DeepCopyM(validationContext)
		validationContext["deferUnknownReviewerInputs"] = true
		validationContext["retainUnverifiedNormativeRemarks"] = true
		general := pyx.L{}
		for _, a := range pyx.GetL(data, "clarifications") {
			am, _ := a.(pyx.M)
			if am == nil {
				continue
			}
			impact := pyx.GetM(am, "impact")
			if pyx.GetS(impact, "kind") == "engineering" && len(pyx.GetL(impact, "parameterBindings")) == 0 &&
				pyx.Get(am, "parameterChange") == nil {
				general = append(general, pyx.L{pyx.Get(am, "id"), pyx.Get(am, "revision")})
			}
		}
		validationContext["generalClarificationKeys"] = general
	}
	validated := ValidateResponse(role, wire, validationContext)
	if role == "reviewer" {
		var deferred []any
		before := pyx.GetL(pyx.GetM(wire, "outputs"), "rowChecks")
		after := pyx.GetL(pyx.GetM(validated, "outputs"), "rowChecks")
		for i := range before {
			bm := before[i].(pyx.M)
			am := after[i].(pyx.M)
			if pyx.GetS(bm, "verdict") == "pass" && pyx.GetS(am, "verdict") == "needs_review" {
				deferred = append(deferred, pyx.Get(bm, "rowId"))
			}
		}
		if len(deferred) > 0 {
			metrics["reviewerUnknownInputRecovery"] = pyx.M{
				"version": "three_agent_saved_reviewer_unknown_input_v1", "rowIds": deferred,
				"originalWireSha256": Digest(wire), "acceptedWireSha256": Digest(validated)}
		}
	}
	wire = validated
	if role == "reader" {
		if sources := ReaderConflictSources(wire, validationContext); len(sources) > 0 {
			metrics["readerContextSources"] = sources
		}
	}
	if role == "reader" {
		expected := map[string]any{}
		for _, d := range pyx.GetL(data, "documents") {
			expected[pyx.GetS(d.(pyx.M), "id")] = pyx.Get(d.(pyx.M), "fileId")
		}
		actual := map[string]any{}
		for _, d := range pyx.GetL(pyx.GetM(wire, "outputs"), "documents") {
			actual[pyx.GetS(d.(pyx.M), "id")] = pyx.Get(d.(pyx.M), "fileId")
		}
		mismatch := canonjson.MustCanonical(expected) != canonjson.MustCanonical(actual)
		if !mismatch {
			for _, d := range pyx.GetL(pyx.GetM(wire, "outputs"), "documents") {
				dm := d.(pyx.M)
				for _, r := range pyx.GetL(dm, "sourceRefs") {
					if pyx.GetS(r.(pyx.M), "fileId") != pyx.GetS(dm, "fileId") {
						mismatch = true
					}
				}
			}
		}
		if mismatch {
			err := rb("three_agent_response_invalid")
			panic(contractErrorWithCode(err, "reader_document_identity_mismatch", ""))
		}
	}

	return wire
}

// AcceptOutput — порт accept_output.
func (e *RoleExecutor) AcceptOutput(role, partID, key string, data, validationContext pyx.M, compactSources pyx.M,
	record, output, metrics pyx.M, duration int, fresh bool, digest, snapshot string) (pyx.M, pyx.M) {
	phase := Phases[role]
	if pyx.GetS(output, "status") != "completed" {
		if pyx.GetS(output, "incompleteReason") == "max_output_tokens" {
			limit := pyx.Get(metrics, "maxOutputTokens")
			if limit == nil {
				switch role {
				case "reader":
					limit = int64(processing.MaxReaderOutputTokens)
				case "composer":
					limit = int64(processing.MaxComposerOutputTokens)
				default:
					limit = int64(processing.MaxOutputTokens)
				}
			}
			panic(processing.NewLimit("openai_output_token_limit", nil, limit, phase))
		}
		panic(rb("openai_response_incomplete"))
	}
	if pyx.Num(pyx.Get(output, "textCount")) != 1 {
		panic(rb("openai_output_missing_or_refused"))
	}
	var wire pyx.M
	func() {
		defer func() {
			if r := recover(); r != nil {
				if ce, ok := r.(*ContractError); ok {
					err := rb("three_agent_response_invalid")
					panic(contractErrorWithCode(err, ce.Code, ce.Path))
				}
				panic(r)
			}
		}()
		rawText := pyx.GetS(output, "text")
		v, err := parseJSONPreservingNumbers(rawText)
		if err != nil {
			salvaged, ok := SalvageTruncatedJSON(rawText)
			if !ok {
				panic(contractErrorWithCode(rb("three_agent_response_invalid"), "invalid_json", err.Error()))
			}
			v2, err2 := parseJSONPreservingNumbers(salvaged)
			if err2 != nil {
				panic(contractErrorWithCode(rb("three_agent_response_invalid"), "invalid_json", err.Error()))
			}
			v = v2
			metrics["truncatedJSONSalvage"] = pyx.M{"originalBytes": int64(len(rawText)), "salvagedBytes": int64(len(salvaged))}
		}
		wire = v.(pyx.M)
		wire = NormalizeWire(role, wire, validationContext, compactSources, data, e.Manifest, metrics)
	}()
	if fresh || pyx.GetS(record, "state") == "received" {
		_ = e.Queue.FinishAgentCall(e.Job, key, "completed", wire, metrics, duration, "")
	}
	processing.Progress(e.Job, phase, "completed", Names[role]+": результат сохранён и проверен.", nil)
	return wire, pyx.M{"callKey": key, "requestSha256": digest, "inputSnapshotSha256": snapshot,
		"rawOutputSha256": Digest(output), "artifactSha256": Digest(wire),
		"reused": !fresh, "internetReceipt": pyx.Get(output, "internetReceipt"), "metrics": metrics}
}

type codedBlock struct {
	*contracts.RuleBlock
	code string
	msg  string
}

func (e *codedBlock) Error() string { return e.code + ": " + e.msg }

func contractErrorWithCode(block *contracts.RuleBlock, code, msg string) error {
	return &codedBlock{RuleBlock: block, code: code, msg: msg}
}

// ModelFor — модель роли (платформенный AI-рантайм; hook для тестов).
var ModelFor = func(role string) string { return "platform-ai/" + role }

func ruleIDs(rules pyx.L) pyx.L {
	out := pyx.L{}
	for _, r := range rules {
		out = append(out, pyx.Get(r.(pyx.M), "id"))
	}
	return out
}

func sortRefs(refs pyx.L) {
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0 && refLess(refs[j].(pyx.M), refs[j-1].(pyx.M)); j-- {
			refs[j], refs[j-1] = refs[j-1], refs[j]
		}
	}
}

func refLess(a, b pyx.M) bool {
	ka := pyx.GetS(a, "fileId") + ":" + pyx.Str(pyx.Get(a, "page"))
	kb := pyx.GetS(b, "fileId") + ":" + pyx.Str(pyx.Get(b, "page"))
	return ka < kb
}

func toAnyList(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

func canonEqualM(a, b pyx.M) bool {
	return canonjson.MustCanonical(a) == canonjson.MustCanonical(b)
}

// NormalizeMeasuredFormulas — порт normalize_measured_formulas.
func NormalizeMeasuredFormulas(wire pyx.M, manifest pyx.M) []string {
	catalogue, _ := formula.Registry(manifest)
	operations := map[string]pyx.M{}
	if catalogue != nil {
		for _, o := range pyx.GetL(catalogue, "operations") {
			om := o.(pyx.M)
			operations[pyx.GetS(om, "id")] = om
		}
	}
	output := pyx.GetM(wire, "outputs")
	if output == nil {
		return []string{}
	}
	normalized := []string{}
	for _, kind := range []string{"rows", "materials"} {
		for _, rowAny := range pyx.GetL(output, kind) {
			row, ok := rowAny.(pyx.M)
			if !ok || pyx.Get(row, "calculationChain") != nil {
				continue
			}
			choice := pyx.GetM(row, "operationChoice")
			inputsAny := pyx.Get(row, "inputs")
			if choice == nil {
				continue
			}
			legacy := pyx.GetS(choice, "method") == "document_measurement" && pyx.Get(manifest, "threeAgentSavedRecovery") != nil
			if pyx.GetS(choice, "method") != "MEASURED-QUANTITY" && !legacy {
				continue
			}
			formulaStr, ok := row["customFormula"].(string)
			if !ok {
				continue
			}
			variable := map[string]string{"m2": "S", "m": "L"}[formula.Unit(pyx.Get(row, "unit"))]
			if variable == "" || variable != strings.TrimSpace(formulaStr) {
				continue
			}
			inputs, ok := inputsAny.([]any)
			if !ok || len(inputs) != 1 {
				continue
			}
			binding, ok := inputs[0].(pyx.M)
			if !ok || pyx.GetS(binding, "valueSource") != "entity" {
				continue
			}
			variableField := strings.TrimSpace(formulaStr)
			if pyx.GetS(binding, "variable") != variableField && pyx.GetS(binding, "variable") != "quantity" {
				continue
			}
			if legacy {
				operation := operations[pyx.GetS(choice, "id")]
				if operation == nil {
					if kind == "rows" {
						operation = operations["OTHER-WORK"]
					} else {
						operation = operations["OTHER-MATERIAL"]
					}
				}
				if operation == nil {
					continue
				}
				hasTemplate := false
				for _, t := range pyx.GetL(operation, "templateIds") {
					if pyx.Str(t) == "MEASURED-QUANTITY" {
						hasTemplate = true
					}
				}
				unitOK := false
				for _, u := range pyx.GetL(operation, "units") {
					if pyx.Str(u) == formula.Unit(pyx.Get(row, "unit")) {
						unitOK = true
					}
				}
				if !hasTemplate || !unitOK {
					continue
				}
				newChoice := pyx.DeepCopyM(choice)
				newChoice["id"] = pyx.Get(operation, "id")
				newChoice["method"] = "MEASURED-QUANTITY"
				row["operationChoice"] = newChoice
			}
			row["customFormula"] = nil
			newBinding := pyx.DeepCopyM(binding)
			newBinding["variable"] = "quantity"
			row["inputs"] = pyx.L{newBinding}
			normalized = append(normalized, pyx.GetS(row, "id"))
		}
	}
	return normalized
}

var _ = rules.RegistryForManifest

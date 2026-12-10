// Порт хелперов preliminary_vor / verified_formula_inputs / composition_resolution /
// work_coordination / quantity_only / source_availability / document_acceptance.
package vor

import (
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func rb(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

func init() {
	// Хуки обратно в formula (избегаем цикл импортов).
	formula.ParameterUnit = ParameterUnit
	formula.SourceValue = SourceValue
}

// ---- preliminary_vor ----

// PreliminaryVorPolicy — порт preliminary_vor.POLICY.
var PreliminaryVorPolicy = pyx.M{"version": "INZH-PRELIMINARY-VOR-2026.10-26.1", "enabled": true}

// PreliminaryVorEnabled — порт preliminary_vor.enabled.
func PreliminaryVorEnabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "preliminaryVorPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(PreliminaryVorPolicy) {
		panic(rb("preliminary_vor_policy_invalid"))
	}
	return true
}

var (
	obsAreaRe    = regexp.MustCompile(`area|площад`)
	obsVolumeRe  = regexp.MustCompile(`volume|об[ъь]ем`)
	obsLenRe     = regexp.MustCompile(`length|width|height|thickness|perimeter|длин|ширин|высот|толщин|elevation`)
	obsLenFullRe = regexp.MustCompile(`^(?:axis.*|overall|.*_mark|absolute_zero|[a-zа-я]{1,2}_[a-zа-я]{1,2})$`)
	obsCountRe   = regexp.MustCompile(`count|количеств`)
)

// ObservationUnit — порт preliminary_vor.observation_unit: единица наблюдения
// по имени поля, ” если не наблюдение.
func ObservationUnit(field, unit string) string {
	name := strings.ToLower(field)
	u := strings.ToLower(unit)
	if obsAreaRe.MatchString(name) {
		if matched, _ := regexp.MatchString(`^(m|м)(2|²)$`, u); matched {
			return unit
		}
		return ""
	}
	if obsVolumeRe.MatchString(name) {
		if matched, _ := regexp.MatchString(`^(m|м)(3|³)$`, u); matched {
			return unit
		}
		return ""
	}
	if obsLenRe.MatchString(name) || obsLenFullRe.MatchString(name) {
		if matched, _ := regexp.MatchString(`^m|м|cm|см|mm|мм$`, u); matched {
			return unit
		}
		return ""
	}
	if obsCountRe.MatchString(name) {
		if matched, _ := regexp.MatchString(`^шт\.?|pcs|unit$`, u); matched {
			return unit
		}
		return ""
	}
	return ""
}

var measurementNameRe = regexp.MustCompile(`sheet|scale|page|дата|лист|масштаб`)
var baseNameRe = regexp.MustCompile(`^(?:base(?:_[ab])?|radius|diameter|depth|span|offset|rise|run|дли[нм]а|радиус|диаметр|глубина)$`)

// MeasurementField — порт verified_formula_inputs.measurement_field.
func MeasurementField(entity pyx.M, field string) bool {
	kind := strings.ToLower(pyx.GetS(entity, "kind"))
	switch kind {
	case "project_quantity", "metadata", "document", "control_estimate", "quotation":
		return false
	}
	name := strings.ToLower(field)
	if measurementNameRe.MatchString(name) {
		return false
	}
	sourceUnit := ParameterUnit(entity, field)
	if ObservationUnit(field, sourceUnit) != "" {
		return true
	}
	u := formula.Unit(sourceUnit)
	if (u == "m" || u == "mm" || u == "cm") && baseNameRe.MatchString(name) {
		return true
	}
	if (u == "m" || u == "m2" || u == "m3" || u == "pcs" || u == "kg" || u == "l" || u == "set") && (name == "quantity" || name == "measured_quantity") {
		return true
	}
	if u == "%" && (strings.Contains(name, "percent") || strings.Contains(name, "процент")) {
		return true
	}
	return u == "kg" && (regexp.MustCompile(`mass|weight|масс|вес`).MatchString(name))
}

var sourceValueRe = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)

// SourceValue — порт verified_formula_inputs.source_value.
func SourceValue(entity pyx.M, field string, pages map[pyx.RefKey]bool) (string, error) {
	if entity == nil || !MeasurementField(entity, field) {
		return "", rb("quantity_input_not_verified")
	}
	refs := pyx.GetL(entity, "sourceRefs")
	if len(refs) == 0 {
		return "", rb("verified_entity_source_missing")
	}
	for _, r := range refs {
		rm, _ := r.(pyx.M)
		if rm == nil {
			return "", rb("verified_entity_source_missing")
		}
		if !pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
			return "", rb("verified_entity_source_missing")
		}
	}
	values := pyx.GetM(entity, "values")
	if values == nil {
		return "", rb("missing_numeric_input")
	}
	value, ok := values[field].(string)
	if !ok || len(value) > 220 || !sourceValueRe.MatchString(value) {
		return "", rb("quantity_input_not_verified")
	}
	if _, err := contracts.Number(value); err != nil {
		return "", err
	}
	return value, nil
}

// FormulaInputModes — порт verified_formula_inputs.MODES.
var FormulaInputModes = []string{"verified_entity", "unknown"}

// ResolveFormulaInputs — порт verified_formula_inputs.resolve.
func ResolveFormulaInputs(manifest pyx.M, row pyx.M, entities map[string]pyx.M, pages map[pyx.RefKey]bool) []string {
	if !formula.FormulaInputsEnabled(manifest) {
		return []string{}
	}
	inputs := pyx.GetM(row, "inputs")
	modes := pyx.GetM(row, "inputModes")
	if inputs == nil || modes == nil || len(modes) != len(inputs) {
		row["inputs"] = pyx.M{}
		if inputs != nil {
			for k := range inputs {
				pyx.GetM(row, "inputs")[k] = nil
			}
		}
		return []string{"formula_input_selection_invalid"}
	}
	for _, mode := range modes {
		if mode != "verified_entity" && mode != "unknown" {
			row["inputs"] = pyx.M{}
			for k := range inputs {
				pyx.GetM(row, "inputs")[k] = nil
			}
			return []string{"formula_input_selection_invalid"}
		}
	}
	issues := []string{}
	for variable := range inputs {
		inputs[variable] = nil
		if modes[variable] == "unknown" {
			continue
		}
		binding := pyx.M{}
		if b := pyx.GetM(row, "inputBindings"); b != nil {
			if bm, ok := b[variable].(pyx.M); ok {
				binding = bm
			}
		}
		eid := pyx.GetS(binding, "entityId")
		found := false
		for _, id := range pyx.GetL(row, "entityIds") {
			if pyx.Str(id) == eid {
				found = true
			}
		}
		if !found {
			issues = append(issues, "quantity_input_provenance_missing")
			continue
		}
		v, err := SourceValue(entities[eid], pyx.GetS(binding, "field"), pages)
		if err != nil {
			issues = append(issues, err.(*contracts.RuleBlock).Code)
			continue
		}
		inputs[variable] = v
	}
	return issues
}

// ---- composition_resolution ----

// UnselectedRoles — порт composition_resolution.UNSELECTED_ROLES.
var UnselectedRoles = map[string]bool{"limit_min": true, "limit_max": true, "range_min": true, "range_max": true, "example": true, "unresolved": true}

// UnselectedBinding — порт composition_resolution.unselected_binding.
func UnselectedBinding(entityID, field string, entities pyx.L, answers ...pyx.L) bool {
	var entity pyx.M
	for _, e := range entities {
		em, _ := e.(pyx.M)
		if em != nil && pyx.GetS(em, "id") == entityID {
			entity = em
			break
		}
	}
	if entity == nil {
		return false
	}
	roles := pyx.GetM(entity, "valueRoles")
	values := pyx.Get(entity, "values")
	var valuesMap pyx.M
	if l, ok := values.([]any); ok {
		roles = pyx.M{}
		valuesMap = pyx.M{}
		for _, v := range l {
			vm, _ := v.(pyx.M)
			if vm == nil {
				continue
			}
			f := pyx.GetS(vm, "field")
			roles[f] = pyx.Get(vm, "valueRole")
			if roles[f] == nil {
				roles[f] = "source_value"
			}
			valuesMap[f] = pyx.Get(vm, "value")
		}
	} else if m, ok := values.(pyx.M); ok {
		valuesMap = m
	}
	if roles == nil || !UnselectedRoles[pyx.Str(roles[field])] {
		return false
	}
	for _, answerList := range answers {
		for _, a := range answerList {
			am, _ := a.(pyx.M)
			if am != nil && pyx.GetS(am, "entityId") == entityID && pyx.GetS(am, "field") == field &&
				pyx.Get(am, "value") != nil && pyx.Str(pyx.Get(am, "value")) == pyx.Str(valuesMap[field]) {
				return false
			}
		}
	}
	return true
}

// RowBindings — порт three_agent_questions.bindings: (entityId, field) пары строки.
func RowBindings(row pyx.M) [][2]string {
	out := [][2]string{}
	b := pyx.GetM(row, "projectQuantityBinding")
	if b != nil && pyx.GetS(b, "entityId") != "" {
		out = append(out, [2]string{pyx.GetS(b, "entityId"), pyx.GetS(b, "field")})
	}
	for _, i := range pyx.GetL(row, "inputs") {
		im, _ := i.(pyx.M)
		if im == nil {
			continue
		}
		if pyx.GetS(im, "valueSource") == "entity" {
			out = append(out, [2]string{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")})
		}
	}
	return out
}

// ParameterIssues — порт composition_resolution.parameter_issues.
func ParameterIssues(row pyx.M, entities pyx.L, answers ...pyx.L) []string {
	for _, pair := range RowBindings(row) {
		b := pyx.GetM(row, "projectQuantityBinding")
		isPQ := b != nil && pyx.GetS(b, "entityId") == pair[0] && pyx.GetS(b, "field") == pair[1]
		if !isPQ && UnselectedBinding(pair[0], pair[1], entities, answers...) {
			return []string{"composition_parameter_not_selected"}
		}
	}
	return []string{}
}

// ScopeIssues — порт composition_resolution.scope_issues.
func ScopeIssues(row pyx.M, kind string) []string {
	scopeAny := pyx.Get(row, "compositionScope")
	if scopeAny == nil {
		return []string{}
	}
	scope, ok := scopeAny.(pyx.M)
	if !ok {
		return []string{}
	}
	issues := []string{}
	objectIDs := pyx.GetL(scope, "objectIds")
	if len(objectIDs) != 1 || len(objectIDs) > 0 && pyx.Str(objectIDs[0]) != pyx.GetS(row, "objectId") {
		issues = append(issues, "composition_mixed_objects")
	}
	operationKeys := pyx.GetL(scope, "operationKeys")
	if len(operationKeys) != 1 || len(operationKeys) > 0 && pyx.Str(operationKeys[0]) != pyx.GetS(row, "operationKey") {
		issues = append(issues, "composition_mixed_operations")
	}
	layers := map[[2]string]bool{}
	for _, bAny := range pyx.GetL(scope, "layerBindings") {
		bm, _ := bAny.(pyx.M)
		if bm != nil {
			layers[[2]string{pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")}] = true
		}
	}
	usedLayers := false
	for _, pair := range RowBindings(row) {
		if layers[pair] {
			usedLayers = true
		}
	}
	if kind == "work" && (pyx.GetS(row, "unit") == "m2" || pyx.GetS(row, "unit") == "м2" || pyx.GetS(row, "unit") == "м²") && usedLayers {
		issues = append(issues, "composition_layers_in_surface")
	}
	if kind == "material" && usedLayers && pyx.GetS(scope, "consumptionBasis") != "per_layer" {
		issues = append(issues, "composition_consumption_basis")
	}
	return pyx.SortedStrings(issues)
}

func containsStr(l pyx.L, s string) bool {
	for _, v := range l {
		if pyx.Str(v) == s {
			return true
		}
	}
	return false
}

// ExpandScope — порт work_coordination.expand_scope: транзитивное замыкание
// по sectionLinks и ancillaryChecks.
func ExpandScope(output pyx.M, affected []string) map[string]bool {
	set := map[string]bool{}
	for _, a := range affected {
		set[a] = true
	}
	changed := true
	for changed {
		previous := len(set)
		for _, g := range pyx.GetL(output, "sectionLinks") {
			gm, _ := g.(pyx.M)
			if gm == nil {
				continue
			}
			for _, t := range CoordinationTargets(gm) {
				if set[t] {
					for _, t2 := range CoordinationTargets(gm) {
						set[t2] = true
					}
					break
				}
			}
		}
		for _, a := range pyx.GetL(output, "ancillaryChecks") {
			am, _ := a.(pyx.M)
			if am == nil {
				continue
			}
			linked := AncillaryTargets(am, output)
			hit := false
			for _, t := range linked {
				if set[t] {
					hit = true
					break
				}
			}
			if hit {
				for _, t := range linked {
					set[t] = true
				}
			}
		}
		changed = len(set) != previous
	}
	return set
}

// ---- quantity_only ----

// QuantityOnlyPolicy — порт quantity_only.POLICY.
var QuantityOnlyPolicy = pyx.M{"version": "INZH-QUANTITY-ONLY-2026.10-28.1", "enabled": true,
	"mode": "quantities_only", "prices": false, "laborHours": false, "technicalNorms": true, "consumptionNorms": true}

// QuantityOnlyEnabled — порт quantity_only.enabled.
func QuantityOnlyEnabled(m pyx.M) bool {
	p := pyx.Get(m, "quantityOnlyPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(QuantityOnlyPolicy) || pyx.GetS(pyx.GetM(m, "kit"), "discipline") != "ОКН" {
		panic(rb("quantity_only_policy_invalid"))
	}
	return true
}

// ValidateQuantityOnlyOutputs — порт quantity_only.validate_outputs.
func ValidateQuantityOnlyOutputs(m pyx.M, out pyx.M) {
	if !QuantityOnlyEnabled(m) {
		return
	}
	if pyx.Get(out, "laborHours") != nil {
		panic(rb("quantity_only_commercial_output"))
	}
	rows := pyx.L{}
	rows = append(rows, pyx.GetL(out, "rows")...)
	rows = append(rows, pyx.GetL(out, "materials")...)
	for _, r := range rows {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		for _, k := range []string{"priceMatch", "priceReference", "laborHoursReference", "laborHours", "norm"} {
			if pyx.Get(rm, k) != nil {
				panic(rb("quantity_only_commercial_output"))
			}
		}
		if pyx.GetS(rm, "kind") == "work" {
			for _, k := range []string{"normMatch", "normReference"} {
				if pyx.Get(rm, k) != nil {
					panic(rb("quantity_only_labor_output"))
				}
			}
		}
	}
	for _, p := range pyx.GetL(out, "referencePlan") {
		pm, _ := p.(pyx.M)
		if pm != nil && (pyx.GetS(pm, "topic") == "price" || pyx.GetS(pm, "source") == "pricebook") {
			panic(rb("quantity_only_commercial_reference"))
		}
	}
	for _, f := range pyx.GetL(pyx.GetM(out, "internetSearch"), "findings") {
		fm, _ := f.(pyx.M)
		if fm != nil && pyx.GetS(fm, "kind") == "price_offer" {
			panic(rb("quantity_only_commercial_search"))
		}
	}
}

// ---- document_acceptance / source_availability ----

// DocumentUsable — порт document_acceptance.usable.
func DocumentUsable(manifest pyx.M, document pyx.M) bool {
	if !pyx.GetB(document, "readable") || pyx.GetS(document, "quality") != "readable" && pyx.Has(document, "quality") && pyx.GetS(document, "quality") != "" {
		// python: not document.get('readable') or quality != 'readable'
	}
	if !pyx.GetB(document, "readable") {
		return false
	}
	if q := pyx.Get(document, "quality"); q != nil && pyx.Str(q) != "readable" {
		return false
	}
	if pyx.Get(document, "quality") == nil {
		// python: document.get('quality','readable') != 'readable' → False
	} else if pyx.Str(pyx.Get(document, "quality")) != "readable" {
		return false
	}
	return pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") == "ОКН" || pyx.GetB(document, "isCurrent")
}

// SourceAvailabilityItem — элемент assess().
type SourceAvailabilityItem struct {
	Resource pyx.M
	Status   string
}

// AssessSourceAvailability — порт source_availability.assess (inventory=nil,
// как в calculate_vor при отсутствии явной описи).
func AssessSourceAvailability(manifest pyx.M) pyx.L {
	registry, err := rulesRegistry(manifest)
	if err != nil || registry == nil {
		return pyx.L{}
	}
	documents := pyx.L{}
	files := map[string]bool{}
	for _, f := range pyx.GetL(manifest, "files") {
		fm, _ := f.(pyx.M)
		if fm != nil {
			files[pyx.GetS(fm, "id")] = true
		}
	}
	ruleIDs := map[string]bool{}
	rs := pyx.GetM(pyx.GetM(manifest, "methodology"), "ruleSet")
	for _, id := range pyx.GetL(rs, "ruleIds") {
		ruleIDs[pyx.Str(id)] = true
	}
	items := pyx.L{}
	for _, resourceAny := range pyx.GetL(registry, "resources") {
		resource, _ := resourceAny.(pyx.M)
		if resource == nil {
			continue
		}
		scopes := pyx.GetL(resource, "scopes")
		inScope := false
		discipline := pyx.GetS(pyx.GetM(manifest, "kit"), "discipline")
		for _, s := range scopes {
			if pyx.Str(s) == discipline {
				inScope = true
			}
		}
		if !inScope {
			continue
		}
		refs := pyx.L{}
		seenRef := map[string]bool{}
		for _, docAny := range documents {
			doc, _ := docAny.(pyx.M)
			if doc == nil || !DocumentUsable(manifest, doc) {
				continue
			}
			kinds := pyx.GetL(doc, "resourceKinds")
			match := pyx.GetS(doc, "type") == pyx.GetS(resource, "id")
			for _, k := range kinds {
				if pyx.Str(k) == pyx.GetS(resource, "id") {
					match = true
				}
			}
			if !match {
				continue
			}
			for _, r := range pyx.GetL(doc, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm == nil || !files[pyx.GetS(rm, "fileId")] || !isPositiveInt(rm["page"]) {
					continue
				}
				sh := canonjson.MustSha256(rm)
				if !seenRef[sh] {
					seenRef[sh] = true
					refs = append(refs, rm)
				}
			}
		}
		status := pyx.GetS(resource, "connectionStatus")
		if pyx.GetS(resource, "kind") == "document" {
			if len(refs) > 0 {
				status = "available"
			} else {
				status = "missing_document"
			}
		}
		if (pyx.GetS(resource, "id") == "work-prices" || pyx.GetS(resource, "id") == "material-prices") &&
			pyx.Get(manifest, "priceBooks") != nil {
			kind := "works"
			if pyx.GetS(resource, "id") == "material-prices" {
				kind = "materials"
			}
			if pyx.GetM(manifest, "priceBooks") != nil && pyx.Get(pyx.GetM(manifest, "priceBooks"), kind) != nil {
				status = "available"
			}
		}
		if (pyx.GetS(resource, "id") == "consumption-norms" || pyx.GetS(resource, "id") == "labor-norms") &&
			pyx.Get(manifest, "resourceNorms") != nil {
			// bundle_for — этап 5; здесь статус по факту ключа не меняем.
		}
		messages := map[string]string{
			"available":        "Подтверждён актуальный читаемый документ в комплекте.",
			"missing_document": "Методика ссылается на документ, который не найден среди актуальных читаемых документов комплекта.",
			"missing_database": "Методика ссылается на базу, которая отсутствует в кабинете. Данные не загружены и не подключены.",
			"not_connected":    "Методика ссылается на внешний источник, но проверяемое подключение отсутствует.",
			"not_checked":      "Наличие документа ещё не проверено описью.",
		}
		message := messages[status]
		var ruleIDsOut []string
		for _, id := range pyx.GetL(resource, "ruleIds") {
			if ruleIDs[pyx.Str(id)] {
				ruleIDsOut = append(ruleIDsOut, pyx.Str(id))
			}
		}
		item := pyx.DeepCopyM(resource)
		item["title"] = pyx.Get(resource, "title")
		item["ruleIds"] = toAnyList(ruleIDsOut)
		item["status"] = status
		item["sourceRefs"] = refs
		item["message"] = message
		items = append(items, item)
	}
	return items
}

func rulesRegistry(manifest pyx.M) (pyx.M, error) {
	return registryForManifest(manifest)
}

func isPositiveInt(v any) bool {
	n, ok := v.(int64)
	if !ok {
		switch num := v.(type) {
		case jsonNumber:
			var err error
			n, err = num.Int64()
			ok = err == nil
		}
	}
	return ok && n > 0
}

func toAnyList(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

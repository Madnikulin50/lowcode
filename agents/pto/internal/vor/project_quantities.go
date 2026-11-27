// Package vor — порт учёта объёмов по ПД: project_quantities.py,
// quantity_accounting.py, numeric_source_review.py (pure, без I/O модели).
package vor

import (
	"regexp"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// POLICY — порт project_quantities.POLICY (pin в манифесте).
var POLICY = pyx.M{"version": "INZH-PROJECT-QUANTITIES-2026.11-06.1", "mode": "explicit_source_assignment"}

// QuantityAccountingPolicy — порт quantity_accounting.POLICY.
var QuantityAccountingPolicy = pyx.M{"version": "INZH-QUANTITY-ACCOUNTING-2026.11-06.1", "mode": "coverage_and_single_count"}

// Enabled — порт project_quantities.enabled.
func Enabled(manifest pyx.M) bool {
	pin := pyx.Get(manifest, "projectQuantityPolicy")
	if pin == nil {
		return false
	}
	if canonjson.MustCanonical(pin) != canonjson.MustCanonical(POLICY) {
		panic(contracts.NewBlock("project_quantity_policy_invalid"))
	}
	return true
}

// AccountingEnabled — порт quantity_accounting.enabled.
func AccountingEnabled(manifest pyx.M) bool {
	pin := pyx.Get(manifest, "quantityAccountingPolicy")
	if pin == nil {
		return false
	}
	if canonjson.MustCanonical(pin) != canonjson.MustCanonical(QuantityAccountingPolicy) || !Enabled(manifest) {
		panic(contracts.NewBlock("quantity_accounting_policy_invalid"))
	}
	return true
}

// Register — порт project_quantities.register: реестр project_quantity сущностей.
func Register(entities pyx.L) pyx.L {
	out := pyx.L{}
	for _, e := range entities {
		m, ok := e.(pyx.M)
		if !ok || pyx.GetS(m, "kind") != "project_quantity" {
			continue
		}
		out = append(out, pyx.M{
			"entityId":         pyx.Get(m, "id"),
			"name":             pyx.Get(m, "name"),
			"quantitySubject":  pyx.Get(m, "quantitySubject"),
			"unit":             pyx.Get(m, "unit"),
			"values":           pyx.DeepCopy(pyx.Get(m, "values")),
			"sourceRefs":       pyx.DeepCopy(pyx.Get(m, "sourceRefs")),
		})
	}
	return out
}

var projectQuantityValueRe = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$`)

// ProjectQuantityReport — порт project_quantities.report. Возвращает nil,
// если политика не закреплена.
func ProjectQuantityReport(result pyx.M, manifest pyx.M) pyx.M {
	if !Enabled(manifest) {
		return nil
	}
	facts := map[string]pyx.M{}
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		if m, ok := e.(pyx.M); ok {
			facts[pyx.GetS(m, "id")] = m
		}
	}
	proof := pyx.GetM(result, "cabinetProof")
	if proof == nil {
		proof = pyx.M{}
	}
	originals := map[string]pyx.M{}
	for _, r := range pyx.GetL(proof, "composerRows") {
		if m, ok := r.(pyx.M); ok {
			originals[pyx.GetS(m, "id")] = m
		}
	}
	pages := pyx.RefKeys(pyx.GetL(proof, "pages"))
	documents := pyx.GetL(proof, "documents")
	inventory := map[pyx.RefKey]pyx.M{}
	for _, p := range pyx.GetL(pyx.GetM(result, "sourceInventory"), "pages") {
		if m, ok := p.(pyx.M); ok {
			k := pyx.RefKey{FileID: pyx.Str(pyx.Get(m, "fileId")), Page: pyx.Num(pyx.Get(m, "page"))}
			inventory[k] = m
		}
	}
	type key struct{ eid, field string }
	numbers := map[key]pyx.M{}
	for _, c := range pyx.GetL(pyx.GetM(result, "numericSourceReview"), "checks") {
		if m, ok := c.(pyx.M); ok {
			numbers[key{pyx.GetS(m, "entityId"), pyx.GetS(m, "field")}] = m
		}
	}
	names := map[string]pyx.M{}
	for _, c := range pyx.GetL(pyx.GetM(result, "sourceNameReview"), "checks") {
		if m, ok := c.(pyx.M); ok {
			names[pyx.GetS(m, "entityId")] = m
		}
	}
	fieldChecks := map[key]pyx.M{}
	decisions := map[string]pyx.M{}
	for _, part := range pyx.GetL(pyx.GetM(result, "threeAgentReview"), "parts") {
		pm, _ := part.(pyx.M)
		for _, c := range pyx.GetL(pm, "entityChecks") {
			cm, _ := c.(pyx.M)
			k := key{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}
			if cur, ok := fieldChecks[k]; !ok || pyx.GetS(cur, "verdict") == "pass" {
				fieldChecks[k] = cm
			}
		}
		for _, c := range pyx.GetL(pm, "rowChecks") {
			cm, _ := c.(pyx.M)
			decisions[pyx.GetS(cm, "rowId")] = cm
		}
	}
	records := pyx.L{}
	for _, r := range pyx.GetL(result, "rows") {
		row, ok := r.(pyx.M)
		if !ok {
			continue
		}
		original := row
		if o, ok := originals[pyx.GetS(row, "id")]; ok {
			original = o
		}
		binding := pyx.GetM(original, "projectQuantityBinding")
		if binding == nil {
			binding = pyx.M{}
		}
		eid := pyx.Get(binding, "entityId")
		field := pyx.Get(binding, "field")
		if eid == nil && field == nil {
			continue
		}
		eidS, fieldS := pyx.Str(eid), pyx.Str(field)
		entity := facts[eidS]
		refs := pyx.GetL(entity, "sourceRefs")
		sourcePages := pyx.RefKeys(refs)
		numeric := numbers[key{eidS, fieldS}]
		sourceName := names[eidS]
		decision := decisions[pyx.GetS(row, "id")]
		fieldCheck := fieldChecks[key{eidS, fieldS}]
		reviewed := pyx.GetS(decision, "verdict") == "pass" && pyx.GetS(fieldCheck, "verdict") == "pass" &&
			pyx.Subset(sourcePages, pyx.RefKeys(pyx.GetL(decision, "checkedSourceRefs"))) &&
			pyx.Subset(sourcePages, pyx.RefKeys(pyx.GetL(fieldCheck, "checkedSourceRefs")))
		values, _ := pyx.Get(entity, "values").(pyx.M)
		value := pyx.Str(values[fieldS])
		issues := []string{}
		if pyx.GetS(entity, "kind") != "project_quantity" {
			issues = append(issues, "not_project_document_quantity")
		}
		if pyx.Get(entity, "quantitySubject") != pyx.Get(row, "kind") {
			issues = append(issues, "quantity_subject_mismatch")
		}
		valueRoles, _ := pyx.Get(entity, "valueRoles").(pyx.M)
		if vr := pyx.Str(valueRoles[fieldS]); vr != "measured" && vr != "design_selected" {
			issues = append(issues, "quantity_value_role_unresolved")
		}
		if v, ok := values[fieldS].(string); !ok || len(v) > 220 || !projectQuantityValueRe.MatchString(v) {
			issues = append(issues, "quantity_value_invalid")
		}
		if !ValidUnit(pyx.Get(entity, "unit")) || Unit(pyx.Get(entity, "unit")) != Unit(pyx.Get(row, "unit")) {
			issues = append(issues, "quantity_unit_mismatch")
		}
		obj := facts[pyx.GetS(original, "objectId")]
		entityIDs := pyx.GetL(original, "entityIds")
		hasEID := false
		for _, id := range entityIDs {
			if pyx.Str(id) == eidS {
				hasEID = true
			}
		}
		badObjKind := false
		switch pyx.GetS(obj, "kind") {
		case "project_quantity", "control_estimate", "quotation", "metadata", "document":
			badObjKind = true
		}
		if !hasEID || pyx.GetS(original, "operationKey") == "" || obj == nil || badObjKind {
			issues = append(issues, "quantity_scope_binding_missing")
		}
		if len(refs) == 0 || !pyx.Subset(sourcePages, pages) ||
			!pyx.Subset(sourcePages, pyx.RefKeys(pyx.GetL(original, "sourceRefs"))) {
			issues = append(issues, "quantity_source_not_bound")
		}
		for f := range sourcePages {
			ok := false
			for _, d := range documents {
				dm, _ := d.(pyx.M)
				if pyx.Str(pyx.Get(dm, "fileId")) == f.FileID &&
					(pyx.Str(pyx.Get(dm, "type")) == "design" || pyx.Str(pyx.Get(dm, "type")) == "tz" || pyx.Str(pyx.Get(dm, "type")) == "survey") &&
					pyx.Get(dm, "isCurrent") == true && pyx.Get(dm, "readable") == true {
					ok = true
					break
				}
			}
			if !ok {
				issues = append(issues, "quantity_source_not_current_project")
				break
			}
		}
		if pyx.Get(manifest, "sourceInventoryPolicy") != nil {
			bad := false
			for p := range sourcePages {
				pm, ok := inventory[p]
				if !ok || pyx.GetS(pm, "versionStatus") != "working" || pyx.GetS(pm, "suitability") == "unreadable" {
					bad = true
					break
				}
				roles := pyx.GetL(pm, "roles")
				if len(roles) == 1 && pyx.Str(roles[0]) == "comparison" {
					bad = true
					break
				}
			}
			if bad {
				issues = append(issues, "quantity_source_inventory_pending")
			}
		}
		if s := pyx.GetS(numeric, "status"); s != "matched_native" && s != "matched_ocr" || pyx.GetS(numeric, "value") != value {
			if !(s == "matched_native" || s == "matched_ocr") || pyx.GetS(numeric, "value") != value {
				issues = append(issues, "quantity_numeric_source_pending")
			}
		}
		snStatus := pyx.GetS(sourceName, "status")
		if snStatus != "source_name_native" && (!reviewed || snStatus == "source_name_foreign") {
			issues = append(issues, "quantity_source_name_pending")
		}
		if fc := fieldChecks[key{eidS, fieldS}]; fc != nil && pyx.GetS(fc, "verdict") != "pass" {
			issues = append(issues, "quantity_rejected_by_reviewer")
		}
		if pyx.Has(row, "sectionReference") && pyx.Get(row, "sectionReference") != nil {
			issues = append(issues, "quantity_reference_only")
		}
		var claim any
		if len(issues) == 0 {
			claim = pyx.M{
				"value": value, "unit": pyx.Get(entity, "unit"), "entityId": eidS, "field": fieldS,
				"sourceRefs": pyx.DeepCopy(refs), "objectId": pyx.Get(original, "objectId"),
				"operationKey": pyx.Get(original, "operationKey"), "quantitySubject": pyx.Get(row, "kind"),
				"reviewStatus": map[bool]string{true: "reviewed", false: "source_verified"}[reviewed],
				"independentMeasurement": false,
			}
		}
		records = append(records, pyx.M{"rowId": pyx.Get(row, "id"), "entityId": eid, "field": field, "claim": claim, "issues": issues})
	}
	// Один и тот же назначенный итог не может учитываться дважды в одной задаче.
	type ownerKey struct{ eid, field, objectID, operationKey, subject string }
	owners := map[ownerKey]pyx.L{}
	for _, r := range records {
		rm := r.(pyx.M)
		if rm["claim"] == nil {
			continue
		}
		c := rm["claim"].(pyx.M)
		k := ownerKey{pyx.GetS(c, "entityId"), pyx.GetS(c, "field"), pyx.GetS(c, "objectId"), pyx.GetS(c, "operationKey"), pyx.GetS(c, "quantitySubject")}
		owners[k] = append(owners[k], rm)
	}
	for _, group := range owners {
		if len(group) > 1 {
			for _, rmAny := range group {
				rm := rmAny.(pyx.M)
				rm["claim"] = nil
				rm["issues"] = append(rm["issues"].([]string), "quantity_duplicate_assignment")
			}
		}
	}
	assigned := map[key]bool{}
	for _, r := range records {
		rm := r.(pyx.M)
		if rm["claim"] != nil {
			assigned[key{pyx.GetS(rm, "entityId"), pyx.Str(rm["field"])}] = true
		}
	}
	unassigned := pyx.L{}
	for _, e := range facts {
		if pyx.GetS(e, "kind") != "project_quantity" {
			continue
		}
		values, _ := pyx.Get(e, "values").(pyx.M)
		for _, f := range pyx.SortedKeys(values) {
			if values[f] == nil || assigned[key{pyx.GetS(e, "id"), f}] {
				continue
			}
			unassigned = append(unassigned, pyx.M{
				"entityId": pyx.Get(e, "id"), "field": f, "value": values[f], "unit": pyx.Get(e, "unit"),
				"quantitySubject": pyx.Get(e, "quantitySubject"), "sourceRefs": pyx.DeepCopy(pyx.Get(e, "sourceRefs")),
			})
		}
	}
	assignedRows := 0
	for _, r := range records {
		if r.(pyx.M)["claim"] != nil {
			assignedRows++
		}
	}
	return pyx.M{"version": pyx.GetS(POLICY, "version"), "rows": records, "unassignedQuantities": unassigned,
		"assignedRows": assignedRows, "newModelCalls": 0}
}

// AttachProjectQuantities — порт project_quantities.attach.
func AttachProjectQuantities(result pyx.M, manifest pyx.M) {
	value := ProjectQuantityReport(result, manifest)
	if value == nil {
		return
	}
	result["projectQuantityPolicy"] = pyx.DeepCopy(POLICY)
	result["projectQuantityReport"] = value
	claims := map[string]any{}
	for _, r := range pyx.GetL(value, "rows") {
		rm, _ := r.(pyx.M)
		claims[pyx.GetS(rm, "rowId")] = rm["claim"]
	}
	for _, r := range pyx.GetL(result, "rows") {
		rm, _ := r.(pyx.M)
		delete(rm, "projectDocumentQuantity")
		if c := claims[pyx.GetS(rm, "id")]; c != nil {
			rm["projectDocumentQuantity"] = pyx.DeepCopy(c)
		}
	}
	AttachQuantityAccounting(result, manifest)
}

// ---- numeric_source_review.py ----

// matchedSet — порт numeric_source_review.MATCHED.
var matchedSet = map[string]bool{"matched_native": true, "matched_ocr": true, "matched_answer": true}

// controlSet — порт CONTROL.
var controlSet = map[string]bool{"project_quantity": true, "control_estimate": true, "quotation": true, "metadata": true, "document": true}

var sourceDecimalRe = regexp.MustCompile(`^[+\-]?\d+(?:\.\d+)?$`)

// SourceDecimal — порт numeric_source_review.decimal: точный Decimal из
// исходной записи (−/запятая нормализуются).
func SourceDecimal(value any) (decimal.Decimal, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(pyx.Str(value), "−", "-"), ",", ".")
	if !sourceDecimalRe.MatchString(text) {
		return decimal.Zero, errInvalidSourceDecimal
	}
	return decimal.NewFromString(text)
}

var errInvalidSourceDecimal = decimalError("invalid_source_decimal")

type decimalError string

func (e decimalError) Error() string { return string(e) }

var unitNorm = map[string]string{
	"м": "m", "мм": "mm", "см": "cm", "м2": "m2", "м3": "m3",
	"мп": "m", "пм": "m", "погм": "m", "л/м2": "l/m2", "шт": "pcs",
}

// Unit — порт numeric_source_review.unit: нормализация единиц.
func Unit(value any) string {
	v := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(pyx.Str(value)), " ", ""), ".", "")
	v = strings.ReplaceAll(strings.ReplaceAll(v, "²", "2"), "³", "3")
	if n, ok := unitNorm[v]; ok {
		return n
	}
	return v
}

// ValidUnit — единица определена (python: bool(str) — не пустая).
func ValidUnit(value any) bool {
	return pyx.Str(value) != ""
}

// SourceTokens — порт source_tokens: {field: [anchors]} для dict- и list-values.
func SourceTokens(entity pyx.M) pyx.M {
	values := pyx.Get(entity, "values")
	if l, ok := values.([]any); ok {
		out := pyx.M{}
		for _, v := range l {
			vm, _ := v.(pyx.M)
			if vm == nil {
				continue
			}
			out[pyx.GetS(vm, "field")] = pyx.Get(vm, "sourceTokens")
		}
		return out
	}
	if m, ok := values.(pyx.M); ok {
		out := pyx.M{}
		if st, ok := pyx.Get(entity, "sourceTokens").(pyx.M); ok {
			for k, v := range st {
				out[k] = v
			}
		} else if st, ok := pyx.Get(entity, "sourceTokens").(map[string]any); ok {
			for k, v := range st {
				out[k] = v
			}
		}
		_ = m
		return out
	}
	if st, ok := pyx.Get(entity, "sourceTokens").(pyx.M); ok {
		return st
	}
	return pyx.M{}
}

var (
	compoundUnitRe  = regexp.MustCompile(`_(g|kg|l)_per_(sq|cu)_m$`)
	suffixSkipRe    = regexp.MustCompile(`_(?:per|sq|cu|square|cubic)_`)
	fieldUnitSuffix = regexp.MustCompile(`_(mm|cm|m|m2|m3|kg|pcs|l|percent)$`)
)

// ParameterUnit — порт parameter_unit: явные суффиксы единиц для смешанных групп.
func ParameterUnit(entity pyx.M, field string) string {
	values := pyx.Get(entity, "values")
	fields := []string{}
	if l, ok := values.([]any); ok {
		for _, v := range l {
			if vm, ok := v.(pyx.M); ok {
				fields = append(fields, pyx.GetS(vm, "field"))
			}
		}
	} else if m, ok := values.(pyx.M); ok {
		fields = pyx.SortedKeys(m)
	}
	units := pyx.M{}
	for _, name := range fields {
		if c := compoundUnitRe.FindStringSubmatch(name); c != nil {
			suffix := "3"
			if c[2] == "sq" {
				suffix = "2"
			}
			units[name] = c[1] + "/m" + suffix
			continue
		}
		if suffixSkipRe.MatchString(name) {
			continue
		}
		if m := fieldUnitSuffix.FindStringSubmatch(name); m != nil {
			if m[1] == "percent" {
				units[name] = "%"
			} else {
				units[name] = m[1]
			}
		}
	}
	scalar := pyx.Str(pyx.Get(entity, "unit"))
	known := map[string]bool{"m": true, "mm": true, "cm": true, "m2": true, "m3": true, "kg": true, "pcs": true, "l": true, "%": true, "l/m2": true, "kg/m2": true, "1": true}
	unitVals := map[string]bool{}
	for _, v := range units {
		unitVals[pyx.Str(v)] = true
	}
	mixed := len(unitVals) > 1 || !known[Unit(scalar)]
	if mixed {
		if u, ok := units[field]; ok {
			if toks, _ := SourceTokens(entity)[field].([]any); len(toks) > 0 {
				return pyx.Str(u)
			}
		}
	}
	return scalar
}

// OverlapBBox — порт _overlap: пересечение bbox > 50% меньшего.
func OverlapBBox(a, b []any) bool {
	if len(a) < 4 || len(b) < 4 {
		return false
	}
	ax0, ay0, ax1, ay1 := numf(a[0]), numf(a[1]), numf(a[2]), numf(a[3])
	bx0, by0, bx1, by1 := numf(b[0]), numf(b[1]), numf(b[2]), numf(b[3])
	width := max(0.0, min(ax1, bx1)-max(ax0, bx0))
	height := max(0.0, min(ay1, by1)-max(ay0, by0))
	minimum := min((ax1-ax0)*(ay1-ay0), (bx1-bx0)*(by1-by0))
	return minimum > 0 && width*height/minimum > .5
}

func numf(v any) float64 {
	d, err := decimal.NewFromString(pyx.Str(v))
	if err != nil {
		return 0
	}
	f, _ := d.Float64()
	return f
}

// NumericReviewResult — порт numeric_source_review.review.
func NumericReviewResult(entities pyx.L, pages pyx.L, parameterAnswers pyx.L) pyx.M {
	index := map[pyx.RefKey]pyx.M{}
	for _, p := range pages {
		pm, _ := p.(pyx.M)
		if pm == nil {
			continue
		}
		index[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
	}
	checks := pyx.L{}
	corrections := pyx.L{}
	for _, e := range entities {
		entity, ok := e.(pyx.M)
		if !ok {
			continue
		}
		values := map[string]any{}
		if l, ok := pyx.Get(entity, "values").([]any); ok {
			for _, v := range l {
				vm, _ := v.(pyx.M)
				if vm != nil {
					values[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
				}
			}
		} else if m, ok := pyx.Get(entity, "values").(pyx.M); ok {
			for k, v := range m {
				values[k] = v
			}
		}
		anchors := SourceTokens(entity)
		allowed := pyx.RefKeys(pyx.GetL(entity, "sourceRefs"))
		for _, field := range pyx.SortedKeys(values) {
			value := values[field]
			fieldUnit := ParameterUnit(entity, field)
			if value == nil {
				checks = append(checks, pyx.M{"entityId": pyx.Get(entity, "id"), "field": field, "value": nil,
					"status": "not_provided", "sourceTokens": pyx.L{}, "quantityInputAllowed": false})
				continue
			}
			proof, _ := anchors[field].([]any)
			resolved := pyx.L{}
			status := "source_binding_missing"
			var answer pyx.M
			for _, a := range parameterAnswers {
				am, _ := a.(pyx.M)
				if am != nil && pyx.GetS(am, "entityId") == pyx.GetS(entity, "id") &&
					pyx.GetS(am, "field") == field && pyx.Str(pyx.Get(am, "value")) == pyx.Str(value) {
					answer = am
					break
				}
			}
			if answer != nil {
				status = "matched_answer"
			} else if len(proof) > 0 {
				status = "matched_native"
				for _, a := range proof {
					anchor, _ := a.(pyx.M)
					if anchor == nil {
						continue
					}
					k := pyx.RefKey{FileID: pyx.GetS(anchor, "fileId"), Page: pyx.Num(pyx.Get(anchor, "page"))}
					page, ok := index[k]
					if !allowed[k] || !ok {
						status = "source_binding_foreign"
						break
					}
					type candidate struct {
						kind  string
						line  pyx.M
						token pyx.M
					}
					var candidates []candidate
					for _, kind := range []string{"nativeLines", "ocrLines"} {
						for _, l := range pyx.GetL(page, kind) {
							lm, _ := l.(pyx.M)
							if lm == nil {
								continue
							}
							for _, t := range pyx.GetL(lm, "tokens") {
								tm, _ := t.(pyx.M)
								if tm != nil && pyx.GetS(tm, "id") == pyx.GetS(anchor, "tokenId") {
									candidates = append(candidates, candidate{kind, lm, tm})
								}
							}
						}
					}
					if len(candidates) != 1 {
						status = "source_token_unknown"
						break
					}
					c := candidates[0]
					entry := pyx.DeepCopyM(anchor)
					entry["pagePdfSha256"] = pyx.Get(page, "pagePdfSha256")
					entry["literal"] = pyx.Get(c.token, "literal")
					entry["unit"] = pyx.Get(c.token, "unit")
					entry["bboxPt"] = pyx.Get(c.token, "bboxPt")
					if c.kind == "nativeLines" {
						entry["origin"] = "native"
					} else {
						entry["origin"] = "ocr"
					}
					resolved = append(resolved, entry)
					literalVal, err1 := SourceDecimal(pyx.Get(c.token, "literal"))
					valueVal, err2 := SourceDecimal(value)
					if err1 != nil || err2 != nil || !literalVal.Equal(valueVal) {
						status = "source_value_mismatch"
						break
					}
					tokenUnit := pyx.Get(c.token, "unit")
					if tokenUnit == nil && Unit(fieldUnit) != Unit(pyx.Get(entity, "unit")) {
						status = "source_unit_missing"
						break
					}
					if tokenUnit != nil && Unit(tokenUnit) != Unit(fieldUnit) {
						status = "source_unit_mismatch"
						break
					}
					if c.kind == "ocrLines" {
						confidence := pyx.Num(pyx.Get(c.line, "confidence"))
						if confidence < 80 || confidence > 100 {
							status = "source_ocr_uncertain"
							break
						}
						var conflicts []pyx.M
						for _, l := range pyx.GetL(page, "nativeLines") {
							lm, _ := l.(pyx.M)
							if lm == nil {
								continue
							}
							for _, n := range pyx.GetL(lm, "tokens") {
								nm, _ := n.(pyx.M)
								if nm == nil {
									continue
								}
								if OverlapBBox(pyx.GetL(nm, "bboxPt"), pyx.GetL(c.token, "bboxPt")) {
									nv, errN := SourceDecimal(pyx.Get(nm, "literal"))
									if errN == nil && !nv.Equal(literalVal) {
										conflicts = append(conflicts, nm)
									}
								}
							}
						}
						if len(conflicts) > 0 {
							status = "source_readings_conflict"
							break
						}
						status = "matched_ocr"
					}
				}
			}
			quantityInputAllowed := matchedSet[status] && !controlSet[pyx.GetS(entity, "kind")]
			checks = append(checks, pyx.M{"entityId": pyx.Get(entity, "id"), "field": field, "value": value,
				"status": status, "sourceTokens": resolved, "quantityInputAllowed": quantityInputAllowed})
			if status == "source_value_mismatch" && len(proof) == 1 && len(resolved) == 1 {
				rm, _ := resolved[0].(pyx.M)
				if rm != nil && pyx.GetS(rm, "origin") == "native" {
					// proposedValue — дословный литерал источника (без нормализации).
					corrections = append(corrections, pyx.M{
						"entityId": pyx.Get(entity, "id"), "field": field, "originalValue": value,
						"proposedValue": pyx.GetS(rm, "literal"), "status": "proposed_requires_review", "source": rm,
					})
				}
			}
		}
	}
	result := pyx.M{"version": "INZH-NUMERIC-SOURCE-2026.10-25.1", "checks": checks,
		"proposedCorrections": corrections, "sourceFactsUnchanged": true, "engineeringVerified": false}
	result["sha256"] = canonjson.MustSha256(result)
	return result
}

// NumericRowIssues — порт numeric_source_review.row_issues.
func NumericRowIssues(row pyx.M, report pyx.M) []string {
	type key struct{ eid, field string }
	deps := map[key]bool{}
	for _, i := range pyx.GetL(row, "inputs") {
		im, _ := i.(pyx.M)
		if im != nil && pyx.GetS(im, "valueSource") == "entity" {
			deps[key{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")}] = true
		}
	}
	chain := pyx.GetM(row, "calculationChain")
	for _, n := range pyx.GetL(chain, "nodes") {
		nm, _ := n.(pyx.M)
		for _, i := range pyx.GetL(nm, "inputs") {
			im, _ := i.(pyx.M)
			if im != nil && pyx.GetS(im, "source") == "entity" {
				deps[key{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")}] = true
			}
		}
	}
	byKey := map[key]pyx.M{}
	for _, c := range pyx.GetL(report, "checks") {
		cm, _ := c.(pyx.M)
		byKey[key{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] = cm
	}
	var out []string
	for k := range deps {
		c, ok := byKey[k]
		if !ok {
			out = append(out, "numeric_source_pending:"+k.eid+":"+k.field)
			continue
		}
		status := pyx.GetS(c, "status")
		if status != "not_provided" && (!matchedSet[status] || !pyx.GetB(c, "quantityInputAllowed")) {
			out = append(out, "numeric_source_pending:"+k.eid+":"+k.field)
		}
	}
	sort.Strings(out)
	return out
}

// NumericQuestions — порт numeric_source_review.questions: адресные технические вопросы.
func NumericQuestions(report pyx.M, entities pyx.L, rows pyx.L) pyx.L {
	if report == nil {
		return pyx.L{}
	}
	grouped := map[string]pyx.L{}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		em, _ := e.(pyx.M)
		if em != nil {
			byID[pyx.GetS(em, "id")] = em
		}
	}
	for _, c := range pyx.GetL(report, "checks") {
		cm, _ := c.(pyx.M)
		if cm == nil {
			continue
		}
		status := pyx.GetS(cm, "status")
		if matchedSet[status] || status == "not_provided" {
			continue
		}
		eid := pyx.GetS(cm, "entityId")
		field := pyx.GetS(cm, "field")
		var affected []string
		for _, r := range rows {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			hit := false
			for _, i := range pyx.GetL(rm, "inputs") {
				im, _ := i.(pyx.M)
				if im != nil && pyx.GetS(im, "entityId") == eid && pyx.GetS(im, "field") == field {
					hit = true
				}
			}
			chain := pyx.GetM(rm, "calculationChain")
			for _, n := range pyx.GetL(chain, "nodes") {
				nm, _ := n.(pyx.M)
				for _, i := range pyx.GetL(nm, "inputs") {
					im, _ := i.(pyx.M)
					if im != nil && pyx.GetS(im, "entityId") == eid && pyx.GetS(im, "field") == field {
						hit = true
					}
				}
			}
			if hit {
				affected = append(affected, pyx.GetS(rm, "id"))
			}
		}
		if len(affected) > 0 {
			grouped[eid] = append(grouped[eid], pyx.M{"check": cm, "affected": affected})
		}
	}
	result := pyx.L{}
	eids := make([]string, 0, len(grouped))
	for eid := range grouped {
		eids = append(eids, eid)
	}
	sort.Strings(eids)
	for _, eid := range eids {
		items := grouped[eid]
		var checks pyx.L
		var rowIDSet []string
		var fields []string
		for _, it := range items {
			im := it.(pyx.M)
			cm := im["check"].(pyx.M)
			checks = append(checks, cm)
			for _, id := range im["affected"].([]string) {
				rowIDSet = append(rowIDSet, id)
			}
			fields = append(fields, pyx.GetS(cm, "field")+" ("+pyx.GetS(cm, "status")+")")
		}
		rowIDs := pyx.SortedStrings(rowIDSet)
		idHash, _ := canonjson.Sha256(pyx.L{eid, pairs(checks)})
		bindings := pyx.L{}
		for _, c := range checks {
			cm := c.(pyx.M)
			bindings = append(bindings, pyx.M{"entityId": eid, "field": pyx.GetS(cm, "field")})
		}
		entity := byID[eid]
		result = append(result, pyx.M{
			"id": "numeric-source:" + idHash[:24],
			"kind": "technical", "effect": "quantity", "cause": "extraction_error",
			"decisionKey": "numeric-source-evidence",
			"objectId": eid, "rowIds": rowIDs,
			"parameterBindings": bindings,
			"missingItem":       "Проверить чтение чисел: " + pyx.GetS(entity, "name"),
			"reason":            "Числовое основание не подтверждено конкретной исходной подписью: " + strings.Join(fields, ", "),
			"affectedRowsOrOperations": rowIDs,
			"checkedSourceRefs":        pyx.DeepCopy(pyx.Get(entity, "sourceRefs")),
			"requestedDocumentOrParameter": "Внутри системы сверить значение, знак, единицу и привязку к оригиналу. " +
				"Исходный ответ не изменять; предложенное исправление проверить отдельно.",
		})
	}
	return result
}

func pairs(checks pyx.L) pyx.L {
	out := pyx.L{}
	for _, c := range checks {
		cm := c.(pyx.M)
		out = append(out, pyx.L{pyx.GetS(cm, "field"), pyx.GetS(cm, "status")})
	}
	return out
}

// ProofPages — порт numeric_source_review.proof_pages: неизменяемые компактные
// снапшоты страниц с выбранными токенами.
func ProofPages(entities pyx.L, pages pyx.L) pyx.L {
	type triple struct{ fileID, page, tokenID string }
	wanted := map[triple]bool{}
	for _, e := range entities {
		em, _ := e.(pyx.M)
		if em == nil {
			continue
		}
		for _, anchors := range SourceTokens(em) {
			for _, a := range pyx.GetL(pyx.M{"v": anchors}, "v") {
				am, _ := a.(pyx.M)
				if am == nil {
					continue
				}
				wanted[triple{pyx.GetS(am, "fileId"), pyx.Str(pyx.Get(am, "page")), pyx.GetS(am, "tokenId")}] = true
			}
		}
	}
	names := map[triple]bool{}
	for _, e := range entities {
		em, _ := e.(pyx.M)
		if em == nil {
			continue
		}
		if sn := pyx.GetM(em, "sourceName"); sn != nil {
			names[triple{pyx.GetS(sn, "fileId"), pyx.Str(pyx.Get(sn, "page")), pyx.GetS(sn, "lineId")}] = true
		}
	}
	for _, p := range pages {
		pm, _ := p.(pyx.M)
		if pm == nil {
			continue
		}
		pageKey := triple{pyx.GetS(pm, "fileId"), pyx.Str(pyx.Get(pm, "page")), ""}
		for _, g := range pyx.GetL(pm, "nativeRowGroups") {
			gm, _ := g.(pyx.M)
			if gm == nil {
				continue
			}
			if wanted[triple{pageKey.fileID, pageKey.page, pyx.GetS(gm, "tokenId")}] {
				names[triple{pageKey.fileID, pageKey.page, pyx.GetS(gm, "nameLineId")}] = true
			}
		}
	}
	out := pyx.L{}
	for _, p := range pages {
		page, ok := p.(pyx.M)
		if !ok {
			continue
		}
		fileID := pyx.GetS(page, "fileId")
		pageNo := pyx.Str(pyx.Get(page, "page"))
		value := pyx.DeepCopyM(page)
		selected := pyx.L{}
		for _, kind := range []string{"nativeLines", "ocrLines"} {
			kept := pyx.L{}
			for _, line := range pyx.GetL(page, kind) {
				lm, _ := line.(pyx.M)
				if lm == nil {
					continue
				}
				keep := names[triple{fileID, pageNo, pyx.GetS(lm, "id")}]
				if !keep {
					for _, t := range pyx.GetL(lm, "tokens") {
						tm, _ := t.(pyx.M)
						if tm != nil && wanted[triple{fileID, pageNo, pyx.GetS(tm, "id")}] {
							keep = true
							break
						}
					}
				}
				if keep {
					kept = append(kept, line)
					selected = append(selected, pyx.GetL(lm, "tokens")...)
				}
			}
			value[kind] = kept
		}
		// Нативные конфликты на месте OCR сохраняются в proof-компакции.
		if len(pyx.GetL(value, "ocrLines")) > 0 {
			var extra pyx.L
			for _, line := range pyx.GetL(page, "nativeLines") {
				lm, _ := line.(pyx.M)
				if lm == nil {
					continue
				}
				kept := false
				for _, kl := range pyx.GetL(value, "nativeLines") {
					if canonjson.MustCanonical(kl) == canonjson.MustCanonical(line) {
						kept = true
						break
					}
				}
				if !kept {
					for _, t := range pyx.GetL(lm, "tokens") {
						tm, _ := t.(pyx.M)
						if tm == nil {
							continue
						}
						for _, ol := range pyx.GetL(value, "ocrLines") {
							olm, _ := ol.(pyx.M)
							if olm == nil {
								continue
							}
							for _, ot := range pyx.GetL(olm, "tokens") {
								otm, _ := ot.(pyx.M)
								if otm != nil && OverlapBBox(pyx.GetL(tm, "bboxPt"), pyx.GetL(otm, "bboxPt")) {
									kept = true
								}
							}
						}
					}
				}
				if kept {
					extra = append(extra, line)
				}
			}
			value["nativeLines"] = append(pyx.GetL(value, "nativeLines"), extra...)
		}
		selectedIDs := map[string]bool{}
		for _, line := range pyx.GetL(value, "nativeLines") {
			lm, _ := line.(pyx.M)
			if lm != nil {
				selectedIDs[pyx.GetS(lm, "id")] = true
			}
		}
		groups := pyx.L{}
		for _, g := range pyx.GetL(value, "nativeRowGroups") {
			gm, _ := g.(pyx.M)
			if gm == nil {
				continue
			}
			if selectedIDs[pyx.GetS(gm, "nameLineId")] && selectedIDs[pyx.GetS(gm, "quantityLineId")] {
				groups = append(groups, g)
			}
		}
		value["nativeRowGroups"] = groups
		delete(value, "sha256")
		value["sha256"] = canonjson.MustSha256(value)
		out = append(out, value)
	}
	return out
}

// ProjectQuantityInstructions — порт project_quantities.INSTRUCTIONS.
const ProjectQuantityInstructions = `
Политика INZH-PROJECT-QUANTITIES-2026.11-06.1 уточняет ENG-COMPARISON.
Во всех проектах ищи ведомости работ, спецификации и явные количества во всём
комплекте: любые страницы, листы и файлы. Номер страницы и число строк не заданы.
Читатель сохраняет каждое прямое проектное количество как project_quantity с
quantitySubject=work либо material по смыслу исходной строки; unknown, если смысл
не установлен. У остальных сущностей quantitySubject=null. Сохрани исходное
наименование строки, единицу, область и sourceTokens/sourceName. Количество
материала не становится объёмом работы. Готовый внешний образец/ЛСР для сравнения
сохраняй как control_estimate: его числа не являются проектными исходными данными.
Составитель связывает подходящее прямое количество через projectQuantityBinding,
включая его entityId в entityIds и исходную страницу в sourceRefs. objectId и
operationKey должны точно задавать объект, операцию и ту же область работы.
Не назначай общее количество каждой детали комплекса или каждому виду ремонта.
Не теряй найденные числа при отсутствии отдельного обмера. Передан отдельный
projectQuantityRegister: проверь все его строки; не связанные количества сохрани
с конкретной причиной, не подставляй их по сходству названия или равенству числа.
Программа показывает связанное число в ВОР и Excel с пометкой «По ПД». Это
отдельное основание, а не независимый расчёт: inputs и calculationChain по-прежнему
содержат только допустимые измерения. Не создавай фиктивную формулу quantity для
проектного итога. Независимый расчёт и расхождение сохраняются отдельно.
Проверяющий сверяет число, единицу, исходную табличную строку, объект, операцию,
область, отсутствие дублей и тип work/material по оригиналу. Противоречие
сохраняется адресным замечанием. Дополнительная проверка применимости не становится
расчётным основанием; обязательные нормативные связи проверяются строго.
Для прямого количества отсутствие отдельного геометрического расчёта само по
себе не означает ошибку исходной строки. Если автоматическая связь названия с
подписью не установлена из-за поворота/многострочной ячейки, проверяющий может
подтвердить её по оригиналу: pass в rowChecks и entityChecks с исходными страницами.`

// AccountingInstructions — порт quantity_accounting.INSTRUCTIONS.
const AccountingInstructions = `
quantityAccountingPolicy: порядок объёма — подходящее прямое количество «По ПД»;
затем независимый расчёт по размерам со сверкой; затем обоснованное явное допущение;
иначе пустым остаётся только затронутый объём. Отсутствие независимого обмера не
повод терять прямой проектный итог или спрашивать его заново.
Прямо заданное количество из рабочей ПД сохраняй с valueRoles[field]=design_selected;
это не разрешает использовать его как независимый геометрический input.
Читатель сохраняет полное назначение комплекса, включая операции в скобках,
область и исходную единицу; не сокращает весь комплекс до одной подоперации.
Составитель ОБЯЗАТЕЛЬНО заполняет projectQuantityDecisions по каждому непустому
полю каждой сущности project_quantity из projectQuantityRegister: entityId, field,
decision=assigned/reference/excluded/needs_binding, rowIds, reason, sourceRefs.
assigned означает точную привязку к работе/материалу с той же областью и единицей.
reference — итог комплекса, раскрытого отдельно; excluded — предметная причина
неприменимости, не просто «не хватает размеров»; needs_binding — точное препятствие
и требуемое действие. Пропуски останутся незакрытыми во внутреннем контроле.
Комплекс сохраняет исходное наименование и измеритель. Для обычной строки
quantityAccounting=null. Для комплекса передай quantityAccounting: mode=parent
(учитывается комплекс) либо components (учитываются независимо обоснованные
подоперации), parentRowId=null, componentRowIds=[...], reason, sourceRefs.
Для каждой дочерней строки mode=component, parentRowId=id комплекса,
componentRowIds=[]. Дочерние строки того же вида work/material; объект каждой
дочерней строки входит в compositionScope.objectIds родителя. Не вкладывай группы.
При parent подоперации раскрывают состав без повторного объёма. При components
общий итог остаётся справочным; подоперациям нужны собственные основания и единицы.
Нельзя копировать общий итог в несколько операций, делить его по догадке или
превращать материал в работу. Разные операции не доказывают право на один итог.
Проверяющий контролирует каждую связь, единицу, область, полноту и двойной учёт по
оригиналу. rowChecks pass должен охватывать страницы quantityAccounting.sourceRefs.
Проверяй все члены группы; до этого учёт группы предварительный.
Проверь projectQuantityDecisionContext: верни projectQuantityChecks по каждому
переданному решению, entityId, field, verdict, checkedSourceRefs, reason. pass для
excluded подтверждает предметную неприменимость; отсутствие размеров не исключает
назначенную проектом работу. Если оригинал не получен, needs_review. Для спорной связи
needs_review затрагивает только группу. Дополнительная проверка применимости
остаётся замечанием; обязательные нормативные связи и арифметика остаются строгими.`

// RemarkReviewInstructions — порт remark_review.INSTRUCTIONS.
const RemarkReviewInstructions = `
Режим «Разбор замечаний». Для каждой строки repairPlan.questionReview проверь,
подходит ли кандидат к участку, операции и конкретному входу расчёта. В rows или
materials верни исходную строку с привязкой неизвестного inputs к одному из
переданных кандидатов. Если точной связи нет, оставь вход unknown. Используй
только entityId и field кандидата. Число подставляет программа. Сохрани метод,
измеритель, состав, согласования и нормативные ссылки. Не добавляй работы,
допущения, источники или новые формулы. Проверяющий повторно сверит изменённые
входы с оригиналами. Остальные сведения в ответе не меняют исходный состав.`

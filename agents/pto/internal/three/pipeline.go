// Порт three_agent_pipeline.execute: оркестрация трёх ролей над очередью и
// детерминированным калькулятором. Базовый путь: без continuation, import,
// reference resolution, autonomy, inventory, compact/background, coordination.
package three

import (
	"log"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
	"github.com/madnikulin50/lowcode/agents/pto/internal/workregistry"
)

// ExecutionContract — порт CONTRACT.
const ExecutionContract = "INZH-THREE-AGENT-EXECUTION-2026.10-29.1"

// SourceRegistries — порт SOURCE_REGISTRIES.
var SourceRegistries = []string{"calculationTemplates", "referenceCatalogue", "resourceNorms", "objectProvisions"}

// ScopeReader — порт _scope_reader.
func ScopeReader(output pyx.M, partID string) pyx.M {
	out := pyx.DeepCopyM(output)
	mapping := map[string]string{}
	for _, key := range []string{"entities", "constraints", "pdComments", "unknowns"} {
		for _, r := range pyx.GetL(out, key) {
			rm, _ := r.(pyx.M)
			if rm != nil {
				mapping[pyx.GetS(rm, "id")] = partID + ":" + pyx.GetS(rm, "id")
			}
		}
	}
	referenceFields := map[string]bool{"entityId": true, "entityIds": true, "objectId": true,
		"affectedObjectIds": true, "constraintRefs": true, "remarkIds": true, "rowIds": true,
		"rowId": true, "questionIds": true, "questionId": true}
	var visit func(value any, key string) any
	visit = func(value any, key string) any {
		switch v := value.(type) {
		case pyx.M:
			out2 := pyx.M{}
			for k, child := range v {
				out2[k] = visit(child, k)
			}
			return out2
		case []any:
			out2 := pyx.L{}
			for _, child := range v {
				out2 = append(out2, visit(child, key))
			}
			return out2
		case string:
			if referenceFields[key] {
				if mapped, ok := mapping[v]; ok {
					return mapped
				}
			}
			return v
		}
		return value
	}
	out = visit(out, "").(pyx.M)
	for _, key := range []string{"entities", "constraints", "pdComments", "unknowns"} {
		for _, r := range pyx.GetL(out, key) {
			rm := r.(pyx.M)
			rm["id"] = mapping[pyx.GetS(rm, "id")]
		}
	}
	for _, entityAny := range pyx.GetL(out, "entities") {
		entity := entityAny.(pyx.M)
		values, _ := pyx.Get(entity, "values").([]any)
		hasRole := false
		hasTokens := false
		for _, v := range values {
			vm := v.(pyx.M)
			if _, ok := vm["valueRole"]; ok {
				hasRole = true
			}
			if _, ok := vm["sourceTokens"]; ok {
				hasTokens = true
			}
		}
		if hasRole {
			roles := pyx.M{}
			for _, v := range values {
				vm := v.(pyx.M)
				role := pyx.Get(vm, "valueRole")
				if role == nil {
					role = "source_value"
				}
				roles[pyx.GetS(vm, "field")] = role
			}
			entity["valueRoles"] = roles
		}
		if hasTokens {
			tokens := pyx.M{}
			for _, v := range values {
				vm := v.(pyx.M)
				tokens[pyx.GetS(vm, "field")] = pyx.DeepCopy(pyx.Get(vm, "sourceTokens"))
			}
			entity["sourceTokens"] = tokens
		}
		newValues := pyx.M{}
		for _, v := range values {
			vm := v.(pyx.M)
			newValues[pyx.GetS(vm, "field")] = contracts.MustNumeric(pyx.Get(vm, "value"))
		}
		entity["values"] = newValues
	}
	for _, plan := range pyx.GetL(out, "measurementPlans") {
		pm := plan.(pyx.M)
		pm["id"] = partID + ":" + pyx.GetS(pm, "id")
	}
	return out
}

// MergeReadings — порт _merge_readings.
func MergeReadings(readings [][2]any, base pyx.M) pyx.M {
	state := pyx.M{}
	for _, key := range []string{"documents", "assignmentFacts", "entities", "constraints", "pdComments", "coverage", "unknowns"} {
		state[key] = pyx.L{}
	}
	if base != nil {
		for k, v := range base {
			state[k] = pyx.DeepCopy(v)
		}
	}
	documents := map[string]pyx.M{}
	typeVotes := map[string]map[string]int{}
	revVotes := map[string]map[string]int{}
	recordVotes := func(id string, dm pyx.M) {
		if typeVotes[id] == nil {
			typeVotes[id] = map[string]int{}
			revVotes[id] = map[string]int{}
		}
		if t := pyx.GetS(dm, "type"); t != "" {
			typeVotes[id][t]++
		}
		if r := plausibleRevision(pyx.GetS(dm, "revision")); r != "" {
			revVotes[id][r]++
		}
	}
	for _, d := range pyx.GetL(state, "documents") {
		dm := d.(pyx.M)
		documents[pyx.GetS(dm, "id")] = dm
		recordVotes(pyx.GetS(dm, "id"), dm)
	}
	for _, reading := range readings {
		partID := reading[0].(string)
		raw := reading[1]
		out := ScopeReader(raw.(pyx.M), partID)
		for _, key := range []string{"sheetInventory", "sheetRegister", "sectionNeeds", "measurementPlans"} {
			if pyx.Has(out, key) {
				if _, ok := state[key]; !ok {
					state[key] = pyx.L{}
				}
			}
		}
		for key := range state {
			if key == "documents" {
				continue
			}
			for _, item := range pyx.GetL(out, key) {
				state[key] = append(pyx.GetL(state, key), item)
			}
		}
		for _, doc := range pyx.GetL(out, "documents") {
			dm := pyx.DeepCopyM(doc.(pyx.M))
			id := pyx.GetS(dm, "id")
			if _, ok := documents[id]; !ok {
				dm["revision"] = plausibleRevision(pyx.GetS(dm, "revision"))
				if dm["revision"] == "" {
					dm["revision"] = "Не указана"
				}
				documents[id] = dm
				recordVotes(id, dm)
				continue
			}
			recordVotes(id, dm)
			previous := documents[id]
			previous["sourceRefs"] = uniqueRefs(append(pyx.GetL(previous, "sourceRefs"), pyx.GetL(dm, "sourceRefs")...))
			// Многостраничный PDF (один fileId) содержит обложку, задание,
			// обследование, спецификации и растры: type/revision/isCurrent/readable
			// отдельных листов — не конфликт идентичности документа.
			sameFile := pyx.GetS(previous, "fileId") == pyx.GetS(dm, "fileId") && pyx.GetS(previous, "fileId") != ""
			if sameFile {
				previous["type"] = majorityDocType(typeVotes[id])
				if r := majorityRevision(revVotes[id]); r != "" {
					previous["revision"] = r
				} else if pyx.GetS(previous, "revision") == "" {
					previous["revision"] = "Не указана"
				}
				previous["readable"] = pyx.GetB(previous, "readable") || pyx.GetB(dm, "readable")
				previous["isCurrent"] = pyx.GetB(previous, "isCurrent") || pyx.GetB(dm, "isCurrent")
				continue
			}
			if strings.HasPrefix(pyx.GetS(previous, "revision"), "INZH-") || pyx.GetS(previous, "revision") == "" {
				previous["revision"] = dm["revision"]
			}
			for _, k := range []string{"fileId", "type", "revision", "isCurrent"} {
				if canonjson.MustCanonical(pyx.Get(previous, k)) != canonjson.MustCanonical(pyx.Get(dm, k)) {
					if !pyx.Has(previous, "conflictingReadings") {
						previous["conflictingReadings"] = pyx.L{}
					}
					previous["conflictingReadings"] = append(pyx.GetL(previous, "conflictingReadings"), pyx.DeepCopy(dm))
				}
			}
			previous["readable"] = pyx.GetB(previous, "readable") && pyx.GetB(dm, "readable")
			previous["isCurrent"] = pyx.GetB(previous, "isCurrent") && pyx.GetB(dm, "isCurrent")
		}
	}
	docs := pyx.L{}
	for _, d := range documents {
		docs = append(docs, d)
	}
	state["documents"] = docs
	return state
}

var docTypePriority = map[string]int{"design": 6, "specification": 5, "survey": 4, "tz": 3, "approval": 2, "other": 1}

func majorityDocType(votes map[string]int) string {
	best, bestScore := "design", -1
	for t, n := range votes {
		score := n*10 + docTypePriority[t]
		if score > bestScore || (score == bestScore && t < best) {
			best, bestScore = t, score
		}
	}
	return best
}

func plausibleRevision(r string) string {
	r = strings.TrimSpace(r)
	if r == "" || strings.HasPrefix(r, "INZH-") || len([]rune(r)) > 60 || strings.Contains(r, "nativeLines") {
		return ""
	}
	letters := 0
	for _, ch := range r {
		if (ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') ||
			(ch >= 'А' && ch <= 'Я') || (ch >= 'а' && ch <= 'я') || ch == 'Ё' || ch == 'ё' {
			letters++
		}
	}
	if letters == 0 {
		return ""
	}
	return r
}

func majorityRevision(votes map[string]int) string {
	best, bestN := "", 0
	for r, n := range votes {
		if n > bestN || (n == bestN && len([]rune(r)) > len([]rune(best))) || (n == bestN && len([]rune(r)) == len([]rune(best)) && r < best) {
			best, bestN = r, n
		}
	}
	return best
}

func uniqueRefs(refs pyx.L) pyx.L {
	return processing.Unique(refs)
}

// NormalizeRow — порт _normalize_row.
func NormalizeRow(manifest pyx.M, original pyx.M, kind string) pyx.M {
	row := pyx.DeepCopyM(original)
	selections := pyx.GetL(row, "inputs")
	inputs := pyx.M{}
	bindings := pyx.M{}
	modes := pyx.M{}
	for _, i := range selections {
		im := i.(pyx.M)
		variable := pyx.GetS(im, "variable")
		inputs[variable] = nil
		eid, _ := pyx.Get(im, "entityId").(string)
		field, _ := pyx.Get(im, "field").(string)
		bindings[variable] = pyx.M{"entityId": eid, "field": field}
		if pyx.GetS(im, "valueSource") == "entity" {
			modes[variable] = "verified_entity"
		} else {
			modes[variable] = "unknown"
		}
	}
	row["inputs"] = inputs
	row["inputBindings"] = bindings
	row["inputModes"] = modes
	if pyx.Get(row, "projectQuantityBinding") == nil {
		row["projectQuantityBinding"] = pyx.M{"entityId": nil, "field": nil}
	}
	expanded, err := formula.Expand(manifest, pyx.M{"outputs": pyx.M{map[bool]string{true: "rows", false: "materials"}[kind == "work"]: pyx.L{row}}})
	if err != nil {
		panic(err)
	}
	row = pyx.GetL(pyx.GetM(expanded, "outputs"), map[bool]string{true: "rows", false: "materials"}[kind == "work"])[0].(pyx.M)
	row["scope"] = "ОКН"
	row["kind"] = kind
	row["quantity"] = nil
	row["norm"] = nil
	row["resourceRefs"] = pyx.L{}
	row["programCalculatedQuantity"] = nil
	return row
}

// Calculate — порт three_agent_pipeline.calculate.
func Calculate(manifest pyx.M, output pyx.M, state pyx.M, prepared pyx.M, sourceContext pyx.M, checks ...*SourceChecks) pyx.M {
	// Гидратация quantity сущностей из statement-фактов читателя: числа
	// извлечены моделью, но values сущностей остаются null — без этого
	// MEASURED-QUANTITY считает null по всем строкам ВОР. Выполняется до
	// чтения entities/answers и numeric-ревью, чтобы синтетические сущности
	// и ответы инженера участвовали в проверках этого же расчёта.
	if n := hydrateEntityQuantities(state, output, prepared); n > 0 {
		log.Printf("hydrated %d entity quantities from reader facts", n)
	}
	finalizeParameterAnswers(manifest, state)
	if prep.PageReadingEnabled(manifest) && len(checks) > 0 && checks[0] != nil {
		checks[0].Update(state)
	}
	entities := toMList(pyx.GetL(state, "entities"))
	questions := append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...)
	var numericAny pyx.M
	if n := pyx.Get(state, "numericSourceReview"); n != nil {
		numericAny = n.(pyx.M)
	}
	var answers pyx.L
	if a := pyx.Get(state, "parameterAnswers"); a != nil {
		answers = a.(pyx.L)
	}
	composition := vor.CompositionResolve(output, entities, questions, numericAny, answers)
	compositionChecks := map[string][]string{}
	for _, c := range pyx.GetL(composition, "checks") {
		cm := c.(pyx.M)
		compositionChecks[pyx.GetS(cm, "rowId")] = pyx.ToStrList(pyx.Get(cm, "codes"))
	}
	valid := []pyx.M{}
	invalid := pyx.L{}
	constraints := map[string]pyx.M{}
	for _, c := range pyx.GetL(state, "constraints") {
		cm := c.(pyx.M)
		constraints[pyx.GetS(cm, "id")] = cm
	}
	approvalDocs := map[string]bool{}
	for _, d := range pyx.GetL(state, "documents") {
		dm := d.(pyx.M)
		if pyx.GetS(dm, "type") == "approval" && pyx.GetB(dm, "readable") && pyx.GetB(dm, "isCurrent") {
			approvalDocs[pyx.GetS(dm, "id")] = true
		}
	}
	for _, keyKind := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, originalAny := range pyx.GetL(output, keyKind[0]) {
			original := originalAny.(pyx.M)
			pending := compositionChecks[pyx.GetS(original, "id")]
			func() {
				defer func() {
					if r := recover(); r != nil {
						block, ok := r.(*contracts.RuleBlock)
						if !ok {
							panic(r)
						}
						inv := pyx.DeepCopyM(original)
						inv["scope"] = "ОКН"
						inv["kind"] = keyKind[1]
						inv["quantity"] = nil
						inv["checks"] = pyx.SortedStrings(append(append([]string{}, pending...), block.Code))
						inv["programStatus"] = "insufficient_data"
						invalid = append(invalid, inv)
					}
				}()
				row := NormalizeRow(manifest, original, keyKind[1])
				if len(pending) > 0 {
					inv := pyx.DeepCopyM(original)
					inv["scope"] = "ОКН"
					inv["kind"] = keyKind[1]
					inv["quantity"] = nil
					inv["checks"] = pending
					inv["programStatus"] = "insufficient_data"
					invalid = append(invalid, inv)
					return
				}
				if pyx.Get(state, "numericSourceReview") != nil {
					rowPending := vor.NumericRowIssues(original, pyx.GetM(state, "numericSourceReview"))
					if len(rowPending) > 0 {
						inv := pyx.DeepCopyM(original)
						inv["scope"] = "ОКН"
						inv["kind"] = keyKind[1]
						inv["quantity"] = nil
						inv["checks"] = rowPending
						inv["programStatus"] = "insufficient_data"
						invalid = append(invalid, inv)
						return
					}
				}
				missingConstraint := false
				for _, id := range pyx.GetL(row, "constraintRefs") {
					if constraints[pyx.Str(id)] == nil {
						missingConstraint = true
					}
				}
				if missingConstraint {
					row["checks"] = append(pyx.ToStrList(pyx.Get(row, "checks")), "constraint_reference_missing")
				}
				for _, c := range constraints {
					affected := pyx.GetL(c, "affectedObjectIds")
					overlap := len(affected) == 0
					for _, a := range affected {
						if pyx.Str(a) == pyx.GetS(row, "objectId") || containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), pyx.Str(a)) {
							overlap = true
						}
					}
					if pyx.GetB(c, "requiresApproval") && overlap {
						row["requiresDesignerApproval"] = true
					}
				}
				if pyx.GetB(row, "requiresDesignerApproval") && !approvalDocs[pyx.GetS(row, "designerApprovalRef")] {
					row["designerApprovalRef"] = nil
				}
				valid = append(valid, row)
			}()
		}
	}
	normalized := pyx.M{"outputs": pyx.M{
		"rows":            toAnyOfKind(valid, "work"),
		"materials":       toAnyOfKind(valid, "material"),
		"formulaResearch": pyx.DeepCopy(pyx.Get(output, "formulaResearch")),
		"referencePlan":   pyx.DeepCopy(pyx.Get(output, "referencePlan")),
		"internetSearch":  pyx.M{"findings": pyx.DeepCopy(pyx.Get(output, "findings"))},
	}}
	if pyx.Get(manifest, "formulaResearchPolicy") != nil {
		normalized = AttachMethods(manifest, normalized, append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...))
	}
	validRows := append(toMList(pyx.GetL(pyx.GetM(normalized, "outputs"), "rows")), toMList(pyx.GetL(pyx.GetM(normalized, "outputs"), "materials"))...)
	docInventory := pyx.M{"documents": pyx.L{}}
	for _, d := range pyx.GetL(state, "documents") {
		dm := d.(pyx.M)
		quality := "partial"
		if pyx.GetB(dm, "readable") {
			quality = "readable"
		}
		resourceKinds := pyx.L{}
		if pyx.GetS(dm, "type") == "tz" {
			resourceKinds = pyx.L{"tz", "design"}
		} else if pyx.GetS(dm, "type") == "design" {
			resourceKinds = pyx.L{"design"}
		}
		doc := pyx.DeepCopyM(dm)
		doc["quality"] = quality
		doc["resourceKinds"] = resourceKinds
		docInventory["documents"] = append(pyx.GetL(docInventory, "documents"), doc)
	}
	pendingApproval := map[string]bool{}
	for _, r := range validRows {
		if pyx.GetB(r, "requiresDesignerApproval") && pyx.Get(r, "designerApprovalRef") == nil {
			pendingApproval[pyx.GetS(r, "id")] = true
		}
	}
	candidates := make([]pyx.M, len(validRows))
	copy(candidates, validRows)
	for _, row := range candidates {
		if pendingApproval[pyx.GetS(row, "id")] {
			row["requiresDesignerApproval"] = false
		}
	}
	var availability pyx.L
	if pyx.Get(manifest, "kit") != nil && rules.Registry() != nil {
		availability = vor.AssessSourceAvailability(manifest)
	}
	result := vor.CalculateVor(manifest, toAnyListOfM(candidates), toAnyListOfM(entities), pyx.GetL(prepared, "pages"), nil, availability, nil)
	for _, rowAny := range pyx.GetL(result, "rows") {
		row := rowAny.(pyx.M)
		if pendingApproval[pyx.GetS(row, "id")] {
			row["requiresDesignerApproval"] = true
			row["checks"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(row, "checks")), "designer_approval_missing"))
		}
	}
	result["rows"] = append(pyx.GetL(result, "rows"), invalid...)
	for _, failure := range pyx.GetL(pyx.GetM(normalized, "outputs"), "methodFailures") {
		fm := failure.(pyx.M)
		for _, r := range pyx.GetL(result, "rows") {
			rm := r.(pyx.M)
			if pyx.GetS(rm, "id") == pyx.GetS(fm, "rowId") {
				rm["checks"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(rm, "checks")), pyx.GetS(fm, "code")))
			}
		}
	}
	result["methodFailures"] = pyx.Get(pyx.GetM(normalized, "outputs"), "methodFailures")
	for _, invAny := range invalid {
		inv := invAny.(pyx.M)
		for _, code := range pyx.ToStrList(pyx.Get(inv, "checks")) {
			result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": pyx.Get(inv, "id"), "code": code})
		}
	}
	if sha := pyx.Get(result, "verifiedEntitiesSha256"); sha != nil {
		result["sourceFactsSha256"] = sha
		delete(result, "verifiedEntitiesSha256")
	}
	if pyx.Get(manifest, "normativeSources") != nil {
		AnnotateNormative(pyx.M{"outputs": pyx.M{"rows": pyx.Get(result, "rows"), "materials": pyx.L{}}},
			pyx.GetM(sourceContext, "normativeSources"))
	}
	result["compositionResolution"] = pyx.DeepCopy(composition)
	if pyx.Get(manifest, "ancillaryReviewPolicy") != nil && pyx.Get(manifest, "workRegistryPolicy") != nil {
		result["workRegistry"] = workregistry.Audit(PreparedRegistry(manifest, prepared), state, output, true)
	}
	result["engineeringEvidence"] = EvidenceReview(output, entities, questions, nil, nil)
	if pyx.Get(state, "numericSourceReview") != nil {
		result["numericSourceReview"] = pyx.DeepCopy(pyx.Get(state, "numericSourceReview"))
		result["sourceNameReview"] = pyx.DeepCopy(pyx.Get(state, "sourceNameReview"))
		result["pageReadingPolicy"] = pyx.M{"version": "INZH-PAGE-READING-2026.10-29.2"}
	}
	for _, rowAny := range pyx.GetL(result, "rows") {
		row := rowAny.(pyx.M)
		row["programCalculatedQuantity"] = pyx.Get(row, "quantity")
		if pyx.Get(row, "quantity") != nil && len(pyx.ToStrList(pyx.Get(row, "checks"))) == 0 {
			row["status"] = "preliminary"
		} else {
			row["status"] = "insufficient_data"
		}
	}
	inventory.Attach(result, manifest, prepared, state, output)
	var invReport pyx.M
	if v := pyx.Get(result, "sourceInventory"); v != nil {
		invReport, _ = v.(pyx.M)
	}
	assumptions.Attach(result, manifest, output, state, pyx.GetL(prepared, "pages"), invReport)
	result["calculationQuestions"] = MissingQuestions(result, output, entities, questions)
	AttachProjectQuantitiesCalculated(result, manifest, output, state, prepared)
	return result
}

// AttachProjectQuantitiesCalculated — порт project_quantities.attach_calculated.
func AttachProjectQuantitiesCalculated(result pyx.M, manifest pyx.M, output pyx.M, state pyx.M, prepared pyx.M) {
	if !vor.Enabled(manifest) {
		return
	}
	temporary := pyx.M{}
	for k, v := range result {
		temporary[k] = v
	}
	temporary["effectiveFacts"] = pyx.Get(state, "entities")
	temporary["numericSourceReview"] = pyx.Get(state, "numericSourceReview")
	temporary["sourceNameReview"] = pyx.Get(state, "sourceNameReview")
	proof := pyx.M{"composerRows": append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...),
		"pages": pyx.Get(prepared, "pages"), "documents": pyx.Get(state, "documents")}
	if pyx.Get(manifest, "quantityAccountingPolicy") != nil {
		proof["projectQuantityDecisions"] = pyx.DeepCopy(pyx.Get(output, "projectQuantityDecisions"))
		if proof["projectQuantityDecisions"] == nil {
			proof["projectQuantityDecisions"] = pyx.L{}
		}
		composerRows := append(pyx.DeepCopyL(pyx.GetL(output, "rows")), pyx.DeepCopyL(pyx.GetL(output, "materials"))...)
		existingProof := pyx.GetM(result, "cabinetProof")
		if existingProof == nil {
			existingProof = pyx.M{}
		}
		existingProof["composerRows"] = composerRows
		existingProof["projectQuantityDecisions"] = pyx.DeepCopy(proof["projectQuantityDecisions"])
		result["cabinetProof"] = existingProof
	}
	temporary["cabinetProof"] = proof
	// attach() через ProjectQuantityReport + accounting.
	vor.AttachProjectQuantities(temporary, manifest)
	result["projectQuantityPolicy"] = temporary["projectQuantityPolicy"]
	result["projectQuantityReport"] = temporary["projectQuantityReport"]
}

// FinishRows — порт _finish_rows.
func FinishRows(result pyx.M, output pyx.M, reviews []pyx.M, readerUnknowns []pyx.M, entities []pyx.M, questionResolutions pyx.M) {
	var coordination pyx.M
	if pyx.Has(output, "sectionLinks") {
		coordination = vor.Sections(output, entities, reviews, pyx.GetM(result, "sourceInventory"))
	}
	if coordination != nil {
		result["sectionCoordination"] = coordination
	}
	evidence := EvidenceReview(output, entities, append(readerUnknowns, toMList(pyx.GetL(output, "unknowns"))...), reviews, coordination)
	result["engineeringEvidence"] = evidence
	var applicability pyx.M
	if pyx.Has(output, "ancillaryChecks") {
		applicability = vor.Ancillary(output, entities, result, reviews, pyx.GetM(result, "sourceInventory"), coordination)
	}
	ancillaryCodes := vor.AncillaryRowCodes(applicability, coordination)
	resolvedDuplicates := map[string]bool{}
	if coordination != nil {
		for _, g := range pyx.GetL(evidence, "objectGroups") {
			gm := g.(pyx.M)
			if pyx.GetS(gm, "status") == "single_count_verified" {
				for _, rid := range pyx.GetL(gm, "rowIds") {
					resolvedDuplicates[pyx.Str(rid)] = true
				}
			}
		}
	}
	evidenceCodes := map[string][]string{}
	for _, c := range pyx.GetL(evidence, "rowChecks") {
		cm := c.(pyx.M)
		evidenceCodes[pyx.GetS(cm, "rowId")] = pyx.ToStrList(pyx.Get(cm, "codes"))
	}
	checked := map[string]pyx.M{}
	findingChecks := map[string]pyx.M{}
	engineeringRules := []pyx.M{}
	for _, reviewAny := range reviews {
		review := reviewAny
		for _, c := range pyx.GetL(review, "rowChecks") {
			cm := c.(pyx.M)
			checked[pyx.GetS(cm, "rowId")] = cm
		}
		for _, c := range pyx.GetL(review, "findingChecks") {
			cm := c.(pyx.M)
			findingChecks[pyx.GetS(cm, "findingId")] = cm
		}
		superseded := map[string]bool{}
		for _, id := range pyx.GetL(review, "repairSupersededRows") {
			superseded[pyx.Str(id)] = true
		}
		for _, c := range pyx.GetL(review, "ruleChecks") {
			cm := c.(pyx.M)
			if pyx.GetS(cm, "status") == "needs_review" {
				engineeringRules = append(engineeringRules, pyx.M{"ruleId": pyx.Get(cm, "ruleId"),
					"rowIds": pyx.Get(cm, "rowIds"), "packetRows": pyx.Get(review, "rowScope"),
					"reason": pyx.Get(cm, "reason"), "superseded": pyx.Get(review, "repairSupersededRows")})
				_ = superseded
			}
		}
	}
	globalIssues := pyx.L{}
	for _, i := range pyx.GetL(result, "issues") {
		im := i.(pyx.M)
		if pyx.Get(im, "rowId") == nil {
			code := pyx.GetS(im, "code")
			drop := false
			if strings.HasPrefix(code, "duplicate_operation:") && resolvedDuplicates[strings.TrimPrefix(code, "duplicate_operation:")] {
				drop = true
			}
			if !drop {
				globalIssues = append(globalIssues, im)
			}
		}
	}
	questions := append(append(append(readerUnknowns, toMList(pyx.GetL(output, "unknowns"))...), reviewUnknowns(reviews)...), toMList(pyx.GetL(result, "calculationQuestions"))...)
	resolved := map[string]bool{}
	if questionResolutions != nil {
		for _, d := range pyx.GetL(questionResolutions, "decisions") {
			dm := d.(pyx.M)
			switch pyx.GetS(dm, "status") {
			case "found_in_project", "internal_check", "source_note":
				resolved[pyx.GetS(dm, "questionId")] = true
			}
		}
	}
	for _, g := range pyx.GetL(pyx.GetM(result, "engineeringEvidence"), "objectGroups") {
		gm := g.(pyx.M)
		if pyx.GetS(gm, "status") == "single_count_verified" {
			for _, q := range pyx.GetL(gm, "questionIds") {
				resolved[pyx.Str(q)] = true
			}
		}
	}
	originalRows := map[string]pyx.M{}
	allOutputRows := append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...)
	for _, r := range allOutputRows {
		originalRows[pyx.GetS(r, "id")] = r
	}
	progRows, progBindings := programmaticNumericEvidence(allOutputRows, entities, pyx.GetM(result, "numericSourceReview"))
	rejectedFields := map[[2]string]bool{}
	for _, reviewAny := range reviews {
		for _, c := range pyx.GetL(reviewAny, "entityChecks") {
			cm := c.(pyx.M)
			if pyx.GetS(cm, "verdict") != "pass" {
				b := [2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}
				if ent, ok := progBindings[b]; ok && !reviewCheckDisputesValue(pyx.GetS(cm, "reason"), ent, b[1]) {
					continue
				}
				rejectedFields[b] = true
			}
		}
	}
	for _, rowAny := range pyx.GetL(result, "rows") {
		row := rowAny.(pyx.M)
		decision := checked[pyx.GetS(row, "id")]
		reasons := []string{}
		for _, c := range pyx.ToStrList(pyx.Get(row, "checks")) {
			if !strings.HasPrefix(c, "cross_section_") && c != "ancillary_applicability_pending" {
				reasons = append(reasons, c)
			}
		}
		delete(row, "sectionReference")
		var coordinated pyx.M
		if coordination != nil {
			for _, vAny := range pyx.GetL(coordination, "rows") {
				vm := vAny.(pyx.M)
				if pyx.GetS(vm, "rowId") == pyx.GetS(row, "id") {
					coordinated = vm
					break
				}
			}
		}
		if coordinated != nil {
			reasons = append(reasons, pyx.ToStrList(pyx.Get(coordinated, "codes"))...)
		}
		reasons = append(reasons, evidenceCodes[pyx.GetS(row, "id")]...)
		reasons = append(reasons, ancillaryCodes[pyx.GetS(row, "id")]...)
		original := originalRows[pyx.GetS(row, "id")]
		if original == nil {
			continue
		}
		bindings := map[[2]string]bool{}
		for _, v := range pyx.GetL(original, "inputs") {
			vm, _ := v.(pyx.M)
			if vm != nil && pyx.GetS(vm, "valueSource") == "entity" {
				bindings[[2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")}] = true
			}
		}
		chain := pyx.GetM(original, "calculationChain")
		for _, n := range pyx.GetL(chain, "nodes") {
			for _, v := range pyx.GetL(n.(pyx.M), "inputs") {
				vm, _ := v.(pyx.M)
				if vm != nil && pyx.GetS(vm, "source") == "entity" {
					bindings[[2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")}] = true
				}
			}
		}
		if qb := pyx.GetM(original, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") != "" {
			bindings[[2]string{pyx.GetS(qb, "entityId"), pyx.GetS(qb, "field")}] = true
		}
		for b := range bindings {
			if rejectedFields[b] {
				reasons = append(reasons, "three_agent_numeric_dependency_requires_review")
				break
			}
		}
		scoped := pyx.DeepCopyM(original)
		scoped["kind"] = pyx.Get(row, "kind")
		pendingIDs := []string{}
		for _, q := range questions {
			if !resolved[pyx.GetS(q, "id")] && QuestionBlocks(q, scoped, entities) {
				pendingIDs = append(pendingIDs, pyx.GetS(q, "id"))
			}
		}
		row["pendingQuestionIds"] = pyx.SortedStrings(pendingIDs)
		if pyx.Get(result, "numericSourceReview") != nil {
			reasons = append(reasons, vor.NumericRowIssues(original, pyx.GetM(result, "numericSourceReview"))...)
		}
		for _, q := range questions {
			if !resolved[pyx.GetS(q, "id")] && QuestionBlocks(q, scoped, entities) {
				reasons = append(reasons, "three_agent_question_pending:"+pyx.GetS(q, "id"))
			}
		}
		numericOK := progRows[pyx.GetS(row, "id")]
		rowPassed := decision != nil && pyx.GetS(decision, "verdict") == "pass"
		if !rowPassed && numericOK && decision != nil && !rowDisputesProgrammaticValue(decision, original, entities) {
			rowPassed = true
		}
		if !rowPassed {
			reasons = append(reasons, "three_agent_engineering_review_pending")
		} else {
			knownQuestionIDs := map[string]bool{}
			for _, q := range questions {
				knownQuestionIDs[pyx.GetS(q, "id")] = true
			}
			var decisionQuestionIDs []string
			for _, id := range pyx.GetL(decision, "questionIds") {
				if !resolved[pyx.Str(id)] {
					if numericOK && !knownQuestionIDs[pyx.Str(id)] {
						continue
					}
					decisionQuestionIDs = append(decisionQuestionIDs, pyx.Str(id))
				}
			}
			if len(BlockingReviewQuestions(decisionQuestionIDs, questions, scoped, entities)) > 0 {
				reasons = append(reasons, "three_agent_engineering_review_pending")
			}
		}
		for _, f := range pyx.GetL(output, "findings") {
			fm := f.(pyx.M)
			if !containsStrL(pyx.ToStrList(pyx.Get(original, "internetFindingIds")), pyx.GetS(fm, "id")) {
				continue
			}
			fc := findingChecks[pyx.GetS(fm, "id")]
			if fc == nil || pyx.GetS(fc, "status") != "suitable" {
				reasons = append(reasons, "three_agent_reference_review_pending")
			}
		}
		for _, rule := range engineeringRules {
			if numericOK && rowPassed && pyx.GetS(rule, "reason") == autoRuleCheckReason {
				continue
			}
			skip := false
			for _, id := range pyx.GetL(rule, "superseded") {
				if pyx.Str(id) == pyx.GetS(row, "id") {
					skip = true
				}
			}
			if skip {
				continue
			}
			rowIDs := pyx.ToStrList(pyx.Get(rule, "rowIds"))
			packetRows := pyx.ToStrList(pyx.Get(rule, "packetRows"))
			if containsStrL(rowIDs, pyx.GetS(row, "id")) || containsStrL(packetRows, pyx.GetS(row, "id")) {
				reasons = append(reasons, "three_agent_rule_requires_review:"+pyx.GetS(rule, "ruleId"))
			}
		}
		if len(reasons) > 0 || pyx.Get(row, "programCalculatedQuantity") == nil {
			row["quantity"] = nil
			if pyx.Get(row, "programCalculatedQuantity") == nil {
				row["status"] = "insufficient_data"
			} else {
				row["status"] = "preliminary"
			}
		} else {
			row["quantity"] = pyx.Get(row, "programCalculatedQuantity")
			row["status"] = "confirmed"
		}
		if coordinated != nil && pyx.GetS(coordinated, "role") == "reference" {
			ref := pyx.M{}
			for _, k := range []string{"groupId", "countedRowId", "ownerSection"} {
				ref[k] = pyx.DeepCopy(pyx.Get(coordinated, k))
			}
			row["sectionReference"] = ref
			row["quantity"] = nil
			if pyx.Get(row, "programCalculatedQuantity") != nil {
				row["status"] = "preliminary"
			} else {
				row["status"] = "insufficient_data"
			}
			row["laborHours"] = nil
			if pyx.Has(row, "laborHoursReference") {
				row["laborHoursReference"] = nil
			}
		}
		row["checks"] = pyx.SortedStrings(reasons)
	}
	newIssues := append(pyx.L{}, globalIssues...)
	for _, rowAny := range pyx.GetL(result, "rows") {
		row := rowAny.(pyx.M)
		if pyx.Get(row, "sectionReference") != nil {
			continue
		}
		for _, c := range pyx.ToStrList(pyx.Get(row, "checks")) {
			newIssues = append(newIssues, pyx.M{"rowId": pyx.Get(row, "id"), "code": c})
		}
	}
	for _, reviewAny := range reviews {
		for _, p := range pyx.GetL(reviewAny, "coverage") {
			pm := p.(pyx.M)
			if pyx.GetS(pm, "status") == "unreadable" {
				newIssues = append(newIssues, pyx.M{"rowId": nil, "code": "three_agent_coverage_incomplete"})
				break
			}
		}
	}
	if len(pyx.GetL(result, "rows")) == 0 {
		newIssues = append(newIssues, pyx.M{"rowId": nil, "code": "empty_vor_rows"})
	}
	result["issues"] = newIssues
	if len(pyx.GetL(result, "rows")) > 0 && len(newIssues) == 0 {
		result["status"] = "calculated_draft"
	} else {
		result["status"] = "blocked_draft"
	}
}

func reviewUnknowns(reviews []pyx.M) []pyx.M {
	out := []pyx.M{}
	for _, reviewAny := range reviews {
		for _, q := range pyx.GetL(reviewAny, "unknowns") {
			if qm, ok := q.(pyx.M); ok {
				out = append(out, qm)
			}
		}
	}
	return out
}

func toMList(l pyx.L) []pyx.M {
	out := []pyx.M{}
	for _, item := range l {
		if m, ok := item.(pyx.M); ok {
			out = append(out, m)
		}
	}
	return out
}

func toAnyOfKind(rows []pyx.M, kind string) pyx.L {
	out := pyx.L{}
	for _, r := range rows {
		if pyx.GetS(r, "kind") == kind {
			out = append(out, r)
		}
	}
	return out
}

// Dependencies — порт _dependencies.
func Dependencies(manifest pyx.M, state pyx.M, row pyx.M, sourceContext pyx.M, output pyx.M) pyx.M {
	ids := map[string]bool{}
	for _, id := range pyx.GetL(row, "entityIds") {
		ids[pyx.Str(id)] = true
	}
	if qb := pyx.GetM(row, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") != "" {
		ids[pyx.GetS(qb, "entityId")] = true
	}
	facts := pyx.L{}
	for _, e := range pyx.GetL(state, "entities") {
		em := e.(pyx.M)
		if ids[pyx.GetS(em, "id")] {
			facts = append(facts, em)
		}
	}
	approvals := pyx.L{}
	for _, d := range pyx.GetL(state, "documents") {
		dm := d.(pyx.M)
		if pyx.GetS(dm, "type") == "approval" {
			approvals = append(approvals, dm)
		}
	}
	registry := pyx.M{}
	for _, k := range []string{"calculationTemplates", "referenceCatalogue", "resourceNorms", "objectProvisions"} {
		registry[k] = pyx.Get(manifest, k)
	}
	answers := pyx.Get(manifest, "clarifications")
	if cl := pyx.GetL(manifest, "clarifications"); len(cl) > 0 {
		answers = scopeClarifications(cl, ids, map[string]bool{pyx.GetS(row, "id"): true})
	}
	value := pyx.M{"ruleSet": pyx.Get(manifest, "methodology"),
		"sourceHashes":     pyx.Get(state, "fileHashes"),
		"facts":            facts,
		"constraints":      pyx.Get(state, "constraints"),
		"answers":          answers,
		"approvals":        approvals,
		"registry":         registry,
		"sourceSelections": sourceContext}
	if output != nil && pyx.Get(manifest, "quantityAccountingPolicy") != nil {
		value["quantityAccountingContext"] = vor.RelatedQuantityRows(output, pyx.GetS(row, "id"))
	}
	return value
}

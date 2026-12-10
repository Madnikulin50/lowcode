// Порт vor_calculation.calculate_vor: детерминированные объёмы ВОР.
package vor

import (
	"strings"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
)

// RowSourceReview — порт vor_calculation.source_review.
func RowSourceReview(manifest pyx.M, row pyx.M, entities map[string]pyx.M, pages map[pyx.RefKey]bool) pyx.M {
	if !PreliminaryVorEnabled(manifest) {
		return nil
	}
	ids := pyx.GetL(row, "entityIds")
	refs := pyx.GetL(row, "sourceRefs")
	if len(ids) == 0 || len(refs) == 0 {
		return nil
	}
	for _, id := range ids {
		if _, ok := entities[pyx.Str(id)]; !ok {
			return nil
		}
	}
	known := map[pyx.RefKey]bool{}
	for _, id := range ids {
		for _, r := range pyx.GetL(entities[pyx.Str(id)], "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm != nil {
				known[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			}
		}
	}
	var bound, unbound pyx.L
	for _, r := range refs {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
		if known[k] {
			bound = append(bound, rm)
		} else {
			unbound = append(unbound, rm)
		}
	}
	if len(unbound) == 0 {
		return nil
	}
	return pyx.M{"version": "INZH-ROW-SOURCES-2026.10-29.1", "status": "needs_review",
		"reason":    "Связь части ссылок с выбранными элементами проекта не подтверждена. Требуется техническая проверка сохранённых чтений; объём не определён.",
		"entityIds": pyx.DeepCopy(ids), "boundSourceRefs": pyx.DeepCopy(bound), "unboundSourceRefs": pyx.DeepCopy(unbound)}
}

// DuplicateAssignments — порт vor_calculation.duplicate_assignments.
func DuplicateAssignments(manifest pyx.M, rows pyx.L) [][2]any {
	payload := pyx.GetM(pyx.GetM(manifest, "projectContext"), "payload")
	var lines [][2]any // (doc, line)
	for _, c := range pyx.GetL(payload, "controlEstimates") {
		cm, _ := c.(pyx.M)
		if cm == nil {
			continue
		}
		for _, line := range pyx.GetL(cm, "lines") {
			lm, _ := line.(pyx.M)
			if lm != nil {
				lines = append(lines, [2]any{cm, lm})
			}
		}
	}
	u := func(v any) string {
		out := formula.Unit(v)
		if len(out) >= len("пог") && out[:len("пог")] == "пог" {
			return out[len("пог"):]
		}
		return out
	}
	type key struct {
		objectID, scopeID, kind, docID, lineID, location, opID, method, unit string
	}
	owners := map[key][]pyx.M{}
	var duplicates [][2]any
	for _, rowAny := range rows {
		row, _ := rowAny.(pyx.M)
		if row == nil {
			continue
		}
		note := pyx.GetS(row, "note")
		var matches [][2]any
		for _, pair := range lines {
			line := pair[1].(pyx.M)
			lineID := pyx.GetS(line, "id")
			location := pyx.GetS(line, "location")
			if lineID == "" || !contains(note, lineID) || location == "" || !contains(note, location) || u(pyx.Get(line, "unit")) != u(pyx.Get(row, "unit")) {
				continue
			}
			matches = append(matches, pair)
		}
		choice := pyx.GetM(row, "operationChoice")
		if len(matches) != 1 || pyx.GetS(row, "objectId") == "" || pyx.GetS(row, "projectScopeId") == "" ||
			pyx.GetS(row, "projectScopeId") == "unassigned" || pyx.GetS(choice, "id") == "" || pyx.GetS(choice, "method") == "" {
			continue
		}
		doc := matches[0][0].(pyx.M)
		line := matches[0][1].(pyx.M)
		k := key{pyx.GetS(row, "objectId"), pyx.GetS(row, "projectScopeId"), pyx.GetS(row, "kind"),
			pyx.GetS(doc, "id"), pyx.GetS(line, "id"), pyx.GetS(line, "location"), pyx.GetS(choice, "id"), pyx.GetS(choice, "method"), u(pyx.Get(row, "unit"))}
		owner := pyx.M(nil)
		for _, p := range owners[k] {
			overlap := false
			for _, a := range pyx.GetL(p, "entityIds") {
				if containsStr(pyx.GetL(row, "entityIds"), pyx.Str(a)) {
					overlap = true
				}
			}
			if overlap {
				owner = p
				break
			}
		}
		if owner != nil {
			duplicates = append(duplicates, [2]any{row, pyx.GetS(owner, "id")})
		} else {
			owners[k] = append(owners[k], row)
		}
	}
	return duplicates
}

func contains(s, sub string) bool {
	return len(sub) > 0 && (s == sub || len(s) > len(sub) && (contains(s[1:], sub) || s[:len(sub)] == sub))
}

// CalculateVor — порт vor_calculation.calculate_vor.
func CalculateVor(manifest pyx.M, rows pyx.L, verifiedEntities pyx.L, pageIndex pyx.L, approvedNorms pyx.M, sourceAvailability pyx.L, chainCache map[string]pyx.M) pyx.M {
	registry, err := rules.RegistryForManifest(manifest)
	if err != nil {
		panic(err)
	}
	templateBundle, err := formula.Registry(manifest)
	if err != nil {
		panic(err)
	}
	sourceInputs := formula.FormulaInputsEnabled(manifest)
	linked := pyx.Get(registry, "executionContract") != nil && pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") == "ОКН"
	if linked && sourceAvailability == nil {
		sourceAvailability = AssessSourceAvailability(manifest)
	}
	available := map[string]pyx.M{}
	for _, r := range sourceAvailability {
		rm, _ := r.(pyx.M)
		if rm != nil {
			available[pyx.GetS(rm, "id")] = rm
		}
	}
	onlyQuantities := QuantityOnlyEnabled(manifest)
	ValidateQuantityOnlyOutputs(manifest, pyx.M{"rows": rows})
	if approvedNorms == nil {
		approvedNorms = pyx.M{}
	}
	files := map[string]bool{}
	for _, f := range pyx.GetL(manifest, "files") {
		fm, _ := f.(pyx.M)
		if fm != nil {
			files[pyx.GetS(fm, "id")] = true
		}
	}
	entities := map[string]pyx.M{}
	for _, e := range verifiedEntities {
		em, _ := e.(pyx.M)
		if em == nil {
			continue
		}
		id := pyx.GetS(em, "id")
		if _, dup := entities[id]; dup {
			panic(rb("duplicate_verified_entity"))
		}
		entities[id] = em
	}
	pages := map[pyx.RefKey]bool{}
	for _, p := range pageIndex {
		pm, _ := p.(pyx.M)
		if pm != nil {
			pages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
		}
	}
	calculated := pyx.L{}
	issues := pyx.L{}
	hours := decimal.Zero
	normsComplete := true
	for _, originalAny := range rows {
		original, ok := originalAny.(pyx.M)
		if !ok {
			continue
		}
		row := pyx.DeepCopyM(original)
		var cache pyx.M
		if chainCache != nil {
			cache = chainCache[pyx.GetS(row, "id")]
		}
		chainIssues := formula.ChainMaterialize(manifest, row, entities, pages, cache)
		inputIssues := append([]string{}, chainIssues...)
		inputIssues = append(inputIssues, ResolveFormulaInputs(manifest, row, entities, pages)...)
		var template pyx.M
		if templateBundle != nil {
			for _, t := range pyx.GetL(templateBundle, "entries") {
				tm, _ := t.(pyx.M)
				if tm != nil && pyx.GetS(tm, "id") == pyx.GetS(pyx.GetM(row, "calculationTemplate"), "id") {
					template = tm
				}
			}
		}
		parameters := map[string]pyx.M{}
		if pyx.Get(row, "calculationChain") != nil {
			for _, p := range pyx.GetL(pyx.GetM(row, "calculationReference"), "parameters") {
				pm, _ := p.(pyx.M)
				if pm != nil {
					parameters[pyx.GetS(pm, "id")] = pm
				}
			}
		} else if template != nil {
			for _, p := range pyx.GetL(template, "parameters") {
				pm, _ := p.(pyx.M)
				if pm != nil {
					parameters[pyx.GetS(pm, "id")] = pm
				}
			}
		}
		// Пропуск значения — запрошенный параметр, не чужое измеренное поле.
		for variable, value := range pyx.GetM(row, "inputs") {
			if value != nil || pyx.Get(row, "calculationChain") != nil {
				continue
			}
			if sourceInputs && pyx.Get(pyx.GetM(row, "inputModes"), variable) == "verified_entity" {
				continue
			}
			bindings := pyx.GetM(row, "inputBindings")
			if bindings == nil {
				bindings = pyx.M{}
				row["inputBindings"] = bindings
			}
			var binding pyx.M
			if bm, ok := bindings[variable].(pyx.M); ok {
				binding = bm
			}
			entity := entities[pyx.GetS(binding, "entityId")]
			values := pyx.GetM(entity, "values")
			if values == nil || pyx.Get(values, pyx.GetS(binding, "field")) == nil {
				if pyx.GetS(binding, "entityId") != "" || pyx.GetS(binding, "field") != "" {
					reported := pyx.GetM(row, "reportedInputBindings")
					if reported == nil {
						reported = pyx.M{}
						row["reportedInputBindings"] = reported
					}
					reported[variable] = pyx.DeepCopy(binding)
				}
				bindings[variable] = pyx.M{"entityId": "", "field": ""}
			}
		}
		result := pyx.M{}
		for k, v := range row {
			result[k] = v
		}
		delete(result, "sourceReview")
		rowIssues := append([]string{}, inputIssues...)
		// catalogue/price/okn/resource аннотаторы — этап 5 (включаются ключами манифеста).
		if pyx.Get(manifest, "referenceCatalogue") != nil {
			panic(rb("reference_catalogue_not_ported"))
		}
		if len(pyx.GetM(manifest, "priceBooks")) > 0 && !onlyQuantities {
			panic(rb("price_books_not_ported"))
		}
		if linked || pyx.Get(manifest, "clarificationPolicy") != nil || sourceInputs {
			result["inputDetails"] = pyx.L{}
			detailKeys := pyx.SortedKeys(pyx.GetM(row, "inputs"))
			for _, variable := range detailKeys {
				value := pyx.Get(row, "inputs").(pyx.M)[variable]
				bindings := pyx.GetM(row, "inputBindings")
				var binding pyx.M
				if bindings != nil {
					if bm, ok := bindings[variable].(pyx.M); ok {
						binding = bm
					}
				}
				entity := entities[pyx.GetS(binding, "entityId")]
				missing := value == nil
				expected := ""
				if pm, ok := parameters[variable]; ok && pm != nil {
					expected = pyx.GetS(pm, "unit")
				}
				if expected == "$quantity" {
					expected = pyx.GetS(row, "unit")
				}
				detail := pyx.M{"variable": variable, "value": value,
					"entityId": pyx.Get(binding, "entityId"), "field": pyx.Get(binding, "field")}
				if missing {
					detail["unit"] = expected
				} else {
					detail["unit"] = ParameterUnit(entity, pyx.GetS(binding, "field"))
				}
				if missing && pyx.Get(row, "calculationChain") == nil {
					detail["sourceRefs"] = pyx.L{}
				} else {
					detail["sourceRefs"] = pyx.Get(entity, "sourceRefs")
				}
				if entity == nil {
					detail["sourceRefs"] = pyx.L{}
				}
				if sourceInputs {
					detail["valueSource"] = pyx.Get(pyx.GetM(row, "inputModes"), variable)
					if detail["valueSource"] == nil {
						detail["valueSource"] = "unknown"
					}
				}
				if missing {
					detail["status"] = "missing"
					detail["expectedUnit"] = expected
				}
				if entity != nil {
					if clarified := pyx.Get(pyx.GetM(entity, "clarificationSources"), pyx.GetS(binding, "field")); clarified != nil {
						detail["clarificationReference"] = clarified
					}
				}
				result["inputDetails"] = append(pyx.GetL(result, "inputDetails"), detail)
			}
		}
		entityIDs := pyx.GetL(row, "entityIds")
		if len(entityIDs) == 0 {
			rowIssues = append(rowIssues, "verified_entity_missing")
		} else {
			for _, e := range entityIDs {
				if _, ok := entities[pyx.Str(e)]; !ok {
					rowIssues = append(rowIssues, "verified_entity_missing")
					break
				}
			}
		}
		refs := pyx.GetL(row, "sourceRefs")
		badRef := len(refs) == 0
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil || !pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
				badRef = true
				break
			}
		}
		if badRef {
			rowIssues = append(rowIssues, "prepared_page_source_missing")
		}
		entityRefs := map[pyx.RefKey]bool{}
		for _, eid := range entityIDs {
			if e, ok := entities[pyx.Str(eid)]; ok {
				for _, r := range pyx.GetL(e, "sourceRefs") {
					rm, _ := r.(pyx.M)
					if rm != nil {
						entityRefs[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
					}
				}
			}
		}
		needsSourceReview := false
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			if !entityRefs[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
				needsSourceReview = true
				break
			}
		}
		if needsSourceReview {
			review := RowSourceReview(manifest, row, entities, pages)
			if review != nil {
				result["sourceReview"] = review
				rowIssues = append(rowIssues, "row_source_requires_review")
			} else {
				rowIssues = append(rowIssues, "unverified_row_source")
			}
		}
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					if block, ok := rec.(*contracts.RuleBlock); ok {
						result["quantity"] = nil
						rowIssues = append(rowIssues, block.Code)
					} else {
						panic(rec)
					}
				}
			}()
			sourceIssue := ""
			for _, c := range rowIssues {
				switch c {
				case "verified_entity_missing", "prepared_page_source_missing", "unverified_row_source", "row_source_requires_review":
					sourceIssue = c
				}
			}
			if sourceIssue != "" {
				panic(rb(sourceIssue))
			}
			if len(inputIssues) > 0 {
				panic(rb(inputIssues[0]))
			}
			if pyx.GetS(row, "formulaResearchStatus") == "needs_review" {
				panic(rb("formula_method_requires_review"))
			}
			if pyx.GetS(row, "formulaResearchStatus") == "registry_pending_review" {
				panic(rb("operation_candidate_requires_approval"))
			}
			if pyx.GetB(row, "formulaResearchDetached") {
				panic(rb("formula_candidate_requires_approval"))
			}
			if pyx.Get(manifest, "formulaResearchPolicy") != nil && pyx.GetS(row, "formulaResearchStatus") == "not_found" {
				panic(rb("formula_method_not_found"))
			}
			trustedTemplate, err := formula.CheckRow(manifest, result, entities)
			if err != nil {
				panic(err)
			}
			if pyx.Get(manifest, "formulaResearchPolicy") != nil && pyx.GetS(pyx.GetM(row, "calculationTemplate"), "id") == "custom" {
				panic(rb("formula_candidate_requires_approval"))
			}
			if linked {
				for _, resourceID := range pyx.GetL(row, "resourceRefs") {
					a, ok := available[pyx.Str(resourceID)]
					if !ok || pyx.GetS(a, "status") != "available" {
						panic(rb("source_dependency_unavailable:" + pyx.Str(resourceID)))
					}
				}
				techNote := strings.TrimSpace(pyx.Str(pyx.Get(row, "technologyNote")))
				techBasis := pyx.GetL(row, "technologyBasis")
				if techNote != "" && techNote != "Не указано" && techNote != "-" && techNote != "—" &&
					(len(techBasis) == 0 || techPagesOutside(techBasis, pages)) {
					panic(rb("technology_source_missing"))
				}
			}
			if pyx.GetS(row, "formula") == "" {
				panic(rb("quantity_formula_missing"))
			}
			if pyx.Get(registry, "oknPolicy") != nil && pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") == "ОКН" {
				if pyx.GetB(row, "requiresDesignerApproval") && pyx.GetS(row, "designerApprovalRef") == "" {
					panic(rb("designer_approval_missing"))
				}
				if pyx.GetB(row, "forbiddenForHeritage") {
					panic(rb("heritage_restriction"))
				}
				if pyx.GetB(row, "coveredByNorm") {
					panic(rb("operation_already_in_full_norm"))
				}
				for _, c := range pyx.GetL(row, "checks") {
					if pyx.Str(c) == "constraint_reference_missing" || pyx.Str(c) == "constraint_approval_missing" {
						panic(rb(pyx.Str(c)))
					}
				}
			}
			inputsMap := map[string]any{}
			for k, v := range pyx.GetM(row, "inputs") {
				inputsMap[k] = v
			}
			var precision *int
			if trustedTemplate {
				p := 250
				precision = &p
			}
			qty, err := rules.Formula(pyx.GetS(row, "formula"), inputsMap, precision)
			if err != nil {
				panic(err)
			}
			if trustedTemplate && pyx.Get(row, "calculationChain") == nil && len(pyx.GetS(pyx.GetM(row, "calculationTemplate"), "id")) > 3 && pyx.GetS(pyx.GetM(row, "calculationTemplate"), "id")[:3] == "TF-" {
				panic(rb("tf_templates_not_ported"))
			}
			variables, constants, err := rules.FormulaNames(pyx.GetS(row, "formula"))
			if err != nil {
				panic(err)
			}
			if len(constants) > 0 && !trustedTemplate {
				panic(rb("literal_quantity_input_forbidden"))
			}
			if len(variables) == 0 {
				panic(rb("quantity_inputs_missing"))
			}
			bindings := pyx.GetM(row, "inputBindings")
			for _, variable := range variables {
				var binding pyx.M
				if bindings != nil {
					if bm, ok := bindings[variable].(pyx.M); ok {
						binding = bm
					}
				}
				entityID := pyx.GetS(binding, "entityId")
				field := pyx.GetS(binding, "field")
				inEntityIDs := false
				for _, id := range entityIDs {
					if pyx.Str(id) == entityID {
						inEntityIDs = true
					}
				}
				if !inEntityIDs || entityID == "" || entities[entityID] == nil || field == "" {
					panic(rb("quantity_input_provenance_missing"))
				}
				entity := entities[entityID]
				if pyx.Get(pyx.GetM(registry, "oknPolicy"), "pdAnalysis") != nil && pyx.GetS(entity, "kind") == "project_quantity" {
					panic(rb("project_quantity_cannot_replace_self_calculation"))
				}
				ev, err := contracts.Number(pyx.Get(pyx.GetM(entity, "values"), field))
				if err != nil {
					panic(err)
				}
				iv, err := contracts.Number(pyx.Get(pyx.GetM(row, "inputs"), variable))
				if err != nil {
					panic(err)
				}
				if !ev.Equal(iv) {
					panic(rb("quantity_input_not_verified"))
				}
				srefs := pyx.GetL(entity, "sourceRefs")
				if len(srefs) == 0 {
					panic(rb("verified_entity_source_missing"))
				}
				for _, r := range srefs {
					rm, _ := r.(pyx.M)
					if rm == nil || !pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
						panic(rb("verified_entity_source_missing"))
					}
				}
			}
			if qty.IsNegative() {
				panic(rb("negative_quantity"))
			}
			if q := pyx.Get(row, "quantity"); q != nil {
				qv, err := contracts.Number(q)
				if err == nil && !qv.Equal(qty) {
					rowIssues = append(rowIssues, "claimed_quantity_mismatch")
				}
			}
			result["quantity"] = rules.FormatF(qty)
		}()
		if pyx.GetS(result, "unit") == "" {
			rowIssues = append(rowIssues, "quantity_unit_missing")
		}
		if pyx.GetS(row, "scope") != pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") {
			rowIssues = append(rowIssues, "row_discipline_mismatch")
		}
		norm := pyx.GetM(row, "norm")
		if pyx.GetS(row, "kind") == "work" {
			if norm == nil {
				normsComplete = false
				result["laborHours"] = nil
				if d := pyx.GetS(pyx.GetM(manifest, "kit"), "discipline"); d == "СС" || d == "ЭОМ" {
					rowIssues = append(rowIssues, "labor_norm_missing")
				}
			} else {
				func() {
					defer func() {
						if rec := recover(); rec != nil {
							result["laborHours"] = nil
							normsComplete = false
							if block, ok := rec.(*contracts.RuleBlock); ok {
								rowIssues = append(rowIssues, block.Code)
							} else {
								rowIssues = append(rowIssues, "invalid_labor_norm")
							}
						}
					}()
					if canonjson.MustCanonical(norm) != canonjson.MustCanonical(approvedNorms[pyx.GetS(norm, "id")]) {
						panic(rb("labor_norm_not_approved"))
					}
					if pyx.GetS(norm, "status") != "approved" || pyx.Get(norm, "source") == nil || pyx.Get(norm, "version") == nil {
						panic(rb("labor_norm_not_approved"))
					}
					rate, err := contracts.Number(pyx.Get(norm, "hoursPerUnit"))
					if err != nil {
						panic(err)
					}
					if !rate.IsPositive() {
						panic(rb("labor_norm_not_positive"))
					}
					value, err := rules.NormHours(pyx.Get(result, "quantity"), rate, pyx.Get(norm, "heightFactor"), pyx.Get(norm, "congestionFactor"))
					if err != nil {
						panic(err)
					}
					result["laborHours"] = value
					h, _ := contracts.Number(value)
					hours = hours.Add(h)
				}()
			}
		}
		if pyx.Get(registry, "oknPolicy") != nil && pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") == "ОКН" {
			// okn_methodology.annotate — этап 5.
		}
		if pyx.Get(manifest, "resourceNorms") != nil {
			panic(rb("resource_norms_not_ported"))
		}
		result["checks"] = pyx.SortedStrings(rowIssues)
		calculated = append(calculated, result)
		for _, code := range pyx.ToStrList(result["checks"]) {
			issues = append(issues, pyx.M{"rowId": pyx.Get(row, "id"), "code": code})
		}
	}
	for _, pair := range DuplicateAssignments(manifest, calculated) {
		row := pair[0].(pyx.M)
		ownerID := pair[1].(string)
		row["duplicateCandidateOf"] = ownerID
		row["quantity"] = nil
		row["laborHours"] = nil
		normsComplete = false
		row["checks"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(row, "checks")), "duplicate_operation_requires_review"))
		issues = append(issues, pyx.M{"rowId": pyx.Get(row, "id"), "code": "duplicate_operation_requires_review"})
	}
	numericRows := pyx.L{}
	for _, r := range calculated {
		rm := r.(pyx.M)
		if pyx.Get(rm, "quantity") != nil {
			numericRows = append(numericRows, rm)
		}
	}
	for _, issue := range rules.ValidateRows(numericRows, files, registry) {
		issues = append(issues, pyx.M{"rowId": nil, "code": issue})
	}
	if len(rows) == 0 {
		issues = append(issues, pyx.M{"rowId": nil, "code": "empty_vor_rows"})
	}
	status := "calculated_draft"
	if len(issues) > 0 {
		status = "blocked_draft"
	}
	laborHours := any(nil)
	if !onlyQuantities && normsComplete && len(issues) == 0 {
		laborHours = hours.String()
	}
	output := pyx.M{"contract": "INZH-VOR-CALC-2026.10-03.1", "rows": calculated,
		"status": status, "issues": issues, "laborHours": laborHours,
		"ruleVersion": pyx.Get(registry, "version"), "ruleBundleSha256": pyx.Get(registry, "bundleSha256"),
		"verifiedEntitiesSha256": canonjson.MustSha256(verifiedEntities), "releaseReady": false,
		"boundary": "quantities", "monetaryCalculationIncluded": false}
	if onlyQuantities {
		output["quantityOnlyPolicy"] = pyx.DeepCopy(pyx.Get(manifest, "quantityOnlyPolicy"))
	}
	if sourceInputs {
		output["formulaInputsPolicy"] = pyx.DeepCopy(pyx.Get(manifest, "formulaInputsPolicy"))
	}
	if templateBundle != nil {
		output["calculationTemplates"] = pyx.M{"id": pyx.Get(templateBundle, "id"), "version": pyx.Get(templateBundle, "version"),
			"bundleSha256": pyx.Get(templateBundle, "bundleSha256"), "mode": pyx.Get(templateBundle, "mode")}
	}
	output["artifactSha256"] = canonjson.MustSha256(output)
	if pyx.Get(manifest, "referenceCatalogue") != nil {
		panic(rb("reference_catalogue_report_not_ported"))
	}
	return output
}

func techPagesOutside(refs pyx.L, pages map[pyx.RefKey]bool) bool {
	for _, r := range refs {
		rm, _ := r.(pyx.M)
		if rm == nil {
			return true
		}
		if !pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
			return true
		}
	}
	return false
}

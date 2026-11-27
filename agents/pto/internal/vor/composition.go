package vor

import (
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// CompositionVersion — порт composition_resolution.VERSION.
const CompositionVersion = "INZH-COMPOSITION-2026.10-30.2"

// CompositionResolve — порт composition_resolution.resolve.
func CompositionResolve(output pyx.M, entities []pyx.M, questions []pyx.M, numeric pyx.M, answers pyx.L) pyx.M {
	rows := []pyx.M{}
	for _, key := range []string{"rows", "materials"} {
		for _, r := range pyx.GetL(output, key) {
			if rm, ok := r.(pyx.M); ok {
				rows = append(rows, rm)
			}
		}
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	repairs := pyx.L{}
	for _, row := range rows {
		for _, repair := range pyx.GetL(pyx.GetM(output, "compositionResolution"), "repairs") {
			rm := repair.(pyx.M)
			if pyx.GetS(rm, "rowId") != pyx.GetS(row, "id") {
				continue
			}
			for _, item := range pyx.GetL(row, "inputs") {
				im := item.(pyx.M)
				if canonjson.MustCanonical(im) == canonjson.MustCanonical(pyx.Get(rm, "after")) {
					for k, v := range pyx.DeepCopyM(pyx.GetM(rm, "before")) {
						im[k] = v
					}
				}
			}
		}
		for _, itemAny := range pyx.GetL(row, "inputs") {
			item := itemAny.(pyx.M)
			if pyx.GetS(item, "valueSource") != "unknown" {
				continue
			}
			candidates := map[[2]string]map[string]bool{}
			for _, qAny := range questions {
				q := qAny
				if q == nil {
					continue
				}
				if pyx.GetS(q, "kind") == "technical" || pyx.GetS(q, "effect") != "quantity" ||
					!containsStrLocal(pyx.ToStrList(pyx.Get(q, "rowIds")), pyx.GetS(row, "id")) ||
					!knownParameter(q, entities) {
					continue
				}
				for _, binding := range pyx.GetL(q, "parameterBindings") {
					bm := binding.(pyx.M)
					eid, field := pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")
					if field != pyx.GetS(item, "variable") || !containsStrLocal(pyx.ToStrList(pyx.Get(row, "entityIds")), eid) {
						continue
					}
					entity := byID[eid]
					if entity == nil || controlKinds[pyx.GetS(entity, "kind")] {
						continue
					}
					if UnselectedBinding(eid, field, toAnyListM(entities), answers) {
						continue
					}
					conflict := false
					for _, cm := range questions {
						if cm == nil {
							continue
						}
						if pyx.GetS(cm, "cause") != "source_conflict" && pyx.GetS(cm, "cause") != "scope_choice" {
							continue
						}
						for _, b := range pyx.GetL(cm, "parameterBindings") {
							bmm := b.(pyx.M)
							if pyx.GetS(bmm, "entityId") == eid && pyx.GetS(bmm, "field") == field {
								conflict = true
							}
						}
					}
					if conflict {
						continue
					}
					if numeric != nil {
						allowed := false
						for _, c := range pyx.GetL(numeric, "checks") {
							cm := c.(pyx.M)
							if pyx.GetS(cm, "entityId") == eid && pyx.GetS(cm, "field") == field && pyx.GetB(cm, "quantityInputAllowed") {
								allowed = true
							}
						}
						if !allowed {
							continue
						}
					}
					key := [2]string{eid, field}
					if candidates[key] == nil {
						candidates[key] = map[string]bool{}
					}
					candidates[key][pyx.GetS(q, "id")] = true
				}
			}
			if len(candidates) != 1 {
				continue
			}
			var key [2]string
			var ids map[string]bool
			for k, v := range candidates {
				key, ids = k, v
			}
			before := pyx.DeepCopyM(item)
			item["valueSource"] = "entity"
			item["entityId"] = key[0]
			item["field"] = key[1]
			idList := []string{}
			for id := range ids {
				idList = append(idList, id)
			}
			for i := 1; i < len(idList); i++ {
				for j := i; j > 0 && idList[j] < idList[j-1]; j-- {
					idList[j], idList[j-1] = idList[j-1], idList[j]
				}
			}
			repairs = append(repairs, pyx.M{"rowId": pyx.Get(row, "id"), "before": before,
				"after": pyx.DeepCopy(item), "questionIds": toAnyList(idList)})
		}
	}
	checks := pyx.L{}
	for _, keyKind := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, rowAny := range pyx.GetL(output, keyKind[0]) {
			row := rowAny.(pyx.M)
			codes := append(ScopeIssues(row, keyKind[1]), ParameterIssues(row, toAnyListM(entities), answers)...)
			checks = append(checks, pyx.M{"rowId": pyx.Get(row, "id"), "codes": pyx.SortedStrings(codes)})
		}
	}
	report := pyx.M{"version": CompositionVersion, "repairs": repairs, "checks": checks}
	report["sha256"] = canonjson.MustSha256(report)
	output["compositionResolution"] = report
	return report
}

var controlKinds = map[string]bool{"project_quantity": true, "control_estimate": true, "quotation": true, "metadata": true, "document": true}

func toAnyListM(in []pyx.M) pyx.L {
	out := make(pyx.L, len(in))
	for i, m := range in {
		out[i] = m
	}
	return out
}

func knownParameter(q pyx.M, entities []pyx.M) bool {
	if pyx.Get(q, "issueClass") != nil {
		return false
	}
	if pyx.GetS(q, "cause") != "missing_parameter" || len(pyx.GetL(q, "parameterBindings")) == 0 {
		return false
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	for _, b := range pyx.GetL(q, "parameterBindings") {
		bm := b.(pyx.M)
		e := byID[pyx.GetS(bm, "entityId")]
		if e == nil || controlKinds[pyx.GetS(e, "kind")] || len(pyx.GetL(e, "sourceRefs")) == 0 {
			return false
		}
		values := pyx.Get(e, "values")
		var valuesMap pyx.M
		if l, ok := values.([]any); ok {
			valuesMap = pyx.M{}
			for _, v := range l {
				vm := v.(pyx.M)
				valuesMap[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
			}
		} else if m, ok := values.(pyx.M); ok {
			valuesMap = m
		}
		if valuesMap == nil || pyx.Get(valuesMap, pyx.GetS(bm, "field")) == nil {
			return false
		}
	}
	return true
}

func containsStrLocal(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// CompositionQuestionsFor — порт composition_resolution.questions_for.
func CompositionQuestionsFor(output pyx.M) pyx.L {
	byID := map[string]pyx.M{}
	for _, r := range append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...) {
		if rm, ok := r.(pyx.M); ok {
			byID[pyx.GetS(rm, "id")] = rm
		}
	}
	out := pyx.L{}
	for _, c := range pyx.GetL(pyx.GetM(output, "compositionResolution"), "checks") {
		cm := c.(pyx.M)
		codes := pyx.ToStrList(pyx.Get(cm, "codes"))
		if len(codes) == 0 {
			continue
		}
		row := byID[pyx.GetS(cm, "rowId")]
		if row == nil {
			continue
		}
		out = append(out, pyx.M{
			"id": "composition:" + canonjson.MustSha256(pyx.L{pyx.Get(cm, "rowId"), pyx.Get(cm, "codes")})[:24],
			"kind": "technical", "effect": "quantity", "cause": "extraction_error", "decisionKey": "composition-scope",
			"objectId": pyx.Get(row, "objectId"), "rowIds": pyx.L{pyx.Get(cm, "rowId")}, "parameterBindings": pyx.L{},
			"missingItem": "Проверить состав расчётной позиции",
			"reason":      "Требуется проверка состава или смысла исходного параметра: " + strings.Join(codes, ", "),
			"affectedRowsOrOperations":     pyx.L{pyx.Get(row, "name")},
			"checkedSourceRefs":            pyx.DeepCopy(pyx.Get(row, "sourceRefs")),
			"requestedDocumentOrParameter": "Внутри системы разделить позицию и проверить связь площади, слоёв и расхода. Сохранённые данные не заменять.",
		})
	}
	return out
}

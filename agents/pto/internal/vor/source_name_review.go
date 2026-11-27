// Порт source_name_review.py: восстановление явно привязанной native-метки
// записи, никогда не выведение материала. Исходная сущность неизменна.
package vor

import (
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// NameReviewVersion — версия политики page_reading (из POLICY).
const NameReviewVersion = "INZH-PAGE-READING-2026.10-29.2"

// sameRow — порт same_row(): существенное вертикальное перекрытие строк.
func sameRow(a, b pyx.L, rotation int64) bool {
	axis := 1
	if rotation%180 != 0 {
		axis = 0
	}
	h := minF(numF(bboxAt(a, axis+2)), numF(bboxAt(b, axis+2))) - maxF(numF(bboxAt(a, axis)), numF(bboxAt(b, axis)))
	height := minF(numF(bboxAt(a, axis+2))-numF(bboxAt(a, axis)), numF(bboxAt(b, axis+2))-numF(bboxAt(b, axis)))
	return height > 0 && h >= height*.7
}

func bboxAt(l pyx.L, i int) any {
	if i < len(l) {
		return l[i]
	}
	return nil
}

func numF(v any) float64 {
	switch n := v.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// NameReview — порт review().
func NameReview(entities []pyx.M, pages pyx.L, numeric pyx.M) pyx.M {
	checks := pyx.L{}
	for _, entity := range entities {
		anchor := pyx.GetM(entity, "sourceName")
		mode := "explicit"
		if anchor == nil {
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
			kind := pyx.GetS(entity, "kind")
			nonNil := 0
			for _, v := range values {
				if v != nil {
					nonNil++
				}
			}
			if (kind != "project_quantity" && kind != "document_measurement") || nonNil != 1 {
				continue
			}
			candidates := map[string]pyx.M{}
			for _, c := range pyx.GetL(numeric, "checks") {
				cm, _ := c.(pyx.M)
				if cm == nil || pyx.GetS(cm, "entityId") != pyx.GetS(entity, "id") || pyx.GetS(cm, "status") != "matched_native" {
					continue
				}
				for _, token := range pyx.GetL(cm, "sourceTokens") {
					tm, _ := token.(pyx.M)
					if tm == nil {
						continue
					}
					for _, p := range pages {
						pm, _ := p.(pyx.M)
						if pm == nil || pyx.GetS(pm, "fileId") != pyx.GetS(tm, "fileId") ||
							pyx.Num(pyx.Get(pm, "page")) != pyx.Num(pyx.Get(tm, "page")) {
							continue
						}
						for _, g := range pyx.GetL(pm, "nativeRowGroups") {
							gm, _ := g.(pyx.M)
							if gm != nil && pyx.GetS(gm, "tokenId") == pyx.GetS(tm, "tokenId") {
								key := pyx.GetS(pm, "fileId") + "|" + pyx.Str(pyx.Get(pm, "page")) + "|" + pyx.GetS(gm, "nameLineId")
								candidates[key] = pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"),
									"lineId": pyx.Get(gm, "nameLineId")}
							}
						}
					}
				}
			}
			if len(candidates) != 1 {
				continue
			}
			for _, c := range candidates {
				anchor = c
			}
			mode = "numeric_row"
		}
		var page pyx.M
		for _, p := range pages {
			pm, _ := p.(pyx.M)
			if pm != nil && pyx.GetS(pm, "fileId") == pyx.GetS(anchor, "fileId") &&
				pyx.Num(pyx.Get(pm, "page")) == pyx.Num(pyx.Get(anchor, "page")) {
				page = pm
			}
		}
		status := "source_name_foreign"
		var resolved pyx.M
		if page != nil && refPageAllowed(entity, anchor) {
			status = "source_name_missing"
			candidates := []pyx.M{}
			for _, l := range pyx.GetL(page, "nativeLines") {
				lm, _ := l.(pyx.M)
				if lm != nil && pyx.GetS(lm, "id") == pyx.GetS(anchor, "lineId") {
					candidates = append(candidates, lm)
				}
			}
			if len(candidates) == 1 {
				line := candidates[0]
				status = "source_name_row_unverified"
				numericAnchors := 0
				for _, c := range pyx.GetL(numeric, "checks") {
					cm, _ := c.(pyx.M)
					if cm == nil || pyx.GetS(cm, "entityId") != pyx.GetS(entity, "id") || pyx.GetS(cm, "status") != "matched_native" {
						continue
					}
					for _, s := range pyx.GetL(cm, "sourceTokens") {
						sm, _ := s.(pyx.M)
						if sm == nil || pyx.GetS(sm, "fileId") != pyx.GetS(anchor, "fileId") ||
							pyx.Num(pyx.Get(sm, "page")) != pyx.Num(pyx.Get(anchor, "page")) {
							continue
						}
						if !sameRow(pyx.GetL(line, "bboxPt"), pyx.GetL(sm, "bboxPt"), pyx.Num(pyx.Get(page, "rotation"))) {
							continue
						}
						tokenHit := false
						for _, t := range pyx.GetL(line, "tokens") {
							if pyx.GetS(t.(pyx.M), "id") == pyx.GetS(sm, "tokenId") {
								tokenHit = true
							}
						}
						if !tokenHit {
							for _, g := range pyx.GetL(page, "nativeRowGroups") {
								gm, _ := g.(pyx.M)
								if gm != nil && pyx.GetS(gm, "nameLineId") == pyx.GetS(line, "id") &&
									pyx.GetS(gm, "tokenId") == pyx.GetS(sm, "tokenId") {
									tokenHit = true
								}
							}
						}
						if tokenHit {
							numericAnchors++
						}
					}
				}
				letters := 0
				for _, c := range pyx.GetS(line, "text") {
					if (c >= 'а' && c <= 'я') || (c >= 'А' && c <= 'Я') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == 'ё' || c == 'Ё' {
						letters++
					}
				}
				if numericAnchors > 0 && letters >= 3 {
					status = "source_name_native"
					src := pyx.DeepCopyM(anchor)
					src["pagePdfSha256"] = pyx.Get(page, "pagePdfSha256")
					src["bboxPt"] = pyx.Get(line, "bboxPt")
					resolved = pyx.M{"text": strings.TrimSpace(pyx.GetS(line, "text")), "source": src}
				}
			}
		}
		checks = append(checks, pyx.M{"entityId": pyx.Get(entity, "id"), "originalName": pyx.Get(entity, "name"),
			"status": status, "bindingMode": mode, "blocksQuantities": !controlKind[pyx.GetS(entity, "kind")],
			"resolved": resolved, "sourceName": pyx.DeepCopy(anchor)})
	}
	report := pyx.M{"version": NameReviewVersion, "checks": checks,
		"sourceFactsUnchanged": true, "engineeringVerified": false}
	report["sha256"] = canonjson.MustSha256(report)
	return report
}

var controlKind = map[string]bool{"project_quantity": true, "control_estimate": true, "quotation": true,
	"metadata": true, "document": true, "work_scope": true, "technology": true}

func refPageAllowed(entity pyx.M, anchor pyx.M) bool {
	for _, r := range pyx.GetL(entity, "sourceRefs") {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "fileId") == pyx.GetS(anchor, "fileId") &&
			pyx.Num(pyx.Get(rm, "page")) == pyx.Num(pyx.Get(anchor, "page")) {
			return true
		}
	}
	return false
}

// NameContextFacts — порт context_facts(): проекция меток и единиц полей;
// числа и идентификаторы идентичны.
func NameContextFacts(state pyx.M) []pyx.M {
	out := []pyx.M{}
	byID := map[string]pyx.M{}
	for _, c := range pyx.GetL(pyx.GetM(state, "sourceNameReview"), "checks") {
		cm, _ := c.(pyx.M)
		if cm != nil && pyx.GetS(cm, "status") == "source_name_native" {
			byID[pyx.GetS(cm, "entityId")] = cm
		}
	}
	for _, e := range pyx.GetL(state, "entities") {
		em, ok := e.(pyx.M)
		if !ok {
			continue
		}
		entity := pyx.DeepCopyM(em)
		if check := byID[pyx.GetS(entity, "id")]; check != nil {
			entity["name"] = pyx.Get(pyx.GetM(check, "resolved"), "text")
			entity["sourceNameResolution"] = pyx.DeepCopy(check)
		}
		units := pyx.M{}
		values := pyx.GetM(entity, "values")
		if values == nil {
			values = pyx.M{}
			for _, v := range pyx.GetL(entity, "values") {
				vm, _ := v.(pyx.M)
				if vm != nil {
					values[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
				}
			}
		}
		for field := range values {
			if Unit(ParameterUnit(entity, field)) != Unit(pyx.Get(entity, "unit")) {
				units[field] = ParameterUnit(entity, field)
			}
		}
		if len(units) > 0 {
			entity["parameterUnits"] = units
		}
		out = append(out, entity)
	}
	return out
}

// NameRowIssues — порт row_issues().
func NameRowIssues(row pyx.M, report pyx.M) []string {
	used := map[string]bool{}
	for _, id := range pyx.GetL(row, "entityIds") {
		used[pyx.Str(id)] = true
	}
	used[pyx.GetS(row, "objectId")] = true
	out := []string{}
	for _, c := range pyx.GetL(report, "checks") {
		cm, _ := c.(pyx.M)
		if cm != nil && used[pyx.GetS(cm, "entityId")] && pyx.GetB(cm, "blocksQuantities") &&
			pyx.GetS(cm, "status") != "source_name_native" {
			out = append(out, "source_name_pending:"+pyx.GetS(cm, "entityId"))
		}
	}
	return out
}

// NameQuestions — порт questions().
func NameQuestions(report pyx.M, entities []pyx.M, rows []pyx.M) pyx.L {
	result := pyx.L{}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	for _, cAny := range pyx.GetL(report, "checks") {
		check := cAny.(pyx.M)
		if pyx.GetS(check, "status") == "source_name_native" {
			continue
		}
		affected := pyx.L{}
		for _, r := range rows {
			hit := pyx.GetS(r, "objectId") == pyx.GetS(check, "entityId")
			for _, id := range pyx.GetL(r, "entityIds") {
				if pyx.Str(id) == pyx.GetS(check, "entityId") {
					hit = true
				}
			}
			if hit {
				affected = append(affected, pyx.Get(r, "id"))
			}
		}
		if len(affected) == 0 || !pyx.GetB(check, "blocksQuantities") {
			continue
		}
		e := byID[pyx.GetS(check, "entityId")]
		result = append(result, pyx.M{"id": "source-name:" + canonjson.MustSha256(check)[:24],
			"kind": "technical", "effect": "quantity", "cause": "extraction_error",
			"decisionKey": "source-name-row", "objectId": pyx.Get(e, "id"), "rowIds": affected,
			"parameterBindings":        pyx.L{},
			"missingItem":              "Проверить строку исходного наименования: " + pyx.GetS(e, "name"),
			"reason":                   "Не подтверждена связь наименования и числовой подписи в одной исходной строке.",
			"affectedRowsOrOperations": affected, "checkedSourceRefs": pyx.DeepCopy(pyx.Get(e, "sourceRefs")),
			"requestedDocumentOrParameter": "Внутри системы связать наименование с правильной строкой оригинала; не запрашивать расшифровку у инженера."})
	}
	return result
}

package vor

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// AccountingReport — порт quantity_accounting.report: покрытие проектных
// количеств, комплексные группы и единственный владелец итога.
// Возвращает nil, если политика не закреплена.
func AccountingReport(result pyx.M, manifest pyx.M) pyx.M {
	if !AccountingEnabled(manifest) {
		return nil
	}
	proof := pyx.GetM(result, "cabinetProof")
	if proof == nil {
		proof = pyx.M{}
	}
	raw := map[string]pyx.M{}
	for _, r := range pyx.GetL(proof, "composerRows") {
		if m, ok := r.(pyx.M); ok {
			raw[pyx.GetS(m, "id")] = m
		}
	}
	rows := map[string]pyx.M{}
	for _, r := range pyx.GetL(result, "rows") {
		if m, ok := r.(pyx.M); ok {
			rows[pyx.GetS(m, "id")] = m
		}
	}
	facts := map[string]pyx.M{}
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		if m, ok := e.(pyx.M); ok {
			facts[pyx.GetS(m, "id")] = m
		}
	}
	allowed := pyx.RefKeys(pyx.GetL(proof, "pages"))
	checks := map[string]pyx.M{}
	for _, part := range pyx.GetL(pyx.GetM(result, "threeAgentReview"), "parts") {
		pm, _ := part.(pyx.M)
		for _, c := range pyx.GetL(pm, "rowChecks") {
			cm, _ := c.(pyx.M)
			if cm == nil {
				continue
			}
			rowID := pyx.GetS(cm, "rowId")
			if cur, ok := checks[rowID]; !ok || pyx.GetS(cur, "verdict") == "pass" {
				checks[rowID] = cm
			}
		}
	}
	groups := pyx.L{}
	membership := map[string]pyx.L{}
	for _, parentAny := range raw {
		parent := parentAny
		a := pyx.GetM(parent, "quantityAccounting")
		if a == nil || pyx.GetS(a, "mode") == "component" {
			continue
		}
		ids := append([]string{pyx.GetS(parent, "id")}, strList(pyx.Get(a, "componentRowIds"))...)
		issues := []string{}
		if pyx.Get(a, "parentRowId") != nil || len(pyx.GetL(a, "componentRowIds")) == 0 ||
			len(ids) != len(pyx.SetFromStrings(ids)) || anyMissing(ids, raw) {
			issues = append(issues, "compound_members_invalid")
		}
		objects := map[string]bool{}
		scope := pyx.GetM(parent, "compositionScope")
		for _, o := range pyx.GetL(scope, "objectIds") {
			objects[pyx.Str(o)] = true
		}
		objects[pyx.GetS(parent, "objectId")] = true
		for _, i := range strList(pyx.Get(a, "componentRowIds")) {
			child := raw[i]
			ca := pyx.GetM(child, "quantityAccounting")
			if ca == nil {
				ca = pyx.M{}
			}
			if pyx.GetS(ca, "mode") != "component" || pyx.GetS(ca, "parentRowId") != pyx.GetS(parent, "id") ||
				len(pyx.GetL(ca, "componentRowIds")) != 0 {
				issues = append(issues, "compound_child_link_invalid")
			}
			if pyx.GetS(rows[i], "kind") != pyx.GetS(rows[pyx.GetS(parent, "id")], "kind") || !objects[pyx.GetS(child, "objectId")] {
				issues = append(issues, "compound_scope_mismatch")
			}
			binding := pyx.GetM(child, "projectQuantityBinding")
			parentBinding := pyx.GetM(parent, "projectQuantityBinding")
			if binding != nil && pyx.GetS(binding, "entityId") != "" && canonjson.MustCanonical(binding) == canonjson.MustCanonical(parentBinding) {
				issues = append(issues, "compound_total_copied_to_component")
			}
		}
		for _, i := range ids {
			rowRaw := raw[i]
			ca := pyx.GetM(rowRaw, "quantityAccounting")
			var refs pyx.L
			if ca != nil {
				refs = pyx.GetL(ca, "sourceRefs")
			}
			if len(refs) == 0 || !pyx.Subset(pyx.RefKeys(refs), allowed) ||
				!pyx.Subset(pyx.RefKeys(refs), pyx.RefKeys(pyx.GetL(rowRaw, "sourceRefs"))) {
				issues = append(issues, "compound_source_not_bound")
			}
			c := checks[i]
			if pyx.GetS(c, "verdict") != "pass" ||
				!pyx.Subset(pyx.RefKeys(refs), pyx.RefKeys(pyx.GetL(c, "checkedSourceRefs"))) {
				issues = append(issues, "compound_review_pending")
			}
		}
		g := pyx.M{"parentRowId": pyx.Get(parent, "id"), "mode": pyx.Get(a, "mode"),
			"rowIds": toAny(ids), "issues": pyx.SortedStrings(issues),
			"sourceRefs": pyx.DeepCopy(pyx.Get(a, "sourceRefs")), "reason": pyx.Get(a, "reason")}
		groups = append(groups, g)
		for _, i := range ids {
			membership[i] = append(membership[i], g)
		}
	}
	for _, gAny := range groups {
		g := gAny.(pyx.M)
		conflict := false
		for _, i := range pyx.GetL(g, "rowIds") {
			if len(membership[pyx.Str(i)]) != 1 {
				conflict = true
			}
		}
		if conflict {
			g["issues"] = pyx.SortedStrings(append(strList(pyx.Get(g, "issues")), "compound_membership_conflict"))
		}
	}
	accounting := pyx.L{}
	for _, rowAny := range rows {
		row := rowAny
		declaration := pyx.GetM(raw[pyx.GetS(row, "id")], "quantityAccounting")
		own := membership[pyx.GetS(row, "id")]
		if declaration == nil && len(own) == 0 {
			continue
		}
		var g pyx.M
		if len(own) == 1 {
			g = own[0].(pyx.M)
		}
		var issues []string
		if g != nil {
			issues = strList(pyx.Get(g, "issues"))
		} else {
			issues = []string{"compound_parent_missing"}
		}
		included := false
		if g != nil && len(issues) == 0 {
			if pyx.GetS(g, "mode") == "parent" {
				included = pyx.GetS(row, "id") == pyx.GetS(g, "parentRowId")
			} else {
				included = pyx.GetS(row, "id") != pyx.GetS(g, "parentRowId")
			}
		}
		var parentRowID, reason any
		if g != nil {
			parentRowID = pyx.Get(g, "parentRowId")
			reason = pyx.Get(g, "reason")
		} else {
			parentRowID = pyx.Get(declaration, "parentRowId")
			reason = pyx.Get(declaration, "reason")
		}
		status := "needs_review"
		if len(issues) == 0 {
			if included {
				status = "counted"
			} else {
				status = "reference"
			}
		}
		accounting = append(accounting, pyx.M{"rowId": pyx.Get(row, "id"), "parentRowId": parentRowID,
			"includedInQuantity": included, "status": status, "issues": issues, "reason": reason})
	}
	// Один проектный итог не может быть назначен разным операциям.
	type bindingKey struct{ eid, field string }
	bindings := map[bindingKey][]string{}
	for _, rAny := range raw {
		r := rAny
		b := pyx.GetM(r, "projectQuantityBinding")
		if b == nil {
			continue
		}
		if pyx.GetS(b, "entityId") == "" || pyx.GetS(b, "field") == "" {
			continue
		}
		k := bindingKey{pyx.GetS(b, "entityId"), pyx.GetS(b, "field")}
		bindings[k] = append(bindings[k], pyx.GetS(r, "id"))
	}
	byRowID := map[string]int{}
	for i, aAny := range accounting {
		byRowID[pyx.GetS(aAny.(pyx.M), "rowId")] = i
	}
	for _, ids := range bindings {
		if len(ids) < 2 {
			continue
		}
		for _, id := range ids {
			idx, ok := byRowID[id]
			if !ok {
				accounting = append(accounting, pyx.M{"rowId": id, "parentRowId": nil,
					"includedInQuantity": false, "status": "needs_review", "issues": []string{},
					"reason": "Общий проектный итог назначен нескольким строкам; определить единственную строку учёта или независимые основания подопераций."})
				idx = len(accounting) - 1
				byRowID[id] = idx
			}
			a := accounting[idx].(pyx.M)
			a["includedInQuantity"] = false
			a["status"] = "needs_review"
			a["issues"] = pyx.SortedStrings(append(strList(pyx.Get(a, "issues")), "project_quantity_multiple_owners"))
		}
	}
	quantityReviews := map[bindingKey]pyx.M{}
	for _, part := range pyx.GetL(pyx.GetM(result, "threeAgentReview"), "parts") {
		pm, _ := part.(pyx.M)
		for _, c := range pyx.GetL(pm, "projectQuantityChecks") {
			cm, _ := c.(pyx.M)
			if cm == nil {
				continue
			}
			k := bindingKey{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}
			if cur, ok := quantityReviews[k]; !ok || pyx.GetS(cur, "verdict") == "pass" {
				quantityReviews[k] = cm
			}
		}
	}
	decisions := pyx.GetL(proof, "projectQuantityDecisions")
	claims := pyx.GetL(pyx.GetM(result, "projectQuantityReport"), "rows")
	coverage := pyx.L{}
	for _, eAny := range facts {
		e := eAny
		if pyx.GetS(e, "kind") != "project_quantity" {
			continue
		}
		values, _ := pyx.Get(e, "values").(pyx.M)
		for _, field := range pyx.SortedKeys(values) {
			if values[field] == nil {
				continue
			}
			value := pyx.Str(values[field])
			eid := pyx.GetS(e, "id")
			var ds []pyx.M
			for _, d := range decisions {
				dm, _ := d.(pyx.M)
				if dm != nil && pyx.GetS(dm, "entityId") == eid && pyx.GetS(dm, "field") == field {
					ds = append(ds, dm)
				}
			}
			linked := bindings[bindingKey{eid, field}]
			var valid []string
			for _, c := range claims {
				cm, _ := c.(pyx.M)
				if cm != nil && pyx.GetS(cm, "entityId") == eid && pyx.GetS(cm, "field") == field && cm["claim"] != nil {
					valid = append(valid, pyx.GetS(cm, "rowId"))
				}
			}
			issues := []string{}
			var d pyx.M
			if len(ds) == 1 {
				d = ds[0]
			}
			if d == nil {
				if len(ds) == 0 {
					issues = append(issues, "quantity_decision_missing")
				} else {
					issues = append(issues, "quantity_decision_duplicate")
				}
			} else {
				entityPages := pyx.RefKeys(pyx.GetL(e, "sourceRefs"))
				decisionPages := pyx.RefKeys(pyx.GetL(d, "sourceRefs"))
				if pyx.GetS(d, "reason") == "" || !pyx.Subset(entityPages, decisionPages) || !pyx.Subset(decisionPages, allowed) {
					issues = append(issues, "quantity_decision_basis_invalid")
				}
				rowIDs := strList(pyx.Get(d, "rowIds"))
				if len(rowIDs) != len(pyx.SetFromStrings(rowIDs)) || anyMissing(rowIDs, rows) {
					issues = append(issues, "quantity_decision_rows_invalid")
				}
				decision := pyx.GetS(d, "decision")
				if decision == "assigned" || decision == "reference" {
					if len(rowIDs) == 0 || !sameSet(rowIDs, linked) || !sameSet(valid, linked) {
						issues = append(issues, "quantity_assignment_unverified")
					}
				}
				if (decision == "excluded" || decision == "needs_binding") && len(linked) > 0 {
					issues = append(issues, "quantity_decision_conflicts_with_binding")
				}
				if decision == "excluded" {
					c := quantityReviews[bindingKey{eid, field}]
					if len(rowIDs) > 0 || pyx.GetS(c, "verdict") != "pass" || pyx.GetS(c, "reason") == "" ||
						!pyx.Subset(decisionPages, pyx.RefKeys(pyx.GetL(c, "checkedSourceRefs"))) ||
						!pyx.Subset(pyx.RefKeys(pyx.GetL(c, "checkedSourceRefs")), allowed) {
						issues = append(issues, "quantity_exclusion_needs_review")
					}
				}
				if decision == "reference" {
					ok := false
					for _, aAny := range accounting {
						a := aAny.(pyx.M)
						for _, rid := range strList(pyx.Get(d, "rowIds")) {
							if pyx.GetS(a, "rowId") == rid && pyx.GetS(a, "status") == "reference" {
								ok = true
							}
						}
					}
					if !ok {
						issues = append(issues, "quantity_reference_unverified")
					}
				}
			}
			for _, id := range linked {
				for _, aAny := range accounting {
					a := aAny.(pyx.M)
					if pyx.GetS(a, "rowId") == id && pyx.GetS(a, "status") == "needs_review" {
						issues = append(issues, "quantity_accounting_pending")
					}
				}
			}
			status := "needs_binding"
			var reason string
			if d != nil && len(issues) == 0 {
				status = pyx.GetS(d, "decision")
			}
			if d != nil {
				reason = pyx.GetS(d, "reason")
			} else {
				reason = "Для «" + pyx.GetS(e, "name") + "», " + value + " " + pyx.Str(pyx.Get(e, "unit")) +
					", не сохранено единственное решение составителя. Установить объект, операцию, область и строку учёта."
			}
			coverage = append(coverage, pyx.M{"entityId": pyx.Get(e, "id"), "field": field, "name": pyx.Get(e, "name"),
				"value": values[field], "unit": pyx.Get(e, "unit"), "quantitySubject": pyx.Get(e, "quantitySubject"),
				"sourceRefs": pyx.DeepCopy(pyx.Get(e, "sourceRefs")), "rowIds": toAny(linked),
				"status": status, "reason": reason, "issues": pyx.SortedStrings(issues)})
		}
	}
	unresolved := 0
	for _, c := range coverage {
		if pyx.GetS(c.(pyx.M), "status") == "needs_binding" {
			unresolved++
		}
	}
	return pyx.M{"version": pyx.GetS(QuantityAccountingPolicy, "version"), "coverage": coverage,
		"groups": groups, "rows": accounting, "unresolvedQuantities": unresolved,
		"newModelCalls": 0, "blocksWholeProject": false}
}

// AttachQuantityAccounting — порт quantity_accounting.attach.
func AttachQuantityAccounting(result pyx.M, manifest pyx.M) {
	value := AccountingReport(result, manifest)
	if value == nil {
		return
	}
	result["quantityAccountingPolicy"] = pyx.DeepCopy(QuantityAccountingPolicy)
	result["quantityAccountingReport"] = value
	by := map[string]pyx.M{}
	for _, r := range pyx.GetL(value, "rows") {
		rm, _ := r.(pyx.M)
		by[pyx.GetS(rm, "rowId")] = rm
	}
	for _, r := range pyx.GetL(result, "rows") {
		rm, _ := r.(pyx.M)
		delete(rm, "quantityAccounting")
		if a, ok := by[pyx.GetS(rm, "id")]; ok {
			rm["quantityAccounting"] = pyx.DeepCopy(a)
		}
	}
}

// RelatedQuantityRows — порт quantity_accounting.related: группа строк для UI.
func RelatedQuantityRows(output pyx.M, rowID string) pyx.M {
	all := append(pyx.L{}, pyx.GetL(output, "rows")...)
	all = append(all, pyx.GetL(output, "materials")...)
	var parent pyx.M
	for _, r := range all {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "id") == rowID {
			parent = rm
		}
	}
	if parent == nil {
		parent = pyx.M{}
	}
	declaration := pyx.GetM(parent, "quantityAccounting")
	if declaration == nil {
		declaration = pyx.M{}
	}
	pid := pyx.GetS(declaration, "parentRowId")
	if pid == "" {
		pid = rowID
	}
	var group pyx.L
	for _, r := range all {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		ra := pyx.GetM(rm, "quantityAccounting")
		if pyx.GetS(rm, "id") == pid || (ra != nil && pyx.GetS(ra, "parentRowId") == pid) {
			group = append(group, rm)
		}
	}
	rows := pyx.L{}
	for _, r := range group {
		rm := r.(pyx.M)
		row := pyx.M{}
		for _, k := range []string{"id", "name", "objectId", "operationKey", "unit", "entityIds", "compositionScope", "projectQuantityBinding", "quantityAccounting"} {
			if pyx.Has(rm, k) {
				row[k] = pyx.DeepCopy(rm[k])
			}
		}
		rows = append(rows, row)
	}
	decisions := pyx.L{}
	for _, d := range pyx.GetL(output, "projectQuantityDecisions") {
		dm, _ := d.(pyx.M)
		if dm == nil {
			continue
		}
		for _, r := range group {
			rm := r.(pyx.M)
			for _, id := range pyx.GetL(dm, "rowIds") {
				if pyx.Str(id) == pyx.GetS(rm, "id") {
					decisions = append(decisions, pyx.DeepCopy(dm))
				}
			}
		}
	}
	return pyx.M{"rows": rows, "decisions": decisions}
}

// ---- локальные хелперы ----

// strList — list → []string (принимает []any и []string).
func strList(l any) []string {
	return pyx.ToStrList(l)
}

func toAny(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

func anyMissing(ids []string, m map[string]pyx.M) bool {
	for _, id := range ids {
		if _, ok := m[id]; !ok {
			return true
		}
	}
	return false
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as, bs := pyx.SetFromStrings(a), pyx.SetFromStrings(b)
	for k := range as {
		if !bs[k] {
			return false
		}
	}
	return true
}

package vor

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// RowBasisPolicy — порт row_basis.POLICY.
var RowBasisPolicy = pyx.M{"version": "INZH-ROW-BASIS-2026.11-01.1", "mode": "explicit_links"}

// RowBasisEnabled — порт row_basis.enabled.
func RowBasisEnabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "rowBasisPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(RowBasisPolicy) {
		panic(rb("row_basis_policy_invalid"))
	}
	return true
}

// basisRefs — порт row_basis.refs: дедупликация ссылок по (fileId, page, region).
func basisRefs(items pyx.L) pyx.L {
	result := pyx.L{}
	seen := map[[3]string]bool{}
	for _, r := range items {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		k := [3]string{pyx.GetS(rm, "fileId"), pyx.Str(pyx.Get(rm, "page")), pyx.Str(pyx.Get(rm, "region"))}
		if !seen[k] {
			seen[k] = true
			result = append(result, pyx.DeepCopy(rm))
		}
	}
	return result
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// RowBasisBuild — порт row_basis.build: явные основания каждой сохранённой строки.
func RowBasisBuild(result pyx.M) pyx.M {
	facts := map[string]pyx.M{}
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		em, _ := e.(pyx.M)
		if em != nil {
			facts[pyx.GetS(em, "id")] = em
		}
	}
	inventory := pyx.GetM(result, "sourceInventory")
	byPage := map[pyx.RefKey]pyx.M{}
	for _, p := range pyx.GetL(inventory, "pages") {
		pm, _ := p.(pyx.M)
		if pm != nil {
			byPage[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
		}
	}
	original := map[string]pyx.M{}
	for _, r := range pyx.GetL(pyx.GetM(result, "cabinetProof"), "composerRows") {
		rm, _ := r.(pyx.M)
		if rm != nil {
			original[pyx.GetS(rm, "id")] = rm
		}
	}
	registry := pyx.GetM(result, "workRegistry")
	rows := pyx.L{}
	composed := pyx.GetL(result, "rows")
	recovered := pyx.GetL(registry, "recoveredRows")
	for _, rowAny := range append(append(pyx.L{}, composed...), recovered...) {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		r := row
		if o, ok := original[pyx.GetS(row, "id")]; ok {
			r = o
		}
		components := pyx.L{}
		add := func(kind, status string, sources pyx.L, ids []string, detail any, reason, solution string) {
			if detail == nil {
				detail = pyx.L{}
			}
			components = append(components, pyx.M{"kind": kind, "status": status, "sourceRefs": basisRefs(sources),
				"entityIds": uniqueStrings(ids), "details": pyx.DeepCopy(detail), "reason": reason,
				"proposedAction": solution, "blocksWholeProject": false})
		}
		// assignment
		var assigned []pyx.M
		for _, c := range pyx.GetL(registry, "checks") {
			cm, _ := c.(pyx.M)
			if cm == nil {
				continue
			}
			inRows := false
			for _, id := range pyx.GetL(cm, "rowIds") {
				if pyx.Str(id) == pyx.GetS(row, "id") {
					inRows = true
				}
			}
			materialViaEntity := pyx.GetS(row, "kind") == "material" && containsStr(pyx.GetL(r, "entityIds"), pyx.GetS(cm, "id"))
			scopeRecovery := pyx.GetS(pyx.GetM(row, "scopeRecovery"), "entryId") == pyx.GetS(cm, "id")
			if inRows || materialViaEntity || scopeRecovery {
				assigned = append(assigned, cm)
			}
		}
		var assignSources pyx.L
		var assignIDs []string
		for _, c := range assigned {
			assignSources = append(assignSources, pyx.GetL(c, "sourceRefs")...)
			assignIDs = append(assignIDs, pyx.GetS(c, "id"))
		}
		assignReason := "Назначение работы сохранено отдельно от количества."
		assignSolution := "Связать строку с назначением из задания, ведомости или технологии; готовое количество не переносить."
		if len(assigned) == 0 {
			assignReason = "Нет явной связи с назначением работы."
		}
		if pyx.Get(result, "projectQuantityPolicy") != nil {
			assignSolution = "Связать назначение и прямое количество по ПД; независимый расчёт сохранить отдельно."
		}
		add("assignment", map[bool]string{true: "linked", false: "missing"}[len(assigned) > 0],
			assignSources, assignIDs, nil, assignReason, assignSolution)
		// object
		zones := pyx.GetL(pyx.GetM(r, "compositionScope"), "zoneEntityIds")
		var linked []pyx.M
		ids := []string{pyx.GetS(r, "objectId")}
		for _, z := range zones {
			ids = append(ids, pyx.Str(z))
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			e := facts[id]
			if e == nil {
				continue
			}
			switch pyx.GetS(e, "kind") {
			case "project_quantity", "control_estimate", "quotation", "metadata", "document", "work_scope", "technology":
				continue
			}
			linked = append(linked, e)
		}
		var objSources pyx.L
		var objIDs []string
		for _, e := range linked {
			objSources = append(objSources, pyx.GetL(e, "sourceRefs")...)
			objIDs = append(objIDs, pyx.GetS(e, "id"))
		}
		objReason := "Объект и участок привязаны явными идентификаторами."
		if len(linked) == 0 {
			objReason = "Не установлена точная привязка к объекту или участку."
		}
		add("object", map[bool]string{true: "linked", false: "missing"}[len(linked) > 0], objSources, objIDs, nil,
			objReason, "Уточнить объект/зону и границы операции; не связывать по похожему названию.")
		// geometry
		selected := pyx.L{}
		if _, ok := pyx.Get(r, "inputs").([]any); ok {
			for _, i := range pyx.GetL(r, "inputs") {
				im, _ := i.(pyx.M)
				if im != nil && pyx.GetS(im, "valueSource") == "entity" {
					selected = append(selected, pyx.M{"entityId": pyx.Get(im, "entityId"), "field": pyx.Get(im, "field")})
				}
			}
		}
		chain := pyx.GetM(r, "calculationChain")
		for _, n := range pyx.GetL(chain, "nodes") {
			nm, _ := n.(pyx.M)
			if nm == nil {
				continue
			}
			for _, i := range pyx.GetL(nm, "inputs") {
				im, _ := i.(pyx.M)
				if im != nil && pyx.GetS(im, "source") == "entity" {
					selected = append(selected, pyx.M{"entityId": pyx.Get(im, "entityId"), "field": pyx.Get(im, "field")})
				}
			}
		}
		geometry := pyx.L{}
		for _, bAny := range selected {
			b := bAny.(pyx.M)
			e := facts[pyx.GetS(b, "entityId")]
			if e == nil || !MeasurementField(e, pyx.GetS(b, "field")) {
				continue
			}
			geometry = append(geometry, pyx.M{"entityId": pyx.Get(b, "entityId"), "field": pyx.Get(b, "field"),
				"value": pyx.Get(pyx.GetM(e, "values"), pyx.GetS(b, "field")), "unit": ParameterUnit(e, pyx.GetS(b, "field")),
				"sourceRefs": pyx.Get(e, "sourceRefs")})
		}
		assumed := pyx.GetM(row, "draftCalculation")
		assumptions := pyx.GetL(assumed, "assumptions")
		codes := []string{}
		for _, c := range pyx.GetL(row, "checks") {
			if len(pyx.Str(c)) >= len("source_inventory_") && pyx.Str(c)[:len("source_inventory_")] == "source_inventory_" {
				codes = append(codes, pyx.Str(c))
			}
		}
		computed := pyx.Get(row, "programCalculatedQuantity") != nil || pyx.Get(row, "quantity") != nil
		geomStatus := "linked"
		geomReason := "Исходные размеры и расчёт привязаны отдельно от проектного количества."
		switch {
		case len(codes) > 0:
			geomStatus = "needs_review"
			geomReason = "Не хватает геометрии, завершённого расчёта или проверки редакции источника."
		case pyx.GetS(assumed, "status") == "assumed":
			geomStatus = "assumed"
			geomReason = "Расчёт с явно отмеченными допущениями."
		case len(geometry) > 0 && computed:
		default:
			geomStatus = "missing"
			geomReason = "Не хватает геометрии, завершённого расчёта или проверки редакции источника."
		}
		var geomSources pyx.L
		var geomIDs []string
		for _, g := range geometry {
			gm := g.(pyx.M)
			geomSources = append(geomSources, pyx.GetL(gm, "sourceRefs")...)
			geomIDs = append(geomIDs, pyx.GetS(gm, "entityId"))
		}
		add("geometry", geomStatus, geomSources, geomIDs, geometry, geomReason,
			"Связать недостающие размеры и шаги расчёта; разумное допущение сохранить отдельно с обоснованием.")
		// technology
		tech := pyx.GetL(r, "technologyBasis")
		techOK := len(tech) > 0
		if techOK {
			for _, s := range tech {
				sm, _ := s.(pyx.M)
				if sm == nil {
					techOK = false
					break
				}
				page := byPage[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}]
				roles := page["roles"]
				isTech := false
				if rl, ok := roles.([]any); ok {
					for _, role := range rl {
						if pyx.Str(role) == "technology" {
							isTech = true
						}
					}
				}
				if page == nil || !isTech || pyx.GetS(page, "versionStatus") != "working" || pyx.GetS(page, "suitability") == "unreadable" {
					techOK = false
					break
				}
			}
		}
		techStatus := "missing"
		techReason := "Технологическое основание не установлено или роль страницы не проверена."
		if len(tech) > 0 {
			techStatus = "needs_review"
		}
		if techOK {
			techStatus = "linked"
			techReason = "Назначенный источник технологии и материалов."
		}
		add("technology", techStatus, tech, nil, nil, techReason,
			"Связать технологическое указание/узел; для справочных данных проверить материал, основание, единицы и число нанесений.")
		// materials
		var materials []pyx.M
		for _, id := range pyx.GetL(r, "entityIds") {
			e := facts[pyx.Str(id)]
			if e != nil && pyx.GetS(e, "kind") == "material" {
				materials = append(materials, e)
			}
		}
		matStatus := "not_applicable"
		matReason := "В этой позиции материал отдельно не назначен."
		if len(materials) > 0 {
			matStatus = "linked"
			matReason = "Материал привязан явно."
		} else if pyx.GetS(row, "kind") == "material" {
			matStatus = "missing"
		}
		var matSources pyx.L
		var matIDs []string
		for _, e := range materials {
			matSources = append(matSources, pyx.GetL(e, "sourceRefs")...)
			matIDs = append(matIDs, pyx.GetS(e, "id"))
		}
		add("materials", matStatus, matSources, matIDs, nil, matReason,
			"Для материальной позиции связать продукт/состав и основание расхода; работу и материал учитывать отдельно.")
		// restrictions
		var constraints []pyx.M
		for _, c := range pyx.GetL(result, "constraints") {
			cm, _ := c.(pyx.M)
			if cm == nil {
				continue
			}
			inRefs := false
			for _, id := range pyx.GetL(r, "constraintRefs") {
				if pyx.Str(id) == pyx.GetS(cm, "id") {
					inRefs = true
				}
			}
			affected := pyx.GetL(cm, "affectedObjectIds")
			overlap := len(affected) == 0
			for _, a := range affected {
				if pyx.Str(a) == pyx.GetS(r, "objectId") || containsStr(pyx.GetL(r, "entityIds"), pyx.Str(a)) {
					overlap = true
				}
			}
			if inRefs || overlap {
				constraints = append(constraints, cm)
			}
		}
		var restrictions []pyx.M
		for _, p := range pyx.GetL(inventory, "pages") {
			pm, _ := p.(pyx.M)
			if pm == nil {
				continue
			}
			if containsStr(pyx.GetL(pm, "roles"), "restrictions") && pyx.GetS(pm, "versionStatus") == "working" &&
				pyx.GetS(pm, "suitability") != "unreadable" {
				restrictions = append(restrictions, pm)
			}
		}
		reviewedNone := len(pyx.GetL(inventory, "pages")) > 0
		if pyx.Get(inventory, "readingComplete") != true || len(restrictions) == 0 {
			reviewedNone = false
		} else {
			for _, p := range pyx.GetL(inventory, "pages") {
				pm := p.(pyx.M)
				if pyx.GetS(pm, "readStatus") != "read" || pyx.GetS(pm, "suitability") != "full" {
					reviewedNone = false
					break
				}
			}
		}
		// python: bool(inventory.readingComplete and restrictions and all(...))
		reviewedNone = pyx.Get(inventory, "readingComplete") == true && len(restrictions) > 0
		if reviewedNone {
			for _, p := range pyx.GetL(inventory, "pages") {
				pm := p.(pyx.M)
				if pyx.GetS(pm, "readStatus") != "read" || pyx.GetS(pm, "suitability") != "full" {
					reviewedNone = false
					break
				}
			}
		}
		restStatus := "not_checked"
		restReason := "Ограничения по имеющимся материалам ещё не проверены полностью."
		if len(constraints) > 0 {
			restStatus = "linked"
			restReason = "Применимые ограничения сохранены."
		} else if reviewedNone {
			restStatus = "reviewed_none"
			restReason = "В прочитанном комплекте ограничений для этой позиции не выявлено."
		}
		var restSources pyx.L
		var restIDs []string
		for _, c := range constraints {
			restSources = append(restSources, pyx.GetL(c, "sourceRefs")...)
			restIDs = append(restIDs, pyx.GetS(c, "id"))
		}
		if len(constraints) == 0 {
			for _, pm := range restrictions {
				restSources = append(restSources, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"), "region": nil})
			}
		}
		add("restrictions", restStatus, restSources, restIDs, nil, restReason,
			"Сохранить применимые ограничения; правовые решения рассматривать отдельно от арифметики ВОР.")
		// assumptions
		assStatus := "not_applicable"
		assReason := "Допущения в этой позиции не применены."
		if len(assumptions) > 0 {
			assStatus = "assumed"
			assReason = "Допущения не являются фактами из ПД."
		}
		var assSources pyx.L
		var assIDs []string
		for _, a := range assumptions {
			am := a.(pyx.M)
			assSources = append(assSources, pyx.GetL(am, "sourceRefs")...)
			assIDs = append(assIDs, pyx.GetS(am, "id"))
		}
		add("assumptions", assStatus, assSources, assIDs, assumptions, assReason,
			"При уточнении параметра пересчитать только зависимые позиции.")
		// project_quantity
		binding := pyx.GetM(r, "projectQuantityBinding")
		control := facts[pyx.GetS(binding, "entityId")]
		var value any
		if control != nil {
			value = pyx.Get(pyx.GetM(control, "values"), pyx.GetS(binding, "field"))
		}
		valid := control != nil && pyx.GetS(control, "kind") == "project_quantity" && value != nil &&
			formula.Unit(pyx.Get(control, "unit")) == formula.Unit(pyx.Get(row, "unit"))
		pqStatus := "missing"
		pqReason := "Сопоставимое проектное количество не привязано."
		if valid {
			pqStatus = "linked"
			if pyx.Get(result, "projectQuantityPolicy") != nil {
				pqReason = "Проектное количество сохранено как отдельное основание «По ПД»."
			} else {
				pqReason = "Только контроль для последующей сверки."
			}
		}
		pqSolution := "Сравнивать после самостоятельного расчёта по тому же объекту, операции и единице; не подставлять вместо обмера."
		if pyx.Get(result, "projectQuantityPolicy") != nil {
			pqSolution = "Использовать точную projectQuantityBinding; количество по ПД не объявлять независимым обмером."
		}
		var pqSources pyx.L
		var pqIDs []string
		var pqDetail any = pyx.L{}
		if valid {
			pqSources = pyx.GetL(control, "sourceRefs")
			pqIDs = []string{pyx.GetS(control, "id")}
			pqDetail = pyx.L{pyx.M{"value": value, "unit": pyx.Get(control, "unit"), "field": pyx.Get(binding, "field")}}
		}
		add("project_quantity", pqStatus, pqSources, pqIDs, pqDetail, pqReason, pqSolution)
		// missing
		required := map[string]bool{"assignment": true, "object": true, "geometry": true, "technology": true, "restrictions": true}
		if pyx.GetS(row, "kind") == "material" {
			required["materials"] = true
		}
		okStatus := map[string]bool{"linked": true, "assumed": true, "reviewed_none": true, "not_applicable": true}
		missing := []string{}
		for _, c := range components {
			cm := c.(pyx.M)
			if required[pyx.GetS(cm, "kind")] && !okStatus[pyx.GetS(cm, "status")] {
				missing = append(missing, pyx.GetS(cm, "kind"))
			}
		}
		status := "supported"
		if len(missing) > 0 {
			status = "partial"
		}
		rows = append(rows, pyx.M{"rowId": pyx.Get(row, "id"), "name": pyx.Get(row, "name"), "kind": pyx.Get(row, "kind"),
			"status": status, "components": components, "missingBases": missing, "quantityFromControl": false,
			"retainedWithoutQuantity": pyx.Get(row, "quantity") == nil, "blocksWholeProject": false})
	}
	supported, partial := 0, 0
	for _, r := range rows {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "status") == "supported" {
			supported++
		}
		if pyx.GetS(rm, "status") == "partial" {
			partial++
		}
	}
	return pyx.M{"version": pyx.GetS(RowBasisPolicy, "version"), "rows": rows, "supportedRows": supported,
		"partialRows": partial, "newModelCalls": 0, "quantitiesChanged": false, "missingAssignmentsRetained": true}
}

// RowBasisAttach — порт row_basis.attach.
func RowBasisAttach(view pyx.M, manifest pyx.M) {
	if !RowBasisEnabled(manifest) {
		return
	}
	view["rowBasis"] = RowBasisBuild(view)
}

var _ = contracts.Number

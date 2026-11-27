// Package inventory — порт source_inventory.py: идентификация листов и
// проверки редакций; без количеств и вызовов модели.
package inventory

import (
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Policy — порт POLICY.
var Policy = pyx.M{"version": "INZH-SOURCE-INVENTORY-2026.11-01.1", "mode": "explicit_sheet_roles"}

// Sections — порт SECTIONS.
var Sections = []string{"AR", "KR", "IOS", "POR", "POS", "assignment", "protection", "research", "quantities", "estimate", "other", "unknown"}

// Roles — порт ROLES.
var Roles = []string{"scope", "geometry", "technology", "restrictions", "comparison", "other"}

// Types — порт TYPES.
var Types = []string{"general", "register", "measurement", "design", "defects", "cartogram", "roof", "section", "node", "floor", "finish", "opening", "stairs", "decor", "colours", "other"}

// Enabled — порт enabled.
func Enabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "sourceInventoryPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(Policy) {
		panic(contracts.NewBlock("source_inventory_policy_invalid"))
	}
	return true
}

// Validate — порт validate.
func Validate(reply pyx.M, context pyx.M) {
	pages := map[pyx.RefKey]bool{}
	for _, r := range pyx.GetL(context, "scopePages") {
		if rm, ok := r.(pyx.M); ok {
			pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	items := pyx.GetL(pyx.GetM(reply, "outputs"), "sheetInventory")
	for _, itemAny := range items {
		item, _ := itemAny.(pyx.M)
		if item == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(item, "fileId"), Page: pyx.Num(pyx.Get(item, "page"))}
		if !pages[k] {
			panic(contracts.NewBlock("source_inventory_coverage_invalid"))
		}
		roles := pyx.ToStrList(pyx.Get(item, "roles"))
		if len(roles) != len(pyx.SetFromStrings(roles)) || len(pyx.ToStrList(pyx.Get(item, "sheetTypes"))) != len(pyx.SetFromStrings(pyx.ToStrList(pyx.Get(item, "sheetTypes")))) {
			panic(contracts.NewBlock("source_inventory_role_duplicate"))
		}
		for _, r := range pyx.GetL(item, "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm == nil || pyx.GetS(rm, "fileId") != pyx.GetS(item, "fileId") || pyx.Num(pyx.Get(rm, "page")) != pyx.Num(pyx.Get(item, "page")) {
				panic(contracts.NewBlock("source_inventory_source_invalid"))
			}
		}
	}
	for _, key := range []string{"sheetRegister", "sectionNeeds"} {
		for _, itemAny := range pyx.GetL(pyx.GetM(reply, "outputs"), key) {
			item, _ := itemAny.(pyx.M)
			if item == nil {
				continue
			}
			for _, r := range pyx.GetL(item, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm == nil || !pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					panic(contracts.NewBlock("source_inventory_source_invalid"))
				}
			}
		}
	}
}

// Preparation — порт preparation.
func Preparation(manifest pyx.M, prepared pyx.M) pyx.L {
	files := map[string]pyx.M{}
	for _, f := range pyx.GetL(manifest, "files") {
		if fm, ok := f.(pyx.M); ok {
			files[pyx.GetS(fm, "id")] = fm
		}
	}
	out := pyx.L{}
	for _, pAny := range pyx.GetL(prepared, "pages") {
		p, _ := pAny.(pyx.M)
		if p == nil {
			continue
		}
		docPage := pyx.Get(p, "documentPage")
		if docPage == nil {
			docPage = pyx.Get(p, "page")
		}
		out = append(out, pyx.M{
			"fileId": pyx.Get(p, "fileId"), "page": pyx.Get(p, "page"),
			"pagePdfSha256": pyx.Get(p, "pagePdfSha256"), "documentId": pyx.Get(p, "documentId"),
			"documentPage": docPage, "memberPath": pyx.Get(p, "memberPath"),
			"fileName":   pyx.Get(files[pyx.GetS(p, "fileId")], "path"),
			"textLayer":  stringsTrim(pyx.GetS(p, "nativeText")) != "",
			"ocrAvailable": stringsTrim(pyx.GetS(pyx.GetM(p, "ocr"), "text")) != "",
			"scaleCalibration": "not_established",
		})
	}
	return out
}

func stringsTrim(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// RestoreRetained — порт restore_retained.
func RestoreRetained(state pyx.M, readings []pyx.M) {
	covered := map[pyx.RefKey]bool{}
	for _, ref := range pyx.GetL(state, "coverage") {
		if rm, ok := ref.(pyx.M); ok {
			covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	type scoped struct {
		output pyx.M
		scope  map[pyx.RefKey]bool
	}
	pageOf := func(ref any) pyx.RefKey {
		rm, _ := ref.(pyx.M)
		return pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
	}
	var retained []scoped
	for _, output := range readings {
		scope := map[pyx.RefKey]bool{}
		for _, ref := range pyx.GetL(output, "coverage") {
			scope[pageOf(ref)] = true
		}
		if len(scope) == 0 {
			continue
		}
		subset := true
		for k := range scope {
			if !covered[k] {
				subset = false
			}
		}
		if subset {
			retained = append(retained, scoped{output, scope})
		}
	}
	existingPages := map[pyx.RefKey]bool{}
	for _, sheet := range pyx.GetL(state, "sheetInventory") {
		if sm, ok := sheet.(pyx.M); ok {
			existingPages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
		}
	}
	for _, field := range []string{"sheetInventory", "sheetRegister", "sectionNeeds"} {
		entries := pyx.L{}
		for _, e := range pyx.GetL(state, field) {
			entries = append(entries, e)
		}
		for _, r := range retained {
			for _, entryAny := range pyx.GetL(r.output, field) {
				entry, _ := entryAny.(pyx.M)
				if entry == nil {
					continue
				}
				sources := map[pyx.RefKey]bool{}
				for _, ref := range pyx.GetL(entry, "sourceRefs") {
					sources[pageOf(ref)] = true
				}
				if len(sources) == 0 {
					continue
				}
				subset := true
				for k := range sources {
					if !r.scope[k] {
						subset = false
					}
				}
				if !subset {
					continue
				}
				if field == "sheetInventory" {
					k := pyx.RefKey{FileID: pyx.GetS(entry, "fileId"), Page: pyx.Num(pyx.Get(entry, "page"))}
					if !r.scope[k] || existingPages[k] {
						continue
					}
				}
				dup := false
				for _, e := range entries {
					if canonjson.MustCanonical(e) == canonjson.MustCanonical(entry) {
						dup = true
						break
					}
				}
				if !dup {
					entries = append(entries, pyx.DeepCopy(entry))
				}
			}
		}
		if len(entries) > 0 {
			state[field] = entries
		}
	}
}

// Key — порт key: идентичность листа по реквизитам.
func Key(sheet pyx.M) [3]string {
	values := []any{pyx.Get(sheet, "section"), pyx.Get(sheet, "documentCode"), pyx.Get(sheet, "sheetNumber")}
	strs := [3]string{}
	for i, v := range values {
		strs[i] = stringsTrim(pyx.Str(v))
	}
	if strs[0] != "" && strs[1] != "" && strs[2] != "" && strs[0] != "unknown" {
		return strs
	}
	return [3]string{}
}

// Build — порт build.
func Build(seed pyx.L, sheets pyx.L, register pyx.L, needs pyx.L, coverage pyx.L) pyx.M {
	by := map[pyx.RefKey][]pyx.M{}
	for _, s := range sheets {
		if sm, ok := s.(pyx.M); ok {
			k := pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}
			by[k] = append(by[k], sm)
		}
	}
	read := map[pyx.RefKey]string{}
	for _, c := range coverage {
		if cm, ok := c.(pyx.M); ok {
			read[pyx.RefKey{FileID: pyx.GetS(cm, "fileId"), Page: pyx.Num(pyx.Get(cm, "page"))}] = pyx.GetS(cm, "status")
		}
	}
	pages := pyx.L{}
	for _, pAny := range seed {
		p, _ := pAny.(pyx.M)
		if p == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(p, "fileId"), Page: pyx.Num(pyx.Get(p, "page"))}
		annotations := by[k]
		var a pyx.M
		if len(annotations) == 1 {
			a = annotations[0]
		}
		status := "unknown"
		if len(annotations) > 1 {
			conflict := false
			first := canonjson.MustCanonical(annotations[0])
			for _, v := range annotations {
				if canonjson.MustCanonical(v) != first {
					conflict = true
				}
			}
			if conflict {
				status = "conflict"
			}
		} else if a != nil {
			switch pyx.GetS(a, "edition") {
			case "superseded":
				status = "superseded"
			case "current":
				status = "working"
			}
		}
		page := pyx.DeepCopyM(p)
		page["annotation"] = pyx.DeepCopy(a)
		readStatus := read[k]
		if readStatus == "" {
			readStatus = "pending"
		}
		page["readStatus"] = readStatus
		page["versionStatus"] = status
		if a != nil {
			page["suitability"] = pyx.Get(a, "suitability")
			page["roles"] = pyx.DeepCopy(pyx.Get(a, "roles"))
		} else {
			page["suitability"] = "unknown"
			page["roles"] = pyx.L{}
		}
		page["problem"] = nil
		page["proposedAction"] = nil
		pages = append(pages, page)
	}
	groups := map[[3]string][]pyx.M{}
	for _, pAny := range pages {
		p := pAny.(pyx.M)
		annotation := pyx.GetM(p, "annotation")
		var a pyx.M
		if annotation != nil {
			a = annotation
		}
		k := Key(a)
		if k != ([3]string{}) {
			groups[k] = append(groups[k], p)
		}
	}
	conflicts := pyx.L{}
	conflictKeys := map[[3]string]bool{}
	for k, items := range groups {
		if len(items) <= 1 {
			continue
		}
		shaSet := map[string]bool{}
		for _, p := range items {
			shaSet[pyx.GetS(p, "pagePdfSha256")] = true
		}
		if len(shaSet) <= 1 {
			continue
		}
		var current []pyx.M
		for _, p := range items {
			if pyx.GetS(p, "versionStatus") == "working" {
				current = append(current, p)
			}
		}
		selected := len(current) == 1
		if selected {
			for _, p := range items {
				if pyx.GetS(p, "versionStatus") != "superseded" && !containsM(current, p) {
					selected = false
				}
			}
		}
		if !selected {
			for _, p := range items {
				p["versionStatus"] = "conflict"
			}
			conflictKeys[k] = true
			refs := pyx.L{}
			for _, p := range items {
				refs = append(refs, pyx.M{"fileId": pyx.Get(p, "fileId"), "page": pyx.Get(p, "page"), "region": nil})
			}
			conflicts = append(conflicts, pyx.M{"section": k[0], "documentCode": k[1], "sheetNumber": k[2],
				"sourceRefs": refs, "problem": "Разные редакции одного листа; рабочая версия не установлена.",
				"proposedAction": "Выбрать рабочую редакцию по реквизитам и изменениям; объёмы редакций не смешивать."})
		}
	}
	for _, pAny := range pages {
		p := pAny.(pyx.M)
		annotation := pyx.GetM(p, "annotation")
		key := Key(annotation)
		switch {
		case pyx.GetS(p, "versionStatus") == "conflict":
			p["problem"] = "Не установлена рабочая редакция листа."
			p["proposedAction"] = "Уточнить редакцию только затронутого листа."
		case pyx.GetS(p, "versionStatus") == "superseded":
			p["problem"] = "Лист заменён или отменён."
			p["proposedAction"] = "Использовать рабочую редакцию, сохранив этот лист в истории."
		case pyx.GetS(p, "suitability") == "unreadable" || pyx.GetS(p, "readStatus") == "unreadable":
			p["problem"] = "Источник не читается."
			p["proposedAction"] = "Получить читаемый лист; другие позиции продолжить."
		case annotation == nil:
			p["problem"] = "Реквизиты и назначение листа ещё не установлены."
			p["proposedAction"] = "Использовать сохранённое чтение; дополнить метаданные при обычном чтении, без отдельного автоматического вызова."
		case key == ([3]string{}) || pyx.GetS(p, "versionStatus") == "unknown":
			p["problem"] = "Идентификация или актуальность листа не подтверждена."
			p["proposedAction"] = "Проверить реквизиты и рабочую редакцию перед подтверждением объёма."
		case pyx.GetS(p, "suitability") != "full":
			p["problem"] = pyx.Get(annotation, "reason")
			p["proposedAction"] = "Использовать читаемую часть и уточнить конкретный недостающий параметр."
		}
	}
	complete := len(seed) > 0
	for _, pAny := range seed {
		p := pAny.(pyx.M)
		status := read[pyx.RefKey{FileID: pyx.GetS(p, "fileId"), Page: pyx.Num(pyx.Get(p, "page"))}]
		if status != "read" && status != "partial" && status != "unreadable" {
			complete = false
		}
	}
	listed := pyx.L{}
	seen := map[string]bool{}
	for _, entryAny := range register {
		entry, _ := entryAny.(pyx.M)
		if entry == nil {
			continue
		}
		identity := Key(entry)
		var dedupe string
		if identity != ([3]string{}) {
			dedupe = canonjson.MustCanonical(pyx.L{identity[0], identity[1], identity[2]})
		} else {
			dedupe = canonjson.MustCanonical(pyx.L{"unidentified", pyx.Get(entry, "section"), pyx.Get(entry, "documentCode"),
				pyx.Get(entry, "sheetNumber"), pyx.Get(entry, "title"), refTuple(pyx.GetL(entry, "sourceRefs"))})
		}
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		var matching []pyx.M
		for _, pAny := range pages {
			p := pAny.(pyx.M)
			if identity != ([3]string{}) && Key(pyx.GetM(p, "annotation")) == identity && pyx.GetS(p, "versionStatus") != "superseded" {
				matching = append(matching, p)
			}
		}
		status := "pending"
		if len(matching) > 0 {
			status = "present"
		} else if complete {
			status = "not_found"
		}
		foundPages := pyx.L{}
		for _, p := range matching {
			foundPages = append(foundPages, pyx.M{"fileId": pyx.Get(p, "fileId"), "page": pyx.Get(p, "page"), "region": nil})
		}
		listed = append(listed, pyx.M{"section": pyx.Get(entry, "section"), "documentCode": pyx.Get(entry, "documentCode"),
			"sheetNumber": pyx.Get(entry, "sheetNumber"), "title": pyx.Get(entry, "title"),
			"sourceRefs": pyx.DeepCopy(pyx.Get(entry, "sourceRefs")), "status": status, "foundPages": foundPages})
	}
	ar := pyx.L{}
	for _, t := range Types {
		if t == "other" {
			continue
		}
		present := false
		for _, pAny := range pages {
			p := pAny.(pyx.M)
			a := pyx.GetM(p, "annotation")
			if a != nil && pyx.GetS(a, "section") == "AR" && pyx.GetS(p, "versionStatus") != "superseded" &&
				containsStr(pyx.ToStrList(pyx.Get(a, "sheetTypes")), t) {
				present = true
			}
		}
		status := "not_found"
		if present {
			status = "present"
		}
		ar = append(ar, pyx.M{"sheetType": t, "status": status, "mandatory": false})
	}
	requirements := pyx.L{}
	seenNeeds := map[string]bool{}
	for _, needAny := range needs {
		need, _ := needAny.(pyx.M)
		if need == nil {
			continue
		}
		identity := canonjson.MustCanonical(pyx.L{pyx.Get(need, "section"), pyx.Get(need, "reason"), refTuple(pyx.GetL(need, "sourceRefs"))})
		if seenNeeds[identity] {
			continue
		}
		seenNeeds[identity] = true
		present := false
		for _, pAny := range pages {
			p := pAny.(pyx.M)
			a := pyx.GetM(p, "annotation")
			if a != nil && pyx.GetS(a, "section") == pyx.GetS(need, "section") && pyx.GetS(p, "versionStatus") != "superseded" {
				present = true
			}
		}
		status := "pending"
		if present {
			status = "present"
		} else if complete {
			status = "not_found"
		}
		requirements = append(requirements, pyx.M{"section": pyx.Get(need, "section"), "reason": pyx.Get(need, "reason"),
			"sourceRefs": pyx.DeepCopy(pyx.Get(need, "sourceRefs")), "status": status, "blocksWholeProject": false})
	}
	return pyx.M{"version": pyx.GetS(Policy, "version"), "pages": pages, "readings": pyx.DeepCopy(sheets),
		"register": pyx.DeepCopy(register), "sectionNeeds": pyx.DeepCopy(needs), "listedSheets": listed,
		"arComposition": ar, "sectionRequirements": requirements, "revisionConflicts": conflicts,
		"readingComplete": complete, "newModelCalls": 0, "quantitiesImported": false, "scaleMeasurementApproved": false}
}

func refTuple(refs pyx.L) pyx.L {
	out := pyx.L{}
	for _, r := range refs {
		if rm, ok := r.(pyx.M); ok {
			out = append(out, pyx.L{pyx.Get(rm, "fileId"), pyx.Get(rm, "page"), pyx.Get(rm, "region")})
		}
	}
	return out
}

func containsM(l []pyx.M, v pyx.M) bool {
	canon := canonjson.MustCanonical(v)
	for _, item := range l {
		if canonjson.MustCanonical(item) == canon {
			return true
		}
	}
	return false
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// RowIssues — порт row_issues (bindings — как в three_agent_questions).
func RowIssues(row pyx.M, entities []pyx.M, report pyx.M) []string {
	if report == nil {
		return []string{}
	}
	geometry := pyx.L{}
	for _, pair := range rowBindings(row) {
		if qb := pyx.GetM(row, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") == pair[0] && pyx.GetS(qb, "field") == pair[1] {
			continue
		}
		for _, e := range entities {
			if pyx.GetS(e, "id") == pair[0] {
				geometry = append(geometry, pyx.GetL(e, "sourceRefs")...)
			}
		}
	}
	own := append(pyx.L{}, pyx.GetL(row, "sourceRefs")...)
	own = append(own, pyx.GetL(row, "technologyBasis")...)
	allPages := map[pyx.RefKey]bool{}
	for _, r := range append(pyx.L{}, own...) {
		if rm, ok := r.(pyx.M); ok {
			allPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	geomPages := map[pyx.RefKey]bool{}
	for _, r := range geometry {
		if rm, ok := r.(pyx.M); ok {
			geomPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	codes := map[string]bool{}
	for _, pAny := range pyx.GetL(report, "pages") {
		p, _ := pAny.(pyx.M)
		if p == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(p, "fileId"), Page: pyx.Num(pyx.Get(p, "page"))}
		if !allPages[k] {
			continue
		}
		a := pyx.GetM(p, "annotation")
		switch {
		case pyx.GetS(p, "versionStatus") == "conflict":
			codes["source_inventory_revision_conflict"] = true
		case pyx.GetS(p, "versionStatus") == "superseded":
			codes["source_inventory_superseded"] = true
		case pyx.GetS(p, "suitability") == "unreadable" || pyx.GetS(p, "readStatus") == "unreadable":
			codes["source_inventory_unreadable"] = true
		case geomPages[k] && a != nil && (pyx.GetS(a, "section") == "quantities" || pyx.GetS(a, "section") == "estimate"):
			codes["source_inventory_control_as_measurement"] = true
		case geomPages[k] && (a == nil || pyx.GetS(p, "versionStatus") != "working" || Key(a) == ([3]string{})):
			codes["source_inventory_not_identified"] = true
		}
	}
	out := []string{}
	for c := range codes {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func rowBindings(row pyx.M) [][2]string {
	out := [][2]string{}
	for _, v := range pyx.GetL(row, "inputs") {
		vm, _ := v.(pyx.M)
		if vm != nil && pyx.GetS(vm, "valueSource") == "entity" {
			out = append(out, [2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")})
		}
	}
	chain := pyx.GetM(row, "calculationChain")
	for _, n := range pyx.GetL(chain, "nodes") {
		nm, _ := n.(pyx.M)
		if nm == nil {
			continue
		}
		for _, v := range pyx.GetL(nm, "inputs") {
			vm, _ := v.(pyx.M)
			if vm != nil && pyx.GetS(vm, "source") == "entity" {
				out = append(out, [2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")})
			}
		}
	}
	if qb := pyx.GetM(row, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") != "" {
		out = append(out, [2]string{pyx.GetS(qb, "entityId"), pyx.GetS(qb, "field")})
	}
	return out
}

// Enforce — порт enforce.
func Enforce(view pyx.M, originals []pyx.M, entities []pyx.M, report pyx.M) {
	by := map[string]pyx.M{}
	for _, r := range originals {
		by[pyx.GetS(r, "id")] = r
	}
	for _, rowAny := range pyx.GetL(view, "rows") {
		row, _ := rowAny.(pyx.M)
		if row == nil {
			continue
		}
		original := by[pyx.GetS(row, "id")]
		if original == nil {
			original = row
		}
		codes := RowIssues(original, entities, report)
		if len(codes) == 0 {
			continue
		}
		row["checks"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(row, "checks")), codes...))
		row["quantity"] = nil
		if pyx.Get(row, "programCalculatedQuantity") != nil {
			row["status"] = "preliminary"
		} else {
			row["status"] = "insufficient_data"
		}
		for _, c := range codes {
			issue := pyx.M{"rowId": pyx.Get(row, "id"), "code": c}
			dup := false
			for _, i := range pyx.GetL(view, "issues") {
				if im, ok := i.(pyx.M); ok && canonjson.MustCanonical(im) == canonjson.MustCanonical(issue) {
					dup = true
				}
			}
			if !dup {
				view["issues"] = append(pyx.GetL(view, "issues"), issue)
			}
		}
		view["status"] = "blocked_draft"
	}
}

// Attach — порт attach.
func Attach(view pyx.M, manifest pyx.M, prepared pyx.M, state pyx.M, output pyx.M) {
	if !Enabled(manifest) {
		return
	}
	seed := Preparation(manifest, prepared)
	report := Build(seed, pyx.GetL(state, "sheetInventory"), pyx.GetL(state, "sheetRegister"),
		pyx.GetL(state, "sectionNeeds"), pyx.GetL(state, "coverage"))
	view["sourceInventory"] = report
	if proof := pyx.GetM(view, "cabinetProof"); proof != nil {
		proof["sourceInventorySeed"] = seed
	}
	var originals []pyx.M
	for _, r := range append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...) {
		if rm, ok := r.(pyx.M); ok {
			originals = append(originals, rm)
		}
	}
	var entities []pyx.M
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			entities = append(entities, em)
		}
	}
	Enforce(view, originals, entities, report)
}

// Context — порт context: компактный индекс для составителя.
func Context(report pyx.M) pyx.M {
	pages := pyx.L{}
	for _, pAny := range pyx.GetL(report, "pages") {
		p, _ := pAny.(pyx.M)
		if p == nil {
			continue
		}
		a := pyx.GetM(p, "annotation")
		get := func(k string) any {
			if a == nil {
				return nil
			}
			return pyx.Get(a, k)
		}
		pages = append(pages, pyx.M{"fileId": pyx.Get(p, "fileId"), "page": pyx.Get(p, "page"),
			"section": get("section"), "documentCode": get("documentCode"), "sheetNumber": get("sheetNumber"),
			"title": get("title"), "revision": get("revision"), "versionStatus": pyx.Get(p, "versionStatus"),
			"suitability": pyx.Get(p, "suitability"), "roles": pyx.Get(p, "roles"), "problem": pyx.Get(p, "problem")})
	}
	missing := pyx.L{}
	for _, s := range pyx.GetL(report, "listedSheets") {
		if sm, ok := s.(pyx.M); ok && pyx.GetS(sm, "status") != "present" {
			missing = append(missing, pyx.DeepCopy(sm))
		}
	}
	return pyx.M{"version": pyx.GetS(Policy, "version"), "pages": pages,
		"revisionConflicts": pyx.DeepCopy(pyx.Get(report, "revisionConflicts")),
		"missingListedSheets": missing,
		"sectionRequirements": pyx.DeepCopy(pyx.Get(report, "sectionRequirements"))}
}

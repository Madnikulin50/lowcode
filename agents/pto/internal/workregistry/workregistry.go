// Порт work_registry.py: постоянные назначения работ со ссылками на источники.
// Без вывода, количеств и вызовов API.
package workregistry

import (
	"regexp"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Version — порт VERSION.
const Version = "INZH-WORK-REGISTRY-2026.11-01.1"

// Policy — порт POLICY.
var Policy = pyx.M{"version": Version, "mode": "source_obligations", "quantities": "separate", "missingWork": "retain_null_position"}

func rb(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

// Enabled — порт enabled().
func Enabled(manifest pyx.M) bool {
	pin := pyx.Get(manifest, "workRegistryPolicy")
	if pin == nil {
		return false
	}
	if canonjson.MustCanonical(pin) != canonjson.MustCanonical(Policy) {
		panic(rb("work_registry_policy_invalid"))
	}
	return true
}

var spaceRe = regexp.MustCompile(`\s+`)

func clean(value any) string {
	return strings.TrimSpace(spaceRe.ReplaceAllString(pyx.Str(value), " "))
}

var itemNumRe = regexp.MustCompile(`^\d`)
var vedomostRe = regexp.MustCompile(`(?:[Вв]едомость[^\n]{0,60}работ|[Нн]аименование\s+работ)`)

// Extract — порт extract(): копирует ТОЛЬКО колонки имён/единиц/позиций.
func Extract(prepared pyx.M) pyx.M {
	entries := pyx.L{}
	coverage := pyx.L{}
	for _, pageAny := range pyx.GetL(prepared, "pages") {
		page := pageAny.(pyx.M)
		found := 0
		for ti, tableAny := range pyx.GetL(page, "nativeTables") {
			table, _ := tableAny.(pyx.M)
			if table == nil {
				continue
			}
			cells := pyx.GetL(table, "cells")
			if len(cells) == 0 {
				continue
			}
			headerRow, ok := cells[0].(pyx.L)
			if !ok {
				continue
			}
			headers := []string{}
			for _, c := range headerRow {
				headers = append(headers, strings.ToLower(clean(c)))
			}
			names, units, items := []int{}, []int{}, []int{}
			for i, h := range headers {
				volumeish := strings.Contains(h, "объем") || strings.Contains(h, "объём") ||
					strings.Contains(h, "колич") || strings.Contains(h, "volume") || strings.Contains(h, "quantity")
				if (strings.Contains(h, "работ") || h == "work" || h == "work name") && !volumeish {
					names = append(names, i)
				}
				if strings.HasPrefix(h, "ед") || strings.HasPrefix(h, "unit") {
					units = append(units, i)
				}
				if strings.HasPrefix(h, "№") || strings.HasPrefix(h, "no.") || strings.HasPrefix(h, "item") {
					items = append(items, i)
				}
			}
			if len(names) != 1 || len(units) != 1 {
				continue
			}
			for ri, rowAny := range cells[1:] {
				row, ok := rowAny.(pyx.L)
				if !ok {
					continue
				}
				if names[0] >= len(row) || units[0] >= len(row) {
					continue
				}
				name, unit := clean(row[names[0]]), clean(row[units[0]])
				item := itoa(ri + 1)
				if len(items) > 0 && items[0] < len(row) {
					item = clean(row[items[0]])
				}
				if name == "" || unit == "" || !itemNumRe.MatchString(item) {
					continue
				}
				ref := pyx.M{"fileId": pyx.Get(page, "fileId"), "page": pyx.Get(page, "page"),
					"region": "Таблица работ, поз. " + item}
				memberPath := pyx.Get(page, "memberPath")
				if memberPath == nil {
					memberPath = ""
				}
				documentPage := pyx.Get(page, "documentPage")
				if documentPage == nil {
					documentPage = pyx.Get(page, "page")
				}
				identity := pyx.L{pyx.Get(page, "fileId"), pyx.Get(page, "originalSha256"), memberPath,
					documentPage, int64(ti), int64(ri + 1), name, unit}
				entries = append(entries, pyx.M{"id": "wr:" + canonjson.MustSha256(identity)[:32],
					"name": name, "unit": unit, "sourceItem": item, "sourceRefs": pyx.L{ref},
					"origin": "native_table", "entityIds": pyx.L{}, "objectId": "", "operationKey": ""})
				found++
			}
		}
		tableStatus := "checked"
		if pyx.Get(page, "tableExtractionError") != nil {
			tableStatus = "extraction_failed"
		} else if found == 0 && vedomostRe.MatchString(pyx.GetS(page, "nativeText")) {
			tableStatus = "needs_reader_mapping"
		}
		coverage = append(coverage, pyx.M{"fileId": pyx.Get(page, "fileId"), "page": pyx.Get(page, "page"),
			"pagePdfSha256": pyx.Get(page, "pagePdfSha256"), "nativeAssignments": int64(found),
			"tableStatus": tableStatus, "proseAndCallouts": "existing_reader"})
	}
	if len(entries) > 2000 {
		panic(rb("work_registry_capacity"))
	}
	body := pyx.M{"version": Version, "entries": entries, "coverage": coverage, "quantitiesIncluded": false}
	body["sha256"] = canonjson.MustSha256(body)
	return body
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}

// PreparedRegistry — порт prepared_registry().
func PreparedRegistry(manifest pyx.M, prepared pyx.M) pyx.M {
	if !Enabled(manifest) {
		return nil
	}
	registry := pyx.Get(prepared, "workRegistry")
	expected := Extract(prepared)
	if canonjson.MustCanonical(registry) != canonjson.MustCanonical(expected) {
		panic(rb("work_registry_preparation_mismatch"))
	}
	return registry.(pyx.M)
}

var operationKeysRe = regexp.MustCompile(`(?:^|[;\s])operationKeys?\s*=\s*([^;\s]+)`)
var objectIDRe = regexp.MustCompile(`(?:^|[;\s])objectId\s*=\s*([^;\s,]+)`)
var opValidRe = regexp.MustCompile(`^[\w:./-]+$`)

// EntriesFor — порт entries_for().
func EntriesFor(registry pyx.M, state pyx.M) pyx.L {
	entries := pyx.DeepCopyL(pyx.GetL(registry, "entries"))
	for _, e := range entries {
		em := e.(pyx.M)
		em["entityIds"] = pyx.L{pyx.Get(em, "id")}
	}
	for _, entityAny := range pyx.GetL(state, "entities") {
		entity, _ := entityAny.(pyx.M)
		if entity == nil {
			continue
		}
		kind := pyx.GetS(entity, "kind")
		if (kind != "work_scope" && kind != "technology") || len(pyx.GetL(entity, "sourceRefs")) == 0 {
			continue
		}
		note := pyx.GetS(entity, "note")
		match := operationKeysRe.FindStringSubmatch(note)
		obj := objectIDRe.FindStringSubmatch(note)
		if match == nil || obj == nil {
			continue
		}
		ops := map[string]bool{}
		for _, v := range strings.Split(match[1], ",") {
			v = strings.TrimRight(v, ".,")
			if opValidRe.MatchString(v) {
				ops[v] = true
			}
		}
		sortedOps := []string{}
		for op := range ops {
			sortedOps = append(sortedOps, op)
		}
		sort.Strings(sortedOps)
		for _, op := range sortedOps {
			entries = append(entries, pyx.M{"id": "wr:" + canonjson.MustSha256(pyx.L{pyx.Get(entity, "id"), obj[1], op})[:32],
				"name": pyx.Get(entity, "name"), "unit": pyx.Get(entity, "unit"), "sourceItem": "",
				"sourceRefs": pyx.DeepCopy(pyx.Get(entity, "sourceRefs")), "origin": "reader_operation",
				"entityIds": pyx.L{pyx.Get(entity, "id")}, "objectId": obj[1], "operationKey": op})
		}
	}
	for _, factAny := range pyx.GetL(state, "assignmentFacts") {
		fact, _ := factAny.(pyx.M)
		if fact == nil || pyx.GetS(fact, "kind") != "work" || len(pyx.GetL(fact, "sourceRefs")) == 0 || clean(pyx.Get(fact, "work")) == "" {
			continue
		}
		entries = append(entries, pyx.M{"id": "wr:" + canonjson.MustSha256(fact)[:32],
			"name": clean(pyx.Get(fact, "work")), "unit": "", "sourceItem": "",
			"sourceRefs": pyx.DeepCopy(pyx.Get(fact, "sourceRefs")), "origin": "reader_assignment",
			"entityIds": pyx.L{}, "objectId": "", "operationKey": ""})
	}
	seen := map[string]bool{}
	out := pyx.L{}
	for _, e := range entries {
		id := pyx.GetS(e.(pyx.M), "id")
		if !seen[id] {
			seen[id] = true
			out = append(out, e)
		}
	}
	return out
}

// Seed — порт seed(): производные сущности, никогда не переписанный ответ.
func Seed(state pyx.M, registry pyx.M) {
	if registry == nil {
		return
	}
	entries := EntriesFor(registry, state)
	ids := map[string]bool{}
	for _, e := range entries {
		ids[pyx.GetS(e.(pyx.M), "id")] = true
	}
	kept := pyx.L{}
	for _, e := range pyx.GetL(state, "entities") {
		if !ids[pyx.GetS(e.(pyx.M), "id")] {
			kept = append(kept, e)
		}
	}
	for _, e := range entries {
		em := e.(pyx.M)
		kept = append(kept, pyx.M{"id": pyx.Get(em, "id"), "name": pyx.Get(em, "name"), "kind": "work_scope",
			"unit": pyx.Get(em, "unit"), "values": pyx.M{}, "sourceRefs": pyx.DeepCopy(pyx.Get(em, "sourceRefs")),
			"note": "workRegistryId=" + pyx.GetS(em, "id"), "sourceName": nil})
	}
	state["entities"] = kept
}

// ContextInstructions — порт instructions из context().
var ContextInstructions = pyx.L{
	`Каждое назначение работ должно иметь явное решение. Готовые количества ведомостей не являются расчётными данными.`,
	`Проза, дефектная ведомость и выноски: сохраняй назначенные операции в assignmentFacts(kind=work) и work_scope/technology. Дефект сам по себе не назначает способ ремонта.`,
	`Для таблиц сохраняй все работы, даже если нет размеров. Многосоставное назначение разложи на операции через note: objectId=...; operationKeys=... .`,
	`Составитель: включи id назначения wr:... в entityIds каждой соответствующей строки. Для reader_operation дополнительно должны совпасть operationKey и объект либо исходная entityId.`,
	`Одна работа может иметь несколько строк. Явный повтор связывай с теми же строками, сохранив все источники; совпадение слов не доказывает повтор.`,
	`При нехватке объёма сохрани работу без количества; не исключай её. Материал не заменяет работу.`,
	`Исключение: unknowns с objectId=id назначения, decisionKey=registry.exclude:<id>, kind=technical, effect=information, cause=source_excluded или not_relevant, reason=предметное обоснование и checkedSourceRefs. Не используй исключение для отсутствующего расчёта.`}

// Context — порт context().
func Context(registry pyx.M, state pyx.M) pyx.M {
	return pyx.M{"version": Version, "entries": EntriesFor(registry, state), "instructions": ContextInstructions}
}

// Audit — порт audit().
func Audit(registry pyx.M, state pyx.M, output pyx.M, completed bool) pyx.M {
	workRows := pyx.GetL(output, "rows")
	decisions := pyx.GetL(output, "unknowns")
	checks := pyx.L{}
	recovered := pyx.L{}
	covered := 0
	missing := 0
	for _, eAny := range EntriesFor(registry, state) {
		e := eAny.(pyx.M)
		linked := func(row pyx.M) bool {
			ids := pyx.ToStrList(pyx.Get(row, "entityIds"))
			direct := containsStr(ids, pyx.GetS(e, "id"))
			if pyx.GetS(e, "origin") == "reader_operation" {
				if pyx.GetS(row, "operationKey") != pyx.GetS(e, "operationKey") {
					return false
				}
				if direct || pyx.GetS(row, "objectId") == pyx.GetS(e, "objectId") {
					return true
				}
				for _, id := range ids {
					if containsStr(pyx.ToStrList(pyx.Get(e, "entityIds")), id) {
						return true
					}
				}
				return false
			}
			return direct
		}
		rows := []pyx.M{}
		for _, rAny := range workRows {
			if rm, ok := rAny.(pyx.M); ok && linked(rm) {
				rows = append(rows, rm)
			}
		}
		ePages := map[pyx.RefKey]bool{}
		for _, s := range pyx.GetL(e, "sourceRefs") {
			if sm, ok := s.(pyx.M); ok {
				ePages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
			}
		}
		exclusions := []pyx.M{}
		for _, qAny := range decisions {
			q, ok := qAny.(pyx.M)
			if !ok {
				continue
			}
			if pyx.GetS(q, "objectId") != pyx.GetS(e, "id") || pyx.GetS(q, "decisionKey") != "registry.exclude:"+pyx.GetS(e, "id") ||
				pyx.GetS(q, "kind") != "technical" || pyx.GetS(q, "effect") != "information" ||
				(pyx.GetS(q, "cause") != "source_excluded" && pyx.GetS(q, "cause") != "not_relevant") ||
				clean(pyx.Get(q, "reason")) == "" || len(pyx.GetL(q, "checkedSourceRefs")) == 0 || len(pyx.GetL(q, "rowIds")) > 0 {
				continue
			}
			hit := false
			for _, r := range pyx.GetL(q, "checkedSourceRefs") {
				if rm, ok := r.(pyx.M); ok && ePages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					hit = true
				}
			}
			if hit {
				exclusions = append(exclusions, q)
			}
		}
		status := "missing"
		if len(rows) > 0 && len(exclusions) > 0 || len(exclusions) > 1 {
			status = "conflict"
		} else if len(rows) > 0 {
			status = "covered"
		} else if len(exclusions) > 0 {
			status = "excluded"
		} else if !completed {
			status = "awaiting_composition"
		}
		reason := ""
		if len(exclusions) > 0 {
			reason = pyx.GetS(exclusions[0], "reason")
		}
		problem := ""
		if status == "missing" || status == "awaiting_composition" {
			problem = "Назначенная работа ещё не связана со строками ВОР."
		} else if status == "conflict" {
			problem = "Противоречивое решение по составу работ."
		}
		rowIDs := pyx.L{}
		for _, r := range rows {
			rowIDs = append(rowIDs, pyx.Get(r, "id"))
		}
		check := pyx.DeepCopyM(e)
		check["status"] = status
		check["rowIds"] = rowIDs
		check["reason"] = reason
		check["problem"] = problem
		check["proposedAction"] = "Внутри системы установить связи и расчётное основание; сохранить позицию без объёма."
		check["requiresEngineerResponse"] = false
		check["blocksContinuation"] = false
		checks = append(checks, check)
		if status == "covered" {
			covered++
		}
		if status == "missing" || status == "conflict" {
			missing++
		}
		if status == "missing" || status == "awaiting_composition" || status == "conflict" {
			recovered = append(recovered, pyx.M{"id": "registry-position:" + pyx.GetS(e, "id"),
				"name": pyx.Get(e, "name"), "kind": "work", "unit": pyx.Get(e, "unit"),
				"quantity": nil, "programCalculatedQuantity": nil, "status": "insufficient_data",
				"quantityBasis": "unconfirmed", "formula": "", "sourceRefs": pyx.DeepCopy(pyx.Get(e, "sourceRefs")),
				"objectId": pyx.Get(e, "objectId"), "operationKey": pyx.Get(e, "operationKey"),
				"entityIds": pyx.DeepCopy(pyx.Get(e, "entityIds")), "checks": pyx.L{},
				"pendingQuestionIds": pyx.L{}, "inputDetails": pyx.L{},
				"note": "Работа сохранена реестром назначений. Объём и связь с расчётом требуют внутренней проверки.",
				"scopeRecovery": pyx.M{"version": Version, "entryId": pyx.Get(e, "id"), "issueOwner": "internal",
					"requiresEngineerResponse": false, "blocksContinuation": false}})
		}
	}
	tablesChecked := true
	for _, c := range pyx.GetL(registry, "coverage") {
		if pyx.GetS(c.(pyx.M), "tableStatus") != "checked" {
			tablesChecked = false
		}
	}
	allCovered := true
	for _, c := range checks {
		st := pyx.GetS(c.(pyx.M), "status")
		if st != "covered" && st != "excluded" {
			allCovered = false
		}
	}
	body := pyx.M{"version": Version, "sourceRegistrySha256": pyx.Get(registry, "sha256"),
		"checks": checks, "recoveredRows": recovered, "checkedOperations": int64(len(checks)),
		"coveredOperations": int64(covered), "missingOperations": int64(missing),
		"compositionCompleted": completed,
		"complete":             completed && allCovered && tablesChecked,
		"controls":             pyx.L{}, "newModelCalls": int64(0), "quantitiesChanged": false,
		"requiresEngineerResponse": false, "blocksContinuation": false}
	body["sha256"] = canonjson.MustSha256(body)
	return body
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// Attach — порт attach().
func Attach(view pyx.M, registry pyx.M, state pyx.M, output pyx.M, completed bool) {
	if registry == nil {
		return
	}
	report := Audit(registry, state, output, completed)
	view["workRegistry"] = report
	pyx.GetM(view, "cabinetProof")["workRegistry"] = pyx.DeepCopy(registry)
	if completed && !pyx.GetB(report, "complete") {
		view["status"] = "blocked_draft"
		exists := false
		for _, i := range pyx.GetL(view, "issues") {
			if pyx.GetS(i.(pyx.M), "code") == "work_registry_incomplete" {
				exists = true
			}
		}
		if !exists {
			view["issues"] = append(pyx.GetL(view, "issues"), pyx.M{"rowId": nil, "code": "work_registry_incomplete"})
		}
	}
}

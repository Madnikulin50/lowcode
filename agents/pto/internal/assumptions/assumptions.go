// Package assumptions — порт draft_assumptions.py: версионированные черновые
// количества с явными допущениями. Факты и подтверждённые строки неизменны.
package assumptions

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/completion"

	"math/big"
	"regexp"
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// Policy — порт POLICY.
var Policy = pyx.M{"version": "INZH-DRAFT-ASSUMPTIONS-2026.11-01.1", "enabled": true}

var valueRe = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$`)

// Enabled — порт enabled.
func Enabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "draftAssumptionsPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(Policy) {
		panic(contracts.NewBlock("draft_assumptions_policy_invalid"))
	}
	return true
}

// errValue — порт ValueError.
type errValue struct{ code string }

func (e *errValue) Error() string { return e.code }

func ev(code string) *errValue { return &errValue{code: code} }

// Finite — порт finite: точное десятичное представление рационала
// (знаменатель только 2^a·5^b, ≤218 знаков после точки).
func Finite(v *big.Rat) (string, error) {
	d := new(big.Int).Set(v.Denom())
	two, five := big.NewInt(2), big.NewInt(5)
	a, b := 0, 0
	rem := new(big.Int)
	for {
		rem.Mod(d, two)
		if rem.Sign() != 0 {
			break
		}
		d.Quo(d, two)
		a++
	}
	for {
		rem.Mod(d, five)
		if rem.Sign() != 0 {
			break
		}
		d.Quo(d, five)
		b++
	}
	digits := a
	if b > a {
		digits = b
	}
	if d.Cmp(big.NewInt(1)) != 0 || digits > 218 {
		return "", ev("non_finite_decimal")
	}
	num := new(big.Int).Set(v.Num())
	abs := new(big.Int).Abs(new(big.Int).Set(num))
	if digits > 0 {
		mul := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
		abs.Mul(abs, mul)
		abs.Quo(abs, v.Denom())
	}
	s := abs.String()
	if digits > 0 {
		for len(s) <= digits {
			s = "0" + s
		}
		intPart, fracPart := s[:len(s)-digits], s[len(s)-digits:]
		fracPart = stringsRightTrim(fracPart, "0")
		if fracPart != "" {
			s = intPart + "." + fracPart
		} else {
			s = intPart
		}
	}
	if num.Sign() < 0 {
		s = "-" + s
	}
	if len(s) > 220 {
		return "", ev("numeric_precision_limit")
	}
	return s, nil
}

func stringsTrimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func stringsRightTrim(s, cut string) string {
	for len(s) > 0 && stringsHasSuffix(s, cut) {
		s = s[:len(s)-len(cut)]
	}
	return s
}

func stringsHasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// calcExact — порт _calc через formula_research.evaluate (все единицы '1').
func calcExact(expression string, values map[string]string) (*big.Rat, error) {
	return rules.FractionEval(expression, values)
}

// ratOf — точный рационал из десятичной строки.
func ratOf(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(ev("invalid_decimal"))
	}
	return r
}

// Build — порт build: чистая арифметика по явным допущениям.
func Build(manifest pyx.M, originals []pyx.M, entities []pyx.M, pages pyx.L, proposals pyx.L, numeric pyx.M, inv pyx.M) pyx.M {
	bundle, _ := formula.Registry(manifest)
	known := map[pyx.RefKey]bool{}
	for _, p := range pages {
		if pm, ok := p.(pyx.M); ok {
			known[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
		}
	}
	by := map[string]pyx.M{}
	for _, r := range originals {
		by[pyx.GetS(r, "id")] = r
	}
	facts := map[string]pyx.M{}
	for _, e := range entities {
		facts[pyx.GetS(e, "id")] = e
	}
	templates := map[string]pyx.M{}
	if bundle != nil {
		for _, t := range pyx.GetL(bundle, "entries") {
			tm := t.(pyx.M)
			templates[pyx.GetS(tm, "id")] = tm
		}
	}
	accepted := pyx.L{}
	rejected := pyx.L{}
	targets := map[[3]string]pyx.M{}
	seen := map[string]bool{}
	for _, aAny := range proposals {
		a, _ := aAny.(pyx.M)
		rejectID := ""
		if a != nil {
			rejectID = pyx.GetS(a, "id")
		}
		if err := acceptAssumption(manifest, a, known, by, facts, templates, seen, targets); err != nil {
			rejected = append(rejected, pyx.M{"id": rejectID, "reason": err.Error()})
			continue
		}
		seen[pyx.GetS(a, "id")] = true
		accepted = append(accepted, pyx.DeepCopy(a))
	}
	rows := pyx.L{}
	for _, row := range originals {
		ids := []string{}
		for _, aAny := range accepted {
			a := aAny.(pyx.M)
			for _, t := range pyx.GetL(a, "targets") {
				if pyx.GetS(t.(pyx.M), "rowId") == pyx.GetS(row, "id") {
					ids = append(ids, pyx.GetS(a, "id"))
				}
			}
		}
		if len(ids) == 0 {
			continue
		}
		entry := buildRow(manifest, bundle, row, entities, facts, templates, targets, ids, accepted, known, numeric, inv)
		rows = append(rows, entry)
	}
	return pyx.M{"version": pyx.GetS(Policy, "version"), "proposals": pyx.DeepCopy(proposals),
		"accepted": accepted, "rejected": rejected, "rows": rows, "newModelCalls": 0}
}

func acceptAssumption(manifest pyx.M, a pyx.M, known map[pyx.RefKey]bool, by map[string]pyx.M, facts map[string]pyx.M, templates map[string]pyx.M, seen map[string]bool, targets map[[3]string]pyx.M) error {
	if a == nil {
		return ev("assumption_invalid")
	}
	required := []string{"id", "parameter", "value", "unit", "rationale", "sourceRefs", "targets"}
	for _, k := range required {
		if !pyx.Has(a, k) {
			return ev("assumption_invalid")
		}
	}
	if len(a) != len(required) {
		return ev("assumption_invalid")
	}
	for _, k := range []string{"id", "parameter", "unit", "rationale"} {
		s, ok := a[k].(string)
		if !ok || stringsTrimSpace(s) == "" || len(s) > 1500 {
			return ev("assumption_invalid")
		}
	}
	if seen[pyx.GetS(a, "id")] {
		return ev("assumption_invalid")
	}
	value, ok := a["value"].(string)
	if !ok || len(value) > 100 || !valueRe.MatchString(value) {
		return ev("assumption_invalid")
	}
	refs, ok := a["sourceRefs"].([]any)
	if !ok || len(refs) < 1 || len(refs) > 30 {
		return ev("assumption_invalid")
	}
	for _, r := range refs {
		rm, ok := r.(pyx.M)
		if !ok || !known[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
			return ev("assumption_invalid")
		}
	}
	tList, ok := a["targets"].([]any)
	if !ok || len(tList) < 1 || len(tList) > 1000 {
		return ev("assumption_invalid")
	}
	local := [][3]string{}
	for _, tAny := range tList {
		t, ok := tAny.(pyx.M)
		if !ok {
			return ev("assumption_target_invalid")
		}
		if len(t) != 3 || !pyx.Has(t, "rowId") || !pyx.Has(t, "variable") || !pyx.Has(t, "nodeId") {
			return ev("assumption_target_invalid")
		}
		row := by[pyx.GetS(t, "rowId")]
		if row == nil {
			return ev("assumption_target_missing")
		}
		var node pyx.M
		var inp pyx.M
		var template pyx.M
		var outUnit string
		if pyx.Get(t, "nodeId") != nil {
			nodeID := pyx.GetS(t, "nodeId")
			chain := pyx.GetM(row, "calculationChain")
			for _, n := range pyx.GetL(chain, "nodes") {
				nm := n.(pyx.M)
				if pyx.GetS(nm, "id") == nodeID {
					node = nm
				}
			}
			if node == nil {
				return ev("assumption_target_missing")
			}
			for _, i := range pyx.GetL(node, "inputs") {
				im := i.(pyx.M)
				if pyx.GetS(im, "parameter") == pyx.GetS(t, "variable") {
					inp = im
				}
			}
			template = templates[pyx.GetS(node, "templateId")]
			outUnit = pyx.GetS(node, "unit")
		} else {
			if pyx.Get(row, "calculationChain") != nil {
				return ev("assumption_target_invalid")
			}
			for _, i := range pyx.GetL(row, "inputs") {
				im := i.(pyx.M)
				if pyx.GetS(im, "variable") == pyx.GetS(t, "variable") {
					inp = im
				}
			}
			choice := pyx.GetM(row, "operationChoice")
			template = templates[pyx.GetS(choice, "method")]
			outUnit = pyx.GetS(row, "unit")
		}
		if inp == nil {
			return ev("assumption_target_missing")
		}
		source := pyx.GetS(inp, "source")
		if source == "" {
			source = pyx.GetS(inp, "valueSource")
		}
		if source != "unknown" {
			return ev("assumption_cannot_replace_source")
		}
		if completion.Enabled(manifest) {
			if objectFact := facts[pyx.GetS(row, "objectId")]; objectFact != nil &&
				pyx.Get(pyx.GetM(objectFact, "values"), pyx.GetS(t, "variable")) != nil {
				return ev("assumption_cannot_replace_source")
			}
		}
		if fact := facts[pyx.GetS(inp, "entityId")]; fact != nil && pyx.Get(pyx.GetM(fact, "values"), pyx.GetS(inp, "field")) != nil {
			return ev("assumption_cannot_replace_source")
		}
		var p pyx.M
		if template != nil {
			for _, pp := range pyx.GetL(template, "parameters") {
				pm := pp.(pyx.M)
				if pyx.GetS(pm, "id") == pyx.GetS(t, "variable") {
					p = pm
				}
			}
		}
		expected := ""
		if p != nil {
			if pyx.GetS(p, "unit") == "$quantity" {
				expected = outUnit
			} else {
				expected = pyx.GetS(p, "unit")
			}
		}
		if p == nil || formula.Unit(pyx.Get(a, "unit")) != formula.Unit(expected) {
			return ev("assumption_unit_mismatch")
		}
		v := ratOf(value)
		lo := ratOf(pyx.GetS(p, "minimum"))
		if v.Cmp(lo) < 0 || (pyx.GetB(p, "exclusiveMinimum") && v.Cmp(lo) == 0) ||
			(pyx.Get(p, "maximum") != nil && v.Cmp(ratOf(pyx.GetS(p, "maximum"))) > 0) {
			return ev("assumption_range")
		}
		key := [3]string{pyx.GetS(t, "rowId"), pyx.Str(pyx.Get(t, "nodeId")), pyx.GetS(t, "variable")}
		if _, dup := targets[key]; dup {
			return ev("assumption_target_duplicate")
		}
		dupLocal := false
		for _, lk := range local {
			if lk == key {
				dupLocal = true
			}
		}
		if dupLocal {
			return ev("assumption_target_duplicate")
		}
		local = append(local, key)
	}
	for _, key := range local {
		targets[key] = a
	}
	return nil
}

func buildRow(manifest pyx.M, bundle pyx.M, row pyx.M, entities []pyx.M, facts map[string]pyx.M, templates map[string]pyx.M, targets map[[3]string]pyx.M, ids []string, accepted pyx.L, known map[pyx.RefKey]bool, numeric pyx.M, inv pyx.M) pyx.M {
	rowID := pyx.GetS(row, "id")
	steps := pyx.L{}
	inputs := pyx.L{}
	active := map[string]bool{}
	done := map[string]string{}
	errorCode := ""
	quantity := any(nil)

	fail := func(code string) {
		errorCode = code
		quantity = nil
	}

	var run func(node pyx.M) string
	run = func(node pyx.M) string {
		id := pyx.GetS(node, "id")
		if v, ok := done[id]; ok {
			return v
		}
		if active[id] || len(active) > 32 {
			panic(ev("assumption_chain_invalid"))
		}
		active[id] = true
		t := templates[pyx.GetS(node, "templateId")]
		u := formula.Unit(pyx.Get(node, "unit"))
		if t == nil || (pyx.GetS(t, "outputUnit") != "$quantity" && pyx.GetS(t, "outputUnit") != u) {
			panic(ev("assumption_template_invalid"))
		}
		if pyx.GetS(t, "id") == "PROCUREMENT-RESERVE" || hasReserveExtension(bundle, pyx.GetS(t, "id")) {
			panic(ev("assumption_reserve_requires_verified_basis"))
		}
		var gotParams, wantParams []string
		for _, i := range pyx.GetL(node, "inputs") {
			gotParams = append(gotParams, pyx.GetS(i.(pyx.M), "parameter"))
		}
		for _, p := range pyx.GetL(t, "parameters") {
			wantParams = append(wantParams, pyx.GetS(p.(pyx.M), "id"))
		}
		sort.Strings(gotParams)
		sort.Strings(wantParams)
		if canonjson.MustCanonical(gotParams) != canonjson.MustCanonical(wantParams) {
			panic(ev("assumption_template_inputs"))
		}
		args := map[string]string{}
		for _, pAny := range pyx.GetL(t, "parameters") {
			p := pAny.(pyx.M)
			var i pyx.M
			for _, ii := range pyx.GetL(node, "inputs") {
				im := ii.(pyx.M)
				if pyx.GetS(im, "parameter") == pyx.GetS(p, "id") {
					i = im
				}
			}
			expected := u
			if pyx.GetS(p, "unit") != "$quantity" {
				expected = pyx.GetS(p, "unit")
			}
			nodeKey := pyx.GetS(node, "id")
			if nodeKey == "__single" {
				nodeKey = ""
			}
			key := [3]string{rowID, nodeKey, pyx.GetS(p, "id")}
			a := targets[key]
			origin := "source"
			refs := pyx.L{}
			var value string
			switch {
			case a != nil:
				value = pyx.GetS(a, "value")
				origin = "assumption"
				refs = pyx.DeepCopyL(pyx.GetL(a, "sourceRefs"))
			case pyx.GetS(i, "source") == "node":
				var parent pyx.M
				for _, n := range pyx.GetL(pyx.GetM(row, "calculationChain"), "nodes") {
					nm := n.(pyx.M)
					if pyx.GetS(nm, "id") == pyx.GetS(i, "nodeId") {
						parent = nm
					}
				}
				if parent == nil || formula.Unit(pyx.Get(parent, "unit")) != formula.Unit(expected) {
					panic(ev("assumption_node_unit"))
				}
				value = run(parent)
				origin = "node"
			case pyx.GetS(i, "source") == "entity":
				e := facts[pyx.GetS(i, "entityId")]
				if !containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), pyx.GetS(i, "entityId")) {
					panic(ev("assumption_source_unbound"))
				}
				if numeric != nil {
					allowed := false
					for _, c := range pyx.GetL(numeric, "checks") {
						cm := c.(pyx.M)
						if pyx.GetS(cm, "entityId") == pyx.GetS(i, "entityId") && pyx.GetS(cm, "field") == pyx.GetS(i, "field") && pyx.GetB(cm, "quantityInputAllowed") {
							allowed = true
						}
					}
					if !allowed {
						panic(ev("assumption_source_requires_review"))
					}
				}
				v, err := vor.SourceValue(e, pyx.GetS(i, "field"), known)
				if err != nil {
					panic(err)
				}
				value = v
				refs = pyx.DeepCopyL(pyx.GetL(e, "sourceRefs"))
				actual := formula.Unit(vor.ParameterUnit(e, pyx.GetS(i, "field")))
				conv := map[string][3]string{"mm_to_m": {"mm", "m", "1000"}, "cm_to_m": {"cm", "m", "100"}, "l_to_m3": {"l", "m3", "1000"}}[pyx.GetS(i, "conversion")]
				if pyx.GetS(i, "conversion") != "none" && conv != ([3]string{}) {
					if actual != conv[0] || expected != conv[1] {
						panic(ev("assumption_source_unit"))
					}
					f, err := Finite(new(big.Rat).Quo(ratOf(value), ratOf(conv[2])))
					if err != nil {
						panic(err)
					}
					value = f
				} else if actual != formula.Unit(expected) {
					panic(ev("assumption_source_unit"))
				}
			default:
				panic(ev("assumption_parameter_missing"))
			}
			v := ratOf(value)
			lo := ratOf(pyx.GetS(p, "minimum"))
			if v.Cmp(lo) < 0 || (pyx.GetB(p, "exclusiveMinimum") && v.Cmp(lo) == 0) ||
				(pyx.Get(p, "maximum") != nil && v.Cmp(ratOf(pyx.GetS(p, "maximum"))) > 0) {
				panic(ev("assumption_range"))
			}
			args[pyx.GetS(p, "id")] = value
			var inputNodeID any
			if pyx.GetS(node, "id") != "__single" {
				inputNodeID = pyx.Get(node, "id")
			}
			inputs = append(inputs, pyx.M{"nodeId": inputNodeID, "variable": pyx.Get(p, "id"),
				"value": value, "unit": expected, "origin": origin,
				"assumptionId": pyx.Get(a, "id"), "sourceRefs": refs})
		}
		result, err := calcExact(pyx.GetS(t, "expression"), args)
		if err != nil {
			panic(ev("assumption_formula_invalid"))
		}
		resultStr, err := Finite(result)
		if err != nil {
			panic(err)
		}
		if result.Sign() < 0 {
			panic(ev("negative_quantity"))
		}
		var stepNodeID any
		if pyx.GetS(node, "id") != "__single" {
			stepNodeID = pyx.Get(node, "id")
		}
		steps = append(steps, pyx.M{"nodeId": stepNodeID, "templateId": pyx.Get(t, "id"),
			"formula": pyx.Get(t, "expression"), "quantity": resultStr, "unit": u})
		delete(active, id)
		done[id] = resultStr
		return resultStr
	}

	func() {
		defer func() {
			if r := recover(); r != nil {
				switch e := r.(type) {
				case *errValue:
					fail(e.code)
				case *contracts.RuleBlock:
					fail(e.Code)
				default:
					fail("assumption_error")
				}
			}
		}()
		if codes := inventory.RowIssues(row, entities, inv); len(codes) > 0 {
			panic(ev(codes[0]))
		}
		var op pyx.M
		if bundle != nil {
			for _, o := range pyx.GetL(bundle, "operations") {
				om := o.(pyx.M)
				if pyx.GetS(om, "id") == pyx.GetS(pyx.GetM(row, "operationChoice"), "id") {
					op = om
				}
			}
		}
		choice := pyx.GetM(row, "operationChoice")
		methodOK := false
		if op != nil {
			for _, t := range pyx.GetL(op, "templateIds") {
				if pyx.Str(t) == pyx.GetS(choice, "method") {
					methodOK = true
				}
			}
		}
		kindOK := false
		unitOK := false
		if op != nil {
			for _, k := range pyx.GetL(op, "kinds") {
				if pyx.Str(k) == pyx.GetS(row, "kind") {
					kindOK = true
				}
			}
			for _, u := range pyx.GetL(op, "units") {
				if pyx.Str(u) == formula.Unit(pyx.Get(row, "unit")) {
					unitOK = true
				}
			}
		}
		if op == nil || !methodOK || !kindOK || !unitOK {
			panic(ev("operation_template_mismatch"))
		}
		if len(vor.ScopeIssues(row, pyx.GetS(row, "kind"))) > 0 || len(vor.ParameterIssues(row, toAnyListM(entities))) > 0 {
			panic(ev("assumption_scope_requires_review"))
		}
		if pyx.GetB(row, "forbiddenForHeritage") || pyx.GetB(row, "coveredByNorm") {
			panic(ev("assumption_operation_restricted"))
		}
		var node pyx.M
		if chain := pyx.GetM(row, "calculationChain"); chain != nil {
			if _, err := formula.ChainStructure(manifest, row); err != nil {
				panic(err)
			}
			outputNodeID := pyx.GetS(chain, "outputNodeId")
			for _, n := range pyx.GetL(chain, "nodes") {
				nm := n.(pyx.M)
				if pyx.GetS(nm, "id") == outputNodeID {
					node = nm
				}
			}
		} else {
			chainInputs := pyx.L{}
			for _, i := range pyx.GetL(row, "inputs") {
				im := i.(pyx.M)
				chainInputs = append(chainInputs, pyx.M{"parameter": pyx.Get(im, "variable"),
					"source": pyx.Get(im, "valueSource"), "entityId": pyx.Get(im, "entityId"),
					"field": pyx.Get(im, "field"), "conversion": "none"})
			}
			node = pyx.M{"id": "__single", "nodeId": nil, "templateId": pyx.Get(choice, "method"),
				"unit": pyx.Get(row, "unit"), "inputs": chainInputs}
		}
		quantity = run(node)
	}()
	status := "insufficient_data"
	if quantity != nil {
		status = "assumed"
	}
	assumptions := pyx.L{}
	for _, aAny := range accepted {
		a := aAny.(pyx.M)
		for _, id := range ids {
			if pyx.GetS(a, "id") == id {
				assumptions = append(assumptions, pyx.DeepCopy(a))
			}
		}
	}
	return pyx.M{"rowId": pyx.Get(row, "id"), "status": status, "quantity": quantity,
		"unit": pyx.Get(row, "unit"), "assumptionIds": toAnyList(ids), "assumptions": assumptions,
		"inputs": inputs, "steps": steps, "reason": errorCode}
}

func hasReserveExtension(bundle pyx.M, templateID string) bool {
	for _, e := range pyx.GetL(bundle, "extensions") {
		em := e.(pyx.M)
		if pyx.GetS(em, "templateId") == templateID && pyx.GetS(pyx.GetM(em, "definition"), "purpose") == "reserve" {
			return true
		}
	}
	return false
}

func toAnyListM(in []pyx.M) pyx.L {
	out := make(pyx.L, len(in))
	for i, m := range in {
		out[i] = m
	}
	return out
}

func containsStrL(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func toAnyList(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// Attach — порт attach.
func Attach(view pyx.M, manifest pyx.M, output pyx.M, state pyx.M, pages pyx.L, inv pyx.M) {
	if !Enabled(manifest) {
		return
	}
	originals := []pyx.M{}
	for _, group := range []string{"rows", "materials"} {
		for _, r := range pyx.GetL(output, group) {
			if rm, ok := r.(pyx.M); ok {
				entry := pyx.DeepCopyM(rm)
				if group == "rows" {
					entry["kind"] = "work"
				} else {
					entry["kind"] = "material"
				}
				originals = append(originals, entry)
			}
		}
	}
	var numeric pyx.M
	if n := pyx.Get(state, "numericSourceReview"); n != nil {
		numeric = n.(pyx.M)
	}
	var entities []pyx.M
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			entities = append(entities, em)
		}
	}
	report := Build(manifest, originals, entities, pages, pyx.GetL(output, "assumptions"), numeric, inv)
	if completion.Enabled(manifest) {
		view["calculationCompletionPolicy"] = pyx.DeepCopy(completion.Policy)
	}
	view["draftAssumptions"] = report
	by := map[string]pyx.M{}
	for _, r := range pyx.GetL(report, "rows") {
		rm := r.(pyx.M)
		by[pyx.GetS(rm, "rowId")] = rm
	}
	for _, rowAny := range pyx.GetL(view, "rows") {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		if calc, ok := by[pyx.GetS(row, "id")]; ok {
			row["draftCalculation"] = pyx.DeepCopy(calc)
		}
	}
}

// MergeProposals — порт merge_proposals.
func MergeProposals(previous pyx.L, fresh pyx.L, removed map[string]bool, allowed map[string]bool) pyx.L {
	combined := map[string]pyx.M{}
	order := []string{}
	for _, aAny := range previous {
		a, ok := aAny.(pyx.M)
		if !ok {
			continue
		}
		value := pyx.DeepCopyM(a)
		kept := pyx.L{}
		for _, t := range pyx.GetL(value, "targets") {
			tm := t.(pyx.M)
			if !removed[pyx.GetS(tm, "rowId")] {
				kept = append(kept, t)
			}
		}
		value["targets"] = kept
		if len(kept) > 0 {
			id := pyx.GetS(value, "id")
			combined[id] = value
			order = append(order, id)
		}
	}
	for _, aAny := range fresh {
		a := aAny.(pyx.M)
		for _, t := range pyx.GetL(a, "targets") {
			if !allowed[pyx.GetS(t.(pyx.M), "rowId")] {
				panic(contracts.NewBlock("assumption_continuation_scope"))
			}
		}
		id := pyx.GetS(a, "id")
		old, exists := combined[id]
		if exists {
			oldStrip := pyx.DeepCopyM(old)
			newStrip := pyx.DeepCopyM(a)
			delete(oldStrip, "targets")
			delete(newStrip, "targets")
			if canonjson.MustCanonical(oldStrip) != canonjson.MustCanonical(newStrip) {
				panic(contracts.NewBlock("assumption_shared_parameter_changed"))
			}
			old["targets"] = append(pyx.GetL(old, "targets"), pyx.DeepCopyL(pyx.GetL(a, "targets"))...)
		} else {
			combined[id] = pyx.DeepCopyM(a)
			order = append(order, id)
		}
	}
	out := pyx.L{}
	for _, id := range order {
		out = append(out, combined[id])
	}
	return out
}

var _ = rules.NewCtx

// Schema — порт draft_assumptions.schema: assumptions в outputs composer-ответа.
func Schema(base pyx.M) pyx.M {
	s := pyx.DeepCopyM(base)
	text := pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)}
	target := pyx.M{"type": "object", "additionalProperties": false, "properties": pyx.M{
		"rowId":    pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)},
		"variable": pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)},
		"nodeId":   pyx.M{"type": []any{"string", "null"}},
	}, "required": pyx.L{"rowId", "variable", "nodeId"}}
	item := pyx.M{"type": "object", "additionalProperties": false, "properties": pyx.M{
		"id":        text,
		"parameter": text,
		"value":     pyx.M{"type": "string", "pattern": `^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$`, "maxLength": int64(100)},
		"unit":      text,
		"rationale": text,
		"sourceRefs": pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(30),
			"items": pyx.M{"$ref": "#/$defs/sourceRef"}},
		"targets": pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(1000), "items": target},
	}, "required": pyx.L{"id", "parameter", "value", "unit", "rationale", "sourceRefs", "targets"}}
	defs := pyx.GetM(s, "$defs")
	composerResponse := pyx.GetM(defs, "composerResponse")
	out := pyx.GetM(composerResponse, "properties")
	outputsObj := pyx.GetM(out, "outputs")
	outputs := pyx.GetM(outputsObj, "properties")
	outputs["assumptions"] = pyx.M{"type": "array", "maxItems": int64(200), "items": item}
	outputsObj["required"] = append(append(pyx.L{}, pyx.GetL(outputsObj, "required")...), "assumptions")
	return s
}

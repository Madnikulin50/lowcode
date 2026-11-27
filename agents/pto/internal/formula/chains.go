package formula

import (
	"regexp"
	"math/big"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
)

// ChainsPolicy — порт calculation_chains.POLICY.
var ChainsPolicy = pyx.M{"version": "INZH-CALCULATION-CHAINS-2026.10-28.1", "enabled": true,
	"rounding": "exact_finite_decimal", "maxNodes": int64(32)}

// Conversions — порт CONVERSIONS: conversion → (from,to,factor).
var Conversions = map[string][3]string{
	"none":     {"", "", ""},
	"mm_to_m":  {"mm", "m", "1000"},
	"cm_to_m":  {"cm", "m", "100"},
	"l_to_m3":  {"l", "m3", "1000"},
}

var nodeIDRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,39}$`)
var identRe = regexp.MustCompile(`\b[A-Za-z_][A-Za-z_0-9]*\b`)

// ChainsEnabled — порт calculation_chains.enabled.
func ChainsEnabled(m pyx.M) bool {
	p := pyx.Get(m, "calculationChainsPolicy")
	if p == nil {
		return false
	}
	b, err := Registry(m)
	if err != nil {
		panic(err)
	}
	if !canonEqual(p, ChainsPolicy) || pyx.Get(m, "formulaInputsPolicy") == nil || b == nil {
		panic(rb("calculation_chain_policy_invalid"))
	}
	return true
}

func canonEqual(a, b any) bool {
	return canonjson.MustCanonical(a) == canonjson.MustCanonical(b)
}

func chainFail(code string) error {
	return rb("calculation_chain_" + code)
}

type chainStructure struct {
	bundle    pyx.M
	by        map[string]pyx.M
	templates map[string]pyx.M
	order     []string
}

// ChainStructure — порт calculation_chains.structure.
func ChainStructure(m pyx.M, row pyx.M) (*chainStructure, error) {
	if !ChainsEnabled(m) {
		return nil, chainFail("policy_invalid")
	}
	c, ok := pyx.Get(row, "calculationChain").(pyx.M)
	if !ok || !sameKeySet(c, []string{"outputNodeId", "nodes"}) {
		return nil, chainFail("invalid")
	}
	nodes := pyx.GetL(c, "nodes")
	if len(nodes) < 1 || len(nodes) > 32 {
		return nil, chainFail("invalid")
	}
	b, err := Registry(m)
	if err != nil {
		return nil, err
	}
	templates := map[string]pyx.M{}
	for _, t := range pyx.GetL(b, "entries") {
		tm, _ := t.(pyx.M)
		if tm != nil {
			templates[pyx.GetS(tm, "id")] = tm
		}
	}
	by := map[string]pyx.M{}
	for _, nAny := range nodes {
		n, ok := nAny.(pyx.M)
		if !ok || !sameKeySet(n, []string{"id", "templateId", "unit", "reason", "inputs"}) {
			return nil, chainFail("invalid")
		}
		id, ok := n["id"].(string)
		if !ok || !nodeIDRe.MatchString(id) {
			return nil, chainFail("invalid")
		}
		if _, dup := by[id]; dup {
			return nil, chainFail("invalid")
		}
		reason, ok := n["reason"].(string)
		if !ok || strings.TrimSpace(reason) == "" || len(reason) > 1500 {
			return nil, chainFail("invalid")
		}
		t := templates[pyx.GetS(n, "templateId")]
		u := Unit(pyx.Get(n, "unit"))
		if t == nil {
			return nil, chainFail("unit")
		}
		if pyx.GetS(t, "outputUnit") != "$quantity" {
			if pyx.GetS(t, "outputUnit") != u {
				return nil, chainFail("unit")
			}
		} else {
			quantityUnits := map[string]bool{"m": true, "m2": true, "m3": true, "pcs": true, "kg": true, "l": true}
			if qu := pyx.GetL(b, "quantityUnits"); len(qu) > 0 {
				quantityUnits = map[string]bool{}
				for _, qu2 := range qu {
					quantityUnits[pyx.Str(qu2)] = true
				}
			}
			if !quantityUnits[u] {
				return nil, chainFail("unit")
			}
		}
		inputs := pyx.GetL(n, "inputs")
		params := pyx.GetL(t, "parameters")
		if len(inputs) != len(params) {
			return nil, chainFail("parameters")
		}
		var gotParams []string
		for _, xAny := range inputs {
			x, ok := xAny.(pyx.M)
			if !ok || !sameKeySet(x, []string{"parameter", "source", "entityId", "field", "nodeId", "conversion"}) {
				return nil, chainFail("parameters")
			}
			gotParams = append(gotParams, pyx.GetS(x, "parameter"))
			src := pyx.GetS(x, "source")
			if src != "entity" && src != "node" && src != "unknown" {
				return nil, chainFail("parameters")
			}
			if _, ok := Conversions[pyx.GetS(x, "conversion")]; !ok {
				return nil, chainFail("parameters")
			}
			for _, k := range []string{"entityId", "field", "nodeId"} {
				sv, ok := x[k].(string)
				if !ok || len(sv) > 180 {
					return nil, chainFail("parameters")
				}
			}
			if src == "node" {
				if pyx.GetS(x, "nodeId") == "" || pyx.GetS(x, "entityId") != "" || pyx.GetS(x, "field") != "" || pyx.GetS(x, "conversion") != "none" {
					return nil, chainFail("reference")
				}
			} else {
				if pyx.GetS(x, "nodeId") != "" {
					return nil, chainFail("reference")
				}
				if src == "entity" && (pyx.GetS(x, "entityId") == "" || pyx.GetS(x, "field") == "") {
					return nil, chainFail("reference")
				}
			}
		}
		sort.Strings(gotParams)
		wantParams := wantParamsMap(params)
		wantKeys := make([]string, 0, len(wantParams))
		for k := range wantParams {
			wantKeys = append(wantKeys, k)
		}
		sort.Strings(wantKeys)
		if strings.Join(gotParams, ",") != strings.Join(wantKeys, ",") {
			return nil, chainFail("parameters")
		}
		by[id] = n
	}
	outputNodeID := pyx.GetS(c, "outputNodeId")
	if _, ok := by[outputNodeID]; !ok {
		return nil, chainFail("reference")
	}
	root := by[outputNodeID]
	choice := pyx.GetM(row, "operationChoice")
	if pyx.GetS(choice, "method") != pyx.GetS(root, "templateId") || Unit(pyx.Get(row, "unit")) != Unit(pyx.Get(root, "unit")) {
		return nil, chainFail("root")
	}
	if _, err := OperationReference(b, row); err != nil {
		return nil, err
	}
	visiting := map[string]bool{}
	done := map[string]bool{}
	var order []string
	var visit func(key string) error
	visit = func(key string) error {
		if visiting[key] {
			return chainFail("cycle")
		}
		n, ok := by[key]
		if !ok {
			return chainFail("reference")
		}
		if done[key] {
			return nil
		}
		visiting[key] = true
		for _, xAny := range pyx.GetL(n, "inputs") {
			x, _ := xAny.(pyx.M)
			if x != nil && pyx.GetS(x, "source") == "node" {
				if err := visit(pyx.GetS(x, "nodeId")); err != nil {
					return err
				}
			}
		}
		delete(visiting, key)
		done[key] = true
		order = append(order, key)
		return nil
	}
	if err := visit(outputNodeID); err != nil {
		return nil, err
	}
	if len(done) != len(by) {
		return nil, chainFail("unused_node")
	}
	return &chainStructure{bundle: b, by: by, templates: templates, order: order}, nil
}

func wantParamsMap(params pyx.L) map[string]bool {
	out := map[string]bool{}
	for _, pAny := range params {
		pm, _ := pAny.(pyx.M)
		if pm != nil {
			out[pyx.GetS(pm, "id")] = true
		}
	}
	return out
}

// ChainEvaluate — порт calculation_chains.evaluate.
func ChainEvaluate(m pyx.M, row pyx.M, entities map[string]pyx.M, pages map[pyx.RefKey]bool, cache pyx.M) (pyx.M, error) {
	st, err := ChainStructure(m, row)
	if err != nil {
		return nil, err
	}
	c := pyx.GetM(row, "calculationChain")
	root := pyx.GetS(c, "outputNodeId")
	steps := pyx.L{}
	values := map[string]any{}
	expressions := map[string]string{}
	leaves := pyx.M{}
	bindings := pyx.M{}
	modes := pyx.M{}
	labels := pyx.M{}
	sources := pyx.M{}
	units := pyx.M{}
	reserve := map[string]bool{}
	reused := 0
	cacheBy := map[string]pyx.M{}
	if cache != nil && pyx.GetS(cache, "graphSha256") == canonjson.MustSha256(c) &&
		pyx.GetS(cache, "registrySha256") == pyx.GetS(st.bundle, "bundleSha256") {
		for _, s := range pyx.GetL(cache, "steps") {
			sm, _ := s.(pyx.M)
			if sm != nil {
				cacheBy[pyx.GetS(sm, "id")] = sm
			}
		}
	}
	var param pyx.M
	for _, key := range st.order {
		n := st.by[key]
		t := st.templates[pyx.GetS(n, "templateId")]
		nu := Unit(pyx.Get(n, "unit"))
		args := pyx.M{}
		expr := pyx.M{}
		refs := pyx.L{}
		errors := []string{}
		hasReserve := false
		stepInputs := pyx.L{}
		params := pyx.GetL(t, "parameters")
		for _, pAny := range params {
			p, _ := pAny.(pyx.M)
			if p == nil {
				continue
			}
			var x pyx.M
			for _, xAny := range pyx.GetL(n, "inputs") {
				xm, _ := xAny.(pyx.M)
				if xm != nil && pyx.GetS(xm, "parameter") == pyx.GetS(p, "id") {
					x = xm
					break
				}
			}
			if x == nil {
				return nil, chainFail("parameters")
			}
			expected := nu
			if pyx.GetS(p, "unit") != "$quantity" {
				expected = pyx.GetS(p, "unit")
			}
			var value any
			var source pyx.M
			if pyx.GetS(x, "source") == "node" {
				other := st.by[pyx.GetS(x, "nodeId")]
				if other == nil || Unit(pyx.Get(other, "unit")) != expected {
					return nil, chainFail("unit")
				}
				value = values[pyx.GetS(x, "nodeId")]
				expr[pyx.GetS(p, "id")] = "(" + expressions[pyx.GetS(x, "nodeId")] + ")"
				var parent pyx.M
				for _, s := range steps {
					sm, _ := s.(pyx.M)
					if sm != nil && pyx.GetS(sm, "id") == pyx.GetS(x, "nodeId") {
						parent = sm
					}
				}
				if parent == nil {
					return nil, chainFail("reference")
				}
				refs = append(refs, pyx.GetL(parent, "sourceRefs")...)
				if reserve[pyx.GetS(x, "nodeId")] {
					hasReserve = true
				}
				if len(pyx.GetL(parent, "issues")) > 0 {
					errors = append(errors, "calculation_chain_dependency")
				}
				source = pyx.M{"nodeId": pyx.Get(x, "nodeId")}
			} else {
				name := "v" + pyx.Str(int64(len(leaves)))
				e := entities[pyx.GetS(x, "entityId")]
				source = pyx.M{"entityId": pyx.Get(x, "entityId"), "field": pyx.Get(x, "field")}
				var u string
				if e != nil {
					u = Unit(ParameterUnit(e, pyx.GetS(x, "field")))
				} else {
					u = expected
				}
				confirmed := pyx.GetS(x, "source") == "entity" || (e != nil && pyx.GetM(e, "clarificationSources") != nil && pyx.Get(pyx.GetM(e, "clarificationSources"), pyx.GetS(x, "field")) != nil)
				if confirmed {
					if !containsStr(pyx.GetL(row, "entityIds"), pyx.GetS(x, "entityId")) {
						return nil, chainFail("provenance")
					}
					v, err := SourceValue(e, pyx.GetS(x, "field"), pages)
					if err != nil {
						errors = append(errors, err.(*contracts.RuleBlock).Code)
					} else {
						value = v
					}
				}
				leaves[name] = value
				units[name] = u
				bindings[name] = source
				if confirmed {
					modes[name] = "verified_entity"
				} else {
					modes[name] = "unknown"
				}
				labels[name] = pyx.Get(p, "label")
				if e != nil {
					sources[name] = pyx.DeepCopy(pyx.Get(e, "sourceRefs"))
				} else {
					sources[name] = pyx.L{}
				}
				expr[pyx.GetS(p, "id")] = name
				conv, ok := Conversions[pyx.GetS(x, "conversion")]
				if !ok {
					return nil, chainFail("unit")
				}
				if pyx.GetS(x, "conversion") != "none" {
					if u != conv[0] || expected != conv[1] {
						return nil, chainFail("unit")
					}
					expr[pyx.GetS(p, "id")] = "(" + name + "/" + conv[2] + ")"
					if value != nil {
						p := 250
						v, err := rules.Formula("x/"+conv[2], map[string]any{"x": value}, &p)
						if err != nil {
							return nil, err
						}
						value = rules.DecimalText(v)
					}
				} else if u != expected {
					return nil, chainFail("unit")
				}
				refs = append(refs, pyx.ToList(pyx.Get(sources, name))...)
			}
			if value == nil {
				errors = append(errors, "missing_numeric_input")
			} else {
				v, err := contracts.Number(value)
				if err != nil {
					return nil, err
				}
				lo, err := contracts.Number(pyx.Get(p, "minimum"))
				if err != nil {
					return nil, err
				}
				if v.LessThan(lo) || (pyx.GetB(p, "exclusiveMinimum") && v.Equal(lo)) ||
					(pyx.Get(p, "maximum") != nil && v.GreaterThan(mustNumber(pyx.Get(p, "maximum")))) {
					errors = append(errors, "template_parameter_out_of_range")
				}
			}
			args[pyx.GetS(p, "id")] = value
			si := pyx.M{"parameter": pyx.Get(p, "id"), "label": pyx.Get(p, "label"), "value": value,
				"unit": expected, "conversion": pyx.Get(x, "conversion")}
			for k, v := range source {
				si[k] = v
			}
			stepInputs = append(stepInputs, si)
		}
		// Подстановка идентификаторов в выражение шаблона.
		expression := identRe.ReplaceAllStringFunc(pyx.GetS(t, "expression"), func(ident string) string {
			if v, ok := expr[ident].(string); ok {
				return v
			}
			return ident
		})
		if len(expression) > 800 {
			return nil, chainFail("size")
		}
		isReserve := pyx.GetS(t, "id") == "PROCUREMENT-RESERVE"
		if !isReserve {
			for _, a := range pyx.GetL(st.bundle, "extensions") {
				am, _ := a.(pyx.M)
				if am != nil && pyx.GetS(am, "templateId") == pyx.GetS(t, "id") &&
					pyx.GetS(pyx.GetM(am, "definition"), "purpose") == "reserve" {
					isReserve = true
				}
			}
		}
		if hasReserve || (isReserve && (key != root || pyx.GetS(row, "kind") != "material")) {
			return nil, chainFail("reserve_repeated")
		}
		if isReserve {
			param = nil
			payload := pyx.GetM(pyx.GetM(m, "projectContext"), "payload")
			for _, pAny := range pyx.GetL(payload, "parameters") {
				pm, _ := pAny.(pyx.M)
				if pm != nil && pyx.GetS(pm, "id") == pyx.GetS(pyx.GetM(row, "calculationTemplate"), "quantityParameterId") {
					param = pm
				}
			}
			if param == nil || pyx.Get(param, "processingAndReserveIncluded") != false || pyx.GetS(param, "basis") != "engineer" ||
				pyx.Get(param, "preliminary") != false || Unit(pyx.Get(param, "unit")) != nu || args["quantity"] == nil {
				errors = append(errors, "template_reserve_confirmation_missing")
			} else {
				pv, err1 := contracts.Number(pyx.Get(param, "value"))
				qv, err2 := contracts.Number(args["quantity"])
				if err1 != nil || err2 != nil || !pv.Equal(qv) {
					errors = append(errors, "template_reserve_confirmation_missing")
				}
			}
		}
		// Дедупликация ссылок по sha256 (python dict по sha).
		bySHA := map[string]any{}
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			bySHA[canonjson.MustSha256(rm)] = r
		}
		refs = refs[:0]
		shas := pyx.SortedKeys(bySHA)
		for _, sh := range shas {
			refs = append(refs, bySHA[sh])
		}
		fingerprint, err := canonjson.Sha256(pyx.M{"node": n, "inputs": stepInputs, "sources": refs,
			"registry": pyx.Get(st.bundle, "bundleSha256"), "reserveBasis": reserveBasis(param, isReserve)})
		if err != nil {
			return nil, err
		}
		prior := cacheBy[key]
		var value any
		execution := "calculated"
		if len(errors) == 0 {
			if prior != nil && pyx.GetS(prior, "fingerprint") == fingerprint && pyx.Get(prior, "value") != nil &&
				len(pyx.GetL(prior, "issues")) == 0 {
				value = pyx.Get(prior, "value")
				execution = "reused"
				reused++
			} else {
				argsStr := map[string]any{}
				for k, v := range args {
					argsStr[k] = v
				}
				p := 250
				v, ferr := rules.Formula(pyx.GetS(t, "expression"), argsStr, &p)
				if ferr != nil {
					errors = append(errors, ferr.(*contracts.RuleBlock).Code)
				} else if v.IsNegative() {
					errors = append(errors, "negative_quantity")
				} else {
					value = rules.DecimalText(v)
					exact, ferr := rules.FractionEval(pyx.GetS(t, "expression"), strArgs(args))
					if ferr != nil {
						errors = append(errors, ferr.(*contracts.RuleBlock).Code)
						value = nil
					} else if len(pyx.Str(value)) > 220 || !ratEqualsString(exact, pyx.Str(value)) {
						errors = append(errors, "formula_numeric_precision_limit")
						value = nil
					}
				}
			}
		}
		values[key] = value
		expressions[key] = expression
		reserve[key] = hasReserve || isReserve
		steps = append(steps, pyx.M{"id": key, "title": pyx.Get(t, "title"), "templateId": pyx.Get(t, "id"),
			"reason": pyx.Get(n, "reason"), "formula": pyx.Get(t, "expression"), "unit": nu,
			"inputs": stepInputs, "sourceRefs": refs, "value": value,
			"issues": pyx.SortedStrings(errors), "fingerprint": fingerprint, "execution": execution})
	}
	report := pyx.M{"version": pyx.GetS(ChainsPolicy, "version"), "graphSha256": canonjson.MustSha256(c),
		"registrySha256": pyx.GetS(st.bundle, "bundleSha256"), "rounding": pyx.GetS(ChainsPolicy, "rounding"),
		"steps": steps, "outputNodeId": root, "reusedNodes": reused}
	if reserve[root] {
		var net any
		for _, s := range steps {
			sm := s.(pyx.M)
			if pyx.GetS(sm, "id") != root {
				continue
			}
			for _, i := range pyx.GetL(sm, "inputs") {
				im := i.(pyx.M)
				if pyx.GetS(im, "parameter") == "quantity" {
					net = pyx.Get(im, "value")
				}
			}
		}
		report["netQuantity"] = net
		report["procurementQuantity"] = values[root]
	} else {
		report["netQuantity"] = values[root]
		report["procurementQuantity"] = nil
	}
	parameters := pyx.L{}
	leafKeys := make([]string, 0, len(leaves))
	for k := range leaves {
		leafKeys = append(leafKeys, k)
	}
	sort.Strings(leafKeys)
	for _, k := range leafKeys {
		parameters = append(parameters, pyx.M{"id": k, "label": pyx.Get(labels, k), "unit": pyx.Get(units, k)})
	}
	return pyx.M{"formula": expressions[root], "inputs": leaves, "inputBindings": bindings,
		"inputModes": modes, "chainReport": report, "parameters": parameters}, nil
}

func reserveBasis(param pyx.M, isReserve bool) any {
	if !isReserve {
		return nil
	}
	return param
}

func strArgs(args pyx.M) map[string]string {
	out := map[string]string{}
	for k, v := range args {
		out[k] = pyx.Str(v)
	}
	return out
}

// ratEqualsString — порт Fraction(value_string) == exact: десятичная строка
// переводится в точный рационал и сравнивается с вычисленным.
func ratEqualsString(r *big.Rat, s string) bool {
	v, ok := new(big.Rat).SetString(s)
	if !ok {
		return false
	}
	return v.Cmp(r) == 0
}

func containsStr(l pyx.L, s string) bool {
	for _, v := range l {
		if pyx.Str(v) == s {
			return true
		}
	}
	return false
}

// SourceValue — hook для verified_formula_inputs.source_value (назначается
// vor-пакетом, чтобы избежать цикла импортов).
var SourceValue = func(entity pyx.M, field string, pages map[pyx.RefKey]bool) (string, error) {
	return "", rb("quantity_input_not_verified")
}

// ChainMaterialize — порт calculation_chains.materialize.
func ChainMaterialize(m pyx.M, row pyx.M, entities map[string]pyx.M, pages map[pyx.RefKey]bool, cache pyx.M) []string {
	if pyx.Get(row, "calculationChain") == nil {
		return []string{}
	}
	result, err := ChainEvaluate(m, row, entities, pages, cache)
	if err != nil {
		row["chainReport"] = pyx.M{"version": pyx.GetS(ChainsPolicy, "version"), "error": err.(*contracts.RuleBlock).Code}
		row["inputs"] = pyx.M{}
		row["inputBindings"] = pyx.M{}
		row["inputModes"] = pyx.M{}
		return []string{err.(*contracts.RuleBlock).Code}
	}
	params := pyx.GetL(result, "parameters")
	delete(result, "parameters")
	for k, v := range result {
		row[k] = v
	}
	ref := pyx.GetM(row, "calculationReference")
	if ref == nil {
		ref = pyx.M{}
	}
	ref["expression"] = pyx.GetS(row, "formula")
	ref["parameters"] = params
	row["calculationReference"] = ref
	for _, s := range pyx.GetL(pyx.GetM(row, "chainReport"), "steps") {
		sm := s.(pyx.M)
		if pyx.GetS(sm, "id") == pyx.GetS(pyx.GetM(row, "chainReport"), "outputNodeId") {
			return pyx.ToStrList(pyx.Get(sm, "issues"))
		}
	}
	return []string{}
}

// ChainCheck — порт calculation_chains.check.
func ChainCheck(m pyx.M, row pyx.M, entities map[string]pyx.M) (bool, error) {
	pages := map[pyx.RefKey]bool{}
	for _, e := range entities {
		for _, r := range pyx.GetL(e, "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm != nil {
				pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			}
		}
	}
	result, err := ChainEvaluate(m, row, entities, pages, pyx.GetM(row, "chainReport"))
	if err != nil {
		return false, err
	}
	params := pyx.GetL(result, "parameters")
	delete(result, "parameters")
	for _, k := range []string{"formula", "inputs", "inputBindings", "inputModes"} {
		if !canonEqual(row[k], result[k]) {
			return false, chainFail("mismatch")
		}
	}
	ref := pyx.GetM(row, "calculationReference")
	if pyx.GetS(ref, "expression") != pyx.GetS(result, "formula") {
		return false, chainFail("mismatch")
	}
	if !equalMList(pyx.Get(ref, "parameters"), params) {
		return false, chainFail("mismatch")
	}
	var root pyx.M
	for _, s := range pyx.GetL(pyx.GetM(result, "chainReport"), "steps") {
		sm := s.(pyx.M)
		if pyx.GetS(sm, "id") == pyx.GetS(pyx.GetM(result, "chainReport"), "outputNodeId") {
			root = sm
		}
	}
	if root != nil && len(pyx.GetL(root, "issues")) > 0 {
		return false, rb(pyx.ToStrList(pyx.Get(root, "issues"))[0])
	}
	return true, nil
}

// Nodes — узлы цепочки по id (порт nodes из structure для chain recovery).
func (st *chainStructure) Nodes() map[string]pyx.M { return st.by }

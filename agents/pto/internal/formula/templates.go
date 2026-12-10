// Package formula — порт formula_templates.py: закреплённые реестры
// арифметических шаблонов, выбор операции, проверка строк.
package formula

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// templatesFS — шаблоны из встроенных assets (assets/calculation_templates).

var (
	templatesOnce sync.Once
	templateReg   map[string]pyx.M // bundleSha256 → bundle
	templatesErr  error
)

func rb(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

func loadTemplates() {
	templatesOnce.Do(func() {
		templateReg = map[string]pyx.M{}
		entries, err := assets.FS.ReadDir("calculation_templates")
		if err != nil {
			templatesErr = err
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			raw, err := assets.FS.ReadFile("calculation_templates/" + e.Name())
			if err != nil {
				templatesErr = err
				return
			}
			v, err := canonjson.ParseCanonical(raw)
			if err != nil {
				templatesErr = err
				return
			}
			b := v.(pyx.M)
			payload := pyx.M{}
			for k, val := range b {
				if k != "bundleSha256" {
					payload[k] = val
				}
			}
			if canonjson.MustSha256(payload) != pyx.GetS(b, "bundleSha256") {
				templatesErr = rb("formula_registry_hash_mismatch")
				return
			}
			templateReg[pyx.GetS(b, "bundleSha256")] = b
		}
	})
}

// Registries — порт formula_templates.REGISTRIES (по bundleSha256).
func Registries() map[string]pyx.M {
	loadTemplates()
	return templateReg
}

// TemplatesError — ошибка загрузки (nil при успехе).
func TemplatesError() error {
	loadTemplates()
	return templatesErr
}

// Pin — порт formula_templates.pin.
func Pin(b pyx.M) pyx.M {
	return pyx.M{
		"id":           pyx.Get(b, "id"),
		"version":      pyx.Get(b, "version"),
		"bundleSha256": pyx.Get(b, "bundleSha256"),
		"mode":         pyx.Get(b, "mode"),
	}
}

// RegistryResolver — hook для formula_registry_extensions.resolve (этап 5);
// подменяется каталогом, чтобы не тащить расширения в ядро.
var RegistryResolver = func(manifest pyx.M, base pyx.M) (pyx.M, error) {
	return nil, rb("formula_registry_unavailable")
}

// Registry — порт formula_templates.registry(manifest).
func Registry(manifest pyx.M) (pyx.M, error) {
	p := pyx.Get(manifest, "calculationTemplates")
	if p == nil {
		return nil, nil
	}
	pm, ok := p.(pyx.M)
	if !ok {
		return nil, rb("formula_registry_unavailable")
	}
	if pyx.Get(pm, "payload") != nil {
		payload, _ := pyx.Get(pm, "payload").(pyx.M)
		baseVersion := "INZH-FORMULAS-2026.10-25.2"
		if payload != nil && pyx.GetS(payload, "baseVersion") != "" {
			baseVersion = pyx.GetS(payload, "baseVersion")
		}
		var base pyx.M
		for _, b := range Registries() {
			if pyx.GetS(b, "version") == baseVersion {
				base = b
				break
			}
		}
		if base == nil {
			return nil, rb("formula_registry_unavailable")
		}
		return RegistryResolver(manifest, base)
	}
	b := Registries()[pyx.GetS(pm, "bundleSha256")]
	if b == nil || !equalM(pm, Pin(b)) || pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") != "ОКН" {
		return nil, rb("formula_registry_unavailable")
	}
	return b, nil
}

func equalM(a, b pyx.M) bool {
	return canonjson.MustCanonical(a) == canonjson.MustCanonical(b)
}

var (
	unitReplaceRe = regexp.MustCompile(`[\s.]`)
	unitMap       = map[string]string{
		"квm": "m2", "кубm": "m3", "пm": "m", "mп": "m", "погm": "m",
		"штук": "pcs", "шт": "pcs", "кг": "kg", "л": "l",
		"коmплект": "set", "коmпл": "set", "к-т": "set",
	}
)

// Unit — порт formula_templates.unit: нормализация единиц с транслитерацией м→m.
func Unit(value any) string {
	s := strings.ToLower(pyx.Str(value))
	switch strings.TrimRight(strings.TrimSpace(s), ".") {
	case "смена", "смен", "мес", "месяц":
		return "set"
	}
	s = strings.ReplaceAll(s, "ё", "е")
	s = strings.ReplaceAll(s, "²", "2")
	s = strings.ReplaceAll(s, "³", "3")
	s = strings.ReplaceAll(s, "м", "m")
	s = unitReplaceRe.ReplaceAllString(s, "")
	if n, ok := unitMap[s]; ok {
		return n
	}
	return s
}

// OperationReference — порт formula_templates.operation_reference.
// normalizeDirectMethod — модель выдумывает алиасы direct_count/direct_fact
// для прямого подтверждённого количества → MEASURED-QUANTITY, если шаблон
// легален для операции бандла.
func normalizeDirectMethod(c pyx.M, op pyx.M) bool {
	for _, t := range pyx.GetL(op, "templateIds") {
		if pyx.Str(t) == "MEASURED-QUANTITY" {
			c["method"] = "MEASURED-QUANTITY"
			return true
		}
	}
	return false
}

func OperationReference(b pyx.M, row pyx.M) (pyx.M, error) {
	choice, ok := pyx.Get(row, "operationChoice").(pyx.M)
	if !ok || !sameKeySet(choice, []string{"id", "method", "reason", "quantityParameterId"}) {
		return nil, rb("operation_selection_invalid")
	}
	reason, ok := choice["reason"].(string)
	if !ok || strings.TrimSpace(reason) == "" || len(reason) > 1500 {
		return nil, rb("operation_selection_invalid")
	}
	if qpid := choice["quantityParameterId"]; qpid != nil {
		if _, ok := qpid.(string); !ok {
			return nil, rb("operation_selection_invalid")
		}
	}
	var op pyx.M
	for _, o := range pyx.GetL(b, "operations") {
		om, _ := o.(pyx.M)
		if om != nil && pyx.GetS(om, "id") == pyx.GetS(choice, "id") {
			op = om
			break
		}
	}
	if op == nil {
		return nil, rb("operation_template_mismatch")
	}
	methodOK := false
	for _, t := range pyx.GetL(op, "templateIds") {
		if pyx.Str(t) == pyx.GetS(choice, "method") {
			methodOK = true
		}
	}
	if !methodOK && strings.HasPrefix(pyx.GetS(choice, "method"), "direct") {
		methodOK = normalizeDirectMethod(choice, op)
	}
	if !methodOK {
		return nil, rb("operation_template_mismatch")
	}
	kindOK := false
	for _, k := range pyx.GetL(op, "kinds") {
		if pyx.Str(k) == pyx.GetS(row, "kind") {
			kindOK = true
		}
	}
	if !kindOK {
		return nil, rb("operation_kind_mismatch")
	}
	unitOK := false
	for _, u := range pyx.GetL(op, "units") {
		if pyx.Str(u) == Unit(pyx.Get(row, "unit")) {
			unitOK = true
		}
	}
	if !unitOK {
		return nil, rb("operation_unit_mismatch")
	}
	out := Pin(b)
	out["operationId"] = pyx.Get(op, "id")
	out["title"] = pyx.Get(op, "title")
	out["templateId"] = pyx.Get(choice, "method")
	out["reason"] = pyx.Get(choice, "reason")
	return out, nil
}

func sameKeySet(m pyx.M, keys []string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if !pyx.Has(m, k) {
			return false
		}
	}
	return true
}

// FormulaInputsEnabled — порт verified_formula_inputs.enabled.
func FormulaInputsEnabled(manifest pyx.M) bool {
	policy := pyx.Get(manifest, "formulaInputsPolicy")
	if policy == nil {
		return false
	}
	want := pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true}
	if !equalM(policy.(pyx.M), want) || pyx.Get(manifest, "calculationTemplates") == nil {
		panic(rb("formula_inputs_policy_invalid"))
	}
	return true
}

// Expand — порт formula_templates.expand.
func Expand(manifest pyx.M, normalized pyx.M) (pyx.M, error) {
	b, err := Registry(manifest)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return normalized, nil
	}
	byID := map[string]pyx.M{}
	for _, e := range pyx.GetL(b, "entries") {
		em, _ := e.(pyx.M)
		if em != nil {
			byID[pyx.GetS(em, "id")] = em
		}
	}
	resolving := FormulaInputsEnabled(manifest)
	outputs := pyx.GetM(normalized, "outputs")
	if outputs == nil {
		return normalized, nil
	}
	for _, keyKind := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		key, kind := keyKind[0], keyKind[1]
		for _, rAny := range pyx.GetL(outputs, key) {
			r, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			if resolving {
				if _, ok := r["inputModes"]; !ok {
					r["inputModes"] = pyx.M{}
				}
			}
			if pyx.Get(b, "selectionContract") != nil {
				for _, k := range []string{"scope", "kind", "quantity", "formula", "calculationTemplate", "operationReference", "calculationReference"} {
					if pyx.Has(r, k) {
						return nil, rb("operation_wire_constants_forbidden")
					}
				}
				r["scope"] = "ОКН"
				r["kind"] = kind
				r["quantity"] = nil
				var op pyx.M
				c, _ := pyx.Get(r, "operationChoice").(pyx.M)
				for _, o := range pyx.GetL(b, "operations") {
					om, _ := o.(pyx.M)
					if om != nil && pyx.GetS(om, "id") == pyx.GetS(c, "id") {
						op = om
						break
					}
				}
				if op == nil {
					return nil, rb("operation_selection_invalid")
				}
				if c != nil && strings.HasPrefix(pyx.GetS(c, "method"), "direct") {
					normalizeDirectMethod(c, op)
				}
				ref := Pin(b)
				ref["operationId"] = pyx.Get(op, "id")
				ref["title"] = pyx.Get(op, "title")
				ref["templateId"] = pyx.Get(c, "method")
				ref["reason"] = pyx.Get(c, "reason")
				r["operationReference"] = ref
				r["calculationTemplate"] = pyx.M{"id": pyx.Get(c, "method"), "reason": pyx.Get(c, "reason"),
					"quantityParameterId": pyx.Get(c, "quantityParameterId")}
			}
			choice, ok := pyx.Get(r, "calculationTemplate").(pyx.M)
			if !ok || !sameKeySet(choice, []string{"id", "reason", "quantityParameterId"}) {
				return nil, rb("formula_selection_invalid")
			}
			reason, ok := choice["reason"].(string)
			if !ok || strings.TrimSpace(reason) == "" || len(reason) > 1500 {
				return nil, rb("formula_selection_invalid")
			}
			if pyx.GetS(choice, "id") == "custom" {
				cf, ok := r["customFormula"].(string)
				if !ok || strings.TrimSpace(cf) == "" {
					return nil, rb("custom_formula_missing")
				}
				r["formula"] = cf
				ref := Pin(b)
				ref["templateId"] = "custom"
				ref["title"] = "Нетиповой расчёт"
				ref["expression"] = cf
				ref["reason"] = pyx.Get(choice, "reason")
				r["calculationReference"] = ref
			} else {
				t := byID[pyx.GetS(choice, "id")]
				if t == nil || pyx.Get(r, "customFormula") != nil {
					return nil, rb("formula_selection_invalid")
				}
				r["formula"] = pyx.Get(t, "expression")
				ref := Pin(b)
				ref["templateId"] = pyx.Get(t, "id")
				ref["title"] = pyx.Get(t, "title")
				ref["expression"] = pyx.Get(t, "expression")
				ref["reason"] = pyx.Get(choice, "reason")
				if strings.HasPrefix(pyx.GetS(t, "id"), "TF-") {
					var params pyx.L
					for _, pAny := range pyx.GetL(t, "parameters") {
						pm, _ := pAny.(pyx.M)
						if pm == nil {
							continue
						}
						params = append(params, pyx.M{"id": pyx.Get(pm, "id"), "label": pyx.Get(pm, "label"), "unit": pyx.Get(pm, "unit")})
					}
					ref["parameters"] = params
				}
				r["calculationReference"] = ref
			}
		}
	}
	return normalized, nil
}

// CheckRow — порт formula_templates.check_row.
func CheckRow(manifest pyx.M, row pyx.M, entities map[string]pyx.M) (bool, error) {
	b, err := Registry(manifest)
	if err != nil {
		return false, err
	}
	if b == nil {
		return false, nil
	}
	if pyx.Get(b, "selectionContract") != nil {
		expected, err := OperationReference(b, row)
		if err != nil {
			return false, err
		}
		if !equalM(expected, pyx.GetM(row, "operationReference")) {
			return false, rb("operation_reference_mismatch")
		}
		c := pyx.GetM(row, "operationChoice")
		if c == nil {
			return false, rb("operation_reference_mismatch")
		}
		want := pyx.M{"id": pyx.Get(c, "method"), "reason": pyx.Get(c, "reason"), "quantityParameterId": pyx.Get(c, "quantityParameterId")}
		if !equalM(pyx.GetM(row, "calculationTemplate"), want) {
			return false, rb("operation_reference_mismatch")
		}
	}
	choice := pyx.GetM(row, "calculationTemplate")
	if choice == nil {
		choice = pyx.M{}
	}
	ref := pyx.GetM(row, "calculationReference")
	if ref == nil {
		ref = pyx.M{}
	}
	if pyx.Get(row, "calculationChain") != nil {
		pin := Pin(b)
		for k := range pin {
			if !equalM(pyx.M{k: ref[k]}, pyx.M{k: pin[k]}) {
				return false, rb("formula_reference_mismatch")
			}
		}
		if pyx.GetS(ref, "templateId") != pyx.GetS(choice, "id") || pyx.GetS(ref, "reason") != pyx.GetS(choice, "reason") {
			return false, rb("formula_reference_mismatch")
		}
		return ChainCheck(manifest, row, entities)
	}
	pin := Pin(b)
	for k := range pin {
		if !equalM(pyx.M{k: ref[k]}, pyx.M{k: pin[k]}) {
			return false, rb("formula_reference_mismatch")
		}
	}
	if pyx.GetS(ref, "templateId") != pyx.GetS(choice, "id") || pyx.GetS(ref, "expression") != pyx.GetS(row, "formula") ||
		pyx.GetS(ref, "reason") != pyx.GetS(choice, "reason") {
		return false, rb("formula_reference_mismatch")
	}
	if pyx.GetS(choice, "id") == "custom" {
		return false, nil
	}
	var t pyx.M
	for _, e := range pyx.GetL(b, "entries") {
		em, _ := e.(pyx.M)
		if em != nil && pyx.GetS(em, "id") == pyx.GetS(choice, "id") {
			t = em
			break
		}
	}
	if t == nil || pyx.GetS(row, "formula") != pyx.GetS(t, "expression") || pyx.GetS(ref, "title") != pyx.GetS(t, "title") {
		return false, rb("formula_reference_mismatch")
	}
	if strings.HasPrefix(pyx.GetS(t, "id"), "TF-") {
		var params pyx.L
		for _, pAny := range pyx.GetL(t, "parameters") {
			pm, _ := pAny.(pyx.M)
			if pm == nil {
				continue
			}
			params = append(params, pyx.M{"id": pyx.Get(pm, "id"), "label": pyx.Get(pm, "label"), "unit": pyx.Get(pm, "unit")})
		}
		if !equalMList(ref["parameters"], params) {
			return false, rb("formula_reference_mismatch")
		}
	}
	inputs := pyx.GetM(row, "inputs")
	bindings := pyx.GetM(row, "inputBindings")
	if inputs == nil {
		inputs = pyx.M{}
	}
	wantParams := map[string]bool{}
	for _, pAny := range pyx.GetL(t, "parameters") {
		pm, _ := pAny.(pyx.M)
		if pm != nil {
			wantParams[pyx.GetS(pm, "id")] = true
		}
	}
	if len(inputs) != len(wantParams) {
		return false, rb("template_parameters_mismatch")
	}
	for id := range inputs {
		if !wantParams[id] {
			return false, rb("template_parameters_mismatch")
		}
	}
	resultUnit := Unit(pyx.Get(row, "unit"))
	if pyx.GetS(t, "outputUnit") == "$quantity" {
		quantityUnits := []string{"m", "m2", "m3", "pcs", "kg", "l"}
		if qu := pyx.GetL(b, "quantityUnits"); len(qu) > 0 {
			quantityUnits = nil
			for _, u := range qu {
				quantityUnits = append(quantityUnits, pyx.Str(u))
			}
		}
		ok := false
		for _, u := range quantityUnits {
			if resultUnit == u {
				ok = true
			}
		}
		if !ok {
			return false, rb("template_output_unit_mismatch")
		}
	} else if resultUnit != pyx.GetS(t, "outputUnit") {
		return false, rb("template_output_unit_mismatch")
	}
	missing := false
	for _, pAny := range pyx.GetL(t, "parameters") {
		p, _ := pAny.(pyx.M)
		if p == nil {
			continue
		}
		pid := pyx.GetS(p, "id")
		if inputs[pid] == nil {
			missing = true
			continue
		}
		binding := pyx.M{}
		if bindings != nil {
			if bm, ok := bindings[pid].(pyx.M); ok {
				binding = bm
			}
		}
		entity := entities[pyx.GetS(binding, "entityId")]
		expected := resultUnit
		if pyx.GetS(p, "unit") != "$quantity" {
			expected = pyx.GetS(p, "unit")
		}
		if Unit(ParameterUnit(entity, pyx.GetS(binding, "field"))) != expected {
			return false, rb("template_input_unit_mismatch")
		}
		value, err := contracts.Number(inputs[pid])
		if err != nil {
			return false, err
		}
		minimum, err := contracts.Number(pyx.Get(p, "minimum"))
		if err != nil {
			return false, err
		}
		if value.LessThan(minimum) || (pyx.GetB(p, "exclusiveMinimum") && value.Equal(minimum)) ||
			(pyx.Get(p, "maximum") != nil && value.GreaterThan(mustNumber(pyx.Get(p, "maximum")))) {
			return false, rb("template_parameter_out_of_range")
		}
	}
	if missing {
		return false, rb("missing_numeric_input")
	}
	if pyx.GetS(t, "id") == "PROCUREMENT-RESERVE" || hasReserveExtension(b, row) {
		pid := pyx.GetS(choice, "quantityParameterId")
		var param pyx.M
		payload := pyx.GetM(pyx.GetM(manifest, "projectContext"), "payload")
		for _, pAny := range pyx.GetL(payload, "parameters") {
			pm, _ := pAny.(pyx.M)
			if pm != nil && pyx.GetS(pm, "id") == pid {
				param = pm
			}
		}
		if param != nil && pyx.Get(param, "processingAndReserveIncluded") == true {
			return false, rb("template_reserve_already_included")
		}
		if param == nil || pyx.Get(param, "processingAndReserveIncluded") != false || pyx.GetS(param, "basis") != "engineer" ||
			pyx.Get(param, "preliminary") != false {
			return false, rb("template_reserve_confirmation_missing")
		}
		pu := Unit(pyx.Get(param, "unit"))
		pv, err1 := contracts.Number(pyx.Get(param, "value"))
		qv, err2 := contracts.Number(inputs["quantity"])
		if pu != resultUnit || err1 != nil || err2 != nil || !pv.Equal(qv) {
			return false, rb("template_reserve_base_mismatch")
		}
	}
	return true, nil
}

func hasReserveExtension(b pyx.M, row pyx.M) bool {
	opID := pyx.GetS(pyx.GetM(row, "operationChoice"), "id")
	for _, a := range pyx.GetL(b, "extensions") {
		am, _ := a.(pyx.M)
		if am == nil || pyx.GetS(am, "operationId") != opID {
			continue
		}
		def := pyx.GetM(am, "definition")
		if def != nil && pyx.GetS(def, "purpose") == "reserve" {
			return true
		}
	}
	return false
}

func mustNumber(v any) decimal.Decimal {
	n, err := contracts.Number(v)
	if err != nil {
		panic(err)
	}
	return n
}

func equalMList(a, b any) bool {
	la, lb := pyx.ToList(a), pyx.ToList(b)
	if len(la) != len(lb) {
		return false
	}
	for i := range la {
		if !equalM(la[i].(pyx.M), lb[i].(pyx.M)) {
			return false
		}
	}
	return true
}

var (
	_ = filepath.Join
	_ = json.Number("")
	_ = sort.Strings
)

// ParameterUnit — re-export из vor (numeric_source_review) через hook,
// назначается в init vor-пакетом, чтобы избежать цикла импортов.
var ParameterUnit = func(entity pyx.M, field string) string {
	return pyx.Str(pyx.Get(entity, "unit"))
}

package three

import (
	"regexp"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

const autoRuleCheckReason = "Правило не проверено моделью при чтении — требуется проверка ревьюером."

var decimalInReasonRe = regexp.MustCompile(`\d+[.,]\d+`)

var matchedNumericStatuses = map[string]bool{"matched_native": true, "matched_ocr": true, "matched_answer": true}

// reviewCheckDisputesValue — в обосновании needs_review есть десятичное число,
// отличное от подтверждённого значения сущности. Целые числа (номера листов,
// страниц, лет) спором о значении не считаются.
func reviewCheckDisputesValue(reason string, entity pyx.M, field string) bool {
	if entity == nil {
		return false
	}
	expDec, err := vor.SourceDecimal(pyx.Get(pyx.GetM(entity, "values"), field))
	if err != nil {
		return false
	}
	for _, m := range decimalInReasonRe.FindAllString(reason, -1) {
		d, err := vor.SourceDecimal(m)
		if err == nil && !d.Equal(expDec) {
			return true
		}
	}
	return false
}

// rowEntityBindings — привязки {entityId, field} строки как до CalculateVor
// (inputs-список), так и после (inputs-карта resolved-значений + entityIds).
func rowEntityBindings(row pyx.M) [][2]string {
	if _, ok := row["inputs"].(pyx.L); ok {
		return RowBindings(row)
	}
	m, ok := row["inputs"].(pyx.M)
	if !ok || len(m) == 0 {
		return nil
	}
	eids := pyx.ToStrList(pyx.Get(row, "entityIds"))
	if len(eids) == 0 {
		eids = []string{"hydrated:" + pyx.GetS(row, "id")}
	}
	var out [][2]string
	for _, eid := range eids {
		for _, f := range pyx.SortedKeys(m) {
			out = append(out, [2]string{eid, f})
		}
	}
	return out
}

// programmaticNumericEvidence — строки MEASURED-QUANTITY без расчётной цепочки,
// все числовые входы которых подтверждены точными токенами источника.
func programmaticNumericEvidence(rows []pyx.M, entities []pyx.M, report pyx.M) (map[string]bool, map[[2]string]pyx.M) {
	progRows := map[string]bool{}
	progBindings := map[[2]string]pyx.M{}
	if report == nil {
		return progRows, progBindings
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	checks := map[[2]string]pyx.M{}
	for _, cAny := range pyx.GetL(report, "checks") {
		if cm, ok := cAny.(pyx.M); ok {
			checks[[2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] = cm
		}
	}
	for _, row := range rows {
		if pyx.GetS(pyx.GetM(row, "operationChoice"), "method") != "MEASURED-QUANTITY" {
			continue
		}
		if pyx.Get(row, "calculationChain") != nil {
			continue
		}
		bindings := rowEntityBindings(row)
		if len(bindings) == 0 {
			continue
		}
		ok := true
		for _, b := range bindings {
			c := checks[b]
			if c == nil || !matchedNumericStatuses[pyx.GetS(c, "status")] || !pyx.GetB(c, "quantityInputAllowed") {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		progRows[pyx.GetS(row, "id")] = true
		for _, b := range bindings {
			if ent := byID[b[0]]; ent != nil {
				progBindings[b] = ent
			}
		}
	}
	return progRows, progBindings
}

func rowDisputesProgrammaticValue(decision pyx.M, row pyx.M, entities []pyx.M) bool {
	if decision == nil {
		return false
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	for _, b := range rowEntityBindings(row) {
		if reviewCheckDisputesValue(pyx.GetS(decision, "reason"), byID[b[0]], b[1]) {
			return true
		}
	}
	return false
}

// matchNamedNativeToken — при нескольких одинаковых количествах на странице
// («1 шт.» у двери, приямка и т.д.) сначала ищет токен на строке, чей текст
// содержит наименование сущности, чтобы разные позиции не ссылались на один токен.
func matchNamedNativeToken(page pyx.M, kind string, valDec decimal.Decimal, unitNorm string, allowBare bool, entityName string) pyx.M {
	lines := pyx.GetL(page, kind)
	if want := normalizeFactName(entityName); want != "" {
		for _, lAny := range lines {
			lm, _ := lAny.(pyx.M)
			if lm == nil || !strings.Contains(normalizeFactName(pyx.GetS(lm, "text")), want) {
				continue
			}
			for _, tAny := range pyx.GetL(lm, "tokens") {
				if tm, _ := tAny.(pyx.M); tm != nil && tokenValueUnitMatch(tm, valDec, unitNorm, allowBare) {
					return tm
				}
			}
		}
	}
	return matchNativeToken(page, kind, valDec, unitNorm, allowBare)
}

// distinctDiscreteOperations — разные штучные/комплектные позиции с разными
// операциями не являются повторным измерением одной поверхности.
func distinctDiscreteOperations(members []pyx.M) bool {
	if len(members) < 2 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range members {
		switch normalizeUnit(pyx.GetS(m, "unit")) {
		case "шт", "компл", "смена":
		default:
			return false
		}
		op := strings.TrimSpace(pyx.GetS(m, "operationKey"))
		if op == "" || seen[op] {
			return false
		}
		seen[op] = true
	}
	return true
}

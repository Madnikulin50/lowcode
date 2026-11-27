// Порт calculation_completion.py: закреплённые уроки и read-only dispositions
// вопросов; без inverse solver и вызовов модели.
package completion

import (
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Bundle — порт _bundle (config/calculation-completion-policy.json).
var Bundle = loadBundle()

func loadBundle() pyx.M {
	raw, err := assets.FS.ReadFile("config/calculation-completion-policy.json")
	if err != nil {
		panic(contracts.NewBlock("calculation_completion_bundle_invalid"))
	}
	value, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(contracts.NewBlock("calculation_completion_bundle_invalid"))
	}
	bundle, ok := value.(pyx.M)
	if !ok {
		panic(contracts.NewBlock("calculation_completion_bundle_invalid"))
	}
	rest := pyx.M{}
	for k, v := range bundle {
		if k != "bundleSha256" {
			rest[k] = v
		}
	}
	if canonjson.MustSha256(rest) != pyx.GetS(bundle, "bundleSha256") {
		panic(contracts.NewBlock("calculation_completion_bundle_invalid"))
	}
	return bundle
}

// Policy — порт POLICY.
var Policy = pyx.M{"version": pyx.Get(Bundle, "version"), "bundleSha256": pyx.Get(Bundle, "bundleSha256")}

// Instructions — порт INSTRUCTIONS.
var Instructions = "\nПолитика заполнения черновой ВОР " + pyx.GetS(Bundle, "version") + "\n" +
	strings.Join(pyx.ToStrList(pyx.Get(Bundle, "rules")), "\n") +
	"\nУчебные примеры (числа вымышленные, не исходные данные проекта):\n" +
	strings.Join(pyx.ToStrList(pyx.Get(Bundle, "examples")), "\n")

// Enabled — порт enabled().
func Enabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "calculationCompletionPolicy")
	if value == nil {
		return false
	}
	if canonjson.MustCanonical(value) != canonjson.MustCanonical(Policy) || pyx.Get(manifest, "draftAssumptionsPolicy") == nil {
		panic(contracts.NewBlock("calculation_completion_policy_invalid"))
	}
	return true
}

// QuestionDispositions — порт question_dispositions().
func QuestionDispositions(result pyx.M) pyx.L {
	if canonjson.MustCanonical(pyx.Get(result, "calculationCompletionPolicy")) != canonjson.MustCanonical(Policy) {
		return pyx.L{}
	}
	originals := pyx.GetL(pyx.GetM(result, "cabinetProof"), "composerRows")
	drafts := map[string]pyx.M{}
	for _, r := range pyx.GetL(result, "rows") {
		rm, _ := r.(pyx.M)
		if rm != nil {
			drafts[pyx.GetS(rm, "id")] = pyx.GetM(rm, "draftCalculation")
		}
	}
	rowKinds := map[string]string{}
	for _, r := range pyx.GetL(result, "rows") {
		rm, _ := r.(pyx.M)
		if rm != nil {
			rowKinds[pyx.GetS(rm, "id")] = pyx.GetS(rm, "kind")
		}
	}
	decisions := pyx.L{}
	for _, qAny := range pyx.GetL(result, "unknowns") {
		q, ok := qAny.(pyx.M)
		if !ok {
			continue
		}
		if pyx.GetS(q, "cause") != "missing_parameter" || (pyx.GetS(q, "effect") != "quantity" && pyx.GetS(q, "effect") != "consumption") {
			continue
		}
		if pyx.GetS(q, "kind") == "technical" || len(pyx.GetL(q, "parameterBindings")) == 0 || len(pyx.GetL(q, "rowIds")) == 0 {
			continue
		}
		ids := map[string]bool{}
		for _, id := range pyx.GetL(q, "rowIds") {
			ids[pyx.Str(id)] = true
		}
		affected := []pyx.M{}
		for _, r := range originals {
			rm, _ := r.(pyx.M)
			if rm != nil && ids[pyx.GetS(rm, "id")] {
				affected = append(affected, rm)
			}
		}
		if len(affected) != len(ids) {
			continue
		}
		assumptions := []pyx.M{}
		covered := true
		for _, row := range affected {
			draft := drafts[pyx.GetS(row, "id")]
			if draft == nil || pyx.GetS(draft, "status") != "assumed" || pyx.Get(draft, "quantity") == nil ||
				(pyx.GetS(q, "objectId") != "" && pyx.GetS(q, "objectId") != pyx.GetS(row, "objectId")) {
				covered = false
				break
			}
			if pyx.GetS(q, "effect") == "consumption" && rowKinds[pyx.GetS(row, "id")] != "material" {
				covered = false
				break
			}
			targets := map[[2]string]pyx.M{}
			for _, a := range pyx.GetL(draft, "assumptions") {
				am, _ := a.(pyx.M)
				if am == nil {
					continue
				}
				for _, t := range pyx.GetL(am, "targets") {
					tm, _ := t.(pyx.M)
					if tm != nil && pyx.GetS(tm, "rowId") == pyx.GetS(row, "id") {
						targets[[2]string{pyx.GetS(tm, "nodeId"), pyx.GetS(tm, "variable")}] = am
					}
				}
			}
			type inputEntry struct {
				node     string
				variable string
				input    pyx.M
			}
			inputs := []inputEntry{}
			for _, i := range pyx.GetL(row, "inputs") {
				im, _ := i.(pyx.M)
				if im != nil {
					inputs = append(inputs, inputEntry{"", pyx.GetS(im, "variable"), im})
				}
			}
			for _, n := range pyx.GetL(pyx.GetM(row, "calculationChain"), "nodes") {
				nm, _ := n.(pyx.M)
				if nm == nil {
					continue
				}
				for _, i := range pyx.GetL(nm, "inputs") {
					im, _ := i.(pyx.M)
					if im != nil {
						inputs = append(inputs, inputEntry{pyx.GetS(nm, "id"), pyx.GetS(im, "parameter"), im})
					}
				}
			}
			for _, bAny := range pyx.GetL(q, "parameterBindings") {
				b, _ := bAny.(pyx.M)
				if b == nil {
					continue
				}
				var entity pyx.M
				for _, e := range pyx.GetL(result, "effectiveFacts") {
					em, _ := e.(pyx.M)
					if em != nil && pyx.GetS(em, "id") == pyx.GetS(b, "entityId") {
						entity = em
						break
					}
				}
				fields := pyx.GetM(entity, "values")
				if fields == nil || !hasKey(fields, pyx.GetS(b, "field")) || pyx.Get(fields, pyx.GetS(b, "field")) != nil {
					covered = false
					break
				}
				matches := []inputEntry{}
				for _, ie := range inputs {
					i := ie.input
					if (pyx.GetS(i, "entityId") == pyx.GetS(b, "entityId") && pyx.GetS(i, "field") == pyx.GetS(b, "field")) ||
						(pyx.Get(i, "entityId") == nil && pyx.Get(i, "field") == nil &&
							pyx.GetS(b, "entityId") == pyx.GetS(row, "objectId") && ie.variable == pyx.GetS(b, "field")) {
						matches = append(matches, ie)
					}
				}
				bad := len(matches) == 0
				for _, ie := range matches {
					source := pyx.Get(ie.input, "source")
					if source == nil {
						source = pyx.Get(ie.input, "valueSource")
					}
					if pyx.Str(source) != "unknown" || targets[[2]string{ie.node, ie.variable}] == nil {
						bad = true
					}
				}
				if bad {
					covered = false
					break
				}
				for _, ie := range matches {
					assumptions = append(assumptions, targets[[2]string{ie.node, ie.variable}])
				}
			}
			if !covered {
				break
			}
		}
		if covered {
			refs := pyx.L{}
			seenRefs := map[string]bool{}
			recordIDs := map[string]bool{}
			for _, a := range assumptions {
				recordIDs[pyx.GetS(a, "id")] = true
				for _, r := range pyx.GetL(a, "sourceRefs") {
					h := canonjson.MustSha256(r)
					if !seenRefs[h] {
						seenRefs[h] = true
						refs = append(refs, pyx.DeepCopy(r))
					}
				}
			}
			decisions = append(decisions, pyx.M{"questionId": pyx.Get(q, "id"), "status": "internal_check",
				"reason":     "Параметр принят с допущением и использован в черновой ВОР. Ответ инженера для получения черновика не требуется; основание и неопределённость сохранены в сноске. Это не подтверждение размера по ПД.",
				"sourceRefs": refs, "recordIds": pyx.L(stringsToAny(sortedKeys(recordIDs)))})
		}
	}
	return decisions
}

func hasKey(m pyx.M, key string) bool {
	_, ok := m[key]
	return ok
}

func sortedKeys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func stringsToAny(in []string) []any {
	out := []any{}
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

// Порт composer_chain_recovery.py: безпотерьное удаление избыточных прямых
// привязок рядом с валидной цепочкой. Значения, формулы, рёбра и источники
// не меняются; идентификаторы узлов могут быть альфа-переименованы.
package three

import (
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// ChainInputsPolicy — порт POLICY.
var ChainInputsPolicy = pyx.M{"version": "INZH-COMPOSER-CHAIN-INPUTS-2026.11-06.1", "mode": "exclusive_inputs"}

// ChainInputsInstructions — порт INSTRUCTIONS.
const ChainInputsInstructions = "\nДля каждой позиции выбери один формат расчёта. При calculationChain != null обязательно inputs=[]; все исходные параметры находятся только в узлах цепочки. При calculationChain=null заполняй inputs обычной формулы. Не дублируй параметры цепочки в inputs строки. Идентификатор узла: латинская буква, затем до 39 латинских букв, цифр, подчёркиваний или дефисов; без точек."

// ChainInputsEnabled — порт enabled().
func ChainInputsEnabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "composerChainInputsPolicy")
	if value != nil && canonjson.MustCanonical(value) != canonjson.MustCanonical(ChainInputsPolicy) {
		panic(rb("composer_chain_inputs_policy_invalid"))
	}
	return value != nil
}

var chainNodeIDRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,39}$`)

// ExclusiveChainSchema — порт exclusive_schema().
func ExclusiveChainSchema(canonical pyx.M) pyx.M {
	value := pyx.DeepCopyM(canonical)
	row := pyx.GetM(pyx.GetM(value, "$defs"), "row")
	if row == nil {
		return value
	}
	direct := pyx.DeepCopyM(row)
	chained := pyx.DeepCopyM(row)
	pyx.GetM(direct, "properties")["calculationChain"] = pyx.M{"type": "null"}
	pyx.GetM(chained, "properties")["calculationChain"] = pyx.M{"$ref": "#/$defs/calculationChain"}
	pyx.GetM(pyx.GetM(chained, "properties"), "inputs")["maxItems"] = int64(0)
	pyx.GetM(value, "$defs")["row"] = pyx.M{"anyOf": pyx.L{direct, chained}}
	chainNode := pyx.GetM(pyx.GetM(value, "$defs"), "chainNode")
	if chainNode != nil {
		pyx.GetM(pyx.GetM(chainNode, "properties"), "id")["pattern"] = `^[A-Za-z][A-Za-z0-9_-]{0,39}$`
	}
	return value
}

// CanonicalNodeIDs — порт canonical_node_ids(): только альфа-переименование.
func CanonicalNodeIDs(chain any) (any, map[string]string) {
	result := pyx.DeepCopy(chain)
	renames := map[string]string{}
	cm, ok := result.(pyx.M)
	if !ok {
		return result, renames
	}
	nodes, ok := pyx.Get(cm, "nodes").(pyx.L)
	if !ok {
		return result, renames
	}
	ids := []string{}
	for _, n := range nodes {
		nm, ok := n.(pyx.M)
		if !ok {
			return result, renames
		}
		id, ok := nm["id"].(string)
		if !ok || id == "" || len(id) > 180 {
			return result, renames
		}
		ids = append(ids, id)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return result, renames
		}
		seen[id] = true
	}
	used := map[string]bool{}
	for _, id := range ids {
		used[id] = true
	}
	for index, key := range ids {
		if chainNodeIDRe.MatchString(key) {
			continue
		}
		name := "recovered_n" + itoa2(index+1)
		for used[name] {
			name += "_"
		}
		used[name] = true
		renames[key] = name
	}
	for _, n := range nodes {
		nm := n.(pyx.M)
		if to, ok := renames[pyx.GetS(nm, "id")]; ok {
			nm["id"] = to
		}
		for _, b := range pyx.GetL(nm, "inputs") {
			bm, ok := b.(pyx.M)
			if !ok || pyx.GetS(bm, "source") != "node" {
				continue
			}
			if to, ok := renames[pyx.GetS(bm, "nodeId")]; ok {
				bm["nodeId"] = to
			}
		}
	}
	if to, ok := renames[pyx.GetS(cm, "outputNodeId")]; ok {
		cm["outputNodeId"] = to
	}
	return result, renames
}

// NormalizeChainInputs — порт normalize().
func NormalizeChainInputs(wire pyx.M, manifest pyx.M, entities []pyx.M) (pyx.M, pyx.M) {
	original := Digest(wire)
	result := pyx.DeepCopyM(wire)
	facts := map[string]pyx.M{}
	for _, e := range entities {
		facts[pyx.GetS(e, "id")] = e
	}
	changes := pyx.L{}
	rejected := pyx.L{}
	for _, kind := range []string{"rows", "materials"} {
		for index, rowAny := range pyx.GetL(pyx.GetM(result, "outputs"), kind) {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			if pyx.Get(row, "calculationChain") == nil {
				continue
			}
			path := "outputs/" + kind + "/" + itoa2(index) + "/inputs"
			before := pyx.DeepCopyM(row)
			func() {
				defer func() {
					if r := recover(); r != nil {
						code := "direct_bindings_not_redundant"
						if rbErr, ok := r.(*contracts.RuleBlock); ok {
							code = rbErr.Code
						}
						rejected = append(rejected, pyx.M{"rowId": pyx.Get(row, "id"), "path": path,
							"code": truncateStr(code, 150)})
					}
				}()
				chainAny, renames := CanonicalNodeIDs(pyx.Get(row, "calculationChain"))
				if len(pyx.GetL(row, "inputs")) == 0 && len(renames) == 0 {
					return
				}
				candidate := pyx.M{}
				for k, v := range row {
					candidate[k] = v
				}
				candidate["inputs"] = pyx.L{}
				candidate["calculationChain"] = chainAny
				kindName := "work"
				if kind == "materials" {
					kindName = "material"
				}
				candidate["kind"] = kindName
				st, err := formula.ChainStructure(manifest, candidate)
				if err != nil {
					panic(err)
				}
				leaves := map[[2]string]bool{}
				unknowns := []string{}
				for _, n := range st.Nodes() {
					for _, i := range pyx.GetL(n, "inputs") {
						im, _ := i.(pyx.M)
						if im == nil {
							continue
						}
						if pyx.GetS(im, "source") == "entity" {
							leaves[[2]string{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")}] = true
						}
						if pyx.GetS(im, "source") == "unknown" && pyx.GetS(im, "entityId") == "" &&
							pyx.GetS(im, "field") == "" && pyx.GetS(im, "nodeId") == "" && pyx.GetS(im, "conversion") == "none" {
							unknowns = append(unknowns, pyx.GetS(im, "parameter"))
						}
					}
				}
				bindings := pyx.Get(row, "inputs")
				bindingsList, bindingsOK := bindings.(pyx.L)
				redundant := func(binding pyx.M) bool {
					if pyx.GetS(binding, "valueSource") == "unknown" {
						count := 0
						for _, u := range unknowns {
							if u == pyx.GetS(binding, "variable") {
								count++
							}
						}
						return pyx.Get(binding, "entityId") == nil && pyx.Get(binding, "field") == nil && count == 1
					}
					if pyx.GetS(binding, "valueSource") == "entity" {
						if !leaves[[2]string{pyx.GetS(binding, "entityId"), pyx.GetS(binding, "field")}] {
							return false
						}
						if !containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), pyx.GetS(binding, "entityId")) {
							return false
						}
						fact := facts[pyx.GetS(binding, "entityId")]
						if fact == nil {
							return false
						}
						_, ok := pyx.GetM(fact, "values")[pyx.GetS(binding, "field")]
						return ok
					}
					return false
				}
				invalid := !bindingsOK
				if bindingsOK {
					variables := map[string]bool{}
					for _, b := range bindingsList {
						if _, ok := b.(pyx.M); !ok {
							invalid = true
						}
					}
					for _, b := range bindingsList {
						bm, _ := b.(pyx.M)
						if bm == nil {
							continue
						}
						variables[pyx.GetS(bm, "variable")] = true
					}
					if len(variables) != len(bindingsList) {
						invalid = true
					}
					for _, b := range bindingsList {
						bm, _ := b.(pyx.M)
						if bm == nil || !sameKeySetSpec(bm, []string{"variable", "valueSource", "entityId", "field"}) {
							invalid = true
							continue
						}
						variable, ok := bm["variable"].(string)
						if !ok || variable == "" || !redundant(bm) {
							invalid = true
						}
					}
				}
				if invalid {
					panic(contracts.NewBlock("direct_bindings_not_redundant"))
				}
				change := pyx.M{"rowId": pyx.Get(row, "id"), "path": path, "removedInputs": pyx.DeepCopy(bindings),
					"originalRowSha256": Digest(before), "derivedRowSha256": Digest(candidate),
					"chainSha256": Digest(pyx.Get(row, "calculationChain")), "derivedChainSha256": Digest(chainAny),
					"nodeIdRenames": renames}
				row["inputs"] = pyx.L{}
				row["calculationChain"] = chainAny
				changes = append(changes, change)
			}()
		}
	}
	if len(changes) == 0 && len(rejected) == 0 {
		return wire, nil
	}
	report := pyx.M{"version": pyx.Get(ChainInputsPolicy, "version"), "changes": changes, "rejected": rejected,
		"originalWireSha256": original, "derivedWireSha256": Digest(result),
		"valuesChanged": false, "chainChanged": chainChanged(changes), "newModelCalls": int64(0)}
	report["sha256"] = Digest(report)
	return result, report
}

func chainChanged(changes pyx.L) bool {
	for _, c := range changes {
		if len(pyx.GetM(c.(pyx.M), "nodeIdRenames")) > 0 {
			return true
		}
	}
	return false
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// SavedDiagnosticSupported — порт saved_diagnostic_supported().
func SavedDiagnosticSupported(diagnostic pyx.M) bool {
	if pyx.GetS(diagnostic, "role") != "composer" || !pyx.GetB(diagnostic, "paidResponseSaved") {
		return false
	}
	if pyx.GetS(diagnostic, "code") == "chain_has_duplicate_direct_inputs" {
		return true
	}
	if pyx.GetS(diagnostic, "code") != "response_schema_invalid" {
		return false
	}
	return regexp.MustCompile(`^outputs/(?:rows|materials)/\d+/customFormula$`).MatchString(pyx.GetS(diagnostic, "path"))
}

var _ = strings.TrimSpace

package rules

import (
	"encoding/json"
	"regexp"
	"sync"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)


var (
	registryOnce sync.Once
	registry     pyx.M
	registries   map[string]pyx.M
	stages       map[string]pyx.M
	stageIDs     map[string]string
	registryErr  error
)

// Registry — текущий реестр методологии (порт rule_runtime.REGISTRY).
func Registry() pyx.M {
	loadRegistries()
	return registry
}

// Registries — все версии по bundleSha256 (порт REGISTRIES).
func Registries() map[string]pyx.M {
	loadRegistries()
	return registries
}

// RegistryError — ошибка загрузки реестра (nil при успехе).
func RegistryError() error {
	loadRegistries()
	return registryErr
}

func loadRegistries() {
	registryOnce.Do(func() {
		registries = map[string]pyx.M{}
		current, err := loadRegistry("methodology/rules.json")
		if err != nil {
			registryErr = err
			return
		}
		registry = current
		registries[pyx.GetS(current, "bundleSha256")] = current
		versions, _ := assets.FS.ReadDir("methodology/versions")
		for _, e := range versions {
			if e.IsDir() || !regexp.MustCompile(`\.json$`).MatchString(e.Name()) {
				continue
			}
			b, err := loadRegistry("methodology/versions/" + e.Name())
			if err != nil {
				registryErr = err
				return
			}
			registries[pyx.GetS(b, "bundleSha256")] = b
		}
		stages = map[string]pyx.M{}
		stageIDs = map[string]string{}
		for _, s := range pyx.GetL(registry, "stages") {
			sm, _ := s.(pyx.M)
			if sm == nil {
				continue
			}
			stages[pyx.GetS(sm, "id")] = sm
			stageIDs[pyx.GetS(sm, "name")] = pyx.GetS(sm, "id")
		}
	})
}

// loadRegistry — порт rule_runtime.load_registry с проверками хешей и overlay.
func loadRegistry(path string) (pyx.M, error) {
	raw, err := assets.FS.ReadFile(path)
	if err != nil {
		return nil, err
	}
	bundleAny, err := canonjson.ParseCanonical(raw)
	if err != nil {
		return nil, err
	}
	bundle, _ := bundleAny.(pyx.M)
	given := pyx.GetS(bundle, "bundleSha256")
	payload := pyx.M{}
	for k, v := range bundle {
		if k != "bundleSha256" {
			payload[k] = v
		}
	}
	if canonjson.MustSha256(payload) != given {
		return nil, rb("registry_hash_mismatch")
	}
	for _, src := range pyx.GetL(bundle, "sources") {
		sm, _ := src.(pyx.M)
		if sm == nil {
			continue
		}
		text := pyx.GetS(sm, "text")
		runes := []rune(text)
		if canonjson.Sha256String(text) != pyx.GetS(sm, "sha256") {
			return nil, rb("source_hash_mismatch")
		}
		covered := map[int]bool{}
		for _, rule := range pyx.GetL(bundle, "rules") {
			rm, _ := rule.(pyx.M)
			if rm == nil {
				continue
			}
			ref := pyx.GetM(rm, "source")
			if ref == nil || pyx.GetS(ref, "id") != pyx.GetS(sm, "id") {
				continue
			}
			start, end := int(pyx.Num(pyx.Get(ref, "start"))), int(pyx.Num(pyx.Get(ref, "end")))
			if start < 0 || end > len(runes) || string(runes[start:end]) != pyx.GetS(rm, "text") {
				return nil, rb("source_span_mismatch")
			}
			for i := start; i < end; i++ {
				covered[i] = true
			}
		}
		for i, c := range runes {
			if c != ' ' && c != '\t' && c != '\n' && c != '\r' && !covered[i] {
				return nil, rb("source_coverage_gap")
			}
		}
	}
	// Overlay применяется только к корневому rules.json (path == None в python).
	if path == "methodology/rules.json" {
		overlayRaw, err := assets.FS.ReadFile("methodology/registry-overlay.json")
		if err == nil {
			overlayAny, err := canonjson.ParseCanonical(overlayRaw)
			if err != nil {
				return nil, err
			}
			overlay, _ := overlayAny.(pyx.M)
			if pyx.GetS(bundle, "version") == pyx.GetS(overlay, "baseVersion") && given == pyx.GetS(overlay, "baseSha256") {
				decRaw, err := assets.FS.ReadFile("methodology/" + pyx.GetS(overlay, "decisionFile"))
				if err != nil {
					return nil, err
				}
				decisionAny, err := canonjson.ParseCanonical(decRaw)
				if err != nil {
					return nil, err
				}
				decision, _ := decisionAny.(pyx.M)
				if pyx.GetS(decision, "status") != "approved" {
					return nil, rb("decision_not_approved")
				}
				bundle["version"] = pyx.GetS(overlay, "targetVersion")
				bundle["decisions"] = pyx.L{decision}
				var conflicts pyx.L
				for _, c := range pyx.GetL(bundle, "conflicts") {
					cm, _ := c.(pyx.M)
					if cm == nil {
						continue
					}
					if pyx.GetS(cm, "id") == pyx.GetS(decision, "id") {
						cm["status"] = "resolved"
						cm["resolution"] = pyx.Get(decision, "instruction")
						cm["decisionId"] = pyx.Get(decision, "id")
					}
					conflicts = append(conflicts, cm)
				}
				bundle["conflicts"] = conflicts
				for _, rule := range pyx.GetL(bundle, "rules") {
					rm, _ := rule.(pyx.M)
					if rm == nil {
						continue
					}
					for _, id := range pyx.GetL(rm, "conflictIds") {
						if pyx.Str(id) == pyx.GetS(decision, "id") {
							rm["check"] = pyx.GetS(rm, "check") + pyx.GetS(overlay, "checkSuffix")
						}
					}
				}
				payload := pyx.M{}
				for k, v := range bundle {
					if k != "bundleSha256" {
						payload[k] = v
					}
				}
				bundle["bundleSha256"] = canonjson.MustSha256(payload)
			}
			if (pyx.GetS(bundle, "version") == pyx.GetS(overlay, "baseVersion") || pyx.GetS(bundle, "version") == pyx.GetS(overlay, "targetVersion")) &&
				(pyx.GetS(bundle, "version") != pyx.GetS(overlay, "targetVersion") || pyx.GetS(bundle, "bundleSha256") != pyx.GetS(overlay, "targetSha256")) {
				return nil, rb("registry_overlay_mismatch")
			}
		}
	}
	return bundle, nil
}

// RegistryForManifest — порт registry_for_manifest (для закреплённой методологии;
// threeAgentPolicy обрабатывается в three-role слое — этап 3).
func RegistryForManifest(manifest pyx.M) (pyx.M, error) {
	if pyx.Get(manifest, "threeAgentPolicy") != nil {
		return ThreeRoleRegistry(manifest)
	}
	methodology := pyx.GetM(manifest, "methodology")
	if methodology == nil {
		return nil, rb("legacy_methodology_no_registry")
	}
	pin := pyx.GetM(methodology, "ruleSet")
	if pin == nil {
		return nil, rb("legacy_methodology_no_registry")
	}
	reg, ok := Registries()[pyx.GetS(pin, "version")]
	_ = ok
	reg = registries[pyx.GetS(pin, "bundleSha256")]
	if reg == nil || pyx.GetS(pin, "bundleSha256") != pyx.GetS(reg, "bundleSha256") {
		return nil, rb("pinned_registry_unavailable")
	}
	return reg, nil
}

// Scopes — порт scopes.
func Scopes(discipline string, registry pyx.M) []string {
	if registry == nil {
		registry = Registry()
	}
	if discipline == "Смешанный" {
		return strList(pyx.GetL(registry, "supportedScopes"))
	}
	for _, s := range pyx.GetL(registry, "supportedScopes") {
		if pyx.Str(s) == discipline {
			return []string{discipline}
		}
	}
	return []string{}
}

// SelectRules — порт select_rules.
func SelectRules(discipline, stage string, registry pyx.M) (pyx.L, error) {
	if registry == nil {
		registry = Registry()
	}
	if stages[stage] == nil {
		return nil, rb("unknown_stage")
	}
	scopes := Scopes(discipline, registry)
	out := pyx.L{}
	for _, rule := range pyx.GetL(registry, "rules") {
		rm, _ := rule.(pyx.M)
		if rm == nil {
			continue
		}
		scope := pyx.GetS(rm, "scope")
		inScope := scope == "Общие"
		for _, s := range scopes {
			if scope == s {
				inScope = true
			}
		}
		if !inScope {
			continue
		}
		for _, st := range pyx.GetL(rm, "stages") {
			if pyx.Str(st) == stage {
				out = append(out, rm)
				break
			}
		}
	}
	return out, nil
}

// PinnedRules — порт pinned_rules.
func PinnedRules(manifest pyx.M, stage string) (pyx.L, error) {
	registry, err := RegistryForManifest(manifest)
	if err != nil {
		return nil, err
	}
	kit := pyx.GetM(manifest, "kit")
	discipline := ""
	if kit != nil {
		discipline = pyx.GetS(kit, "discipline")
	}
	expected, err := SelectRules(discipline, stage, registry)
	if err != nil {
		return nil, err
	}
	methodology := pyx.GetM(manifest, "methodology")
	pin := pyx.GetM(methodology, "ruleSet")
	pinRuleIDs := map[string]bool{}
	for _, id := range pyx.GetL(pin, "ruleIds") {
		pinRuleIDs[pyx.Str(id)] = true
	}
	all := map[string]bool{}
	scopes := Scopes(discipline, registry)
	for _, rule := range pyx.GetL(registry, "rules") {
		rm, _ := rule.(pyx.M)
		if rm == nil {
			continue
		}
		scope := pyx.GetS(rm, "scope")
		inScope := scope == "Общие"
		for _, s := range scopes {
			if scope == s {
				inScope = true
			}
		}
		if inScope {
			all[pyx.GetS(rm, "id")] = true
		}
	}
	if len(pinRuleIDs) != len(all) {
		return nil, rb("pinned_rule_ids_mismatch")
	}
	for id := range all {
		if !pinRuleIDs[id] {
			return nil, rb("pinned_rule_ids_mismatch")
		}
	}
	if stage != "intake" && stage != "inventory" && stage != "extraction" && len(scopes) == 0 {
		return nil, rb("discipline_methodology_missing")
	}
	expectedIDs := map[string]bool{}
	for _, r := range expected {
		expectedIDs[pyx.GetS(r.(pyx.M), "id")] = true
	}
	var out pyx.L
	for _, rule := range pyx.GetL(registry, "rules") {
		rm, _ := rule.(pyx.M)
		if rm != nil && expectedIDs[pyx.GetS(rm, "id")] {
			out = append(out, rm)
		}
	}
	return out, nil
}

// NormHours — порт norm_hours.
func NormHours(quantity, norm any, height, constrained any) (string, error) {
	q, err := contracts.Number(quantity)
	if err != nil {
		return "", err
	}
	n, err := contracts.Number(norm)
	if err != nil {
		return "", err
	}
	h, err := contracts.Number(height)
	if err != nil {
		return "", err
	}
	c, err := contracts.Number(constrained)
	if err != nil {
		return "", err
	}
	if q.IsNegative() || !n.IsPositive() || !h.IsPositive() || !c.IsPositive() {
		return "", rb("invalid_norm_parameters")
	}
	return q.Mul(n).Mul(h).Mul(c).String(), nil
}

// ValidateRows — порт validate_rows (структурные проверки числовых строк).
func ValidateRows(rows pyx.L, knownFileIDs map[string]bool, registry pyx.M) []string {
	if registry == nil {
		registry = Registry()
	}
	issues := []string{}
	seen := map[[3]string]bool{}
	selected := map[string]bool{}
	for _, r := range pyx.GetL(registry, "rules") {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		scope := pyx.GetS(rm, "scope")
		if scope == "Общие" {
			selected[pyx.GetS(rm, "id")] = true
		}
	}
	for _, rowAny := range rows {
		row, ok := rowAny.(pyx.M)
		if !ok {
			issues = append(issues, "invalid_row")
			continue
		}
		refs := pyx.GetL(row, "sourceRefs")
		bad := false
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil || !knownFileIDs[pyx.GetS(rm, "fileId")] || !isInt(rm["page"]) || pyx.Num(rm["page"]) < 1 {
				bad = true
				break
			}
		}
		if len(refs) == 0 || bad {
			issues = append(issues, "row_source_missing:"+pyx.GetS(row, "id"))
		}
		key := [3]string{pyx.GetS(row, "scope"), pyx.GetS(row, "objectId"), pyx.GetS(row, "operationKey")}
		if key[0] == "" || key[1] == "" || key[2] == "" {
			issues = append(issues, "operation_identity_missing")
		} else if seen[key] {
			issues = append(issues, "duplicate_operation:"+pyx.GetS(row, "id"))
		}
		seen[key] = true
		if kind := pyx.GetS(row, "kind"); kind != "work" && kind != "material" {
			issues = append(issues, "mixed_work_material_row")
		}
		ruleRefs := pyx.GetL(row, "ruleRefs")
		if len(ruleRefs) == 0 {
			issues = append(issues, "row_rule_missing")
		} else {
			bad := false
			for _, id := range ruleRefs {
				// python: selected = rules с scope Общие ИЛИ scope строки
				if !selected[pyx.Str(id)] && !ruleInScope(registry, pyx.Str(id), pyx.GetS(row, "scope")) {
					bad = true
				}
			}
			if bad {
				issues = append(issues, "row_rule_scope_mismatch")
			}
		}
		if pyx.GetB(row, "requiresDesignerApproval") && pyx.GetS(row, "designerApprovalRef") == "" {
			issues = append(issues, "designer_approval_missing")
		}
		if pyx.GetB(row, "forbiddenForHeritage") {
			issues = append(issues, "heritage_restriction")
		}
		if pyx.GetB(row, "coveredByNorm") {
			issues = append(issues, "operation_already_in_full_norm")
		}
		qty, err := contracts.Number(pyx.Get(row, "quantity"))
		if err != nil {
			issues = append(issues, err.(*contracts.RuleBlock).Code)
		} else {
			if qty.IsNegative() {
				issues = append(issues, "negative_quantity")
			}
			precision := (*int)(nil)
			if tid := pyx.GetS(pyx.GetM(row, "calculationReference"), "templateId"); tid != "" && tid != "custom" {
				p := 250
				precision = &p
			}
			if f := pyx.GetS(row, "formula"); f != "" {
				v, ferr := Formula(f, pyx.GetM(row, "inputs"), precision)
				if ferr != nil {
					issues = append(issues, ferr.(*contracts.RuleBlock).Code)
				} else if !v.Equal(qty) {
					issues = append(issues, "quantity_formula_mismatch")
				}
			}
		}
	}
	return pyx.SortedStrings(issues)
}

func ruleInScope(registry pyx.M, id, scope string) bool {
	for _, r := range pyx.GetL(registry, "rules") {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "id") == id && pyx.GetS(rm, "scope") == scope {
			return true
		}
	}
	return false
}

func isInt(v any) bool {
	switch n := v.(type) {
	case json.Number:
		_, err := n.Int64()
		return err == nil
	case float64:
		return n == float64(int64(n))
	case int, int64:
		return true
	}
	return false
}

func strList(l pyx.L) []string {
	out := []string{}
	for _, v := range l {
		out = append(out, pyx.Str(v))
	}
	return out
}

// ThreeRoleRegistry — hook для three-role реестра (порт three_role_methodology);
// подменяется пакетом roles в этапе 3, чтобы избежать цикла импортов.
var ThreeRoleRegistry = func(manifest pyx.M) (pyx.M, error) {
	return nil, rb("three_role_registry_unavailable")
}


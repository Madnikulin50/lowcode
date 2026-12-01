package three

import (
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// RecoverSnapshotEcho — детерминированное восстановление эха снапшота входа.
//
// Локальные модели платформы регулярно копируют в inputSnapshotSha256 другой
// 64-hex хеш из того же запроса (pagePdfSha256 страницы, sha256 файла и т.п.).
// Если возвращённое значение встречается в контексте запроса или в extra
// (доставка оригиналов и т.п.), ответ доказуемо привязан к этому запросу
// (свежесть и происхождение сохраняются), поэтому поле исправляется на точное
// значение, а замена журналируется. Хеш, не встречающийся в запросе
// (чужой/устаревший ответ), остаётся жёсткой ошибкой input_snapshot_mismatch.
func RecoverSnapshotEcho(wire, context pyx.M, extra ...any) (pyx.M, pyx.M) {
	expected := pyx.GetS(context, "inputSnapshotSha256")
	got := pyx.GetS(wire, "inputSnapshotSha256")
	if expected == "" || got == "" || got == expected {
		return wire, nil
	}
	found := hashInContext(context, got)
	for _, e := range extra {
		if !found {
			found = hashInContext(e, got)
		}
	}
	if !found {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["inputSnapshotSha256"] = expected
	return fixed, pyx.M{"returned": got, "expected": expected}
}

// hashInContext — встречается ли строка-хеш среди строковых значений контекста.
func hashInContext(v any, needle string) bool {
	switch t := v.(type) {
	case pyx.M:
		for k, x := range t {
			if k == "inputSnapshotSha256" {
				continue
			}
			if hashInContext(x, needle) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if hashInContext(x, needle) {
				return true
			}
		}
	case string:
		return strings.Contains(t, needle)
	}
	return false
}

// RecoverPartIdEcho — модель опускает или искажает partId (короткий
// идентификатор части). Привязка ответа к запросу уже обеспечена проверкой
// снапшота, поэтому partId детерминированно исправляется на ожидаемый.
func RecoverPartIdEcho(wire, context pyx.M) (pyx.M, pyx.M) {
	expected := pyx.GetS(context, "partId")
	got := pyx.GetS(wire, "partId")
	if expected == "" || got == expected {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["partId"] = expected
	return fixed, pyx.M{"returned": got, "expected": expected}
}

// RecoverUnknownRowRefs — модель привязывает вопрос (unknowns) к rowId,
// которого нет среди строк/материалов её же ответа. Несуществующие ссылки
// отбрасываются (сам вопрос сохраняется), замена журналируется.
func RecoverUnknownRowRefs(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	allowed := map[string]bool{}
	for _, key := range []string{"rows", "materials"} {
		for _, r := range pyx.GetL(outputs, key) {
			if rm, ok := r.(pyx.M); ok {
				allowed[pyx.GetS(rm, "id")] = true
			}
		}
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) == 0 {
		return wire, nil
	}
	changed := false
	dropped := []string{}
	fixedUnknowns := make(pyx.L, 0, len(unknowns))
	for _, qAny := range unknowns {
		q, ok := qAny.(pyx.M)
		if !ok {
			fixedUnknowns = append(fixedUnknowns, qAny)
			continue
		}
		refs := pyx.GetL(q, "rowIds")
		kept := pyx.L{}
		for _, r := range refs {
			if allowed[pyx.Str(r)] {
				kept = append(kept, r)
			} else {
				dropped = append(dropped, pyx.Str(r))
				changed = true
			}
		}
		if len(kept) != len(refs) {
			qc := pyx.DeepCopyM(q)
			qc["rowIds"] = kept
			fixedUnknowns = append(fixedUnknowns, qc)
		} else {
			fixedUnknowns = append(fixedUnknowns, q)
		}
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["unknowns"] = fixedUnknowns
	return fixed, pyx.M{"droppedRowIds": dropped}
}

// RecoverDuplicateRuleChecks — локальные модели иногда повторяют проверку
// одного правила. Дубли схлопываются детерминированно: побеждает первый
// вердикт, но needs_review любого дубля важнее (консервативный выбор);
// замена журналируется. Отсутствующие правила остаются жёсткой ошибкой
// coverage-проверок дальше по контракту.
func RecoverDuplicateRuleChecks(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	checks, ok := outputs["ruleChecks"].(pyx.L)
	if !ok || len(checks) == 0 {
		return wire, nil
	}
	order := []string{}
	byID := map[string]pyx.M{}
	duplicates := []string{}
	for _, cAny := range checks {
		c, ok := cAny.(pyx.M)
		if !ok {
			return wire, nil
		}
		id := pyx.GetS(c, "ruleId")
		if prev, seen := byID[id]; seen {
			duplicates = append(duplicates, id)
			if pyx.GetS(prev, "status") != "needs_review" && pyx.GetS(c, "status") == "needs_review" {
				byID[id] = c
			}
			continue
		}
		order = append(order, id)
		byID[id] = c
	}
	if len(duplicates) == 0 {
		return wire, nil
	}
	deduped := make(pyx.L, 0, len(order))
	for _, id := range order {
		deduped = append(deduped, byID[id])
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["ruleChecks"] = deduped
	return fixed, pyx.M{"duplicateRuleIds": duplicates}
}

// RecoverRuleCheckCoverage — локальные модели часто оценивают не все
// переданные правила (сводят их в один общий вердикт) и/или выдумывают
// несуществующие ruleId. Детерминированная нормализация: неизвестные
// идентификаторы отбрасываются, для пропущенных обязательных правил
// добавляется консервативный вердикт needs_review («не проверено моделью») —
// ни одно правило не может молча стать pass. Замены журналируются.
func RecoverRuleCheckCoverage(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	required := []string{}
	for _, id := range pyx.GetL(context, "requiredRuleIds") {
		required = append(required, pyx.Str(id))
	}
	if len(required) == 0 {
		return wire, nil
	}
	requiredSet := map[string]bool{}
	for _, id := range required {
		requiredSet[id] = true
	}
	checks, _ := outputs["ruleChecks"].(pyx.L)
	kept := pyx.L{}
	seen := map[string]bool{}
	dropped := []string{}
	for _, cAny := range checks {
		c, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		id := pyx.GetS(c, "ruleId")
		if !requiredSet[id] {
			dropped = append(dropped, id)
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		kept = append(kept, c)
	}
	missing := []string{}
	for _, id := range required {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	if len(dropped) == 0 && len(missing) == 0 {
		return wire, nil
	}
	for _, id := range missing {
		kept = append(kept, pyx.M{"ruleId": id, "status": "needs_review",
			"reason": "Правило не проверено моделью при чтении — требуется проверка ревьюером.",
			"rowIds": pyx.L{}})
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["ruleChecks"] = kept
	return fixed, pyx.M{"droppedRuleIds": dropped, "filledRuleIds": missing}
}

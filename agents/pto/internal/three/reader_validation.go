// Порт reader_validation.py: инкрементальные программные проверки источников.
// Никогда не часть provider-запроса.
package three

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// ReaderValidationVersion — порт VERSION.
const ReaderValidationVersion = "INZH-READER-VALIDATION-2026.11-06.2"

type sourceCheckEntry struct {
	key     string
	numeric pyx.M
	name    pyx.M
}

// SourceChecks — порт SourceChecks.
type SourceChecks struct {
	runner     *RoleExecutor
	pageHashes map[pyx.RefKey]string
	cache      map[string]*sourceCheckEntry
	pages      map[pyx.RefKey]pyx.M
	checked    int
	reused     int
	inherited  int
	elapsedMs  int64
	updates    []pyx.M
}

// NewSourceChecks — конструктор; parent — результат родителя для restore.
func NewSourceChecks(runner *RoleExecutor, prepared pyx.M, parent pyx.M) *SourceChecks {
	sc := &SourceChecks{runner: runner, pageHashes: map[pyx.RefKey]string{},
		cache: map[string]*sourceCheckEntry{}, pages: map[pyx.RefKey]pyx.M{}}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm, _ := p.(pyx.M)
		if pm != nil {
			sc.pageHashes[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pyx.GetS(pm, "pagePdfSha256")
		}
	}
	if parent != nil {
		sc.restore(parent)
	}
	return sc
}

// Key — порт key().
func (sc *SourceChecks) Key(entity pyx.M, answers pyx.L) string {
	refs := []pyx.L{}
	seen := map[pyx.RefKey]bool{}
	for _, r := range pyx.GetL(entity, "sourceRefs") {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
		if !seen[k] {
			seen[k] = true
			refs = append(refs, pyx.L{k.FileID, k.Page})
		}
	}
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0 && (refs[j][0].(string) < refs[j-1][0].(string) ||
			(refs[j][0].(string) == refs[j-1][0].(string) && refs[j][1].(int64) < refs[j-1][1].(int64))); j-- {
			refs[j], refs[j-1] = refs[j-1], refs[j]
		}
	}
	entityAnswers := pyx.L{}
	for _, a := range answers {
		if pyx.GetS(a.(pyx.M), "entityId") == pyx.GetS(entity, "id") {
			entityAnswers = append(entityAnswers, a)
		}
	}
	pageKeys := pyx.L{}
	for _, r := range refs {
		k := pyx.RefKey{FileID: r[0].(string), Page: r[1].(int64)}
		pageKeys = append(pageKeys, pyx.L{k.FileID, k.Page, sc.pageHashes[k]})
	}
	return Digest(pyx.L{ReaderValidationVersion, prep.PageReadingPolicy, entity, entityAnswers, pageKeys})
}

// restore — порт _restore().
func (sc *SourceChecks) restore(parent pyx.M) {
	numbers := pyx.GetM(parent, "numericSourceReview")
	names := pyx.GetM(parent, "sourceNameReview")
	if numbers == nil || names == nil {
		return
	}
	if canonjson.MustCanonical(pyx.Get(parent, "pageReadingPolicy")) != canonjson.MustCanonical(prep.PageReadingPolicy) {
		return
	}
	for _, r := range []pyx.M{numbers, names} {
		rest := pyx.M{}
		for k, v := range r {
			if k != "sha256" {
				rest[k] = v
			}
		}
		if pyx.GetS(r, "sha256") != Digest(rest) {
			return
		}
	}
	for _, p := range pyx.GetL(pyx.GetM(parent, "cabinetProof"), "readingEvidence") {
		pm, _ := p.(pyx.M)
		if pm == nil {
			continue
		}
		key := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
		rest := pyx.M{}
		for k, v := range pm {
			if k != "sha256" {
				rest[k] = v
			}
		}
		if sc.pageHashes[key] == pyx.GetS(pm, "pagePdfSha256") && pyx.GetS(pm, "sha256") == Digest(rest) {
			sc.pages[key] = pyx.DeepCopyM(pm)
		}
	}
	metadata := pyx.GetM(parent, "readerValidation")
	answers := pyx.GetL(parent, "parameterAnswers")
	for _, e := range pyx.GetL(parent, "effectiveFacts") {
		entity, _ := e.(pyx.M)
		if entity == nil {
			continue
		}
		refsOK := true
		for _, r := range pyx.GetL(entity, "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			if _, ok := sc.pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}]; !ok {
				refsOK = false
			}
		}
		if !refsOK {
			continue
		}
		key := sc.Key(entity, answers)
		numeric := pyx.M{}
		for k, v := range numbers {
			if k != "sha256" {
				numeric[k] = pyx.DeepCopy(v)
			}
		}
		numericChecks := pyx.L{}
		for _, c := range pyx.GetL(numeric, "checks") {
			if pyx.GetS(c.(pyx.M), "entityId") == pyx.GetS(entity, "id") {
				numericChecks = append(numericChecks, c)
			}
		}
		numeric["checks"] = numericChecks
		corrections := pyx.L{}
		for _, c := range pyx.GetL(numeric, "proposedCorrections") {
			if pyx.GetS(c.(pyx.M), "entityId") == pyx.GetS(entity, "id") {
				corrections = append(corrections, c)
			}
		}
		numeric["proposedCorrections"] = corrections
		numeric["sha256"] = Digest(numeric)
		name := pyx.M{}
		for k, v := range names {
			if k != "sha256" {
				name[k] = pyx.DeepCopy(v)
			}
		}
		nameChecks := pyx.L{}
		for _, c := range pyx.GetL(name, "checks") {
			if pyx.GetS(c.(pyx.M), "entityId") == pyx.GetS(entity, "id") {
				nameChecks = append(nameChecks, c)
			}
		}
		name["checks"] = nameChecks
		name["sha256"] = Digest(name)
		if pyx.GetS(metadata, "version") == ReaderValidationVersion &&
			pyx.GetS(pyx.GetM(metadata, "entityInputs"), pyx.GetS(entity, "id")) == key {
			sc.cache[pyx.GetS(entity, "id")] = &sourceCheckEntry{key, numeric, name}
		} else {
			// Локальная миграция старых чекпоинтов: воспроизвести проверки из
			// сохранённого доказательства без чтения PDF.
			pages := sc.entityPages(entity)
			fresh := vor.NumericReviewResult(pyx.L{entity}, pages, answers)
			freshName := vor.NameReview([]pyx.M{entity}, pages, fresh)
			if canonjson.MustCanonical(fresh) == canonjson.MustCanonical(numeric) &&
				canonjson.MustCanonical(freshName) == canonjson.MustCanonical(name) {
				sc.cache[pyx.GetS(entity, "id")] = &sourceCheckEntry{key, fresh, freshName}
			}
		}
	}
	sc.inherited = len(sc.cache)
}

func (sc *SourceChecks) entityPages(entity pyx.M) pyx.L {
	pages := pyx.L{}
	for _, r := range pyx.GetL(entity, "sourceRefs") {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		if p := sc.pages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}]; p != nil {
			pages = append(pages, p)
		}
	}
	return pages
}

// Update — порт update().
func (sc *SourceChecks) Update(state pyx.M) pyx.M {
	started := time.Now()
	entities := toMList(pyx.GetL(state, "entities"))
	answers := pyx.GetL(state, "parameterAnswers")
	inputs := map[string]string{}
	changed := []pyx.M{}
	for _, e := range entities {
		inputs[pyx.GetS(e, "id")] = sc.Key(e, answers)
		if entry := sc.cache[pyx.GetS(e, "id")]; entry == nil || entry.key != inputs[pyx.GetS(e, "id")] {
			changed = append(changed, e)
		}
	}
	// Изменённая привязка на сохранённой компактной странице требует полного aid.
	refs := pyx.L{}
	seenRefs := map[pyx.RefKey]bool{}
	for _, e := range changed {
		for _, r := range pyx.GetL(e, "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
			if !seenRefs[k] {
				seenRefs[k] = true
				refs = append(refs, pyx.M{"fileId": k.FileID, "page": k.Page, "region": nil})
			}
		}
	}
	if len(refs) > 0 {
		for _, page := range sc.runner.PageEvidence(refs) {
			pm := page.(pyx.M)
			sc.pages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
		}
	}
	for _, entity := range changed {
		pages := sc.entityPages(entity)
		if bindNativeSourceTokens(entity, pages) {
			inputs[pyx.GetS(entity, "id")] = sc.Key(entity, answers)
		}
		numeric := vor.NumericReviewResult(pyx.L{entity}, pages, answers)
		sc.cache[pyx.GetS(entity, "id")] = &sourceCheckEntry{inputs[pyx.GetS(entity, "id")], numeric,
			vor.NameReview([]pyx.M{entity}, pages, numeric)}
	}
	// Только текущие сущности (порт пересборки cache).
	current := map[string]*sourceCheckEntry{}
	for _, e := range entities {
		if entry := sc.cache[pyx.GetS(e, "id")]; entry != nil {
			current[pyx.GetS(e, "id")] = entry
		}
	}
	sc.cache = current
	numeric := vor.NumericReviewResult(pyx.L{}, pyx.L{}, pyx.L{})
	names := vor.NameReview(nil, pyx.L{}, numeric)
	numericChecks := pyx.L{}
	corrections := pyx.L{}
	nameChecks := pyx.L{}
	for _, e := range entities {
		entry := sc.cache[pyx.GetS(e, "id")]
		numericChecks = append(numericChecks, pyx.GetL(entry.numeric, "checks")...)
		corrections = append(corrections, pyx.GetL(entry.numeric, "proposedCorrections")...)
		nameChecks = append(nameChecks, pyx.GetL(entry.name, "checks")...)
	}
	numeric["checks"] = numericChecks
	numeric["proposedCorrections"] = corrections
	names["checks"] = nameChecks
	for _, report := range []pyx.M{numeric, names} {
		delete(report, "sha256")
		report["sha256"] = Digest(report)
	}
	used := pyx.L{}
	seenUsed := map[pyx.RefKey]bool{}
	for _, e := range entities {
		for _, r := range pyx.GetL(e, "sourceRefs") {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
			if !seenUsed[k] {
				seenUsed[k] = true
				if p := sc.pages[k]; p != nil {
					used = append(used, p)
				}
			}
		}
	}
	state["readingEvidence"] = used
	state["numericSourceReview"] = numeric
	state["sourceNameReview"] = names
	sc.checked += len(changed)
	sc.reused += len(entities) - len(changed)
	sc.elapsedMs += time.Since(started).Milliseconds()
	changedIDs := pyx.L{}
	for _, e := range changed {
		changedIDs = append(changedIDs, pyx.Get(e, "id"))
	}
	sc.updates = append(sc.updates, pyx.M{"checkedEntityIds": changedIDs,
		"reusedEntities": int64(len(entities) - len(changed))})
	inputMap := pyx.M{}
	for id, key := range inputs {
		inputMap[id] = key
	}
	return inputMap
}

// Report — порт report().
func (sc *SourceChecks) Report() pyx.M {
	entityInputs := pyx.M{}
	for id, entry := range sc.cache {
		entityInputs[id] = entry.key
	}
	return pyx.M{"version": ReaderValidationVersion, "checkedEntities": int64(sc.checked),
		"reusedEntities": int64(sc.reused), "inheritedEntities": int64(sc.inherited),
		"sourceCheckMs": sc.elapsedMs, "entityInputs": entityInputs}
}

// bindNativeSourceTokens — детерминированная привязка числовых полей сущности
// к токенам её sourceRefs, когда модель не передала sourceTokens: точное
// совпадение значения (SourceDecimal) и единицы (Unit) в nativeLines (либо
// ocrLines с confidence 80..100 без конфликта с native). Существующие якоря
// не перезаписываются; при отсутствии точного совпадения поле остаётся без
// привязки (source_binding_missing).
func bindNativeSourceTokens(entity pyx.M, pages pyx.L) bool {
	if entity == nil {
		return false
	}
	values, _ := pyx.Get(entity, "values").(pyx.M)
	if len(values) == 0 {
		return false
	}
	allowedSet := pyx.RefKeys(pyx.GetL(entity, "sourceRefs"))
	if len(allowedSet) == 0 {
		return false
	}
	allowed := make([]pyx.RefKey, 0, len(allowedSet))
	for k := range allowedSet {
		allowed = append(allowed, k)
	}
	sort.Slice(allowed, func(i, j int) bool {
		if allowed[i].FileID != allowed[j].FileID {
			return allowed[i].FileID < allowed[j].FileID
		}
		return allowed[i].Page < allowed[j].Page
	})
	index := map[pyx.RefKey]pyx.M{}
	for _, p := range pages {
		pm, _ := p.(pyx.M)
		if pm != nil {
			index[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
		}
	}
	existing := vor.SourceTokens(entity)
	var resolved pyx.M
	for _, field := range pyx.SortedKeys(values) {
		if len(pyx.GetL(existing, field)) > 0 {
			continue
		}
		val := values[field]
		if val == nil {
			continue
		}
		valDec, err := vor.SourceDecimal(val)
		if err != nil {
			continue
		}
		fieldUnit := vor.ParameterUnit(entity, field)
		unitNorm := vor.Unit(fieldUnit)
		if unitNorm == "" || unitNorm == "1" {
			continue
		}
		allowBare := unitNorm == vor.Unit(pyx.Get(entity, "unit"))
		anchors := pyx.L{}
		for _, k := range allowed {
			page, ok := index[k]
			if !ok {
				continue
			}
			tok := matchNamedNativeToken(page, "nativeLines", valDec, unitNorm, allowBare, pyx.GetS(entity, "name"))
			if tok == nil {
				tok = matchUnconflictedOCRToken(page, valDec, unitNorm, allowBare)
			}
			if tok != nil {
				anchors = append(anchors, pyx.M{"fileId": k.FileID, "page": k.Page, "tokenId": pyx.GetS(tok, "id")})
			}
		}
		if len(anchors) > 0 {
			if resolved == nil {
				resolved = pyx.M{}
			}
			resolved[field] = anchors
		}
	}
	if len(resolved) == 0 {
		return false
	}
	st, _ := pyx.Get(entity, "sourceTokens").(pyx.M)
	if st == nil {
		st = pyx.M{}
		entity["sourceTokens"] = st
	}
	for field, anchors := range resolved {
		if len(pyx.GetL(st, field)) == 0 {
			st[field] = anchors
		}
	}
	return true
}

func tokenValueUnitMatch(tm pyx.M, valDec decimal.Decimal, unitNorm string, allowBare bool) bool {
	litDec, err := vor.SourceDecimal(pyx.Get(tm, "literal"))
	if err != nil || !litDec.Equal(valDec) {
		return false
	}
	tu := pyx.Get(tm, "unit")
	if tu == nil || pyx.Str(tu) == "" {
		return allowBare
	}
	return vor.Unit(tu) == unitNorm
}

func matchNativeToken(page pyx.M, kind string, valDec decimal.Decimal, unitNorm string, allowBare bool) pyx.M {
	for _, lAny := range pyx.GetL(page, kind) {
		lm, _ := lAny.(pyx.M)
		if lm == nil {
			continue
		}
		for _, tAny := range pyx.GetL(lm, "tokens") {
			tm, _ := tAny.(pyx.M)
			if tm != nil && tokenValueUnitMatch(tm, valDec, unitNorm, allowBare) {
				return tm
			}
		}
	}
	return nil
}

func matchUnconflictedOCRToken(page pyx.M, valDec decimal.Decimal, unitNorm string, allowBare bool) pyx.M {
	for _, lAny := range pyx.GetL(page, "ocrLines") {
		lm, _ := lAny.(pyx.M)
		if lm == nil {
			continue
		}
		if conf := pyx.Num(pyx.Get(lm, "confidence")); conf < 80 || conf > 100 {
			continue
		}
		for _, tAny := range pyx.GetL(lm, "tokens") {
			tm, _ := tAny.(pyx.M)
			if tm == nil || !tokenValueUnitMatch(tm, valDec, unitNorm, allowBare) {
				continue
			}
			conflict := false
			for _, nlAny := range pyx.GetL(page, "nativeLines") {
				nlm, _ := nlAny.(pyx.M)
				if nlm == nil {
					continue
				}
				for _, nAny := range pyx.GetL(nlm, "tokens") {
					nm, _ := nAny.(pyx.M)
					if nm == nil || !vor.OverlapBBox(pyx.GetL(nm, "bboxPt"), pyx.GetL(tm, "bboxPt")) {
						continue
					}
					if nv, err := vor.SourceDecimal(pyx.Get(nm, "literal")); err == nil && !nv.Equal(valDec) {
						conflict = true
					}
				}
			}
			if !conflict {
				return tm
			}
		}
	}
	return nil
}

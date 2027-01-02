package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
)

// Сервис инцидентов шифровальщиков (specs/009-ransomware-detection).
// Единая серверная логика для REST-хендлеров, инструментов чата/MCP и
// syslog-сканера (anomaly/service/ransom_syslog.go). Инциденты хранятся
// compose-модулем ransom_incidents в пространстве backup — см. data-model.md.

// Индиректоры над DefaultRecord — позволяют unit-тестам подменять
// хранение, не трогая глобальный конкретный сервис (*record).
var ransomFindByID = func(ctx context.Context, nsID, moduleID, recordID uint64) (*types.Record, *types.RecordValueErrorSet, error) {
	return DefaultRecord.FindByID(ctx, nsID, moduleID, recordID)
}
var ransomFind = func(ctx context.Context, flt types.RecordFilter) (types.RecordSet, types.RecordFilter, error) {
	return DefaultRecord.Find(ctx, flt)
}
var ransomCreate = func(ctx context.Context, rec *types.Record) (*types.Record, *types.RecordValueErrorSet, error) {
	return DefaultRecord.Create(ctx, rec)
}
var ransomUpdate = func(ctx context.Context, rec *types.Record) (*types.Record, *types.RecordValueErrorSet, error) {
	return DefaultRecord.Update(ctx, rec)
}

// RansomLoadIncident — загрузка инцидента и поля status для REST-слоя
// (var — точка подмены в тестах без полного compose-стека).
var RansomLoadIncident = func(ctx context.Context, nsID, incidentID uint64) (*types.Record, *types.ModuleField, error) {
	mod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, fmt.Errorf("ransom modules are not provisioned in namespace %d", nsID)
	}
	rec, _, err := ransomFindByID(ctx, nsID, mod.ID, incidentID)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range mod.Fields {
		if f.Name == "status" {
			return rec, f, nil
		}
	}
	return rec, nil, nil
}

// RansomSyslogScan — запуск syslog-сканера ransomware (specs/009).
// Инъектируется из anomaly/service при инициализации (compose/service не
// может импортировать anomaly/service — цикл); до инъекции честная ошибка.
var RansomSyslogScan = func(ctx context.Context, nsID uint64, windowSec int) (map[string]interface{}, error) {
	return nil, fmt.Errorf("anomaly scanner is not initialized")
}

// RansomIncidentAuthorizeStatusChange — точка проверки RBAC на смену статуса
// инцидента. По умолчанию — права compose (update записи + update поля
// status); переопределяется в тестах.
var RansomIncidentAuthorizeStatusChange = func(ctx context.Context, rec *types.Record, statusField *types.ModuleField) bool {
	if DefaultAccessControl == nil || rec == nil {
		return false
	}
	if !DefaultAccessControl.CanUpdateRecord(ctx, rec) {
		return false
	}
	if statusField != nil && !DefaultAccessControl.CanUpdateRecordValueOnModuleField(ctx, statusField) {
		return false
	}
	return true
}

func ransomQL(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return `'` + s + `'`
}

func ransomValue(rec *types.Record, name string) string {
	if rec == nil {
		return ""
	}
	v := rec.Values.Get(name, 0)
	if v == nil {
		return ""
	}
	return v.Value
}

// setRansomValue меняет значение поля записи, помечая его Updated для
// штатного прохождения через DefaultRecord.Update (RBAC, ревизии, кэш).
func setRansomValue(rec *types.Record, name, value string) {
	if v := rec.Values.Get(name, 0); v != nil {
		if v.Value != value {
			if v.OldValue == "" {
				v.OldValue = v.Value
			}
			v.Value = value
			v.Updated = true
		}
		return
	}
	rec.Values = append(rec.Values, &types.RecordValue{Name: name, Value: value, Updated: true})
}

// LookupRansomModule находит модуль по handle в namespace (например
// ransom_incidents / sources / snapshots). Второе значение — false, если
// модули фичи ещё не провижинированы (сканер тогда молча пропускается).
func LookupRansomModule(ctx context.Context, nsID uint64, handle string) (*types.Module, bool, error) {
	if DefaultStore == nil {
		return nil, false, fmt.Errorf("store is not initialized")
	}
	m, err := store.LookupComposeModuleByNamespaceIDHandle(ctx, DefaultStore, nsID, handle)
	if err != nil || m == nil {
		return nil, false, nil
	}
	return m, true, nil
}

// RansomNamespaceID — ID пространства backup (по slug).
func RansomNamespaceID(ctx context.Context) (uint64, error) {
	if DefaultStore == nil {
		return 0, fmt.Errorf("store is not initialized")
	}
	ns, err := store.LookupComposeNamespaceBySlug(ctx, DefaultStore, "backup")
	if err != nil || ns == nil {
		return 0, fmt.Errorf("namespace slug backup not found")
	}
	return ns.ID, nil
}

func ransomActiveQuery(in RansomIncidentInput) string {
	active := fmt.Sprintf("(status = %s OR status = %s OR status = %s)",
		ransomQL(RansomStatusNew), ransomQL(RansomStatusAcknowledged), ransomQL(RansomStatusContained))
	if in.SourceID > 0 {
		subj := fmt.Sprintf("source = %s", ransomQL(strconv.FormatUint(in.SourceID, 10)))
		if h := strings.TrimSpace(in.Hostname); h != "" {
			subj = fmt.Sprintf("(%s OR hostname = %s)", subj, ransomQL(h))
		}
		return fmt.Sprintf("%s AND %s", subj, active)
	}
	return fmt.Sprintf("hostname = %s AND %s", ransomQL(strings.TrimSpace(in.Hostname)), active)
}

// findActiveIncident — самый свежий активный инцидент субъекта.
func findActiveIncident(ctx context.Context, mod *types.Module, in RansomIncidentInput) (*types.Record, error) {
	f := types.RecordFilter{
		NamespaceID: mod.NamespaceID,
		ModuleID:    mod.ID,
		Query:       ransomActiveQuery(in),
	}
	f.Limit = 5
	f.Sort = filter.SortExprSet{&filter.SortExpr{Column: "last_signal_at", Descending: true}}
	set, _, err := ransomFind(ctx, f)
	if err != nil || len(set) == 0 {
		return nil, err
	}
	return set[0], nil
}

// cooldownSuppresses — true, если слабый сигнал подавляется cooldown'ом
// последнего закрытого инцидента субъекта (data-model.md §1/§6).
func cooldownSuppresses(ctx context.Context, mod *types.Module, in RansomIncidentInput, now time.Time) (bool, error) {
	weak := ransomSeverityRank(in.Severity) <= 2 &&
		(in.SignalSource == RansomSignalDelta || in.SignalSource == RansomSignalEntropy || in.SignalSource == RansomSignalSyslog)
	if !weak {
		return false, nil
	}
	f := types.RecordFilter{NamespaceID: mod.NamespaceID, ModuleID: mod.ID}
	if in.SourceID > 0 {
		f.Query = fmt.Sprintf("source = %s", ransomQL(strconv.FormatUint(in.SourceID, 10)))
	} else {
		f.Query = fmt.Sprintf("hostname = %s", ransomQL(strings.TrimSpace(in.Hostname)))
	}
	f.Query += fmt.Sprintf(" AND (status = %s OR status = %s)", ransomQL(RansomStatusResolved), ransomQL(RansomStatusFalsePositive))
	f.Limit = 1
	f.Sort = filter.SortExprSet{&filter.SortExpr{Column: "resolved_at", Descending: true}}
	set, _, err := ransomFind(ctx, f)
	if err != nil || len(set) == 0 {
		return false, err
	}
	until, _ := time.Parse(time.RFC3339, ransomValue(set[0], "cooldown_until"))
	return !until.IsZero() && now.Before(until), nil
}

// findCleanSnapshot — последний чистый снапшот источника (до атаки):
// restorable, без ransom suspicious/infected, без AV-infected (data-model §6).
func findCleanSnapshot(ctx context.Context, nsID, sourceID uint64) (uint64, error) {
	if sourceID == 0 {
		return 0, nil
	}
	mod, ok, err := LookupRansomModule(ctx, nsID, "snapshots")
	if err != nil || !ok {
		return 0, err
	}
	q := fmt.Sprintf("source = %s AND restorable = '1'", ransomQL(strconv.FormatUint(sourceID, 10)))
	q += fmt.Sprintf(" AND (ransom_status != %s AND ransom_status != %s)", ransomQL(RansomVerdictSuspicious), ransomQL(RansomVerdictInfected))
	q += " AND scan_status != 'infected'"
	f := types.RecordFilter{NamespaceID: nsID, ModuleID: mod.ID, Query: q}
	f.Limit = 1
	f.Sort = filter.SortExprSet{&filter.SortExpr{Column: "createdAt", Descending: true}}
	set, _, err := ransomFind(ctx, f)
	if err != nil || len(set) == 0 {
		return 0, err
	}
	return set[0].ID, nil
}

// UpsertRansomIncident создаёт новый активный инцидент или дополняет
// существующий (дедупликация, эскалация, cooldown) и синхронизирует
// блокировку источника. Возвращает запись и флаг создания.
func UpsertRansomIncident(ctx context.Context, nsID uint64, in RansomIncidentInput) (*types.Record, bool, error) {
	mod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, fmt.Errorf("ransom modules are not provisioned in namespace %d", nsID)
	}
	now := time.Now().UTC()
	nowS := now.Format(time.RFC3339)
	if in.Confidence < 0 {
		in.Confidence = 0
	}
	if in.Confidence > 100 {
		in.Confidence = 100
	}
	in.Evidence = SanitizeRansomEvidence(in.Evidence)

	existing, err := findActiveIncident(ctx, mod, in)
	if err != nil {
		return nil, false, err
	}

	if existing == nil {
		suppressed, err := cooldownSuppresses(ctx, mod, in, now)
		if err != nil {
			return nil, false, err
		}
		if suppressed {
			return nil, false, nil
		}
		cleanID := in.CleanSnapshotID
		if cleanID == 0 {
			cleanID, err = findCleanSnapshot(ctx, nsID, in.SourceID)
			if err != nil {
				return nil, false, err
			}
		}
		subject := strings.TrimSpace(in.Hostname)
		if in.SourceID > 0 {
			subject = strconv.FormatUint(in.SourceID, 10)
		}
		name := fmt.Sprintf("Ransomware: %s (%s)", subject, firstRansomString(in.Detector, in.SignalSource))
		hostKey := "host:" + strings.ToLower(strings.TrimSpace(in.Hostname))
		if in.SourceID > 0 {
			hostKey = "source:" + strconv.FormatUint(in.SourceID, 10)
		}
		rec := &types.Record{NamespaceID: nsID, ModuleID: mod.ID, Values: types.RecordValueSet{
			{Name: "name", Value: name},
			{Name: "severity", Value: in.Severity},
			{Name: "status", Value: RansomStatusNew},
			{Name: "confidence", Value: strconv.Itoa(in.Confidence)},
			{Name: "signal_source", Value: in.SignalSource},
			{Name: "hostname", Value: in.Hostname},
			{Name: "host_key", Value: hostKey},
			{Name: "first_signal_at", Value: nowS},
			{Name: "last_signal_at", Value: nowS},
			{Name: "detectors", Value: in.Detector},
			{Name: "evidence", Value: marshalRansomJSON(in.Evidence)},
			{Name: "history", Value: marshalRansomJSON([]map[string]interface{}{{
				"at": nowS, "by": "system", "from": "", "to": RansomStatusNew,
				"comment": "signal: " + in.Detector,
			}})},
		}}
		if in.SourceID > 0 {
			rec.Values = append(rec.Values, &types.RecordValue{Name: "source", Value: strconv.FormatUint(in.SourceID, 10)})
		}
		if cleanID > 0 {
			rec.Values = append(rec.Values, &types.RecordValue{Name: "clean_snapshot", Value: strconv.FormatUint(cleanID, 10)})
		}
		out, _, err := ransomCreate(ctx, rec)
		if err != nil {
			return nil, false, err
		}
		if err = SyncSourceRansomLock(auth.SetIdentityToContext(ctx, auth.ServiceUser()), nsID, in.SourceID); err != nil {
			return out, true, err
		}
		return out, true, nil
	}

	// Слияние с существующим активным инцидентом.
	setRansomValue(existing, "last_signal_at", nowS)
	prevSev := ransomValue(existing, "severity")
	if ransomSeverityRank(in.Severity) > ransomSeverityRank(prevSev) {
		setRansomValue(existing, "severity", in.Severity)
	}
	prevConf, _ := strconv.Atoi(ransomValue(existing, "confidence"))
	if in.Confidence > prevConf {
		setRansomValue(existing, "confidence", strconv.Itoa(in.Confidence))
	}
	prevSource := ransomValue(existing, "signal_source")
	if prevSource != RansomSignalCorrelated && prevSource != in.SignalSource {
		setRansomValue(existing, "signal_source", RansomSignalCorrelated)
	}
	setRansomValue(existing, "detectors", mergeRansomDetectors(ransomValue(existing, "detectors"), in.Detector))
	setRansomValue(existing, "evidence", mergeRansomEvidenceJSON(ransomValue(existing, "evidence"), in.Evidence))
	setRansomValue(existing, "history", appendRansomHistory(ransomValue(existing, "history"), map[string]interface{}{
		"at": nowS, "by": "system",
		"from":    prevSev + "/" + ransomValue(existing, "status"),
		"to":      ransomValue(existing, "severity") + "/" + ransomValue(existing, "status"),
		"comment": "signal: " + in.Detector,
	}))
	if in.SourceID > 0 && ransomValue(existing, "source") == "" {
		setRansomValue(existing, "source", strconv.FormatUint(in.SourceID, 10))
	}
	out, _, err := ransomUpdate(ctx, existing)
	if err != nil {
		return nil, false, err
	}
	if err = SyncSourceRansomLock(auth.SetIdentityToContext(ctx, auth.ServiceUser()), nsID, in.SourceID); err != nil {
		return out, false, err
	}
	return out, false, nil
}

// SetRansomIncidentStatus — операторская смена статуса (таблица переходов
// data-model.md §1). RBAC проверяет вызывающий слой через
// RansomIncidentAuthorizeStatusChange до вызова. Var (не func) — точка
// подмены в REST-тестах.
var SetRansomIncidentStatus = func(ctx context.Context, nsID, incidentID uint64, status, comment, actor string) (*types.Record, error) {
	mod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ransom modules are not provisioned in namespace %d", nsID)
	}
	rec, _, err := ransomFindByID(ctx, nsID, mod.ID, incidentID)
	if err != nil {
		return nil, err
	}
	from := ransomValue(rec, "status")
	if !allowedRansomTransitions[from][status] {
		return nil, fmt.Errorf("status transition %s -> %s is not allowed", from, status)
	}
	now := time.Now().UTC()
	nowS := now.Format(time.RFC3339)
	setRansomValue(rec, "status", status)
	setRansomValue(rec, "history", appendRansomHistory(ransomValue(rec, "history"), map[string]interface{}{
		"at": nowS, "by": actor, "from": from, "to": status, "comment": comment,
	}))
	if status == RansomStatusResolved || status == RansomStatusFalsePositive {
		setRansomValue(rec, "resolved_at", nowS)
		setRansomValue(rec, "resolved_by", actor)
		setRansomValue(rec, "cooldown_until", now.Add(ransomCooldownMinutes*time.Minute).Format(time.RFC3339))
	}
	out, _, err := ransomUpdate(ctx, rec)
	if err != nil {
		return nil, err
	}
	// Синхронизация блокировки именно источника инцидента (source может
	// быть пуст для чисто syslog-инцидентов — тогда нечего разблокировать).
	svcCtx := auth.SetIdentityToContext(ctx, auth.ServiceUser())
	srcID, _ := strconv.ParseUint(ransomValue(rec, "source"), 10, 64)
	if srcID > 0 {
		if err = SyncSourceRansomLock(svcCtx, nsID, srcID); err != nil {
			return out, err
		}
	}
	return out, nil
}

// SyncSourceRansomLock восстанавливает инвариант блокировки источника:
// активный high/critical инцидент → blocked + ссылка; активных нет →
// protected (data-model.md §6). Идемпотентна (пишет только при изменении).
func SyncSourceRansomLock(ctx context.Context, nsID, sourceID uint64) error {
	if sourceID == 0 {
		return nil
	}
	mod, ok, err := LookupRansomModule(ctx, nsID, "sources")
	if err != nil || !ok {
		return err
	}
	src, _, err := ransomFindByID(ctx, nsID, mod.ID, sourceID)
	if err != nil {
		return err
	}
	// активные инциденты этого источника ищем по модулю инцидентов
	incMod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil || !ok {
		return err
	}
	f := types.RecordFilter{NamespaceID: nsID, ModuleID: incMod.ID}
	f.Query = fmt.Sprintf("source = %s AND (status = %s OR status = %s OR status = %s)",
		ransomQL(strconv.FormatUint(sourceID, 10)),
		ransomQL(RansomStatusNew), ransomQL(RansomStatusAcknowledged), ransomQL(RansomStatusContained))
	f.Limit = 20
	set, _, err := ransomFind(ctx, f)
	if err != nil {
		return err
	}
	var newest *types.Record
	for i := range set {
		if ransomSeverityRank(ransomValue(set[i], "severity")) >= 3 {
			if newest == nil || ransomValue(set[i], "last_signal_at") > ransomValue(newest, "last_signal_at") {
				newest = set[i]
			}
		}
	}
	curStatus := ransomValue(src, "ransom_status")
	curIncident := ransomValue(src, "ransom_incident")
	changed := false
	if newest != nil {
		idS := strconv.FormatUint(newest.ID, 10)
		if curStatus != RansomSourceBlocked || curIncident != idS {
			setRansomValue(src, "ransom_status", RansomSourceBlocked)
			setRansomValue(src, "ransom_incident", idS)
			setRansomValue(src, "ransom_lock_at", time.Now().UTC().Format(time.RFC3339))
			changed = true
		}
	} else if curStatus != RansomSourceProtected || curIncident != "" {
		setRansomValue(src, "ransom_status", RansomSourceProtected)
		setRansomValue(src, "ransom_incident", "")
		changed = true
	}
	if !changed {
		return nil
	}
	_, _, err = ransomUpdate(ctx, src)
	return err
}

// --- helpers ---

func firstRansomString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return "signal"
}

func marshalRansomJSON(v interface{}) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func mergeRansomDetectors(existing, add string) string {
	seen := map[string]bool{}
	out := []string{}
	for _, d := range strings.Split(existing+", "+add, ",") {
		d = strings.TrimSpace(d)
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return strings.Join(out, ",")
}

// appendRansomHistory добавляет запись в JSON-массив истории (≤ 100 записей).
func appendRansomHistory(existing string, entry map[string]interface{}) string {
	var list []map[string]interface{}
	if existing != "" {
		_ = json.Unmarshal([]byte(existing), &list)
	}
	list = append(list, entry)
	if len(list) > ransomHistoryLimit {
		list = list[len(list)-ransomHistoryLimit:]
	}
	return marshalRansomJSON(list)
}

// mergeRansomEvidenceJSON сливает доказательства: массивы примеров
// объединяются с лимитом 20 на категорию, доли — по максимуму, счётчики
// заменяются большими (data-model.md §1).
func mergeRansomEvidenceJSON(existing string, add map[string]interface{}) string {
	var base map[string]interface{}
	if existing != "" {
		_ = json.Unmarshal([]byte(existing), &base)
	}
	if base == nil {
		base = map[string]interface{}{}
	}
	for k, v := range add {
		if v == nil {
			continue
		}
		switch k {
		case "canaries", "syslog":
			var old, newL []interface{}
			if b, ok := base[k].([]interface{}); ok {
				old = b
			}
			if n, ok := v.([]interface{}); ok {
				newL = n
			}
			base[k] = ransomCapSamples(append(append([]interface{}{}, old...), newL...))
		case "extensions", "notes":
			base[k] = mergeRansomCountSamples(base[k], v)
		case "delta", "entropy":
			base[k] = mergeRansomMetrics(base[k], v)
		default:
			base[k] = v
		}
	}
	return marshalRansomJSON(base)
}

func toMap(v interface{}) map[string]interface{} {
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	return map[string]interface{}{}
}

func mergeRansomCountSamples(old, new interface{}) map[string]interface{} {
	om, nm := toMap(old), toMap(new)
	out := map[string]interface{}{}
	for k, v := range om {
		out[k] = v
	}
	if c, ok := nm["count"]; ok {
		if oc, ok := out["count"]; ok {
			if cf, ok := c.(float64); ok {
				if ocf, ok := oc.(float64); ok && ocf > cf {
					c = ocf
				}
			}
		}
		out["count"] = c
	}
	for _, key := range []string{"list", "masks", "samples"} {
		if v, ok := nm[key].([]interface{}); ok {
			out[key] = ransomCapSamples(append(append([]interface{}{}, toIfaceSlice(out[key])...), v...))
		}
	}
	return out
}

func mergeRansomMetrics(old, new interface{}) map[string]interface{} {
	om, nm := toMap(old), toMap(new)
	out := map[string]interface{}{}
	for k, v := range om {
		out[k] = v
	}
	for k, v := range nm {
		switch k {
		case "changedPct", "highEntropyRatio", "meanEntropy":
			if of, ok := out[k].(float64); ok {
				if nf, ok := v.(float64); ok && nf <= of {
					continue
				}
			}
			out[k] = v
		case "totalFiles", "sampledFiles", "sampled", "highEntropyFiles", "highEntropy", "threshold", "budgetExhausted", "truncated":
			if of, ok := out[k].(float64); ok {
				if nf, ok := v.(float64); ok && nf <= of {
					continue
				}
			}
			out[k] = v
		default:
			out[k] = v
		}
	}
	return out
}

func toIfaceSlice(v interface{}) []interface{} {
	if s, ok := v.([]interface{}); ok {
		return s
	}
	return nil
}

// SanitizeRansomEvidence маскирует секреты в строках доказательств:
// Bearer-токены, password=/token= значения, шифротексты enc1.*.
func SanitizeRansomEvidence(ev map[string]interface{}) map[string]interface{} {
	if ev == nil {
		return nil
	}
	out := map[string]interface{}{}
	for k, v := range ev {
		out[k] = sanitizeRansomValue(v)
	}
	return out
}

func sanitizeRansomValue(v interface{}) interface{} {
	switch t := v.(type) {
	case string:
		return sanitizeRansomString(t)
	case []interface{}:
		out := make([]interface{}, 0, len(t))
		for _, e := range t {
			out = append(out, sanitizeRansomValue(e))
		}
		return out
	case map[string]interface{}:
		m := map[string]interface{}{}
		for k, e := range t {
			m[k] = sanitizeRansomValue(e)
		}
		return m
	default:
		return v
	}
}

func sanitizeRansomString(s string) string {
	if !strings.Contains(s, "enc1.") && !strings.Contains(s, "Bearer ") &&
		!strings.Contains(s, "password=") && !strings.Contains(s, "token=") {
		return s
	}
	s = maskEnc(s)
	s = maskPrefixValue(s, "Bearer ")
	s = maskPrefixValue(s, "password=")
	s = maskPrefixValue(s, "token=")
	return s
}

func maskEnc(s string) string {
	return maskSecretTail(s, "enc1.", 12)
}

func maskPrefixValue(s, prefix string) string {
	return maskSecretTail(s, prefix, 4)
}

// maskSecretTail сокращает значение после prefix до keep символов + "…".
func maskSecretTail(s, prefix string, keep int) string {
	searchFrom := 0
	for {
		i := strings.Index(s[searchFrom:], prefix)
		if i < 0 {
			return s
		}
		i += searchFrom
		j := i + len(prefix)
		for j < len(s) && !strings.ContainsRune(" \t\n'\";,)", rune(s[j])) {
			j++
		}
		tail := s[i+len(prefix) : j]
		if len(tail) > keep {
			tail = tail[:keep] + "…"
		}
		s = s[:i+len(prefix)] + tail + s[j:]
		searchFrom = i + len(prefix) + len(tail)
	}
}

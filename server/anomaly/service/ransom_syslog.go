package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	"go.uber.org/zap"
)

// RansomSyslogStats — сводка прогона сканера syslog-сигнатур (specs/009, US3).
type RansomSyslogStats struct {
	RulesLoaded       int    `json:"rulesLoaded"`
	RowsRead          int    `json:"rowsRead"`
	Matched           int    `json:"matched"`
	IncidentsCreated  int    `json:"incidentsCreated"`
	IncidentsUpdated  int    `json:"incidentsUpdated"`
	IncidentsUpserted int    `json:"incidentsUpserted"` // суммарно (совм. поле)
	Skipped           bool   `json:"skipped"`
	SkipReason        string `json:"skipReason,omitempty"`
	Watermark         string `json:"watermark,omitempty"`
}

// RansomSyslogOpts — параметры одного прогона.
type RansomSyslogOpts struct {
	// SyslogNamespaceID — пространство с модулем syslog_events (0 = slug syslog-analysis).
	SyslogNamespaceID uint64
	// Limit — максимум событий за прогон (0 = 5000).
	Limit int
	// WindowSec (30..86400) — ручное окно [now-WindowSec, now]; водяной знак
	// сдвигается на now. 0 = обычный режим от сохранённого знака.
	WindowSec int
}

// ransomSyslogRule — распарсенная сигнатура из модуля ransom_rules.
type ransomSyslogRule struct {
	code       string
	pattern    string
	matchField string
	severity   string
	category   string
	confidence int
	threshold  int
	windowSec  int
	re         *regexp.Regexp
}

// upsertRansomIncident — точка подмены в тестах сканера (var по аналогии
// с индирекциями compose/service).
var upsertRansomIncident = composeService.UpsertRansomIncident

// matchedSyslogEvent — событие, попавшее под сигнатуру.
type matchedSyslogEvent struct {
	rule     *ransomSyslogRule
	hostname string
	ts       time.Time
	sample   string
}

// WatchRansomSyslog — фоновый цикл syslog-детекции ransomware (тикер,
// recover+лог как в WatchWindows).
func (svc *scanner) WatchRansomSyslog(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		defer sentry.Recover()
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				func() {
					defer func() {
						if r := recover(); r != nil {
							svc.log.Error("ransom syslog scan panicked", zap.Any("panic", r))
						}
					}()
					if _, err := svc.ScanRansomSyslog(ctx, 0, RansomSyslogOpts{}); err != nil {
						svc.log.Error("ransom syslog scan failed", zap.Error(err))
					}
				}()
			}
		}
	}()
}

// ScanRansomSyslog — один прогон: правила ransom_rules → окно syslog_events
// после водяного знака → пороговые срабатывания → UpsertRansomIncident.
// Модули не провижинированы — Skipped=true без ошибки (стенды без backup).
func (svc *scanner) ScanRansomSyslog(ctx context.Context, namespaceID uint64, opts RansomSyslogOpts) (RansomSyslogStats, error) {
	var stats RansomSyslogStats
	ctx = auth.SetIdentityToContext(ctx, auth.ServiceUser())

	if namespaceID == 0 {
		nsID, err := composeService.RansomNamespaceID(ctx)
		if err != nil {
			stats.Skipped = true
			stats.SkipReason = err.Error()
			return stats, nil
		}
		namespaceID = nsID
	}

	rulesMod, ok, err := composeService.LookupRansomModule(ctx, namespaceID, "ransom_rules")
	if err != nil {
		return stats, err
	}
	if !ok {
		stats.Skipped = true
		stats.SkipReason = fmt.Sprintf("ransom modules are not provisioned in namespace %d", namespaceID)
		return stats, nil
	}
	syslogNsID := opts.SyslogNamespaceID
	if syslogNsID == 0 {
		if svc.store == nil {
			stats.Skipped = true
			stats.SkipReason = "store is not initialized"
			return stats, nil
		}
		ns, err := store.LookupComposeNamespaceBySlug(ctx, svc.store, "syslog-analysis")
		if err != nil || ns == nil {
			stats.Skipped = true
			stats.SkipReason = "namespace slug syslog-analysis not found"
			return stats, nil
		}
		syslogNsID = ns.ID
	}
	syslogMod, ok, err := composeService.LookupRansomModule(ctx, syslogNsID, "syslog_events")
	if err != nil {
		return stats, err
	}
	if !ok {
		stats.Skipped = true
		stats.SkipReason = fmt.Sprintf("syslog_events module not found in namespace %d", syslogNsID)
		return stats, nil
	}

	rules, err := svc.loadRansomSyslogRules(ctx, namespaceID, rulesMod.ID)
	if err != nil {
		return stats, err
	}
	stats.RulesLoaded = len(rules)
	if len(rules) == 0 {
		return stats, nil
	}

	watermark, stateRec, err := svc.ransomSyslogWatermark(ctx, namespaceID)
	if err != nil {
		return stats, err
	}
	manualWindow := opts.WindowSec >= 30 && opts.WindowSec <= 86400
	if manualWindow {
		watermark = time.Now().UTC().Add(-time.Duration(opts.WindowSec) * time.Second)
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 5000
	}
	windowFilter := fmt.Sprintf("timestamp > %s", ransomQL(watermark.Format(time.RFC3339)))
	windowPaging := filter.Paging{Limit: uint(limit)}
	set, _, err := svc.record.Find(ctx, composeTypes.RecordFilter{
		NamespaceID: syslogNsID,
		ModuleID:    syslogMod.ID,
		Query:       windowFilter,
		Paging:      windowPaging,
	})
	if err != nil {
		return stats, fmt.Errorf("syslog window: %w", err)
	}

	now := time.Now().UTC()
	var matched []matchedSyslogEvent
	for _, rec := range set {
		stats.RowsRead++
		host := ransomVal(rec, "hostname")
		process := ransomVal(rec, "process")
		message := ransomVal(rec, "message")
		tmpl := ransomVal(rec, "messageTemplate")
		ts := ransomTime(rec, now)
		for _, r := range rules {
			text := ""
			switch r.matchField {
			case "message":
				text = message + " " + tmpl
			case "process":
				text = process
			default: // any
				text = process + " " + message + " " + tmpl
			}
			if !r.re.MatchString(text) {
				continue
			}
			stats.Matched++
			matched = append(matched, matchedSyslogEvent{rule: r, hostname: host, ts: ts, sample: firstNonEmptyRansom(message, tmpl)})
		}
	}

	// Пороговый подсчёт по (rule, hostname) в окне rule.windowSec.
	byKey := map[string][]matchedSyslogEvent{}
	for _, m := range matched {
		key := m.rule.code + "\x00" + m.hostname
		byKey[key] = append(byKey[key], m)
	}
	for _, events := range byKey {
		rule := events[0].rule
		host := events[0].hostname
		windowStart := now.Add(-time.Duration(rule.windowSec) * time.Second)
		count := 0
		var samples []interface{}
		for _, ev := range events {
			if !ev.ts.Before(windowStart) {
				count++
				if len(samples) < 5 {
					samples = append(samples, map[string]interface{}{
						"at": ev.ts.Format(time.RFC3339), "sample": ev.sample,
					})
				}
			}
		}
		if count < rule.threshold {
			continue
		}
		sourceID := svc.ransomSourceByHostname(ctx, namespaceID, host)
		evidence := map[string]interface{}{
			"syslog": []interface{}{
				map[string]interface{}{
					"rule":     rule.code,
					"category": rule.category,
					"count":    count,
					"windowSec": rule.windowSec,
					"hostname": host,
					"samples":  samples,
				},
			},
		}
		in := composeService.RansomIncidentInput{
			Severity:     rule.severity,
			Confidence:   rule.confidence,
			SignalSource: "syslog",
			SourceID:     sourceID,
			Hostname:     host,
			Detector:     "syslog:" + rule.code,
			Evidence:     evidence,
		}
		_, created, err := upsertRansomIncident(ctx, namespaceID, in)
		if err != nil {
			svc.log.Warn("ransom syslog incident upsert failed", zap.String("rule", rule.code), zap.Error(err))
			continue
		}
		stats.IncidentsUpserted++
		if created {
			stats.IncidentsCreated++
		} else {
			stats.IncidentsUpdated++
		}
	}

	// Водяной знак — по максимальному прочитанному timestamp; при ручном
	// окне знак сдвигается на now (контракт §1.2).
	nextMark := watermark
	for _, rec := range set {
		if t := ransomTime(rec, now); t.After(nextMark) {
			nextMark = t
		}
	}
	if manualWindow {
		nextMark = now
	}
	stats.Watermark = nextMark.Format(time.RFC3339)
	if nextMark.After(watermark) {
		if err := svc.saveRansomSyslogWatermark(ctx, namespaceID, stateRec, nextMark, stats); err != nil {
			svc.log.Warn("ransom syslog watermark save failed", zap.Error(err))
		}
	}
	return stats, nil
}

func (svc *scanner) loadRansomSyslogRules(ctx context.Context, nsID, moduleID uint64) ([]*ransomSyslogRule, error) {
	set, _, err := svc.record.Find(ctx, composeTypes.RecordFilter{
		NamespaceID: nsID, ModuleID: moduleID, Paging: filter.Paging{Limit: 200},
	})
	if err != nil {
		return nil, err
	}
	out := make([]*ransomSyslogRule, 0, len(set))
	for _, rec := range set {
		if ransomVal(rec, "enabled") != "1" && !strings.EqualFold(ransomVal(rec, "enabled"), "true") {
			continue
		}
		r := &ransomSyslogRule{
			code:       ransomVal(rec, "code"),
			pattern:    ransomVal(rec, "pattern"),
			matchField: firstNonEmptyRansom(ransomVal(rec, "match_field"), "any"),
			severity:   firstNonEmptyRansom(ransomVal(rec, "severity"), "high"),
			category:   ransomVal(rec, "category"),
			confidence: ransomInt(ransomVal(rec, "confidence"), 85),
			threshold:  ransomInt(ransomVal(rec, "threshold"), 1),
			windowSec:  ransomInt(ransomVal(rec, "window_sec"), 300),
		}
		if r.code == "" || r.pattern == "" {
			continue
		}
		if r.windowSec < 10 {
			r.windowSec = 10
		}
		re, err := regexp.Compile("(?i)" + r.pattern)
		if err != nil {
			svc.log.Warn("ransom rule regex skipped", zap.String("code", r.code), zap.Error(err))
			continue
		}
		r.re = re
		out = append(out, r)
	}
	return out, nil
}

// ransomSyslogWatermark читает singleton syslog-scanner из ransom_state.
func (svc *scanner) ransomSyslogWatermark(ctx context.Context, nsID uint64) (time.Time, *composeTypes.Record, error) {
	mod, ok, err := composeService.LookupRansomModule(ctx, nsID, "ransom_state")
	if err != nil || !ok {
		return time.Now().Add(-10 * time.Minute).UTC(), nil, err
	}
	set, _, err := svc.record.Find(ctx, composeTypes.RecordFilter{
		NamespaceID: nsID, ModuleID: mod.ID, Paging: filter.Paging{Limit: 5},
	})
	if err != nil {
		return time.Time{}, nil, err
	}
	for _, rec := range set {
		if ransomVal(rec, "name") != "syslog-scanner" {
			continue
		}
		var state struct {
			Watermark string `json:"watermark"`
		}
		_ = json.Unmarshal([]byte(ransomVal(rec, "value_json")), &state)
		if t, err := time.Parse(time.RFC3339, state.Watermark); err == nil {
			return t.UTC(), rec, nil
		}
		return time.Now().Add(-10 * time.Minute).UTC(), rec, nil
	}
	return time.Now().Add(-10 * time.Minute).UTC(), nil, nil
}

func (svc *scanner) saveRansomSyslogWatermark(ctx context.Context, nsID uint64, rec *composeTypes.Record, mark time.Time, stats RansomSyslogStats) error {
	mod, ok, err := composeService.LookupRansomModule(ctx, nsID, "ransom_state")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"watermark": mark.Format(time.RFC3339),
		"lastRunAt": time.Now().UTC().Format(time.RFC3339),
		"lastStats": map[string]interface{}{
			"rowsRead": stats.RowsRead, "matched": stats.Matched,
			"incidentsUpserted": stats.IncidentsUpserted,
		},
	})
	if rec != nil {
		rec.Values = setRansomRecordValue(rec.Values, "value_json", string(payload))
		_, _, err := svc.record.Update(ctx, rec)
		return err
	}
	_, _, err = svc.record.Create(ctx, &composeTypes.Record{
		NamespaceID: nsID,
		ModuleID:    mod.ID,
		Values: composeTypes.RecordValueSet{
			{Name: "name", Value: "syslog-scanner"},
			{Name: "value_json", Value: string(payload)},
		},
	})
	return err
}

// ransomSourceByHostname — Source с явной привязкой syslog_hostname.
func (svc *scanner) ransomSourceByHostname(ctx context.Context, nsID uint64, host string) uint64 {
	host = strings.TrimSpace(host)
	if host == "" {
		return 0
	}
	mod, ok, err := composeService.LookupRansomModule(ctx, nsID, "sources")
	if err != nil || !ok {
		return 0
	}
	set, _, err := svc.record.Find(ctx, composeTypes.RecordFilter{
		NamespaceID: nsID, ModuleID: mod.ID, Paging: filter.Paging{Limit: 1},
		Query: fmt.Sprintf("syslog_hostname = %s", ransomQL(host)),
	})
	if err != nil || len(set) == 0 {
		return 0
	}
	return set[0].ID
}

func ransomVal(rec *composeTypes.Record, name string) string {
	if rec == nil {
		return ""
	}
	v := rec.Values.Get(name, 0)
	if v == nil {
		return ""
	}
	return v.Value
}

func ransomTime(rec *composeTypes.Record, fallback time.Time) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, ransomVal(rec, "timestamp")); err == nil {
			return t.UTC()
		}
	}
	return fallback
}

func ransomInt(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

func ransomQL(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

func firstNonEmptyRansom(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func setRansomRecordValue(values composeTypes.RecordValueSet, name, value string) composeTypes.RecordValueSet {
	for _, v := range values {
		if v.Name == name {
			if v.OldValue == "" {
				v.OldValue = v.Value
			}
			v.Value = value
			v.Updated = true
			return values
		}
	}
	return append(values, &composeTypes.RecordValue{Name: name, Value: value, Updated: true})
}

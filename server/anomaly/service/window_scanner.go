package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/madnikulin50/lowcode/server/anomaly/types"
	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeTypes "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/id"
	"github.com/madnikulin50/lowcode/server/pkg/wfevent"
	"github.com/madnikulin50/lowcode/server/store"
	"go.uber.org/zap"
)

type WindowScanStats struct {
	RulesProcessed   int `json:"rulesProcessed"`
	WindowsProcessed int `json:"windowsProcessed"`
	FindingsUpserted int `json:"findingsUpserted"`
}

type reportRow map[string]any

func decodeReportRows(raw any) ([]reportRow, error) {
	if raw == nil {
		return nil, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var rows []reportRow
	if err = json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func rowCount(r reportRow) float64 {
	switch v := r["count"].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	default:
		return 0
	}
}

func qlQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

func qlTime(t time.Time) string {
	return qlQuote(t.UTC().Format("2006-01-02 15:04:05"))
}

func windowFilter(tsField string, from, to time.Time) string {
	return fmt.Sprintf("%s >= %s AND %s < %s", tsField, qlTime(from), tsField, qlTime(to))
}

func (svc *scanner) WatchWindows(ctx context.Context, interval time.Duration) {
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
							svc.log.Error("window anomaly scan panicked", zap.Any("panic", r))
						}
					}()
					if _, err := svc.ScanWindows(ctx, 0); err != nil {
						svc.log.Error("window anomaly scan failed", zap.Error(err))
					}
				}()
			}
		}
	}()
}

func (svc *scanner) ScanWindows(ctx context.Context, onlyModuleID uint64) (WindowScanStats, error) {
	var stats WindowScanStats
	ctx = auth.SetIdentityToContext(ctx, auth.ServiceUser())

	rules, _, err := store.SearchAnomalyRules(ctx, svc.store, types.RuleFilter{Enabled: true})
	if err != nil {
		return stats, err
	}

	now := time.Now().UTC()
	for _, rule := range rules {
		if !IsWindowDetector(rule.Detector) {
			continue
		}
		if onlyModuleID > 0 && rule.ModuleID != onlyModuleID {
			continue
		}
		stats.RulesProcessed++
		n, err := func() (out windowPassCount, err error) {
			defer func() {
				if r := recover(); r != nil {
					svc.log.Error("window rule panicked",
						zap.Uint64("ruleID", rule.ID),
						zap.String("detector", rule.Detector),
						zap.Any("panic", r),
						zap.Stack("stack"))
					err = fmt.Errorf("panic: %v", r)
				}
			}()
			return svc.scanWindowRule(ctx, rule, now)
		}()
		stats.WindowsProcessed += n.windows
		stats.FindingsUpserted += n.findings
		if err != nil {
			svc.log.Error("window rule scan failed",
				zap.Uint64("ruleID", rule.ID),
				zap.String("detector", rule.Detector),
				zap.Error(err))
		}
	}
	return stats, nil
}

type windowPassCount struct{ windows, findings int }

func (svc *scanner) scanWindowRule(ctx context.Context, rule *types.Rule, now time.Time) (windowPassCount, error) {
	var out windowPassCount

	p, err := ParseWindowParams(rule.Params)
	if err != nil {
		return out, err
	}
	if rule.Threshold <= 0 {
		rule.Threshold = 3
	}

	var m *composeTypes.Module
	if svc.modules != nil {
		m, err = svc.modules.FindModuleByID(ctx, rule.NamespaceID, rule.ModuleID)
	} else {
		m, err = composeService.DefaultModule.FindByID(ctx, rule.NamespaceID, rule.ModuleID)
	}
	if err != nil {
		return out, err
	}
	if m.Fields.FindByName(p.TimestampField) == nil {
		return out, fmt.Errorf("module %s has no timestamp field %q", m.Handle, p.TimestampField)
	}

	baseline, err := svc.loadBaseline(ctx, rule)
	if err != nil {
		return out, err
	}
	st := &WindowBaselineState{}
	if len(baseline.State) > 0 {
		if b, err := json.Marshal(baseline.State); err == nil {
			_ = json.Unmarshal(b, st)
		}
	}

	winDur := time.Duration(p.WindowSec) * time.Second
	to := now.Truncate(winDur)
	from := to.Add(-winDur)
	if st.Watermark != nil && !st.Watermark.After(to) && to.Sub(*st.Watermark) <= 24*time.Hour {
		from = *st.Watermark
	}
	if !from.Before(to) {
		return out, nil
	}

	wf := windowFilter(p.TimestampField, from, to)
	var findings int

	switch rule.Detector {
	case DetectorFrequencySpike, DetectorErrorSpike:
		subject := "global"
		cond := wf
		if rule.Detector == DetectorErrorSpike {
			subject = "severity:error"
			cond += " AND severity <= 3"
		}
		cnt, err := svc.windowCount(ctx, m, cond)
		if err != nil {
			return out, err
		}
		v := EvaluateWindowSpike(cnt, st, rule.Threshold, p)
		if v.Anomalous {
			ok, err := svc.upsertWindowFinding(ctx, rule, m, subject, cond, from, to, v)
			if err != nil {
				return out, err
			}
			if ok {
				findings++
			}
		} else if v.Quiet {
			if err := svc.resolveWindowFinding(ctx, rule.ID, subject); err != nil {
				return out, err
			}
		}

	case DetectorNoisyProcess:
		if st.Subjects == nil {
			st.Subjects = make(map[string]*WindowBaselineState)
		}
		rows, err := svc.windowReport(ctx, m, "", "process", wf, uint(p.MaxSubjects), "count DESC")
		if err != nil {
			return out, err
		}
		seen := map[string]bool{}
		for _, row := range rows {
			proc, _ := row["dimension_0"].(string)
			if proc == "" {
				continue
			}
			subject := "process:" + proc
			seen[subject] = true
			subSt, ok := st.Subjects[subject]
			if !ok {
				subSt = &WindowBaselineState{}
				st.Subjects[subject] = subSt
			}
			cnt := rowCount(row)
			v := EvaluateWindowSpike(cnt, subSt, rule.Threshold, p)
			subCond := wf + fmt.Sprintf(" AND process = %s", qlQuote(proc))
			if v.Anomalous {
				ok, err := svc.upsertWindowFinding(ctx, rule, m, subject, subCond, from, to, v)
				if err != nil {
					return out, err
				}
				if ok {
					findings++
				}
			} else if v.Quiet {
				if err := svc.resolveWindowFinding(ctx, rule.ID, subject); err != nil {
					return out, err
				}
			}
		}
		for subject, subSt := range st.Subjects {
			if !seen[subject] {
				v := EvaluateWindowSpike(0, subSt, rule.Threshold, p)
				if v.Quiet {
					if err := svc.resolveWindowFinding(ctx, rule.ID, subject); err != nil {
						return out, err
					}
				}
			}
		}

	case DetectorNewPattern:
		rows, err := svc.windowReport(ctx, m, "", rule.Field, wf, 100, "count DESC")
		if err != nil {
			return out, err
		}
		warmupDone := st.Watermark != nil
		for _, row := range rows {
			tpl, _ := row["dimension_0"].(string)
			if tpl == "" {
				continue
			}
			hash := templateHash(tpl)
			if st.IsKnownTemplate(hash) {
				continue
			}
			st.RememberTemplate(hash, to)

			seenBefore, err := svc.templateSeenBefore(ctx, m, rule.Field, tpl, from)
			if err != nil {
				return out, err
			}
			if seenBefore {
				continue
			}
			subject := "template:" + hash
			cnt := rowCount(row)
			v := WindowVerdict{
				Anomalous: true,
				Score:     cnt,
				Severity:  types.SeverityMedium,
				Current:   cnt,
				Baseline:  0,
			}
			tplCond := wf + fmt.Sprintf(" AND %s = %s", rule.Field, qlQuote(tpl))
			ok, err := svc.upsertWindowFinding(ctx, rule, m, subject, tplCond, from, to, v)
			if err != nil {
				return out, err
			}
			if ok && warmupDone {
				findings++
			}
		}
		st.learn(float64(len(rows)))
	}

	wm := to
	st.Watermark = &wm
	baseline.State = types.BaselineState{}
	rawState, err := json.Marshal(st)
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(rawState, &baseline.State); err != nil {
		return out, err
	}
	if err = svc.saveBaseline(ctx, baseline); err != nil {
		return out, err
	}

	rule.LastScannedAt = &now
	if err = store.UpdateAnomalyRule(ctx, svc.store, rule); err != nil {
		return out, err
	}

	out.windows = 1
	out.findings = findings
	return out, nil
}

func templateHash(tpl string) string {
	sum := sha256.Sum256([]byte(tpl))
	return hex.EncodeToString(sum[:])[:16]
}

func (svc *scanner) windowCount(ctx context.Context, m *composeTypes.Module, cond string) (float64, error) {
	raw, err := svc.record.Report(ctx, m.NamespaceID, m.ID, "", "", cond)
	if err != nil {
		return 0, err
	}
	rows, err := decodeReportRows(raw)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rowCount(rows[0]), nil
}

func (svc *scanner) windowReport(ctx context.Context, m *composeTypes.Module, metrics, dims, cond string, limit uint, sortBy string) ([]reportRow, error) {
	r, ok := svc.record.(interface {
		ReportWithOptions(context.Context, uint64, uint64, string, string, string, uint, string) (any, error)
	})
	if !ok {
		return nil, fmt.Errorf("record service does not support ReportWithOptions")
	}
	raw, err := r.ReportWithOptions(ctx, m.NamespaceID, m.ID, metrics, dims, cond, limit, sortBy)
	if err != nil {
		return nil, err
	}
	return decodeReportRows(raw)
}

func (svc *scanner) templateSeenBefore(ctx context.Context, m *composeTypes.Module, field, tpl string, before time.Time) (bool, error) {
	q := fmt.Sprintf("%s = %s AND %s < %s", field, qlQuote(tpl), "timestamp", qlTime(before))
	f := composeTypes.RecordFilter{
		NamespaceID: m.NamespaceID,
		ModuleID:    m.ID,
		Query:       q,
	}
	f.Limit = 1
	set, _, err := svc.record.Find(ctx, f)
	if err != nil {
		return false, err
	}
	return len(set) > 0, nil
}

func (svc *scanner) upsertWindowFinding(ctx context.Context, rule *types.Rule, m *composeTypes.Module, subject, sourceFilter string, from, to time.Time, v WindowVerdict) (bool, error) {
	now := time.Now().UTC()

	sf := composeTypes.RecordFilter{
		NamespaceID: m.NamespaceID,
		ModuleID:    m.ID,
		Query:       sourceFilter,
	}
	sf.Limit = 3
	sf.Sort = filter.SortExprSet{&filter.SortExpr{Column: "timestamp", Descending: true}}
	samples, _, err := svc.record.Find(ctx, sf)
	if err != nil {
		return false, err
	}

	var sampleIDs []string
	var representative uint64
	for i, rec := range samples {
		sampleIDs = append(sampleIDs, fmt.Sprintf("%d", rec.ID))
		if i == 0 {
			representative = rec.ID
		}
	}

	explanation := types.FindingExplanation{
		"kind":          rule.Detector,
		"subjectKey":    subject,
		"field":         rule.Field,
		"detector":      rule.Detector,
		"threshold":     rule.Threshold,
		"windowStart":   from.UTC().Format(time.RFC3339),
		"windowEnd":     to.UTC().Format(time.RFC3339),
		"currentValue":  v.Current,
		"baselineValue": v.Baseline,
		"score":         v.Score,
		"sampleRecordIDs": sampleIDs,
		"sourceFilter":  sourceFilter,
	}

	existing, err := store.LookupAnomalyFindingByRuleIDSubjectKey(ctx, svc.store, rule.ID, subject)
	if errors.IsNotFound(err) {
		if representative == 0 {
			return false, nil
		}
		finding := &types.Finding{
			ID:          id.Next(),
			NamespaceID: rule.NamespaceID,
			ModuleID:    rule.ModuleID,
			RecordID:    representative,
			RuleID:      rule.ID,
			Score:       v.Score,
			Severity:    v.Severity,
			Status:      types.StatusNew,
			SubjectKey:  subject,
			Explanation: explanation,
			CreatedAt:   now,
			UpdatedAt:   &now,
		}
		if err = store.CreateAnomalyFinding(ctx, svc.store, finding); err != nil {
			return false, err
		}
		emitFinding(ctx, wfevent.OnCreate, finding, rule)
		return true, nil
	} else if err != nil {
		return false, err
	}

	reopened := existing.Status != types.StatusNew
	existing.RecordID = representative
	existing.Score = v.Score
	existing.Severity = v.Severity
	existing.Status = types.StatusNew
	existing.Explanation = explanation
	existing.UpdatedAt = &now
	if err = store.UpdateAnomalyFinding(ctx, svc.store, existing); err != nil {
		return false, err
	}
	if reopened {
		emitFinding(ctx, wfevent.OnReopen, existing, rule)
	}
	return reopened, nil
}

func (svc *scanner) resolveWindowFinding(ctx context.Context, ruleID uint64, subject string) error {
	existing, err := store.LookupAnomalyFindingByRuleIDSubjectKey(ctx, svc.store, ruleID, subject)
	if errors.IsNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	now := time.Now().UTC()
	existing.Status = types.StatusResolved
	existing.UpdatedAt = &now
	if existing.Explanation == nil {
		existing.Explanation = types.FindingExplanation{}
	}
	existing.Explanation["autoResolved"] = true
	existing.Explanation["resolvedAt"] = now.Format(time.RFC3339)
	return store.UpdateAnomalyFinding(ctx, svc.store, existing)
}

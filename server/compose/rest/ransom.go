package rest

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	anomalyService "github.com/madnikulin50/lowcode/server/anomaly/service"
	"github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
)

// Ransomware-инциденты (specs/009, US3) — hand-written REST (не в rest.yaml).
//
//	POST /namespace/{namespaceID}/ransom/incident-status
//	POST /namespace/{namespaceID}/ransom/scan-syslog
func MountRansomRoutes(r chi.Router) {
	r.Post("/namespace/{namespaceID}/ransom/incident-status", ransomIncidentStatusHandler)
	r.Post("/namespace/{namespaceID}/ransom/scan-syslog", ransomScanSyslogHandler)
}

// ransomIncidentStatus — операторская смена статуса инцидента (contracts §1.1).
func ransomIncidentStatusHandler(w http.ResponseWriter, r *http.Request) {
	var (
		ctx  = r.Context()
		nsID = payload.ParseUint64(chi.URLParam(r, "namespaceID"))
	)
	if nsID == 0 {
		api.Send(w, r, errors.InvalidData("invalid namespaceID"))
		return
	}
	var body struct {
		IncidentID string `json:"incidentID"`
		Status     string `json:"status"`
		Comment    string `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		api.Send(w, r, errors.InvalidData("invalid JSON body"))
		return
	}
	incidentID := payload.ParseUint64(body.IncidentID)
	if incidentID == 0 {
		api.Send(w, r, errors.InvalidData("invalid incidentID"))
		return
	}
	status := strings.TrimSpace(body.Status)
	switch status {
	case service.RansomStatusAcknowledged, service.RansomStatusContained,
		service.RansomStatusResolved, service.RansomStatusFalsePositive:
	default:
		api.Send(w, r, errors.InvalidData("invalid status"))
		return
	}
	if len(body.Comment) > 1000 {
		api.Send(w, r, errors.InvalidData("comment too long (max 1000)"))
		return
	}

	// Загрузка инцидента и поля status под идентичностью вызывающего.
	rec, statusField, err := service.RansomLoadIncident(ctx, nsID, incidentID)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	if !service.RansomIncidentAuthorizeStatusChange(ctx, rec, statusField) {
		// 403 без утечки содержимого чужих инцидентов.
		api.Send(w, r, errors.Unauthenticated("not allowed to change incident status"))
		return
	}

	actor := "operator"
	if id := auth.GetIdentityFromContext(ctx); id != nil && id.Identity() > 0 {
		actor = strings.TrimSpace(id.String())
		if actor == "" {
			actor = "operator"
		}
	}
	out, err := service.SetRansomIncidentStatus(ctx, nsID, incidentID, status, body.Comment, actor)
	if err != nil {
		if strings.Contains(err.Error(), "is not allowed") {
			api.Send(w, r, errors.InvalidData("%s", err.Error()))
			return
		}
		api.Send(w, r, err)
		return
	}
	sourceID := payload.ParseUint64(ransomRecordValue(out, "source"))
	srcUnlocked := false
	if sourceID > 0 && (status == service.RansomStatusResolved || status == service.RansomStatusFalsePositive) {
		if srcMod, ok, _ := service.LookupRansomModule(ctx, nsID, "sources"); ok {
			src, _, serr := service.DefaultRecord.FindByID(ctx, nsID, srcMod.ID, sourceID)
			if serr == nil && ransomRecordValue(src, "ransom_status") == service.RansomSourceProtected {
				srcUnlocked = true
			}
		}
	}
	api.Send(w, r, map[string]any{
		"incident":         out,
		"status":           status,
		"sourceID":         sourceID,
		"sourceUnlocked":   srcUnlocked,
	})
}

// ransomScanSyslog — ручной запуск syslog-сканера (contracts §1.2).
func ransomScanSyslogHandler(w http.ResponseWriter, r *http.Request) {
	var (
		ctx  = r.Context()
		nsID = payload.ParseUint64(chi.URLParam(r, "namespaceID"))
	)
	if nsID == 0 {
		api.Send(w, r, errors.InvalidData("invalid namespaceID"))
		return
	}
	var body struct {
		SyslogNamespaceID string `json:"syslogNamespaceID"`
		WindowSec         int    `json:"windowSec"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body) // все поля опциональны

	rulesMod, ok, err := service.LookupRansomModule(ctx, nsID, "ransom_rules")
	if err != nil {
		api.Send(w, r, err)
		return
	}
	if !ok {
		api.Send(w, r, errors.InvalidData("ransom modules are not provisioned"))
		return
	}
	if !service.DefaultAccessControl.CanUpdateModule(ctx, rulesMod) {
		api.Send(w, r, errors.Unauthenticated("not allowed to run syslog scan"))
		return
	}

	opts := anomalyService.RansomSyslogOpts{
		SyslogNamespaceID: payload.ParseUint64(body.SyslogNamespaceID),
		WindowSec:         body.WindowSec,
	}
	scanner := anomalyService.DefaultRansomScanner
	if scanner == nil {
		api.Send(w, r, errors.InvalidData("anomaly scanner is not initialized"))
		return
	}
	stats, err := scanner.ScanRansomSyslog(ctx, nsID, opts)
	if err != nil {
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, map[string]any{
		"rowsRead":         stats.RowsRead,
		"matched":          stats.Matched,
		"incidentsCreated": stats.IncidentsCreated,
		"incidentsUpdated": stats.IncidentsUpdated,
		"watermark":        stats.Watermark,
		"skipped":          stats.Skipped,
		"skipReason":       stats.SkipReason,
	})
}

func ransomRecordValue(rec *types.Record, name string) string {
	if rec == nil {
		return ""
	}
	v := rec.Values.Get(name, 0)
	if v == nil {
		return ""
	}
	return v.Value
}

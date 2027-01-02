package service

// Ransomware tools for compose chat (see MCP handlers/ransom.go for the same
// set over MCP). Mutating tools (acknowledge/resolve/scan) are confirmation-
// gated via ToolDef.Mutating (constitution VII).

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

func chatRansomTools() []chat.ToolDef {
	return []chat.ToolDef{
		{
			Name:        "ransom_incidents_list",
			Description: "List ransomware incidents (optionally filtered by status/severity) with a summary by status. Uses the backup namespace by default.",
			Params: []chat.ParamDef{
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
				{Name: "status", Type: "string", Description: "Filter: new | acknowledged | contained | resolved | false_positive"},
				{Name: "severity", Type: "string", Description: "Filter: low | medium | high | critical"},
				{Name: "limit", Type: "integer", Description: "Max incidents (default 20)"},
			},
			Handler: chatRansomIncidentsList,
		},
		{
			Name:        "ransom_incident_get",
			Description: "Get one ransomware incident in full: evidence, history, protection measures, clean restore point",
			Params: []chat.ParamDef{
				{Name: "incidentID", Type: "string", Required: true, Description: "Incident record ID"},
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
			},
			Handler: chatRansomIncidentGet,
		},
		{
			Name:        "ransom_sources_status",
			Description: "Ransomware protection status of backup sources: ransom_status, canary state, last check, active incident",
			Params: []chat.ParamDef{
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
			},
			Handler: chatRansomSourcesStatus,
		},
		{
			Name:        "ransom_incident_acknowledge",
			Description: "Acknowledge a ransomware incident (operator action, keeps the source blocked). Needs user confirmation.",
			Params: []chat.ParamDef{
				{Name: "incidentID", Type: "string", Required: true, Description: "Incident record ID"},
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
				{Name: "comment", Type: "string", Description: "Operator comment"},
			},
			Mutating: true,
			Handler:  chatRansomIncidentAcknowledge,
		},
		{
			Name:        "ransom_incident_resolve",
			Description: "Close a ransomware incident (resolved or false positive). Unlocks the source when no other active incidents remain. Needs user confirmation.",
			Params: []chat.ParamDef{
				{Name: "incidentID", Type: "string", Required: true, Description: "Incident record ID"},
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
				{Name: "comment", Type: "string", Description: "Operator comment"},
				{Name: "falsePositive", Type: "boolean", Description: "Close as false positive (default false = resolved)"},
			},
			Mutating: true,
			Handler:  chatRansomIncidentResolve,
		},
		{
			Name:        "ransom_scan_syslog",
			Description: "Run the syslog ransomware signature scan now (usually periodic). Requires update permission on ransom_rules. Needs user confirmation.",
			Params: []chat.ParamDef{
				{Name: "namespaceID", Type: "string", Description: "Namespace ID (default: ns with slug backup)"},
				{Name: "windowSec", Type: "integer", Description: "Manual window seconds 30..86400 (default: from saved watermark)"},
			},
			Mutating: true,
			Handler:  chatRansomScanSyslog,
		},
	}
}

func chatRansomJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "Error: " + err.Error()
	}
	return string(b)
}

// chatRansomNamespaceID разрешает ns: явный ID или slug backup.
func chatRansomNamespaceID(ctx context.Context, nsID string) (uint64, string) {
	if v := strings.TrimSpace(nsID); v != "" {
		id, err := strconv.ParseUint(v, 10, 64)
		if err != nil || id == 0 {
			return 0, "Error: invalid namespaceID " + v
		}
		return id, ""
	}
	id, err := RansomNamespaceID(ctx)
	if err != nil {
		return 0, "Error: " + err.Error()
	}
	return id, ""
}

func chatRansomIncidentsList(ctx context.Context, params map[string]string) string {
	nsID, msg := chatRansomNamespaceID(ctx, params["namespaceID"])
	if msg != "" {
		return msg
	}
	mod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil {
		return "Error: " + err.Error()
	}
	if !ok {
		return "ransom modules are not provisioned in this namespace"
	}
	f := types.RecordFilter{NamespaceID: nsID, ModuleID: mod.ID}
	conds := []string{}
	if v := strings.TrimSpace(params["status"]); v != "" {
		conds = append(conds, "status = "+ransomQL(v))
	}
	if v := strings.TrimSpace(params["severity"]); v != "" {
		conds = append(conds, "severity = "+ransomQL(v))
	}
	if len(conds) > 0 {
		f.Query = strings.Join(conds, " AND ")
	}
	limit := 20
	if v := strings.TrimSpace(params["limit"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	f.Limit = uint(limit)
	set, _, err := DefaultRecord.Find(ctx, f)
	if err != nil {
		return "Error: " + err.Error()
	}
	if len(set) == 0 {
		return "No ransomware incidents found"
	}
	byStatus := map[string]int{}
	rows := make([]map[string]interface{}, 0, len(set))
	for _, rec := range set {
		st := ransomValue(rec, "status")
		byStatus[st]++
		rows = append(rows, map[string]interface{}{
			"incidentID":    strconv.FormatUint(rec.ID, 10),
			"name":          ransomValue(rec, "name"),
			"severity":      ransomValue(rec, "severity"),
			"status":        st,
			"signalSource":  ransomValue(rec, "signal_source"),
			"hostname":      ransomValue(rec, "hostname"),
			"lastSignalAt":  ransomValue(rec, "last_signal_at"),
			"cleanSnapshot": ransomValue(rec, "clean_snapshot"),
		})
	}
	return chatRansomJSON(map[string]interface{}{"incidents": rows, "byStatus": byStatus})
}

func chatRansomIncidentGet(ctx context.Context, params map[string]string) string {
	incidentID, err := strconv.ParseUint(strings.TrimSpace(params["incidentID"]), 10, 64)
	if err != nil || incidentID == 0 {
		return "Error: invalid incidentID"
	}
	nsID, msg := chatRansomNamespaceID(ctx, params["namespaceID"])
	if msg != "" {
		return msg
	}
	mod, ok, err := LookupRansomModule(ctx, nsID, "ransom_incidents")
	if err != nil {
		return "Error: " + err.Error()
	}
	if !ok {
		return "ransom modules are not provisioned in this namespace"
	}
	rec, _, err := DefaultRecord.FindByID(ctx, nsID, mod.ID, incidentID)
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatRansomJSON(map[string]interface{}{
		"incidentID":    strconv.FormatUint(rec.ID, 10),
		"name":          ransomValue(rec, "name"),
		"severity":      ransomValue(rec, "severity"),
		"status":        ransomValue(rec, "status"),
		"confidence":    ransomValue(rec, "confidence"),
		"signalSource":  ransomValue(rec, "signal_source"),
		"source":        ransomValue(rec, "source"),
		"hostname":      ransomValue(rec, "hostname"),
		"detectors":     ransomValue(rec, "detectors"),
		"evidence":      SanitizeRansomEvidence(chatRansomRawMap(ransomValue(rec, "evidence"))),
		"cleanSnapshot": ransomValue(rec, "clean_snapshot"),
		"protection":    ransomValue(rec, "protection"),
		"warnings":      ransomValue(rec, "protection_warnings"),
		"history":       ransomValue(rec, "history"),
		"firstSignalAt": ransomValue(rec, "first_signal_at"),
		"lastSignalAt":  ransomValue(rec, "last_signal_at"),
		"resolvedAt":    ransomValue(rec, "resolved_at"),
	})
}

func chatRansomSourcesStatus(ctx context.Context, params map[string]string) string {
	nsID, msg := chatRansomNamespaceID(ctx, params["namespaceID"])
	if msg != "" {
		return msg
	}
	mod, ok, err := LookupRansomModule(ctx, nsID, "sources")
	if err != nil {
		return "Error: " + err.Error()
	}
	if !ok {
		return "ransom modules are not provisioned in this namespace"
	}
	set, _, err := DefaultRecord.Find(ctx, types.RecordFilter{NamespaceID: nsID, ModuleID: mod.ID})
	if err != nil {
		return "Error: " + err.Error()
	}
	if len(set) == 0 {
		return "No sources found"
	}
	rows := make([]map[string]interface{}, 0, len(set))
	for _, rec := range set {
		rows = append(rows, map[string]interface{}{
			"sourceID":       strconv.FormatUint(rec.ID, 10),
			"name":           ransomValue(rec, "name"),
			"type":           ransomValue(rec, "type"),
			"ransomStatus":   ransomValue(rec, "ransom_status"),
			"canaryState":    ransomValue(rec, "ransom_canary_state"),
			"lastCheck":      ransomValue(rec, "ransom_last_check"),
			"ransomEnabled":  ransomValue(rec, "ransom_enabled"),
			"activeIncident": ransomValue(rec, "ransom_incident"),
			"syslogHostname": ransomValue(rec, "syslog_hostname"),
		})
	}
	return chatRansomJSON(map[string]interface{}{"sources": rows})
}

func chatRansomIncidentAcknowledge(ctx context.Context, params map[string]string) string {
	return chatRansomSetStatus(ctx, params, RansomStatusAcknowledged)
}

func chatRansomIncidentResolve(ctx context.Context, params map[string]string) string {
	status := RansomStatusResolved
	if v := params["falsePositive"]; v == "true" || v == "1" {
		status = RansomStatusFalsePositive
	}
	return chatRansomSetStatus(ctx, params, status)
}

func chatRansomSetStatus(ctx context.Context, params map[string]string, status string) string {
	incidentID, err := strconv.ParseUint(strings.TrimSpace(params["incidentID"]), 10, 64)
	if err != nil || incidentID == 0 {
		return "Error: invalid incidentID"
	}
	nsID, msg := chatRansomNamespaceID(ctx, params["namespaceID"])
	if msg != "" {
		return msg
	}
	rec, statusField, err := RansomLoadIncident(ctx, nsID, incidentID)
	if err != nil {
		return "Error: " + err.Error()
	}
	if !RansomIncidentAuthorizeStatusChange(ctx, rec, statusField) {
		return "Error: not allowed to change incident status"
	}
	actor := "chat"
	if id := auth.GetIdentityFromContext(ctx); id != nil && id.Valid() {
		if s := strings.TrimSpace(id.String()); s != "" {
			actor = s
		} else {
			actor = strconv.FormatUint(id.Identity(), 10)
		}
	}
	out, err := SetRansomIncidentStatus(ctx, nsID, incidentID, status, params["comment"], actor)
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatRansomJSON(map[string]interface{}{
		"incidentID": strconv.FormatUint(out.ID, 10),
		"status":     status,
	})
}

func chatRansomScanSyslog(ctx context.Context, params map[string]string) string {
	nsID, msg := chatRansomNamespaceID(ctx, params["namespaceID"])
	if msg != "" {
		return msg
	}
	rulesMod, ok, err := LookupRansomModule(ctx, nsID, "ransom_rules")
	if err != nil {
		return "Error: " + err.Error()
	}
	if !ok {
		return "ransom modules are not provisioned in this namespace"
	}
	if !DefaultAccessControl.CanUpdateModule(ctx, rulesMod) {
		return "Error: not allowed to run syslog scan"
	}
	windowSec := 0
	if v := strings.TrimSpace(params["windowSec"]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 30 || n > 86400 {
			return "Error: windowSec must be 30..86400"
		}
		windowSec = n
	}
	stats, err := RansomSyslogScan(ctx, nsID, windowSec)
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatRansomJSON(stats)
}

func chatRansomRawMap(raw string) map[string]interface{} {
	out := map[string]interface{}{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// RansomChatTools — экспорт определений инструментов для MCP-слоя
// (handlers/ransom.go регистрирует тот же набор через MCP-транспорт).
func RansomChatTools() []chat.ToolDef {
	return chatRansomTools()
}

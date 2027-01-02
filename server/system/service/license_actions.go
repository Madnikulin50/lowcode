package service

// Hand-written actionlog builders для лицензирования (по образцу
// vault_actions.go). События записываются LicenseService только ПОСЛЕ
// успешного коммита store.Tx (внутри closure store.Tx этот файл не вызывается).

import (
	"sort"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

const licenseActionResource = "system:license-state"

type licenseActionBuilder struct {
	action      string
	severity    actionlog.Severity
	description string
	meta        actionlog.Meta
}

func (b licenseActionBuilder) toAction() *actionlog.Action {
	meta := b.meta
	if meta == nil {
		meta = actionlog.Meta{}
	}
	return &actionlog.Action{
		Resource:    licenseActionResource,
		Action:      b.action,
		Severity:    b.severity,
		Description: b.description,
		Meta:        meta,
	}
}

// buildLicenseActivateAction — успешная активация. meta: licenseId, serial,
// revision, bindingMode, bindingSource, slotsBefore/slotsAfter ([]uint64
// отсортированы, не nil), source ("api"|"file"), опционально
// previousLicenseId/previousRevision и reason="reactivate_existing".
func buildLicenseActivateAction(meta map[string]any) *actionlog.Action {
	cp := make(map[string]any, len(meta)+2)
	for k, v := range meta {
		cp[k] = v
	}
	sortSlots(cp, "slotsBefore")
	sortSlots(cp, "slotsAfter")
	return licenseActionBuilder{
		action:      "license.activate",
		severity:    actionlog.Info,
		description: "license activated",
		meta:        cp,
	}.toAction()
}

func sortSlots(m map[string]any, key string) {
	v, ok := m[key].([]uint64)
	if !ok {
		return
	}
	cp := make([]uint64, len(v))
	copy(cp, v)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	m[key] = cp
}

// buildLicenseActivateFailedAction — отказ активации. tokenSHA256 пишется
// всегда; serial/licenseId/revision — только из проверенных claims.
func buildLicenseActivateFailedAction(reasonCode, tokenSHA256 string, verifiedClaims *license.Claims) *actionlog.Action {
	meta := actionlog.Meta{
		"reasonCode":  reasonCode,
		"tokenSHA256": tokenSHA256,
	}
	if verifiedClaims != nil {
		meta["licenseId"] = verifiedClaims.LicenseID
		meta["serial"] = verifiedClaims.Serial
		meta["revision"] = verifiedClaims.Revision
	}
	return licenseActionBuilder{
		action:      "license.activate_failed",
		severity:    actionlog.Warning,
		description: "license activation failed",
		meta:        meta,
	}.toAction()
}

// buildLicenseStateChangeAction — переход состояния (grace/expired и т.п.).
func buildLicenseStateChangeAction(state string) *actionlog.Action {
	return licenseActionBuilder{
		action:      "license.state_change",
		severity:    actionlog.Warning,
		description: "license state changed",
		meta:        actionlog.Meta{"state": state},
	}.toAction()
}

// buildLicenseNamespaceAssignAction — резервирование слота.
func buildLicenseNamespaceAssignAction(namespaceID uint64) *actionlog.Action {
	return licenseActionBuilder{
		action:      "license.namespace_assign",
		severity:    actionlog.Info,
		description: "license slot assigned",
		meta:        actionlog.Meta{"namespaceID": namespaceID},
	}.toAction()
}

// buildLicenseNamespaceUnassignAction — освобождение слота.
func buildLicenseNamespaceUnassignAction(namespaceID uint64, reason string) *actionlog.Action {
	return licenseActionBuilder{
		action:      "license.namespace_unassign",
		severity:    actionlog.Info,
		description: "license slot released",
		meta:        actionlog.Meta{"namespaceID": namespaceID, "reason": reason},
	}.toAction()
}

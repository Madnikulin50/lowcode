// Package license — чистое ядро лицензирования пространств и агентов
// (specs/010-namespace-agent-licensing): подписанные токены LIC1, отпечатки
// привязки, монотонные часы, снимок прав Runtime, разрешения вызова агентов
// (permit) и стабильные машинные коды ошибок. Пакет намеренно не импортирует
// store/system/compose/automation/aiagent/rulesgo, чтобы его могли
// безопасно использовать любые слои платформы без циклических зависимостей.
package license

import "errors"

// Стабильные машинные коды причин (meta.code в HTTP-ответах и поле Code в
// CodeError). Значения — неизменяемый контракт (data-model.md §10,
// contracts/rest-api.md §7); переименование запрещено.
const (
	CodeMissing                    = "license_missing"
	CodeExpired                    = "license_expired"
	CodeGraceActive                = "license_grace_active"
	CodeSignatureInvalid           = "license_signature_invalid"
	CodeSchemaInvalid              = "license_schema_invalid"
	CodeKeyUnknown                 = "license_key_unknown"
	CodeVerifierUnconfigured       = "license_verifier_unconfigured"
	CodeNotYetValid                = "license_not_yet_valid"
	CodeClockInvalid               = "license_clock_invalid"
	CodeBindingMismatch            = "binding_mismatch"
	CodeBindingUnavailable         = "binding_source_unavailable"
	CodeRevisionRollback           = "license_revision_rollback"
	CodeNamespaceNotLicensed       = "namespace_not_licensed"
	CodeNamespaceQuotaExceeded     = "namespace_quota_exceeded"
	CodeNamespaceSlugNotLicensed   = "namespace_slug_not_licensed"
	CodeSlotConflict               = "license_slot_conflict"
	CodeAgentNotLicensed           = "agent_not_licensed"
	CodeAgentNamespaceNotLicensed  = "agent_namespace_not_licensed"
	CodeAgentEndpointNotLicensed   = "agent_endpoint_not_licensed"
	CodeWorkerNotLicensed          = "worker_not_licensed"
	CodeWorkerNamespaceNotLicensed = "worker_namespace_not_licensed"
	CodeLeaseRequired              = "license_lease_required"
	CodeLeaseInvalid               = "license_lease_invalid"

	// CodeInteractiveUserRequired — попытка управлять лицензией от
	// неинтерактивного субъекта (service token агента и т.п.).
	CodeInteractiveUserRequired = "license_interactive_user_required"
)

// CodeError — типизированная ошибка лицензирования со стабильным кодом причины.
type CodeError struct {
	Code    string
	Message string
	Meta    map[string]any
}

func (e *CodeError) Error() string {
	return e.Code + ": " + e.Message
}

// CodeOf извлекает стабильный код лицензионной ошибки (пустая строка, если
// err не является *CodeError).
func CodeOf(err error) string {
	var ce *CodeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// denyCodes — множество кодов, которые являются причиной отказа операции.
// license_grace_active сюда НЕ входит: это информационный код баннера
// (операции в grace разрешены).
var denyCodes = map[string]bool{
	CodeMissing:                    true,
	CodeExpired:                    true,
	CodeSignatureInvalid:           true,
	CodeSchemaInvalid:              true,
	CodeKeyUnknown:                 true,
	CodeVerifierUnconfigured:       true,
	CodeNotYetValid:                true,
	CodeClockInvalid:               true,
	CodeBindingMismatch:            true,
	CodeBindingUnavailable:         true,
	CodeRevisionRollback:           true,
	CodeNamespaceNotLicensed:       true,
	CodeNamespaceQuotaExceeded:     true,
	CodeNamespaceSlugNotLicensed:   true,
	CodeSlotConflict:               true,
	CodeAgentNotLicensed:           true,
	CodeAgentNamespaceNotLicensed:  true,
	CodeAgentEndpointNotLicensed:   true,
	CodeWorkerNotLicensed:          true,
	CodeWorkerNamespaceNotLicensed: true,
	CodeLeaseRequired:              true,
	CodeLeaseInvalid:               true,
	CodeInteractiveUserRequired:    true,
}

// IsLicenseCode истинно для кодов, являющихся причиной отказа операции.
func IsLicenseCode(code string) bool {
	return denyCodes[code]
}

// IsKnownCode истинно для всех известных кодов лицензирования, включая
// информационный license_grace_active.
func IsKnownCode(code string) bool {
	return code == CodeGraceActive || denyCodes[code]
}

package license

// Единая HTTP-сериализация лицензионных ошибок (contracts/rest-api.md §1 п.3,
// §7, data-model.md §10): реальный HTTP-статус (никогда 200/401) + компактный
// JSON с машинным meta.code.

import (
	"encoding/json"
	"errors"
	"net/http"
)

// HTTPErrContext — контекст вызова, определяющий маппинг кода в HTTP-статус.
type HTTPErrContext int

const (
	// HTTPErrDataAccess — доступ к данным/операциям в пространстве, запуск
	// агента через платформенный endpoint: любые лицензионные отказы → 403.
	HTTPErrDataAccess HTTPErrContext = iota
	// HTTPErrNamespaceLifecycle — операции жизненного цикла пространства:
	// квоты/slug/конфликты слотов → 409, прочее → 403.
	HTTPErrNamespaceLifecycle
	// HTTPErrTokenActivate — активация/проверка токена: ошибки токена → 400,
	// verifier_unconfigured → 503, конфликты → 409.
	HTTPErrTokenActivate
)

var lifecycleConflictCodes = map[string]bool{
	CodeNamespaceQuotaExceeded:   true,
	CodeNamespaceSlugNotLicensed: true,
	CodeSlotConflict:             true,
	CodeRevisionRollback:         true,
}

// HTTPStatusForError выбирает HTTP-статус по коду ошибки и контексту вызова.
// Для не-лицензионных ошибок (CodeOf == "") возвращает 403 (для
// HTTPErrTokenActivate — 400); вызывающие REST передают сюда только
// проверенные лицензионные ошибки (RBAC идёт отдельным путём).
func HTTPStatusForError(err error, kind HTTPErrContext) int {
	code := CodeOf(err)

	switch kind {
	case HTTPErrTokenActivate:
		if code == "" {
			return http.StatusBadRequest
		}
		switch code {
		case CodeVerifierUnconfigured:
			return http.StatusServiceUnavailable
		case CodeInteractiveUserRequired:
			return http.StatusForbidden
		}
		if lifecycleConflictCodes[code] {
			return http.StatusConflict
		}
		// Ошибки присланного токена и namespace_not_licensed как отказ токена.
		return http.StatusBadRequest

	case HTTPErrNamespaceLifecycle:
		if lifecycleConflictCodes[code] {
			return http.StatusConflict
		}
		return http.StatusForbidden

	default: // HTTPErrDataAccess
		return http.StatusForbidden
	}
}

const maxDetailsBytes = 64 << 10

// metaWhitelist — ключи CodeError.Meta, допустимые наружу.
var metaWhitelist = map[string]bool{
	"field":   true,
	"details": true,
}

// WriteHTTPError пишет JSON-ошибку с ЯВНЫМ httpStatus (никогда не вычисляет
// 200 и не меняет переданный статус): {"error":{"message":...,"meta":{...}}}.
func WriteHTTPError(w http.ResponseWriter, httpStatus int, err error) {
	message := "license error"
	meta := map[string]any{"code": CodeSchemaInvalid}

	var ce *CodeError
	if errors.As(err, &ce) && ce.Code != "" {
		message = ce.Message
		meta["code"] = ce.Code
		for k, v := range ce.Meta {
			if !metaWhitelist[k] {
				continue
			}
			if k == "details" {
				if b, mErr := json.Marshal(v); mErr == nil && len(b) <= maxDetailsBytes {
					meta[k] = json.RawMessage(b)
				}
				continue
			}
			meta[k] = v
		}
	}

	if message == "" {
		message = "license error"
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(httpStatus)

	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": message,
			"meta":    meta,
		},
	})
	_, _ = w.Write(body)
}

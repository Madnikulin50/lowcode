package service

// Ручное расширение compose accessControl (генератор перезаписывает только
// *.gen.go — этот файл сохраняется между make codegen).

import (
	"context"

	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
)

// CanReadLicense — compose-сервисы используют его в F-фильтрации списков
// пространств: владелец права license.read видит также нелицензированные
// пространства (с флагом licenseAllowed=false в /license/availability), а
// обычные пользователи — только лицензированные (specs/010-namespace-agent-
// licensing, data-model.md §11). Операция висят на wildcard-ресурсе
// corteza::system:license-state/* (как в system/service/access_control.go).
func (svc accessControl) CanReadLicense(ctx context.Context) bool {
	return svc.rbac.Can(rbac.ContextToSession(ctx), "read", rbac.NewResource(systemType.LicenseStateRbacResource(0)))
}

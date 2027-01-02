package rest

// REST агентов лицензии US2: GET /license/agents (обзор грантов и endpoint'ов)
// и POST /license/agents/probe-lease (диагностическая проба permit агента).

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	pkgerrors "github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
)

// MountLicenseAgentRoutes монтирует маршруты агентов внутрь license-группы.
// Вызывается из MountLicenseRoutes.
func MountLicenseAgentRoutes(r chi.Router) {
	h := licenseAgentHandlers{}
	r.Get("/license/agents", h.overview)
	r.Post("/license/agents/probe-lease", h.probe)
}

type licenseAgentHandlers struct{}

func licenseAgentRBAC(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}
	if _, ok := err.(*systemService.LicenseRBACError); ok {
		pkgerrors.ServeHTTPWithCode(w, r, http.StatusForbidden, err, true)
		return
	}
	licenseWriteError(w, r, err, license.HTTPErrDataAccess)
}

func (licenseAgentHandlers) overview(w http.ResponseWriter, r *http.Request) {
	out, err := systemService.DefaultLicense.AgentsOverview(r.Context())
	if err != nil {
		licenseAgentRBAC(w, r, err)
		return
	}
	api.Send(w, r, out)
}

type probeLeaseBody struct {
	Handle  string `json:"handle"`
	BaseURL string `json:"baseURL"`
}

func (licenseAgentHandlers) probe(w http.ResponseWriter, r *http.Request) {
	var body probeLeaseBody
	if err := decodeLicenseBody(w, r, &body); err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	if body.Handle == "" {
		licenseWriteError(w, r, &license.CodeError{Code: license.CodeSchemaInvalid, Message: "handle is required", Meta: map[string]any{"field": "handle"}}, license.HTTPErrTokenActivate)
		return
	}
	out, err := systemService.DefaultLicense.ProbeAgentLease(r.Context(), body.Handle, body.BaseURL)
	if err != nil {
		// RBAC-отказ — 403; бизнес-отказы probe (неизвестный endpoint,
		// нет секрета) — HTTP 200 с error-конвертом (rest-api.md §3.6).
		if _, ok := err.(*systemService.LicenseRBACError); ok {
			licenseAgentRBAC(w, r, err)
			return
		}
		api.Send(w, r, err)
		return
	}
	api.Send(w, r, out)
}

package rest

// Hand-written REST лицензирования (contracts/rest-api.md §1–4, §7):
// /license/status|fingerprints|request-code|precheck|activate|namespaces|activations.
// Транспортные правила: Cache-Control: no-store, MaxBytesReader 64 KiB,
// DisallowUnknownFields, реальные HTTP-статусы через license.WriteHTTPError.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	pkgerrors "github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
)

func MountLicenseRoutes(r chi.Router) {
	h := licenseHandlers{}
	r.Group(func(r chi.Router) {
		r.Use(licenseNoStoreMiddleware)
		r.Get("/license/status", h.status)
		r.Get("/license/fingerprints", h.fingerprints)
		r.Post("/license/request-code", h.requestCode)
		r.Post("/license/precheck", h.precheck)
		r.Post("/license/activate", h.activate)
		r.Get("/license/namespaces", h.namespaces)
		r.Put("/license/namespaces/{namespaceID}", h.namespaceSlot)
		r.Get("/license/activations", h.activations)
		MountLicenseAgentRoutes(r)
	})
}

func licenseNoStoreMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type licenseHandlers struct{}

func (licenseHandlers) svc() *systemService.LicenseService {
	return systemService.DefaultLicense
}

// errLicenseBodyTooLarge помечает превышение 64 KiB (маппится в HTTP 413).
var errLicenseBodyTooLarge = errors.New("license request body too large")

// decodeLicenseBody читает строгое JSON-тело (≤64 KiB).
func decodeLicenseBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return fmt.Errorf("%w: %v", errLicenseBodyTooLarge, err)
		}
		return &license.CodeError{Code: license.CodeSchemaInvalid, Message: "invalid JSON body"}
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return &license.CodeError{Code: license.CodeSchemaInvalid, Message: "trailing data after JSON body"}
	}
	return nil
}

func licenseSend(w http.ResponseWriter, r *http.Request, payload any, err error) {
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrDataAccess)
		return
	}
	// Успех: отвечаем в конвенте платформы api.Send — JSON {response: ...}.
	// api.Send пишет HTTP 200 + конверт; middleware captureSmallJSON на
	// lifecycle-маршрутах переписывает лицензионные отказы в реальные статусы.
	api.Send(w, r, payload)
}

// licenseWriteError пишет ошибку: RBAC — стандартной формой, лицензионные —
// license.WriteHTTPError с реальным статусом по контексту; oversized-тело —
// 413 с license_schema_invalid.
func licenseWriteError(w http.ResponseWriter, r *http.Request, err error, kind license.HTTPErrContext) {
	if err == nil {
		return
	}
	if errors.Is(err, errLicenseBodyTooLarge) {
		license.WriteHTTPError(w, http.StatusRequestEntityTooLarge, &license.CodeError{
			Code: license.CodeSchemaInvalid, Message: "request body too large",
		})
		return
	}
	if license.CodeOf(err) == "" {
		// Не лицензионная ошибка (RBAC, валидация) — стандартный ответ.
		pkgerrors.ServeHTTPWithCode(w, r, http.StatusForbidden, err, true)
		return
	}
	license.WriteHTTPError(w, license.HTTPStatusForError(err, kind), err)
}

func (h licenseHandlers) status(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc().Status(r.Context())
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrDataAccess)
		return
	}
	api.Send(w, r, out)
}

func (h licenseHandlers) fingerprints(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc().Fingerprints(r.Context())
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrDataAccess)
		return
	}
	api.Send(w, r, out)
}

type licenseRequestCodeBody struct {
	Mode   string `json:"mode"`
	Source string `json:"source"`
}

func (h licenseHandlers) requestCode(w http.ResponseWriter, r *http.Request) {
	var body licenseRequestCodeBody
	if err := decodeLicenseBody(w, r, &body); err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	out, err := h.svc().RequestCode(r.Context(), body.Mode, body.Source)
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	api.Send(w, r, out)
}

// rawTokenBody — приём с отслеживанием наличия ключа namespaceIDs.
type rawTokenBody struct {
	Token         string    `json:"token"`
	SerialConfirm string    `json:"serialConfirm"`
	NamespaceIDs  *[]string `json:"namespaceIDs"`
}

// parseNamespaceIDs разбирает строковые ID (конвенция json:",string");
// невалидный элемент — schema_invalid.
func parseNamespaceIDs(in []string) ([]uint64, error) {
	out := make([]uint64, 0, len(in))
	for _, s := range in {
		id, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		if err != nil || id == 0 {
			return nil, &license.CodeError{Code: license.CodeSchemaInvalid, Message: "invalid namespaceIDs element", Meta: map[string]any{"field": "namespaceIDs"}}
		}
		out = append(out, id)
	}
	return out, nil
}

func (h licenseHandlers) precheck(w http.ResponseWriter, r *http.Request) {
	var body rawTokenBody
	if err := decodeLicenseBody(w, r, &body); err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	var nsIDs []uint64
	if body.NamespaceIDs != nil {
		var err error
		nsIDs, err = parseNamespaceIDs(*body.NamespaceIDs)
		if err != nil {
			licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
			return
		}
	}
	out, err := h.svc().Precheck(r.Context(), body.Token, body.SerialConfirm, nsIDs)
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	api.Send(w, r, out)
}

func (h licenseHandlers) activate(w http.ResponseWriter, r *http.Request) {
	var body rawTokenBody
	if err := decodeLicenseBody(w, r, &body); err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	if strings.TrimSpace(body.Token) == "" {
		licenseWriteError(w, r, &license.CodeError{Code: license.CodeSchemaInvalid, Message: "token is required", Meta: map[string]any{"field": "token"}}, license.HTTPErrTokenActivate)
		return
	}
	var nsIDs []uint64
	if body.NamespaceIDs != nil {
		var err error
		nsIDs, err = parseNamespaceIDs(*body.NamespaceIDs)
		if err != nil {
			licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
			return
		}
	}
	out, err := h.svc().Activate(r.Context(), body.Token, body.SerialConfirm, nsIDs)
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	api.Send(w, r, out)
}

func (h licenseHandlers) namespaces(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc().Namespaces(r.Context(), r.URL.Query().Get("query"))
	if err != nil {
		licenseWriteError(w, r, err, license.HTTPErrDataAccess)
		return
	}
	api.Send(w, r, out)
}

type licenseSlotBody struct {
	Reserved *bool `json:"reserved"`
}

func (h licenseHandlers) namespaceSlot(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "namespaceID")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || id == 0 {
		license.WriteHTTPError(w, http.StatusBadRequest, &license.CodeError{
			Code: license.CodeSchemaInvalid, Message: "invalid namespaceID",
			Meta: map[string]any{"field": "namespaceID"},
		})
		return
	}

	var body licenseSlotBody
	if err := decodeLicenseBody(w, r, &body); err != nil {
		licenseWriteError(w, r, err, license.HTTPErrTokenActivate)
		return
	}
	if body.Reserved == nil {
		license.WriteHTTPError(w, http.StatusBadRequest, &license.CodeError{
			Code: license.CodeSchemaInvalid, Message: "reserved boolean is required",
			Meta: map[string]any{"field": "reserved"},
		})
		return
	}

	if err := h.svc().SetNamespaceSlot(r.Context(), id, *body.Reserved); err != nil {
		// Глобальные отказы (expired/missing) — 403; квоты/slug — 409.
		licenseWriteError(w, r, err, license.HTTPErrNamespaceLifecycle)
		return
	}
	api.Send(w, r, map[string]any{"reserved": *body.Reserved})
}

func (h licenseHandlers) activations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := h.svc().Activations(r.Context(), limit, q.Get("pageCursor"))
	if err != nil {
		// Невалидный курсор — 400; прочие отказы — по контексту.
		if license.CodeOf(err) == license.CodeSchemaInvalid {
			license.WriteHTTPError(w, http.StatusBadRequest, err)
			return
		}
		licenseWriteError(w, r, err, license.HTTPErrDataAccess)
		return
	}
	api.Send(w, r, out)
}

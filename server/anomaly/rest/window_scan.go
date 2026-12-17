package rest

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	anomalyService "github.com/madnikulin50/lowcode/server/anomaly/service"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
)

func scanWindowRoutes(r chi.Router) {
	r.Post("/namespace/{namespaceID}/anomaly/scan-window", func(w http.ResponseWriter, req *http.Request) {
		ctx := req.Context()
		nsID, err := strconv.ParseUint(chi.URLParam(req, "namespaceID"), 10, 64)
		if err != nil || nsID == 0 {
			api.Send(w, req, errors.InvalidData("invalid namespaceID"))
			return
		}

		var body struct {
			ModuleID uint64 `json:"moduleID,string"`
		}
		if req.Body != nil {
			_ = json.NewDecoder(req.Body).Decode(&body)
		}
		if raw := req.URL.Query().Get("moduleID"); raw != "" {
			if v, perr := strconv.ParseUint(raw, 10, 64); perr == nil {
				body.ModuleID = v
			}
		}
		if body.ModuleID == 0 {
			api.Send(w, req, errors.InvalidData("moduleID is required"))
			return
		}

		if _, err = canManageRules(ctx, nsID, body.ModuleID); err != nil {
			api.Send(w, req, err)
			return
		}

		if anomalyService.DefaultScanner == nil {
			api.Send(w, req, errors.Internal("anomaly scanner is not initialized"))
			return
		}

		stats, err := anomalyService.DefaultScanner.ScanWindows(ctx, body.ModuleID)
		if err != nil {
			api.Send(w, req, err)
			return
		}
		api.Send(w, req, stats)
	})
}

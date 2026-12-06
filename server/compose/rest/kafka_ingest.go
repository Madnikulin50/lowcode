package rest

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/payload"
)

// Kafka ingest status — REST-статус kafka-приема модуля (FR-011,
// specs/002-kafka-ingest/contracts/kafka-ingest-config.md).
// Hand-written (not in rest.yaml).
//
//	GET /namespace/{namespaceID}/module/{moduleID}/kafka-ingest/status
func MountKafkaIngestRoutes(r chi.Router) {
	r.Get("/namespace/{namespaceID}/module/{moduleID}/kafka-ingest/status", kafkaIngestStatusHandler)
}

func kafkaIngestStatusHandler(w http.ResponseWriter, r *http.Request) {
	var (
		ctx   = r.Context()
		nsID  = payload.ParseUint64(chi.URLParam(r, "namespaceID"))
		modID = payload.ParseUint64(chi.URLParam(r, "moduleID"))
	)

	// доступ — как на чтение модуля (сервис проверяет права)
	if _, err := service.DefaultModule.FindByID(ctx, nsID, modID); err != nil {
		api.Send(w, r, err)
		return
	}

	api.Send(w, r, service.DefaultKafkaIngest.Status(modID))
}

package rest

import (
	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/compose/rest/handlers"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

func MountRoutes() func(r chi.Router) {
	return func(r chi.Router) {
		var (
			namespace    = Namespace{}.New()
			module       = Module{}.New()
			chat         = Chat{}.New()
			record       = Record{}.New()
			page         = Page{}.New()
			pageIcon     = Icon{}.New()
			pageLayout   = PageLayout{}.New()
			chart        = Chart{}.New()
			notification = Notification{}.New()
			attachment   = Attachment{}.New()
			automation   = Automation{}.New()
			dataPrivacy  = DataPrivacy{}.New()
			imageSearch  = ImageSearch{}.New()
			rag          = RAG{}.New()
		)

		// Initialize handlers & controllers.
		r.Group(func(r chi.Router) {
			// Use alternative handlers that support file serving
			handlers.NewAttachment(attachment).MountRoutes(r)
		})

		// Protect all _private_ routes
		r.Group(func(r chi.Router) {
			r.Use(auth.HttpTokenValidator("api"))

			// Лицензионная проверка пространств (specs/010): бизнес-отказы
			// 403 до handler; классификация по пути, см. pkg/license.
			r.Use(license.NamespaceHTTPMiddleware())
			r.Get("/license/availability", licenseAvailabilityGet)

			handlers.NewPermissions(Permissions{}.New()).MountRoutes(r)
			handlers.NewNamespace(namespace).MountRoutes(r)
			handlers.NewPage(page).MountRoutes(r)
			handlers.NewChat(chat).MountRoutes(r)
			handlers.NewIcon(pageIcon).MountRoutes(r)
			handlers.NewPageLayout(pageLayout).MountRoutes(r)
			handlers.NewAutomation(automation).MountRoutes(r)
			handlers.NewModule(module).MountRoutes(r)
			handlers.NewRecord(record).MountRoutes(r)
			handlers.NewChart(chart).MountRoutes(r)
			handlers.NewNotification(notification).MountRoutes(r)
			handlers.NewDataPrivacy(dataPrivacy).MountRoutes(r)
			handlers.NewImageSearch(imageSearch).MountRoutes(r)
			handlers.NewETL(ETL{}.New()).MountRoutes(r)
			handlers.NewConnector(Connector{}.New()).MountRoutes(r)
			handlers.NewDatasource(Datasource{}.New()).MountRoutes(r)
			MountDocumentRoutes(r)
			MountPageExportRoutes(r)
			MountRuleChainRoutes(r)
			MountRuleChainAdminRoutes(r)
			MountRiskAdminRoutes(r)
			MountPageBlockTriggerRoutes(r)
			MountResourceVersionRoutes(r)
			MountRecordDraftRoutes(r)
			MountKafkaIngestRoutes(r)
			MountRansomRoutes(r)
			MountStockReorderRoutes(r)
			MountMCPHTTPBridge(r)
			MountAIResponsesRoutes(r)
			MountPtoProxyRoutes(r)
			MountHealthRoutes(r)
			rag.MountRoutes(r)
		})
	}
}

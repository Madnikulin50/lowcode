package rest

import (
	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/system/rest/handlers"
	"github.com/madnikulin50/lowcode/server/system/service"
)

func MountRoutes() func(r chi.Router) {
	return func(r chi.Router) {
		r.Group(func(r chi.Router) {
			handlers.NewLocale(Locale{}.New()).MountRoutes(r)

			handlers.NewAttachment(Attachment{}.New()).MountRoutes(r)
			handlers.NewAuth((Auth{}).New()).MountRoutes(r)

			// A special case that, we do not add this through standard request, handlers & controllers
			// combo but directly -- we need access to r.Body
			r.Handle(service.SinkBaseURL+"*", &Sink{
				svc:  service.DefaultSink,
				sign: auth.DefaultSigner,
			})
		})

		// Protect all _private_ routes
		r.Group(func(r chi.Router) {
			r.Use(auth.HttpTokenValidator("api"))

			handlers.NewAuthClient(AuthClient{}.New()).MountRoutes(r)
			handlers.NewAutomation(Automation{}.New()).MountRoutes(r)
			handlers.NewUser(User{}.New()).MountRoutes(r)
			handlers.NewDalConnection(DalConnection{}.New()).MountRoutes(r)
			handlers.NewDalSensitivityLevel(SensitivityLevel{}.New()).MountRoutes(r)
			handlers.NewDalDriver(DalDriver{}.New()).MountRoutes(r)
			handlers.NewDalSchemaAlteration(DalSchemaAlteration{}.New()).MountRoutes(r)
			handlers.NewRole(Role{}.New()).MountRoutes(r)
			handlers.NewUserGroup(UserGroup{}.New()).MountRoutes(r)
			handlers.NewPermissions(Permissions{}.New()).MountRoutes(r)
			handlers.NewLabel(Label{}.New()).MountRoutes(r)
			handlers.NewApplication(Application{}.New()).MountRoutes(r)
			handlers.NewTemplate(Template{}.New()).MountRoutes(r)
			handlers.NewReport(Report{}.New()).MountRoutes(r)
			handlers.NewSettings(Settings{}.New()).MountRoutes(r)
			handlers.NewStats(Stats{}.New()).MountRoutes(r)
			handlers.NewReminder(Reminder{}.New()).MountRoutes(r)
			handlers.NewActionlog(Actionlog{}.New()).MountRoutes(r)
			handlers.NewNotification(Notification{}.New()).MountRoutes(r)
			handlers.NewQueues(Queue{}.New()).MountRoutes(r)
			handlers.NewApigwRoute(ApigwRoute{}.New()).MountRoutes(r)
			handlers.NewApigwFilter(ApigwFilter{}.New()).MountRoutes(r)
			handlers.NewApigwProfiler(ApigwProfiler{}.New()).MountRoutes(r)
			handlers.NewDataPrivacy(DataPrivacy{}.New()).MountRoutes(r)
			handlers.NewSmtpConfigurationChecker(SmtpConfigurationChecker{}.New()).MountRoutes(r)
			handlers.NewExpression(Expression{}.New()).MountRoutes(r)

			// Vault (hand-written REST, see vault.go)
			MountVaultRoutes(r)

			// LLM server pool (hand-written REST, see llm_pool.go)
			MountLLMPoolRoutes(r)

			// AI worker document library (hand-written REST, see ai_worker_document.go)
			MountAiWorkerDocumentRoutes(r)

			// AI workers, pipelines and run journal (hand-written REST, see ai_worker.go)
			MountAiWorkerRoutes(r)

			// License (hand-written REST, see license.go)
			MountLicenseRoutes(r)
		})
	}
}

module github.com/madnikulin50/lowcode/agents/backup-verify

go 1.25.0

require (
	github.com/google/uuid v1.6.0
	github.com/madnikulin50/lowcode/agents/checkkit v0.0.0
	github.com/madnikulin50/lowcode/agents/sdk v0.0.0
)

require github.com/go-chi/chi/v5 v5.3.1 // indirect

replace github.com/madnikulin50/lowcode/agents/checkkit => ../checkkit

replace github.com/madnikulin50/lowcode/agents/sdk => ../sdk

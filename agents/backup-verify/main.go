package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/agent"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/rubrik"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/storage"
	"github.com/madnikulin50/lowcode/agents/sdk"
)

// backup-verify — независимый верификатор резервных копий внешних систем
// (ТЗ «Backup Verify», docs/ТЗ_BackupVerify_п-01.md).
func main() {
	listen := flag.String("listen", sdk.Env("BV_LISTEN", ":8090"), "HTTP listen address")
	publicURL := flag.String("public-url", sdk.Env("BV_PUBLIC_URL", "http://localhost:8090"), "URL Compose uses to reach this agent")
	api := flag.String("api", sdk.Env("BV_CORTEZA_API", "http://localhost:3333"), "origin сервера, не /api")
	token := flag.String("token", sdk.Env("BV_TOKEN", ""), "JWT (пусто = AGENT_SHARED_SECRET enroll)")
	flag.Parse()

	if *token == "" {
		*token = sdk.SelfToken(*api)
	}

	cfg := agent.LoadConfig()
	ag := agent.New(cfg)
	registerConnectors(ag)

	svc := sdk.New(sdk.Config{
		Handle:      "backup-verify",
		Name:        "Backup Verify",
		Listen:      *listen,
		PublicURL:   *publicURL,
		Slug:        "backup-verify",
		CortezaAPI:  *api,
		Token:       *token,
		NamespaceID: cfg.NamespaceID,
		Heartbeat:   sdk.HeartbeatConfig{Module: "agents", Interval: time.Minute},
	})
	svc.Register(agent.Components()...)
	// Синхронные операции: system-test и due (паттерн backup/due, А5).
	svc.Sync("system-test").Sync("due")
	svc.SetBackend(agent.NewBackend(ag))

	if err := svc.Listen(context.Background()); err != nil {
		panic(err)
	}
}

// registerConnectors подключает коннекторы из env. До провижининга
// пространства Compose (BV-12) конфигурация подключений — здесь; затем
// записи systems + vault платформы (решение А2).
func registerConnectors(ag *agent.Agent) {
	if uri := sdk.Env("BV_STORAGE_URI", ""); uri != "" {
		st, err := storage.New(storage.Config{URI: uri, Format: sdk.Env("BV_STORAGE_FORMAT", "auto")})
		if err != nil {
			log.Printf("storage connector: %v", err)
		} else {
			ag.RegisterConnector("storage", st)
		}
	}
	if url := sdk.Env("BV_RUBRIK_URL", ""); url != "" {
		rk, err := rubrik.New(rubrik.Config{
			BaseURL:  url,
			Token:    sdk.Env("BV_RUBRIK_TOKEN", ""), // dev-fallback; основное хранилище — vault платформы
			Insecure: os.Getenv("BV_RUBRIK_INSECURE") == "1",
		})
		if err != nil {
			log.Printf("rubrik connector: %v", err)
		} else {
			ag.RegisterConnector("rubrik", rk)
		}
	}
}

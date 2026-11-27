package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/madnikulin50/lowcode/agents/sdk"
)

// Version is the agent build version, set at link time:
// go build -ldflags "-X main.Version=$(git rev-parse --short HEAD)".
var Version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	log.SetOutput(os.Stdout)

	listen := flag.String("listen", ":8101", "HTTP listen address")
	publicURL := flag.String("public-url", "http://localhost:8101", "URL Compose uses to reach this agent")
	cortezaAPI := flag.String("api", "http://localhost:3333", "Lowcode origin (APIs live at /compose on the server)")
	token := flag.String("token", "", "Lowcode API token (default: TOKEN env or self-enroll via AGENT_SHARED_SECRET)")
	namespaceID := flag.Uint64("namespace", 0, "Default namespace ID (slug pto if 0)")
	dbDSN := flag.String("db-dsn", env("PTO_DSN", ""), "PostgreSQL DSN for the inzh queue (empty = queue disabled)")
	minioEndpoint := flag.String("minio-endpoint", env("MINIO_ENDPOINT", "127.0.0.1:9000"), "MinIO endpoint host:port")
	minioAccess := flag.String("minio-access", env("MINIO_ACCESS_KEY", env("MINIO_ROOT_USER", "minioadmin")), "MinIO access key")
	minioSecret := flag.String("minio-secret", env("MINIO_SECRET_KEY", env("MINIO_ROOT_PASSWORD", "minioadmin")), "MinIO secret key")
	minioBucket := flag.String("minio-bucket", env("PTO_BUCKET", "pto"), "Bucket for kit originals and artifacts")
	minioSecure := flag.Bool("minio-secure", env("MINIO_SECURE", "") == "true", "HTTPS to MinIO")
	flag.Parse()

	if *token == "" {
		*token = sdk.SelfToken(*cortezaAPI)
	}

	_ = context.Background()

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Timeout(120 * time.Second))

	r.Handle("/metrics", promhttp.Handler())
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"version":   Version,
			"queue":     *dbDSN != "",
			"bucket":    *minioBucket, "minio": *minioEndpoint, "secure": *minioSecure, "minioAuth": *minioAccess != "" && *minioSecret != "",
			"namespace": *namespaceID,
		})
	})

	srv := &http.Server{Addr: *listen, Handler: r, ReadHeaderTimeout: 15 * time.Second}

	go func() {
		log.Printf("pto-agent %s listening on %s (api=%s public=%s bucket=%s minio=%s queue=%t ns=%d)",
			Version, *listen, *cortezaAPI, *publicURL, *minioBucket, *minioEndpoint, *dbDSN != "", *namespaceID)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	log.Printf("pto-agent stopped")
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/madnikulin50/lowcode/agents/pto/internal/api"
	"github.com/madnikulin50/lowcode/agents/pto/internal/llm"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/queue"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
	"github.com/madnikulin50/lowcode/agents/pto/internal/worker"
	"github.com/madnikulin50/lowcode/agents/sdk"
	"github.com/madnikulin50/lowcode/agents/sdk/storage"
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

	store, err := storage.NewObjectStore(storage.MinioConfig{
		Endpoint: *minioEndpoint,
		Access:   *minioAccess,
		Secret:   *minioSecret,
		Bucket:   *minioBucket,
		Secure:   *minioSecure,
	})
	if err != nil {
		log.Fatalf("minio: %v", err)
	}
	if err := store.EnsureBucket(context.Background()); err != nil {
		log.Printf("ensure bucket %s: %v", *minioBucket, err)
	}

	var q *queue.Queue
	var db *sql.DB
	if *dbDSN != "" {
		q = queue.New(*dbDSN)
		if db, err = q.Connect(); err != nil {
			log.Printf("queue connect: %v", err)
			q = nil
		} else if err = q.Migrate(db); err != nil {
			log.Printf("queue migrate: %v", err)
		}
	}

	compose := sdk.NewClient(*cortezaAPI, *token, *namespaceID).WithSlug("pto")

	apiSrv := api.New(api.Config{
		Store:     store,
		Queue:     q,
		DB:        db,
		Compose:   compose,
		ComposeNS: *namespaceID,
		Bucket:    *minioBucket,
		PublicURL: *publicURL,
	})

	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	if q != nil && db != nil && env("PTO_WORKER", "true") == "true" {
		configureModels()
		transport := llm.New(llm.Config{
			BaseURL: *cortezaAPI,
			Token:   *token,
			Agent:   env("PTO_AI_AGENT", ""),
			Timeout: aiTimeout(),
		})
		w := worker.New(worker.Config{
			Queue:          q,
			DB:             db,
			Store:          store,
			Bucket:         *minioBucket,
			Transport:      transport.Call,
			Deliver:        apiSrv.AcceptWorkerResults,
			Progress:       apiSrv.MirrorProgress,
			UseOcr:         env("PTO_OCR", "true") == "true",
			ReaderParallel: atoiEnv("PTO_READER_PARALLEL", 2),
			AIStatus: func(ctx context.Context) ([]string, error) {
				return transport.Status(ctx)
			},
		})
		go w.Run(workerCtx)
	}

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Timeout(120 * time.Second))

	r.Handle("/metrics", promhttp.Handler())
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"version": Version,
			"queue":   q != nil,
			"bucket":  *minioBucket, "minio": *minioEndpoint, "secure": *minioSecure, "minioAuth": *minioAccess != "" && *minioSecret != "",
			"namespace": *namespaceID,
		})
	})

	apiSrv.Routes(r)

	srv := &http.Server{Addr: *listen, Handler: r, ReadHeaderTimeout: 15 * time.Second}

	go func() {
		log.Printf("pto-agent %s listening on %s (api=%s public=%s bucket=%s minio=%s queue=%t ns=%d)",
			Version, *listen, *cortezaAPI, *publicURL, *minioBucket, *minioEndpoint, q != nil, *namespaceID)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	stopWorker()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	log.Printf("pto-agent stopped")
}

// atoiEnv — целое из env с дефолтом.
func atoiEnv(k string, def int) int {
	if v := env(k, ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// aiTimeout — таймаут одного вызова модели (PTO_AI_TIMEOUT, default 120m):
// локальная CPU-модель генерирует большие структурированные ответы десятки минут.
func aiTimeout() time.Duration {
	if v := env("PTO_AI_TIMEOUT", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 120 * time.Minute
}

// configureModels — модели ролей из env: PTO_AI_MODEL (все) или
// PTO_AI_MODEL_READER/COMPOSER/REVIEWER. Пусто — платформенный дефолт.
func configureModels() {
	def := func(role string) string { return "platform-ai/" + role }
	three.ModelFor = func(role string) string {
		if v := env("PTO_AI_MODEL_"+strings.ToUpper(role), ""); v != "" {
			return v
		}
		if v := env("PTO_AI_MODEL", ""); v != "" {
			return v
		}
		return def(role)
	}
	processing.ModelFor = three.ModelFor
}

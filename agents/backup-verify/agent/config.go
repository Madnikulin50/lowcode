package agent

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config — доменная конфигурация агента (env BV_*). Подключение к платформе
// (listen/api/token) живёт в sdk.Config и собирается в main.go.
type Config struct {
	NamespaceID uint64 // BV_NAMESPACE — fallback при отсутствии в запросе

	ClamAVAddr   string // BV_CLAMAV_ADDR: tcp://host:3310 | unix:///path
	ScanMaxMB    int64  // BV_SCAN_MAX_MB, лимит сканирования на файл
	StagingDir   string // BV_STAGING_DIR
	StagingMaxGB int64  // BV_STAGING_MAX_GB
	QuickFiles   int    // BV_QUICK_FILES_LIMIT — выборка quick-профиля
	QuickMB      int64  // BV_QUICK_MB_LIMIT
	Concurrency  int    // BV_CONCURRENCY — семафор проверок
	SandboxTTL   time.Duration
	DockerHost   string // DOCKER_HOST — изолированный docker-хост учений
	VMKVM        bool   // BV_VM_KVM (default true) — /dev/kvm для qemu
	VMTimeoutMin int64  // BV_VM_TTL_MIN (default 10) — TTL VM-учения
}

// LoadConfig читает конфигурацию из env.
func LoadConfig() Config {
	return Config{
		NamespaceID:  envUint("BV_NAMESPACE", 0),
		ClamAVAddr:   strings.TrimSpace(os.Getenv("BV_CLAMAV_ADDR")),
		ScanMaxMB:    envInt64("BV_SCAN_MAX_MB", 256),
		StagingDir:   sdkEnv("BV_STAGING_DIR", "/tmp/bv"),
		StagingMaxGB: envInt64("BV_STAGING_MAX_GB", 50),
		QuickFiles:   int(envInt64("BV_QUICK_FILES_LIMIT", 500)),
		QuickMB:      envInt64("BV_QUICK_MB_LIMIT", 2048),
		Concurrency:  int(envInt64("BV_CONCURRENCY", 2)),
		SandboxTTL:   time.Duration(envInt64("BV_SANDBOX_TTL_MIN", 30)) * time.Minute,
		DockerHost:   strings.TrimSpace(os.Getenv("DOCKER_HOST")),
		VMKVM:        os.Getenv("BV_VM_KVM") != "0",
		VMTimeoutMin: envInt64("BV_VM_TTL_MIN", 10),
	}
}

func sdkEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fallback
	}
	return n
}

func envUint(key string, fallback uint64) uint64 {
	if n := envInt64(key, 0); n > 0 {
		return uint64(n)
	}
	return fallback
}

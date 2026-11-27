package agent

import (
	"testing"
	"time"
)

func TestLoadConfigDefaults(t *testing.T) {
	cfg := LoadConfig()
	if cfg.ScanMaxMB != 256 {
		t.Fatalf("ScanMaxMB: %d", cfg.ScanMaxMB)
	}
	if cfg.StagingDir != "/tmp/bv" {
		t.Fatalf("StagingDir: %q", cfg.StagingDir)
	}
	if cfg.Concurrency != 2 {
		t.Fatalf("Concurrency: %d", cfg.Concurrency)
	}
	if cfg.QuickFiles != 500 || cfg.QuickMB != 2048 {
		t.Fatalf("quick limits: %d/%d", cfg.QuickFiles, cfg.QuickMB)
	}
	if cfg.SandboxTTL != 30*time.Minute {
		t.Fatalf("SandboxTTL: %s", cfg.SandboxTTL)
	}
}

func TestLoadConfigEnv(t *testing.T) {
	t.Setenv("BV_SCAN_MAX_MB", "512")
	t.Setenv("BV_CONCURRENCY", "4")
	t.Setenv("BV_SANDBOX_TTL_MIN", "15")
	t.Setenv("BV_NAMESPACE", "42")
	cfg := LoadConfig()
	if cfg.ScanMaxMB != 512 || cfg.Concurrency != 4 || cfg.NamespaceID != 42 {
		t.Fatalf("env parse: %+v", cfg)
	}
	if cfg.SandboxTTL != 15*time.Minute {
		t.Fatalf("SandboxTTL: %s", cfg.SandboxTTL)
	}
}

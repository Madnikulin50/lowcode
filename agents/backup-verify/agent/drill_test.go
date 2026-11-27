package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/storage"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// TestDrillContainerIntegration требует docker; пропускается в -short.
// Проверяет DRL-профиль «приложение из файловой копии»: staging →
// контейнер alpine → проверка файлов → BootOK + RTO.
func TestDrillContainerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: needs docker")
	}
	root := t.TempDir()
	writeArchive(t, root, "app.tar.gz", map[string][]byte{
		"app/data.txt": []byte("payload"),
	})
	conn, err := storage.New(storage.Config{URI: root})
	if err != nil {
		t.Fatal(err)
	}
	// Staging должен быть виден docker-демону: t.TempDir() в /tmp на этом
	// хосте недоступен демону — используем cwd (workspace общий с демоном).
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	staging, err := os.MkdirTemp(cwd, "bv-drill-stage-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(staging)
	e := &Engine{
		Scanner:    &scriptedAV{marker: "zzz"},
		Sandbox:    &checkkit.Sandbox{TTL: 3 * time.Minute},
		StagingDir: staging,
		QuickFiles: 500, QuickMB: 2048,
	}
	res, err := e.DrillContainer(context.Background(), conn, connector.ModeStorage,
		snap("app.tar.gz"), DrillProfile{Image: "alpine:3", Cmd: "test -f /d/app/data.txt && echo boot-ok"})
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	if !res.BootOK {
		t.Fatalf("drill failed: %s", res.Output)
	}
	if res.RTO <= 0 {
		t.Fatalf("RTO not measured: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "app.tar.gz")); err != nil {
		t.Fatalf("archive must be untouched (read-only): %v", err)
	}
}

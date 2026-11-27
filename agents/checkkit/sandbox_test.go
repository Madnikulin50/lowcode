package checkkit

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBuildRunArgsIsolation(t *testing.T) {
	sb := &Sandbox{Memory: "1g", CPUs: "1", TTL: time.Minute}
	got := sb.BuildRunArgs(RunOpts{
		Image:    "postgres:16-alpine",
		Cmd:      []string{"sh", "-c", "true"},
		MountDir: "/tmp/staging",
		Env:      []string{"POSTGRES_PASSWORD=postgres"},
	})
	wantPrefix := []string{"run", "--rm", "--network", "none", "--memory", "1g", "--cpus", "1",
		"-v", "/tmp/staging:/d:ro", "-e", "POSTGRES_PASSWORD=postgres",
		"postgres:16-alpine", "sh", "-c", "true"}
	if !reflect.DeepEqual(got, wantPrefix) {
		t.Fatalf("args:\n got %q\nwant %q", got, wantPrefix)
	}
}

func TestBuildRunArgsMinimal(t *testing.T) {
	sb := &Sandbox{}
	got := sb.BuildRunArgs(RunOpts{Image: "alpine", Cmd: []string{"id"}})
	want := []string{"run", "--rm", "--network", "none", "alpine", "id"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args: got %q want %q", got, want)
	}
}

func TestRunRequiresImage(t *testing.T) {
	sb := &Sandbox{}
	if _, err := sb.Run(context.Background(), RunOpts{}); err == nil {
		t.Fatal("empty image must fail")
	}
}

func TestPgListScript(t *testing.T) {
	s := pgListScript("dump.sql")
	if !strings.Contains(s, "pg_restore --list /d/'dump.sql'") {
		t.Fatalf("script: %s", s)
	}
	if !strings.Contains(s, "exit 1") {
		t.Fatalf("script must fail on error: %s", s)
	}
}

func TestMysqlReplayScriptEscapes(t *testing.T) {
	s := mysqlReplayScript("my dump.sql")
	if !strings.Contains(s, `/d/'my dump.sql'`) {
		t.Fatalf("script: %s", s)
	}
	if !strings.Contains(s, "information_schema.tables") {
		t.Fatalf("script must count user tables: %s", s)
	}
}

func TestShellEscapeQuote(t *testing.T) {
	got := shellescape("a'b")
	want := `'a'\''b'`
	if got != want {
		t.Fatalf("escape: got %q want %q", got, want)
	}
}

func TestFirstLine(t *testing.T) {
	if got := firstLine("12\nrest"); got != "12" {
		t.Fatalf("firstLine: %q", got)
	}
	if got := firstLine("single"); got != "single" {
		t.Fatalf("firstLine: %q", got)
	}
}

// TestSandboxIntegration требует docker; идёт только без -short.
func TestSandboxIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: needs docker")
	}
	sb := &Sandbox{Memory: "64m", CPUs: "1", TTL: 2 * time.Minute}
	out, err := sb.Run(context.Background(), RunOpts{
		Image: "alpine:3",
		Cmd:   []string{"sh", "-c", "echo ok"},
	})
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	if !strings.Contains(out, "ok") {
		t.Fatalf("output: %q", out)
	}
}

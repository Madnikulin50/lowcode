package agent

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/agents/sdk"
)

func testAgent(t *testing.T) *Agent {
	t.Helper()
	t.Setenv("BV_STAGING_DIR", t.TempDir())
	return New(LoadConfig())
}

func TestBackendRejectsUnknownAsyncOp(t *testing.T) {
	b := NewBackend(testAgent(t))
	_, err := b.StartJob(context.Background(), sdk.StartRequest{Operation: "hack"})
	if err == nil {
		t.Fatal("unknown operation must fail")
	}
}

func TestBackendStartJobReturnsRunning(t *testing.T) {
	b := NewBackend(testAgent(t))
	env, err := b.StartJob(context.Background(), sdk.StartRequest{
		Operation: "discover", NamespaceID: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	if env.Status != sdk.StatusRunning {
		t.Fatalf("status: %s", env.Status)
	}
	if env.Service != "backup-verify" || env.Operation != "discover" {
		t.Fatalf("envelope: %+v", env)
	}
	got := b.GetJob(env.ID)
	if got == nil || got.ID != env.ID {
		t.Fatalf("GetJob: %+v", got)
	}
}

// TestPlaceholderJobFinishes — заглушки-исполнители обязаны довести джобу
// до финального статуса (не оставлять running), рестарт без reconcile
// не должен рождать вечные джобы.
func TestPlaceholderJobFinishes(t *testing.T) {
	b := NewBackend(testAgent(t))
	env, err := b.StartJob(context.Background(), sdk.StartRequest{Operation: "check"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := b.GetJob(env.ID)
		if got.Status == sdk.StatusFailed || got.Status == sdk.StatusCompleted {
			if got.Error == "" {
				t.Fatalf("placeholder must report error: %+v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job stuck: %s", got.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCallDueEmpty(t *testing.T) {
	b := NewBackend(testAgent(t))
	out, err := b.Call(context.Background(), "due", sdk.StartRequest{})
	if err != nil {
		t.Fatal(err)
	}
	list, ok := out.([]map[string]string)
	if !ok || len(list) != 0 {
		t.Fatalf("due: %#v", out)
	}
}

func TestCallSystemTest(t *testing.T) {
	b := NewBackend(testAgent(t))
	out, err := b.Call(context.Background(), "system-test", sdk.StartRequest{})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("system-test: %#v", out)
	}
	if _, ok := m["clamav"]; !ok {
		t.Fatalf("clamav key missing: %v", m)
	}
}

func TestCallUnknown(t *testing.T) {
	b := NewBackend(testAgent(t))
	if _, err := b.Call(context.Background(), "nope", sdk.StartRequest{}); err == nil {
		t.Fatal("unknown sync op must fail")
	}
}

func TestHealthKeys(t *testing.T) {
	a := testAgent(t)
	h := a.Health(context.Background())
	for _, k := range []string{"status", "clamav", "heuristicOnly", "docker", "stagingDir", "jobsRunning"} {
		if _, ok := h[k]; !ok {
			t.Fatalf("health key %q missing: %v", k, h)
		}
	}
}

func TestComponentsCoverOperations(t *testing.T) {
	want := map[string]bool{
		"bv/system-test": false, "bv/discover": false, "bv/check": false,
		"bv/drill": false, "bv/canary": false, "bv/due": false,
	}
	for _, c := range Components() {
		d := c.Descriptor()
		if _, ok := want[d.Type]; ok {
			want[d.Type] = true
		}
		if d.Service != "backup-verify" {
			t.Fatalf("service: %s", d.Service)
		}
	}
	for typ, seen := range want {
		if !seen {
			t.Fatalf("descriptor %s missing", typ)
		}
	}
}

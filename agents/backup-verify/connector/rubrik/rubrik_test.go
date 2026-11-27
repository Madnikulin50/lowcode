package rubrik

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
)

// fakeRubrik эмулирует подмножество REST CDM для тестов.
func fakeRubrik(t *testing.T) (*httptest.Server, *Rubrik) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/cluster/me", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"id": "cluster-1", "name": "rubrik-dev"})
	})
	mux.HandleFunc("/api/v1/vmware/vm", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "vm-1", "name": "dc01"},
			map[string]any{"id": "vm-2", "name": "app01"},
		}})
	})
	mux.HandleFunc("/api/v1/vmware/vm/vm-1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "snap-a", "date": "2026-11-20T02:00:00Z"},
			map[string]any{"id": "snap-b", "date": "2026-11-21T02:00:00Z"},
		}})
	})
	mux.HandleFunc("/api/v1/vmware/vm/vm-2/snapshot", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	})
	mux.HandleFunc("/api/v1/fileset", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "fs-1", "name": "", "template": map[string]any{"name": "fileset-tpl"}},
		}})
	})
	mux.HandleFunc("/api/v1/fileset/fs-1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"id": "fs-snap-1", "date": "2026-11-21T03:00:00Z"},
		}})
	})
	mux.HandleFunc("/api/v1/fileset/snapshot/fs-snap-1/browse", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		srv := r.Context().Value(http.ServerContextKey).(*http.Server)
		_ = srv
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		dl := scheme + "://" + r.Host + "/download/contract.pdf"
		json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{
				"filename": "/contract.pdf", "fileMode": "file", "size": 4,
				"links": []any{map[string]any{"rel": "self", "href": dl}},
			},
		}})
	})
	mux.HandleFunc("/download/contract.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("PDF!"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	rk, err := New(Config{BaseURL: srv.URL, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	return srv, rk
}

func TestModesAndTest(t *testing.T) {
	_, rk := fakeRubrik(t)
	if len(rk.Modes()) != 1 || rk.Modes()[0] != connector.ModeAPI {
		t.Fatalf("modes: %v", rk.Modes())
	}
	if err := rk.Test(context.Background(), connector.ModeAPI); err != nil {
		t.Fatal(err)
	}
	if err := rk.Test(context.Background(), connector.ModeStorage); err == nil {
		t.Fatal("storage mode must fail for rubrik")
	}
}

func TestDiscover(t *testing.T) {
	_, rk := fakeRubrik(t)
	objs, err := rk.Discover(context.Background(), connector.ModeAPI)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 3 {
		t.Fatalf("objects: %+v", objs)
	}
	var vm, fs *connector.Object
	for i := range objs {
		switch objs[i].Kind {
		case "vm":
			if objs[i].Name == "dc01" {
				vm = &objs[i]
			}
		case "fileset":
			fs = &objs[i]
		}
	}
	if vm == nil || vm.LastSnapshot.ExternalID != "snap-b" {
		t.Fatalf("vm object: %+v", vm)
	}
	if fs == nil || fs.LastSnapshot.ExternalID != "fs-snap-1" {
		t.Fatalf("fileset object: %+v", fs)
	}
}

func TestListSnapshots(t *testing.T) {
	_, rk := fakeRubrik(t)
	snaps, err := rk.ListSnapshots(context.Background(), connector.ModeAPI, "vm-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 || snaps[1].ExternalID != "snap-b" {
		t.Fatalf("snapshots: %+v", snaps)
	}
	if snaps[1].CreatedAt.IsZero() {
		t.Fatal("snapshot date not parsed")
	}
}

func TestOpenViaBrowse(t *testing.T) {
	_, rk := fakeRubrik(t)
	rc, size, err := rk.Open(context.Background(), connector.ModeAPI,
		connector.Snapshot{ExternalID: "fs-snap-1"}, "/contract.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != "PDF!" {
		t.Fatalf("download: %q", body)
	}
	if size != 4 {
		t.Fatalf("size: %d", size)
	}
}

func TestOpenNotFound(t *testing.T) {
	_, rk := fakeRubrik(t)
	_, _, err := rk.Open(context.Background(), connector.ModeAPI,
		connector.Snapshot{ExternalID: "fs-snap-1"}, "/missing.bin")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing: %v", err)
	}
}

func TestHTTPErrorSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("bad token"))
	}))
	t.Cleanup(srv.Close)
	rk, err := New(Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := rk.Test(context.Background(), connector.ModeAPI); err == nil ||
		!strings.Contains(err.Error(), "bad token") {
		t.Fatalf("error surface: %v", err)
	}
}

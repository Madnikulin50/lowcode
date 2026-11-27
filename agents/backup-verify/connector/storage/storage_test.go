package storage

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
)

func writeTarGz(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		body := files[n]
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
}

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[n])); err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	f.Close()
}

func fixtureDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTarGz(t, filepath.Join(root, "srv-docs.tar.gz"), map[string]string{
		"docs/readme.txt": "hello",
		"docs/canary.txt": "canary-body",
	})
	writeZip(t, filepath.Join(root, "app-backup.zip"), map[string]string{
		"app/config.yml": "key: value",
	})
	return root
}

func TestModesAndTest(t *testing.T) {
	s, err := New(Config{URI: fixtureDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Modes()) != 1 || s.Modes()[0] != connector.ModeStorage {
		t.Fatalf("modes: %v", s.Modes())
	}
	if err := s.Test(context.Background(), connector.ModeStorage); err != nil {
		t.Fatal(err)
	}
	if err := s.Test(context.Background(), connector.ModeAPI); err == nil {
		t.Fatal("api mode must fail for storage")
	}
}

func TestDiscoverFindsArchives(t *testing.T) {
	s, _ := New(Config{URI: fixtureDir(t)})
	objs, err := s.Discover(context.Background(), connector.ModeStorage)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 {
		t.Fatalf("objects: %+v", objs)
	}
	byName := map[string]connector.Object{}
	for _, o := range objs {
		byName[o.Name] = o
		if o.Kind != "fileset" || o.LastSnapshot.ExternalID == "" {
			t.Fatalf("object incomplete: %+v", o)
		}
	}
	if _, ok := byName["srv-docs.tar.gz"]; !ok {
		t.Fatalf("missing tar.gz object: %+v", byName)
	}
	if _, ok := byName["app-backup.zip"]; !ok {
		t.Fatalf("missing zip object: %+v", byName)
	}
}

func TestStageTarGz(t *testing.T) {
	s, _ := New(Config{URI: fixtureDir(t)})
	dest := t.TempDir()
	err := s.Stage(context.Background(), connector.ModeStorage,
		connector.Snapshot{ExternalID: "srv-docs.tar.gz"}, dest,
		connector.Selector{Paths: []string{"docs/"}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "docs", "readme.txt"))
	if err != nil || string(body) != "hello" {
		t.Fatalf("extracted: %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "docs", "canary.txt")); err != nil {
		t.Fatalf("second file: %v", err)
	}
}

func TestStageZipWithLimits(t *testing.T) {
	s, _ := New(Config{URI: fixtureDir(t)})
	err := s.Stage(context.Background(), connector.ModeStorage,
		connector.Snapshot{ExternalID: "app-backup.zip"}, t.TempDir(),
		connector.Selector{MaxFiles: 0, MaxBytes: 1})
	if !errors.Is(err, connector.ErrSelectorLimit) {
		t.Fatalf("limit error: %v", err)
	}
}

func TestOpenSingleFile(t *testing.T) {
	s, _ := New(Config{URI: fixtureDir(t)})
	rc, size, err := s.Open(context.Background(), connector.ModeStorage,
		connector.Snapshot{ExternalID: "srv-docs.tar.gz"}, "docs/canary.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != "canary-body" || size == 0 {
		t.Fatalf("open: %q size=%d", body, size)
	}
}

func TestOpenMissing(t *testing.T) {
	s, _ := New(Config{URI: fixtureDir(t)})
	_, _, err := s.Open(context.Background(), connector.ModeStorage,
		connector.Snapshot{ExternalID: "srv-docs.tar.gz"}, "nope.txt")
	if err == nil {
		t.Fatal("missing file must fail")
	}
}

func TestStageBlocksZipSlip(t *testing.T) {
	root := t.TempDir()
	// zip с записью, выходящей за пределы dest.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.txt")
	w.Write([]byte("boom"))
	zw.Close()
	if err := os.WriteFile(filepath.Join(root, "evil.zip"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := New(Config{URI: root})
	err := s.Stage(context.Background(), connector.ModeStorage,
		connector.Snapshot{ExternalID: "evil.zip"}, t.TempDir(), connector.Selector{})
	if err == nil {
		t.Fatal("zip-slip must be rejected")
	}
}

func TestResticMarkerUnsupported(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{URI: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Test(context.Background(), connector.ModeStorage); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("restic marker: %v", err)
	}
}

func TestMissingDir(t *testing.T) {
	if _, err := New(Config{URI: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Fatal("missing dir must fail")
	}
}

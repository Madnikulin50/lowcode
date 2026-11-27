package agent

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/backup-verify/connector/storage"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// scriptedAV помечает файлы, чьи имена содержат маркер, infected.
type scriptedAV struct {
	marker string
}

func (s *scriptedAV) MaxBytes() int64 { return 1 << 20 }
func (s *scriptedAV) Scan(_ context.Context, r io.Reader, name string) (*checkkit.ScanResult, error) {
	io.Copy(io.Discard, r)
	if strings.Contains(name, s.marker) {
		return &checkkit.ScanResult{Status: checkkit.ScanInfected, Signature: "Test-Sig"}, nil
	}
	return &checkkit.ScanResult{Status: checkkit.ScanClean}, nil
}

func writeArchive(t *testing.T, root, name string, files map[string][]byte) string {
	t.Helper()
	path := filepath.Join(root, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	if filepath.Ext(name) == ".zip" {
		zw := zip.NewWriter(f)
		for _, n := range names {
			w, _ := zw.Create(n)
			w.Write(files[n])
		}
		zw.Close()
	} else {
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		for _, n := range names {
			body := files[n]
			tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
			tw.Write(body)
		}
		tw.Close()
		gz.Close()
	}
	f.Close()
	return name
}

func testEngine(t *testing.T, av checkkit.Scanner) (*Engine, connector.Connector) {
	t.Helper()
	root := t.TempDir()
	writeArchive(t, root, "snap.tar.gz", map[string][]byte{
		"docs/readme.txt":  []byte("plain text file"),
		"docs/notes.pdf":   []byte("%PDF-1.4 ok trailer startxref %%EOF"),
		"evil-eicar.bin":   []byte("X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*"),
		"broken.pdf":       []byte("this is not a pdf at all"),
		"sealed.docx":      randomBytes(64 << 10),
		"canary/flag.txt":  []byte("canary-content"),
	})
	st, err := storage.New(storage.Config{URI: root})
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{
		Scanner:    av,
		StagingDir: t.TempDir(),
		QuickFiles: 500, QuickMB: 2048,
	}, st
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func snap(name string) connector.Snapshot { return connector.Snapshot{ExternalID: name} }

func TestCheckMissingArchiveErrors(t *testing.T) {
	_, conn := testEngine(t, &scriptedAV{marker: "eicar-not-present"})
	e := &Engine{Scanner: &scriptedAV{marker: "x"}, StagingDir: t.TempDir(), QuickFiles: 10, QuickMB: 1}
	if _, err := e.Check(context.Background(), conn, connector.ModeStorage, snap("empty.tar.gz"), CheckOptions{Profile: "full"}); err == nil {
		t.Fatal("missing archive must error")
	}
}

func TestCheckVerdicts(t *testing.T) {
	e, conn := testEngine(t, &scriptedAV{marker: "eicar"})
	res, err := e.Check(context.Background(), conn, connector.ModeStorage, snap("snap.tar.gz"), CheckOptions{Profile: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictInfected {
		t.Fatalf("verdict: %s (findings %+v)", res.Verdict, res.Findings)
	}
	if res.Stats.Infected != 1 {
		t.Fatalf("infected count: %+v", res.Stats)
	}
	var hasVirus, hasCorrupt, hasRansom bool
	for _, fnd := range res.Findings {
		switch fnd.Category {
		case "virus":
			hasVirus = true
			if fnd.Severity != "critical" {
				t.Fatalf("virus severity: %+v", fnd)
			}
		case "corrupt":
			hasCorrupt = true
		case "ransomware":
			hasRansom = true
		}
	}
	if !hasVirus || !hasCorrupt || !hasRansom {
		t.Fatalf("findings: %+v", res.Findings)
	}
	// sealed.docx — высокая энтропия, 1 из 6 файлов < 20% → вердикт по infected
	if res.Stats.Encrypted != 1 {
		t.Fatalf("encrypted: %+v", res.Stats)
	}
}

func TestCheckEncryptedVerdict(t *testing.T) {
	root := t.TempDir()
	writeArchive(t, root, "locked.tar.gz", map[string][]byte{
		"a.docx": randomBytes(32 << 10),
		"b.docx": randomBytes(32 << 10),
		"c.docx": randomBytes(32 << 10),
		"d.docx": randomBytes(32 << 10),
	})
	st, _ := storage.New(storage.Config{URI: root})
	e := &Engine{Scanner: &scriptedAV{marker: "zzz"}, StagingDir: t.TempDir(), QuickFiles: 500, QuickMB: 2048, EncryptedShare: 0.5}
	res, err := e.Check(context.Background(), st, connector.ModeStorage, snap("locked.tar.gz"), CheckOptions{Profile: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictEncrypted {
		t.Fatalf("verdict: %s stats %+v", res.Verdict, res.Stats)
	}
}

func TestCheckAllUnknownVerdict(t *testing.T) {
	// Только «тихие» файлы: AV-unknown (эвристика без clamd) не должен
	// маскироваться под clean — вердикт unknown.
	root := t.TempDir()
	writeArchive(t, root, "plain.tar.gz", map[string][]byte{
		"a.txt": []byte("hello world"),
		"b.txt": []byte("plain backup content"),
	})
	st, _ := storage.New(storage.Config{URI: root})
	e := &Engine{Scanner: &checkkit.HeuristicScanner{MaxScan: 1 << 10}, StagingDir: t.TempDir(), QuickFiles: 500, QuickMB: 2048}
	res, err := e.Check(context.Background(), st, connector.ModeStorage, snap("plain.tar.gz"), CheckOptions{Profile: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictUnknown {
		t.Fatalf("verdict: %s (stats %+v)", res.Verdict, res.Stats)
	}
}

func TestCheckCanaries(t *testing.T) {
	e, conn := testEngine(t, &scriptedAV{})
	sum := sha256.Sum256([]byte("canary-content"))
	good := hex.EncodeToString(sum[:])
	findings, err := e.CheckCanaries(context.Background(), conn, connector.ModeStorage, snap("snap.tar.gz"), []Canary{
		{Path: "canary/flag.txt", SHA256: good},
	})
	if err != nil || len(findings) != 0 {
		t.Fatalf("good canary: %v %+v", err, findings)
	}
	findings, _ = e.CheckCanaries(context.Background(), conn, connector.ModeStorage, snap("snap.tar.gz"), []Canary{
		{Path: "canary/flag.txt", SHA256: "deadbeef"},
		{Path: "canary/gone.txt", SHA256: good},
	})
	if len(findings) != 2 {
		t.Fatalf("findings: %+v", findings)
	}
	cats := map[string]bool{}
	for _, f := range findings {
		cats[f.Category] = true
		if f.Severity != "high" {
			t.Fatalf("severity: %+v", f)
		}
	}
	if !cats["canary_mismatch"] || !cats["canary_missing"] {
		t.Fatalf("categories: %+v", findings)
	}
}

func TestDefaultScenariosCoverTZCatalog(t *testing.T) {
	want := []string{"chk-documents", "chk-pg-dump", "chk-mysql-dump", "chk-system-files", "drl-app-container", "drl-db-replay"}
	sc := DefaultScenarios()
	for _, h := range want {
		if _, err := FindScenario(sc, h); err != nil {
			t.Fatalf("scenario %s: %v", h, err)
		}
	}
	if _, err := FindScenario(sc, "nope"); err == nil {
		t.Fatal("unknown scenario must fail")
	}
}

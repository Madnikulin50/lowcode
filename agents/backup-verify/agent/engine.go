package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
	"github.com/madnikulin50/lowcode/agents/checkkit"
)

// Finding — одна находка проверки (FR-7.1 ТЗ).
type Finding struct {
	Severity  string `json:"severity"`
	Category  string `json:"category"`
	Path      string `json:"path"`
	Signature string `json:"signature,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
}

// CheckStats — счётчики контент-проверки.
type CheckStats struct {
	FilesTotal int   `json:"filesTotal"`
	Scanned    int   `json:"scanned"`
	Infected   int   `json:"infected"`
	Encrypted  int   `json:"encrypted"`
	Suspicious int   `json:"suspicious"`
	Corrupt    int   `json:"corrupt"`
	Skipped    int   `json:"skipped"`
	Unknown    int   `json:"unknown"`
	Bytes      int64 `json:"bytes"`
}

// CheckResult — итог контент-проверки (FR-3.8).
type CheckResult struct {
	Verdict  Verdict    `json:"verdict"`
	Stats    CheckStats `json:"stats"`
	Findings []Finding  `json:"findings,omitempty"`
}

// CheckOptions — параметры запуска.
type CheckOptions struct {
	Profile    string // quick|full
	AccessMode connector.AccessMode
	Paths      []string // префиксы выборки (пусто = всё)
	Progress   func(path string)
}

// Engine — движок контент-проверок поверх коннектора (BV-08).
type Engine struct {
	Scanner    checkkit.Scanner
	Sandbox    *checkkit.Sandbox
	StagingDir string
	QuickFiles int
	QuickMB    int64
	// EncryptedShare — доля зашифрованных «документных» файлов для вердикта
	// encrypted (FR-3.3, порог env-настраиваемый).
	EncryptedShare float64
}

func (e *Engine) threshold() float64 {
	if e.EncryptedShare > 0 && e.EncryptedShare < 1 {
		return e.EncryptedShare
	}
	return 0.2
}

// Check: staging копии → проход файлов → АВ + doctype + эвристики шифровальщика.
func (e *Engine) Check(ctx context.Context, conn connector.Connector, mode connector.AccessMode, snap connector.Snapshot, opts CheckOptions) (*CheckResult, error) {
	if opts.Profile == "" {
		opts.Profile = "quick"
	}
	stage, err := os.MkdirTemp(e.StagingDir, "bv-check-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	sel := connector.Selector{Paths: opts.Paths}
	if opts.Profile != "full" {
		sel.MaxFiles = e.QuickFiles
		sel.MaxBytes = e.QuickMB << 20
	}
	// Частичная выгрузка по лимитам quick-профиля — штатно (FR-3.1).
	if err := conn.Stage(ctx, mode, snap, stage, sel); err != nil && !errors.Is(err, connector.ErrSelectorLimit) {
		return nil, fmt.Errorf("stage: %w", err)
	}

	res := &CheckResult{Verdict: VerdictClean}
	err = filepath.WalkDir(stage, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(stage, path)
		rel = filepath.ToSlash(rel)
		res.Stats.FilesTotal++
		if opts.Progress != nil {
			opts.Progress(rel)
		}
		if err := e.checkFile(ctx, stage, rel, res); err != nil {
			res.Stats.Skipped++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Verdict = e.verdict(res)
	return res, nil
}

func (e *Engine) checkFile(ctx context.Context, root, rel string, res *CheckResult) error {
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	res.Stats.Scanned++

	// 1) Антивирус (поток).
	avRes, avErr := e.Scanner.Scan(ctx, f, rel)
	f.Close()
	if avErr != nil {
		res.Stats.Unknown++
	} else {
		res.Stats.Bytes += avRes.Bytes
		switch avRes.Status {
		case checkkit.ScanInfected:
			res.Stats.Infected++
			res.Findings = append(res.Findings, Finding{
				Severity: "critical", Category: "virus", Path: rel,
				Signature: avRes.Signature, Detail: avRes.Detail,
				Evidence: truncate(avRes.LogLine(rel), 4<<10),
			})
		case checkkit.ScanUnknown:
			res.Stats.Unknown++
		}
	}

	// Заголовок для doctype и эвристик.
	head, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	head = head[:min(len(head), 256<<10)]

	// 2) Корректность документа.
	kind := checkkit.DetectDocKind(rel)
	if kind != checkkit.DocNone {
		doc := checkkit.ValidateDocument(rel, bytes.NewReader(head), 0)
		if !doc.Valid {
			res.Stats.Corrupt++
			res.Findings = append(res.Findings, Finding{
				Severity: "medium", Category: "corrupt", Path: rel, Detail: doc.Detail,
			})
		}
	}

	// 3) Эвристики шифровальщика: «документ», чьи байты не похожи на
	// заявленный формат — при высокой энтропии это шифрование, иначе
	// подозрительный файл (подмена/повреждение).
	mismatch, known := magicMismatch(rel, head)
	ent := checkkit.Entropy(head)
	switch {
	case kind != checkkit.DocNone && ent >= 7.5:
		// Шифрованное содержимое — высокая энтропия у «документа».
		res.Stats.Encrypted++
		res.Findings = append(res.Findings, Finding{
			Severity: "high", Category: "ransomware", Path: rel,
			Detail: fmt.Sprintf("entropy %.2f bits/byte for document extension", ent),
		})
	case known && mismatch:
		// Подмена/повреждение при низкой энтропии — не обязательно шифрование.
		res.Stats.Suspicious++
		res.Findings = append(res.Findings, Finding{
			Severity: "low", Category: "suspicious", Path: rel,
			Detail: "magic bytes do not match extension",
		})
	}
	return nil
}

// magicMismatch: известные сигнатуры против расширения.
func magicMismatch(name string, head []byte) (mismatch, known bool) {
	if len(head) < 4 {
		return false, false
	}
	has := func(prefix ...[]byte) bool {
		for _, p := range prefix {
			if len(head) >= len(p) && bytes.Equal(head[:len(p)], p) {
				return true
			}
		}
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return !has([]byte("%PDF-")), true
	case ".png":
		return !has([]byte("\x89PNG")), true
	case ".jpg", ".jpeg":
		return !has([]byte("\xff\xd8\xff")), true
	case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".zip":
		return !has([]byte("PK\x03\x04")), true
	case ".tif", ".tiff":
		return !has([]byte("II*\x00"), []byte("MM\x00*")), true
	case ".gz":
		return !has([]byte("\x1f\x8b")), true
	}
	return false, false
}

// verdict собирает итоговый вердикт по счётчикам.
func (e *Engine) verdict(res *CheckResult) Verdict {
	s := &res.Stats
	if s.Scanned == 0 {
		return VerdictUnknown
	}
	if s.Infected > 0 {
		return VerdictInfected
	}
	if s.Encrypted > 0 && float64(s.Encrypted)/float64(max(s.FilesTotal, 1)) >= e.threshold() {
		return VerdictEncrypted
	}
	corrupt, suspicious := s.Corrupt > 0, s.Suspicious > 0
	switch {
	case corrupt && suspicious:
		return VerdictMixed
	case corrupt:
		return VerdictCorrupt
	case suspicious:
		return VerdictSuspicious
	case s.Unknown > 0 && s.Scanned == s.Unknown:
		return VerdictUnknown
	}
	return VerdictClean
}

// Canary — контрольная метка (FR-3.6).
type Canary struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// CheckCanaries сверяет метки объекта с эталоном: пропавшая/изменённая
// метка — находка severity high.
func (e *Engine) CheckCanaries(ctx context.Context, conn connector.Connector, mode connector.AccessMode, snap connector.Snapshot, canaries []Canary) ([]Finding, error) {
	var out []Finding
	for _, c := range canaries {
		rc, _, err := conn.Open(ctx, mode, snap, c.Path)
		if err != nil {
			out = append(out, Finding{
				Severity: "high", Category: "canary_missing",
				Path: c.Path, Detail: err.Error(),
			})
			continue
		}
		sum := sha256.New()
		io.Copy(sum, rc)
		rc.Close()
		got := hex.EncodeToString(sum.Sum(nil))
		if !strings.EqualFold(got, strings.TrimSpace(c.SHA256)) {
			out = append(out, Finding{
				Severity: "high", Category: "canary_mismatch",
				Path: c.Path, Detail: "sha256 mismatch",
				Evidence: "got " + got,
			})
		}
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

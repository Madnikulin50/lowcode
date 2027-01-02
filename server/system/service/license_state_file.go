package service

// Sidecar-файл высокого водораздела лицензии (data-model.md §5.1, D-9/D-11):
// JSON {version, lastObservedAt, updatedAt, maxRevisions}, права 0600,
// атомарная запись tmp → fsync → rename. Только временные отметки и ревизии —
// не секреты. Повреждённый файл карантинится (<path>.corrupt-<unix>), слепая
// перезапись запрещается. Высокий водораздел никогда не понижается.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	licenseStateFileVersion = 1
	licenseStateMaxRecords  = 256
	warnStateFileCorrupt    = "state_file_corrupt"
)

type (
	// LicenseStateFile — сериализуемое состояние sidecar.
	LicenseStateFile struct {
		Version        int                       `json:"version"`
		LastObservedAt string                    `json:"lastObservedAt"`
		UpdatedAt      string                    `json:"updatedAt"`
		MaxRevisions   map[string]RevisionRecord `json:"maxRevisions"`
	}

	// RevisionRecord — высокий водораздел ревизии для одного licenseRef.
	RevisionRecord struct {
		MaxRevision uint64 `json:"maxRevision"`
		LastSeenAt  string `json:"lastSeenAt"`
	}

	licenseSidecar struct {
		path    string
		enabled bool

		mu               sync.Mutex
		warningCode      string
		disableOverwrite bool
	}
)

// resolveLicenseStateFilePath определяет путь sidecar по умолчанию.
func resolveLicenseStateFilePath() (path string, enabled bool) {
	if p := strings.TrimSpace(os.Getenv("LICENSE_STATE_FILE")); p != "" {
		return p, true
	}
	if st, err := os.Stat("/data"); err == nil && st.IsDir() {
		return "/data/license-state.json", true
	}
	log.Printf("license sidecar disabled: set LICENSE_STATE_FILE or mount /data")
	return "", false
}

func newLicenseSidecar(explicitPath string) *licenseSidecar {
	if p := strings.TrimSpace(explicitPath); p != "" {
		return &licenseSidecar{path: p, enabled: true}
	}
	p, ok := resolveLicenseStateFilePath()
	return &licenseSidecar{path: p, enabled: ok}
}

func newDisabledLicenseSidecar() *licenseSidecar {
	return &licenseSidecar{}
}

func (sc *licenseSidecar) statusInfo() (enabled bool, path string, warningCode string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.enabled, sc.path, sc.warningCode
}

// loadAndMerge читает sidecar и объединяет с данными БД в сторону большего.
// Никогда не падает; при повреждении — карантин и warningCode.
func (sc *licenseSidecar) loadAndMerge(dbFloor *time.Time, dbMax map[string]uint64) (mergedFloor time.Time, mergedMax map[string]uint64, warningCode string) {
	mergedMax = make(map[string]uint64, len(dbMax))
	for k, v := range dbMax {
		mergedMax[k] = v
	}
	if dbFloor != nil {
		mergedFloor = dbFloor.UTC()
	}

	if !sc.enabled {
		return mergedFloor, mergedMax, ""
	}

	raw, err := sc.readLimited()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return mergedFloor, mergedMax, ""
		}
		return mergedFloor, mergedMax, sc.setWarning(warnStateFileCorrupt)
	}

	var lsf LicenseStateFile
	if err := json.Unmarshal(raw, &lsf); err != nil ||
		lsf.Version != licenseStateFileVersion ||
		!validRFC3339(lsf.LastObservedAt) ||
		!validRFC3339(lsf.UpdatedAt) {
		return mergedFloor, mergedMax, sc.quarantineLocked()
	}
	for _, rec := range lsf.MaxRevisions {
		if rec.MaxRevision < 1 || !validRFC3339(rec.LastSeenAt) {
			return mergedFloor, mergedMax, sc.quarantineLocked()
		}
	}

	mergedFloor = mergeMaxTimeT(mergedFloor, parseRFC3339OrZero(lsf.LastObservedAt))
	for ref, rec := range lsf.MaxRevisions {
		mergedMax[ref] = mergeMaxRevision(mergedMax[ref], rec.MaxRevision)
	}
	return mergedFloor, mergedMax, ""
}

func (sc *licenseSidecar) readLimited() ([]byte, error) {
	f, err := os.Open(sc.path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, 1<<20+1))
}

func (sc *licenseSidecar) setWarning(code string) string {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.warningCode = code
	return code
}

// quarantineLocked карантинит повреждённый файл. Вызывается из loadAndMerge —
// warningCode под sc.mu устанавливается здесь же.
func (sc *licenseSidecar) quarantineLocked() string {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.warningCode = warnStateFileCorrupt

	if fi, err := os.Stat(sc.path); err == nil {
		_ = os.Chmod(sc.path, fi.Mode().Perm()|0o600)
		corrupt := fmt.Sprintf("%s.corrupt-%d", sc.path, time.Now().Unix())
		if err := os.Rename(sc.path, corrupt); err != nil {
			// rename не удался — блокируем слепую перезапись до первой
			// успешной полной записи нового валидного состояния.
			sc.disableOverwrite = true
		}
	}
	log.Printf("license state file corrupt: quarantined %s", sc.path)
	return warnStateFileCorrupt
}

// save пишет sidecar атомарно (tmp → fsync → chmod 0600 → rename). Ошибка
// возвращается вызывающему (активация в БД при этом НЕ откатывается — WARN).
func (sc *licenseSidecar) save(lsf *LicenseStateFile) error {
	if !sc.enabled {
		return nil
	}

	sc.mu.Lock()
	if sc.disableOverwrite {
		sc.mu.Unlock()
		return fmt.Errorf("license state file overwrite blocked until quarantined file removed")
	}
	sc.mu.Unlock()

	lsf.Version = licenseStateFileVersion
	lsf.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	// Вытеснение самых давних записей.
	if len(lsf.MaxRevisions) > licenseStateMaxRecords {
		keys := make([]string, 0, len(lsf.MaxRevisions))
		for k := range lsf.MaxRevisions {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := lsf.MaxRevisions[keys[i]].LastSeenAt, lsf.MaxRevisions[keys[j]].LastSeenAt
			if a == b {
				return keys[i] < keys[j]
			}
			return a < b
		})
		for _, k := range keys[:len(keys)-licenseStateMaxRecords] {
			delete(lsf.MaxRevisions, k)
		}
	}

	b, err := json.Marshal(lsf)
	if err != nil {
		return err
	}

	dir := filepath.Dir(sc.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".license-state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	fail := func(e error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return e
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(b); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, sc.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	sc.mu.Lock()
	sc.warningCode = ""
	sc.mu.Unlock()
	return nil
}

// validRFC3339 принимает пустую строку (zero time) или валидный RFC3339 UTC.
func validRFC3339(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func parseRFC3339OrZero(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func mergeMaxRevision(cur, cand uint64) uint64 {
	if cand > cur {
		return cand
	}
	return cur
}

// mergeMaxTimeT возвращает более позднее время (zero — «пустое»).
func mergeMaxTimeT(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

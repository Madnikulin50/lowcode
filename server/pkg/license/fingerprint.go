package license

// Отпечаток привязки и источники идентификаторов хоста/контейнера
// (contracts/license-token.md §2, data-model.md §4). Сырой идентификатор
// железа наружу не выдаётся нигде — только доменный SHA-256 хеш.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

type (
	// FingerprintCandidate — кандидат источника привязки для API статуса и UI.
	FingerprintCandidate struct {
		Mode              string `json:"mode"`
		Source            string `json:"source"`
		SourceLabel       string `json:"sourceLabel"`
		Available         bool   `json:"available"`
		Recommended       bool   `json:"recommended"`
		Fingerprint       string `json:"fingerprint"`
		WarningCode       string `json:"warningCode"`
		UnavailableReason string `json:"unavailableReason"`
	}

	// BindingCheck — результат сравнения привязки токена с текущим железом.
	BindingCheck struct {
		Mode              string    `json:"mode"`
		Source            string    `json:"source"`
		ExpectedHash      string    `json:"expectedHash"`
		CurrentHash       string    `json:"currentHash"`
		Status            string    `json:"status"` // "match" | "mismatch" | "unavailable"
		CheckedAt         time.Time `json:"checkedAt"`
		UnavailableReason string    `json:"unavailableReason"`
	}

	// FingerprintReader читает и нормализует источники идентификаторов.
	// root — тестовый корень ФС (production — ""); getenv подменяется в тестах.
	FingerprintReader struct {
		root   string
		getenv func(string) string
	}
)

// Коды UnavailableReason (ровно 7, data-model.md §4.2).
const (
	ReasonFileNotFound       = "file_not_found"
	ReasonPermissionDenied   = "permission_denied"
	ReasonEmptyOrPlaceholder = "empty_or_placeholder"
	ReasonCgroupIDNotFound   = "cgroup_id_not_found"
	ReasonCgroupIDAmbiguous  = "cgroup_id_ambiguous"
	ReasonEnvNotSet          = "env_not_set"
	ReasonInvalidFormat      = "invalid_format"
)

const (
	StatusMatch                    = "match"
	StatusMismatch                 = "mismatch"
	StatusUnavailable              = "unavailable"
	WarningMachineIDNotHostMounted = "machine_id_not_host_mounted"
)

var (
	hex32Re  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hex64Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	uuid36Re = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	podUIDRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,128}$`)

	// cgroupIDSegmentRe — 64hex, либо <prefix>-<64hex>[.scope].
	cgroupIDSegmentRe = regexp.MustCompile(`^(?:docker|cri-containerd|libpod|crio)-([0-9a-f]{64})(?:\.scope)?$`)

	cgroupMarkers = []string{"docker", "kubepods", "containerd", "crio", "libpod"}
)

// dmiPaths — приоритетные пути DMI product UUID.
var dmiPaths = []string{
	"/sys/class/dmi/id/product_uuid",
	"/sys/devices/virtual/dmi/id/product_uuid",
}

// NewFingerprintReader конструирует reader. production: root = "", getenv = os.Getenv.
func NewFingerprintReader(root string, getenv func(string) string) *FingerprintReader {
	if getenv == nil {
		getenv = os.Getenv
	}
	return &FingerprintReader{root: root, getenv: getenv}
}

// HashBinding — доменный SHA-256 хеш отпечатка привязки.
func HashBinding(mode, source, normalizedValue string) string {
	h := sha256.New()
	h.Write([]byte("lowcode-license-fp:v1"))
	h.Write([]byte{0x00})
	h.Write([]byte(mode))
	h.Write([]byte{0x00})
	h.Write([]byte(source))
	h.Write([]byte{0x00})
	h.Write([]byte(normalizedValue))
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func (r *FingerprintReader) path(p string) string {
	return filepath.Join(r.root, p)
}

func (r *FingerprintReader) readFile(p string) (string, error) {
	b, err := os.ReadFile(r.path(p))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func reasonForFileErr(err error) string {
	if os.IsNotExist(err) {
		return ReasonFileNotFound
	}
	if os.IsPermission(err) {
		return ReasonPermissionDenied
	}
	return ReasonInvalidFormat
}

// normalizeMachineID — trim/lower; 32 hex или UUID-36 → 32 hex без дефисов.
func normalizeMachineID(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" || v == strings.Repeat("0", 32) {
		return "", false
	}
	if hex32Re.MatchString(v) {
		return v, true
	}
	if uuid36Re.MatchString(v) {
		return strings.ReplaceAll(v, "-", ""), true
	}
	return "", false
}

// Candidates возвращает ровно 6 кандидатов в фиксированном порядке
// (host: dmi-product-uuid, machine-id, dbus-machine-id; container: остальные).
func (r *FingerprintReader) Candidates() []FingerprintCandidate {
	out := make([]FingerprintCandidate, 0, 6)

	dmiValue, dmiReason := r.readDMI()
	out = append(out, FingerprintCandidate{
		Mode: "host", Source: "dmi-product-uuid",
		SourceLabel:       dmiPaths[0],
		Available:         dmiValue != "",
		Fingerprint:       hashOrEmpty("host", "dmi-product-uuid", dmiValue),
		UnavailableReason: dmiReason,
	})

	inContainer := r.inContainer()

	for _, src := range []struct {
		source string
		label  string
	}{
		{"machine-id", "/etc/machine-id"},
		{"dbus-machine-id", "/var/lib/dbus/machine-id"},
	} {
		value, reason := r.readMachineIDFile(src.label)
		warning := ""
		if value != "" && inContainer && !r.isHostMounted(src.label) {
			warning = WarningMachineIDNotHostMounted
		}
		out = append(out, FingerprintCandidate{
			Mode: "host", Source: src.source,
			SourceLabel:       src.label,
			Available:         value != "",
			Fingerprint:       hashOrEmpty("host", src.source, value),
			WarningCode:       warning,
			UnavailableReason: reason,
		})
	}

	cgValue, cgReason := r.readCgroupID()
	out = append(out, FingerprintCandidate{
		Mode: "container", Source: "container-cgroup-id",
		SourceLabel:       "/proc/self/cgroup",
		Available:         cgValue != "",
		Fingerprint:       hashOrEmpty("container", "container-cgroup-id", cgValue),
		UnavailableReason: cgReason,
	})

	podValue, podReason := r.readPodUID()
	out = append(out, FingerprintCandidate{
		Mode: "container", Source: "pod-uid",
		SourceLabel:       "POD_UID",
		Available:         podValue != "",
		Fingerprint:       hashOrEmpty("container", "pod-uid", podValue),
		UnavailableReason: podReason,
	})

	envValue, envReason := r.readContainerIDEnv()
	out = append(out, FingerprintCandidate{
		Mode: "container", Source: "container-id-env",
		SourceLabel:       "LICENSE_CONTAINER_ID",
		Available:         envValue != "",
		Fingerprint:       hashOrEmpty("container", "container-id-env", envValue),
		UnavailableReason: envReason,
	})

	// Recommended — ровно один доступный host-кандидат без предупреждения
	// по приоритету dmi-product-uuid → machine-id → dbus-machine-id.
	for i := range out {
		c := &out[i]
		if c.Mode != "host" || !c.Available || c.WarningCode != "" {
			continue
		}
		c.Recommended = true
		break
	}

	return out
}

func hashOrEmpty(mode, source, normalized string) string {
	if normalized == "" {
		return ""
	}
	return HashBinding(mode, source, normalized)
}

func (r *FingerprintReader) readDMI() (value, reason string) {
	var raw string
	var err error
	for _, p := range dmiPaths {
		raw, err = r.readFile(p)
		if err == nil {
			break
		}
	}
	if err != nil {
		return "", reasonForFileErr(err)
	}

	u, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || u == uuid.Nil {
		return "", ReasonInvalidFormat
	}
	return u.String(), ""
}

func (r *FingerprintReader) readMachineIDFile(p string) (value, reason string) {
	raw, err := r.readFile(p)
	if err != nil {
		return "", reasonForFileErr(err)
	}
	if v, ok := normalizeMachineID(raw); ok {
		return v, ""
	}
	return "", ReasonEmptyOrPlaceholder
}

// readCgroupID собирает множество уникальных валидных 64hex ID из всех строк
// /proc/self/cgroup. Ровно 1 → значение; 0/несколько → недоступен.
func (r *FingerprintReader) readCgroupID() (value, reason string) {
	raw, err := r.readFile("/proc/self/cgroup")
	if err != nil {
		return "", reasonForFileErr(err)
	}

	ids := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		// Формат: <hierarchy>:<controllers>:<path>. Сегменты пути — после
		// второго ':'.
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		rest := line[idx+1:]
		idx = strings.Index(rest, ":")
		if idx < 0 {
			continue
		}
		path := rest[idx+1:]

		for _, seg := range strings.Split(path, "/") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			lower := strings.ToLower(seg)
			if hex64Re.MatchString(lower) {
				ids[lower] = true
				continue
			}
			if m := cgroupIDSegmentRe.FindStringSubmatch(lower); m != nil {
				ids[m[1]] = true
			}
		}
	}

	switch len(ids) {
	case 0:
		return "", ReasonCgroupIDNotFound
	case 1:
		for id := range ids {
			return id, ""
		}
	}
	return "", ReasonCgroupIDAmbiguous
}

func (r *FingerprintReader) readPodUID() (value, reason string) {
	raw := r.getenv("POD_UID")
	if strings.TrimSpace(raw) == "" {
		return "", ReasonEnvNotSet
	}
	v := strings.ToLower(strings.TrimSpace(raw))
	if !podUIDRe.MatchString(v) {
		return "", ReasonInvalidFormat
	}
	return v, ""
}

func (r *FingerprintReader) readContainerIDEnv() (value, reason string) {
	raw := r.getenv("LICENSE_CONTAINER_ID")
	if strings.TrimSpace(raw) == "" {
		return "", ReasonEnvNotSet
	}
	v := strings.ToLower(strings.TrimSpace(raw))
	if !hex64Re.MatchString(v) {
		return "", ReasonInvalidFormat
	}
	return v, ""
}

// inContainer — признак контейнерной среды: /.dockerenv, /run/.containerenv
// или маркеры в /proc/1/cgroup.
func (r *FingerprintReader) inContainer() bool {
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if st, err := os.Stat(r.path(p)); err == nil && !st.IsDir() {
			return true
		}
	}

	raw, err := r.readFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	lower := strings.ToLower(raw)
	for _, m := range cgroupMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// isHostMounted — точное совпадение пути файла с mount point (fields[4])
// строк /proc/self/mountinfo.
func (r *FingerprintReader) isHostMounted(filePath string) bool {
	raw, err := r.readFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}

	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if fields[4] == filePath {
			return true
		}
	}
	return false
}

// CheckBinding сравнивает привязку токена с текущим значением указанного в
// токене source. Никакого скрытого fallback на другой источник.
func (r *FingerprintReader) CheckBinding(b Binding, now time.Time) BindingCheck {
	out := BindingCheck{
		Mode:         b.Mode,
		Source:       b.Source,
		ExpectedHash: b.Hash,
		CheckedAt:    now.UTC(),
	}

	value, reason := r.readSource(b.Mode, b.Source)
	if value == "" {
		out.Status = StatusUnavailable
		out.UnavailableReason = reason
		return out
	}

	current := HashBinding(b.Mode, b.Source, value)
	out.CurrentHash = current

	exp, err := hex.DecodeString(strings.TrimPrefix(b.Hash, "sha256:"))
	if err != nil {
		out.Status = StatusMismatch
		return out
	}
	cur, err := hex.DecodeString(strings.TrimPrefix(current, "sha256:"))
	if err != nil {
		out.Status = StatusMismatch
		return out
	}

	if hmac.Equal(exp, cur) {
		out.Status = StatusMatch
	} else {
		out.Status = StatusMismatch
	}
	return out
}

func (r *FingerprintReader) readSource(mode, source string) (value, reason string) {
	switch source {
	case "dmi-product-uuid":
		return r.readDMI()
	case "machine-id":
		return r.readMachineIDFile("/etc/machine-id")
	case "dbus-machine-id":
		return r.readMachineIDFile("/var/lib/dbus/machine-id")
	case "container-cgroup-id":
		return r.readCgroupID()
	case "pod-uid":
		return r.readPodUID()
	case "container-id-env":
		return r.readContainerIDEnv()
	}
	return "", ReasonInvalidFormat
}

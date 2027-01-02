package license

// Тесты отпечатков и источников (contracts/license-token.md §2.1–2.2,
// data-model.md §4.1–4.2, векторы fingerprint.cases).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fpCase struct {
	Mode       string `json:"mode"`
	Source     string `json:"source"`
	Raw        string `json:"raw"`
	Normalized string `json:"normalized"`
	Hash       string `json:"hash"`
}

func loadFingerprintCases(t *testing.T) []fpCase {
	t.Helper()
	b, err := os.ReadFile("testdata/license_contract_vectors.json")
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var doc struct {
		Fingerprint struct {
			Cases []fpCase `json:"cases"`
		} `json:"fingerprint"`
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	return doc.Fingerprint.Cases
}

func TestHashBindingVectors(t *testing.T) {
	for _, c := range loadFingerprintCases(t) {
		if got := HashBinding(c.Mode, c.Source, c.Normalized); got != c.Hash {
			t.Fatalf("%s/%s: hash mismatch: got %s want %s", c.Mode, c.Source, got, c.Hash)
		}
	}
}

// fakeGetenv строит getenv из карты.
func fakeGetenv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// writeFile пишет файл под root (создавая каталоги).
func writeFile(t *testing.T, root, path, content string) {
	t.Helper()
	full := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCandidatesOrderAndRecommendation(t *testing.T) {
	root := t.TempDir()
	r := NewFingerprintReader(root, fakeGetenv(nil))

	cs := r.Candidates()
	if len(cs) != 6 {
		t.Fatalf("expected 6 candidates, got %d", len(cs))
	}
	wantOrder := []struct{ mode, source string }{
		{"host", "dmi-product-uuid"},
		{"host", "machine-id"},
		{"host", "dbus-machine-id"},
		{"container", "container-cgroup-id"},
		{"container", "pod-uid"},
		{"container", "container-id-env"},
	}
	for i, w := range wantOrder {
		if cs[i].Mode != w.mode || cs[i].Source != w.source {
			t.Fatalf("candidate %d: got %s/%s want %s/%s", i, cs[i].Mode, cs[i].Source, w.mode, w.source)
		}
		if cs[i].Available {
			t.Fatalf("candidate %d must be unavailable on empty root", i)
		}
		if cs[i].Fingerprint != "" {
			t.Fatalf("unavailable candidate %d must have empty fingerprint", i)
		}
		if cs[i].SourceLabel == "" {
			t.Fatalf("candidate %d must have SourceLabel", i)
		}
	}

	// Все недоступны → Recommended=false у всех.
	for i := range cs {
		if cs[i].Recommended {
			t.Fatalf("candidate %d recommended without available sources", i)
		}
	}

	// JSON не содержит сырых значений (их просто нет — недоступны).
	if b, _ := json.Marshal(cs); strings.Contains(string(b), "550e8400") {
		t.Fatal("candidate JSON leaks raw id")
	}
}

func TestDMIReading(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/sys/class/dmi/id/product_uuid", "550E8400-E29B-41D4-A716-446655440000\n")
	r := NewFingerprintReader(root, fakeGetenv(nil))

	cs := r.Candidates()
	dmi := cs[0]
	if !dmi.Available || dmi.Recommended != true {
		t.Fatalf("dmi must be available and recommended: %+v", dmi)
	}
	if dmi.Fingerprint != "sha256:f6a448e51994e9c186f0d1aeb40c25df26f97c6c301aa98e8eec240bf44e1b68" {
		t.Fatalf("dmi fingerprint: %s", dmi.Fingerprint)
	}

	// Приоритет первого пути: если первый есть, второй игнорируется.
	root2 := t.TempDir()
	writeFile(t, root2, "/sys/class/dmi/id/product_uuid", "550e8400-e29b-41d4-a716-446655440000")
	writeFile(t, root2, "/sys/devices/virtual/dmi/id/product_uuid", "11111111-2222-3333-4444-555555555555")
	dmi2 := NewFingerprintReader(root2, fakeGetenv(nil)).Candidates()[0]
	if dmi2.Fingerprint != dmi.Fingerprint {
		t.Fatalf("first existing DMI path must win: %s", dmi2.Fingerprint)
	}

	// Недоступные случаи DMI.
	for _, content := range []string{"00000000-0000-0000-0000-000000000000", "", "To Be Filled By O.E.M."} {
		root3 := t.TempDir()
		writeFile(t, root3, "/sys/class/dmi/id/product_uuid", content)
		c := NewFingerprintReader(root3, fakeGetenv(nil)).Candidates()[0]
		if c.Available || c.Fingerprint != "" {
			t.Fatalf("dmi %q must be unavailable: %+v", content, c)
		}
		if c.UnavailableReason != ReasonInvalidFormat {
			t.Fatalf("dmi %q reason: %s", content, c.UnavailableReason)
		}
	}

	// Отсутствующий файл → file_not_found.
	r4 := NewFingerprintReader(t.TempDir(), fakeGetenv(nil))
	if got := r4.Candidates()[0].UnavailableReason; got != ReasonFileNotFound {
		t.Fatalf("missing dmi reason: %s", got)
	}

	// Сырое значение не утекает в JSON кандидатов.
	b, _ := json.Marshal(NewFingerprintReader(root, fakeGetenv(nil)).Candidates())
	if strings.Contains(string(b), "550E8400") || strings.Contains(string(b), "550e8400") {
		t.Fatal("candidate JSON leaks raw DMI uuid")
	}
}

func TestMachineIDReadingAndWarnings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/sys/class/dmi/id/product_uuid", "550E8400-E29B-41D4-A716-446655440000")
	// Не в контейнере (нет маркеров), machine-id смонтирован с хоста — mountinfo есть.
	writeFile(t, root, "/etc/machine-id", "AABBCCDDEEFF00112233445566778899")
	writeFile(t, root, "/proc/self/mountinfo", "26 1 8:1 / /etc/machine-id rw,relatime - ext4 /dev/sda1 rw\n")

	cs := NewFingerprintReader(root, fakeGetenv(nil)).Candidates()
	if !cs[1].Available || cs[1].WarningCode != "" {
		t.Fatalf("host-mounted machine-id must be available without warning: %+v", cs[1])
	}
	if cs[1].Recommended {
		t.Fatal("machine-id must not be recommended while DMI available")
	}
	if cs[1].Fingerprint == "" {
		t.Fatal("machine-id fingerprint empty")
	}

	// В контейнере без отдельного mount → warning.
	root2 := t.TempDir()
	writeFile(t, root2, "/sys/class/dmi/id/product_uuid", "550E8400-E29B-41D4-A716-446655440000")
	writeFile(t, root2, "/etc/machine-id", "aabbccddeeff00112233445566778899")
	writeFile(t, root2, "/.dockerenv", "")
	cs2 := NewFingerprintReader(root2, fakeGetenv(nil)).Candidates()
	if !cs2[1].Available || cs2[1].WarningCode != WarningMachineIDNotHostMounted {
		t.Fatalf("container machine-id must warn: %+v", cs2[1])
	}

	// DMI недоступен + machine-id с warning → Recommended=false у всех.
	root3 := t.TempDir()
	writeFile(t, root3, "/etc/machine-id", "aabbccddeeff00112233445566778899")
	writeFile(t, root3, "/.dockerenv", "")
	cs3 := NewFingerprintReader(root3, fakeGetenv(nil)).Candidates()
	for i := range cs3 {
		if cs3[i].Recommended {
			t.Fatalf("candidate %d must not be recommended", i)
		}
	}

	// DMI недоступен + machine-id без warning (есть mountinfo) → Recommended.
	root4 := t.TempDir()
	writeFile(t, root4, "/etc/machine-id", "AABBCCDDEEFF00112233445566778899")
	writeFile(t, root4, "/proc/self/mountinfo", "26 1 8:1 / /etc/machine-id rw - ext4 /dev/sda1 rw\n")
	cs4 := NewFingerprintReader(root4, fakeGetenv(nil)).Candidates()
	if !cs4[1].Recommended {
		t.Fatalf("host machine-id must be recommended: %+v", cs4[1])
	}

	// 32 нуля и пустая строка отклоняются; UUID-36 нормализуется.
	for _, bad := range []string{strings.Repeat("0", 32), ""} {
		rootB := t.TempDir()
		writeFile(t, rootB, "/etc/machine-id", bad)
		c := NewFingerprintReader(rootB, fakeGetenv(nil)).Candidates()[1]
		if c.Available || c.UnavailableReason != ReasonEmptyOrPlaceholder {
			t.Fatalf("machine-id %q must be unavailable: %+v", bad, c)
		}
	}
	rootU := t.TempDir()
	writeFile(t, rootU, "/etc/machine-id", "550E8400-E29B-41D4-A716-446655440000")
	cU := NewFingerprintReader(rootU, fakeGetenv(nil)).Candidates()[1]
	// UUID-36 → 32 hex без дефисов.
	if cU.Fingerprint != HashBinding("host", "machine-id", "550e8400e29b41d4a716446655440000") {
		t.Fatalf("uuid-36 machine-id hash: %s", cU.Fingerprint)
	}
}

func TestCgroupIDReading(t *testing.T) {
	id := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

	// Несколько строк cgroup v1 с одним ID (разные префиксы/.scope).
	var cgroupVectorHash string
	for _, c := range loadFingerprintCases(t) {
		if c.Source == "container-cgroup-id" {
			cgroupVectorHash = c.Hash
		}
	}

	root := t.TempDir()
	writeFile(t, root, "/proc/self/cgroup", "9:devices:/docker/"+id+"\n1:name=systemd:/docker/"+id+".scope\n")
	cs := NewFingerprintReader(root, fakeGetenv(nil)).Candidates()
	cg := cs[3]
	if !cg.Available {
		t.Fatalf("cgroup id must be available: %+v", cg)
	}
	if cg.Fingerprint != cgroupVectorHash {
		t.Fatalf("cgroup fingerprint must match vector: %s", cg.Fingerprint)
	}

	// Перестановка строк — тот же результат.
	root2 := t.TempDir()
	writeFile(t, root2, "/proc/self/cgroup", "1:name=systemd:/cri-containerd-"+id+".scope\n9:devices:/docker/"+id+"\n")
	cs2 := NewFingerprintReader(root2, fakeGetenv(nil)).Candidates()
	if cs2[3].Fingerprint != cg.Fingerprint || !cs2[3].Available {
		t.Fatalf("cgroup id must be order-independent: %+v", cs2[3])
	}

	// 0 кандидатов → cgroup_id_not_found.
	root3 := t.TempDir()
	writeFile(t, root3, "/proc/self/cgroup", "9:devices:/user.slice\n")
	if got := NewFingerprintReader(root3, fakeGetenv(nil)).Candidates()[3]; got.Available || got.UnavailableReason != ReasonCgroupIDNotFound {
		t.Fatalf("0 ids: %+v", got)
	}

	// 2 разных ID → cgroup_id_ambiguous, HOSTNAME не используется.
	root4 := t.TempDir()
	writeFile(t, root4, "/proc/self/cgroup", "9:a:/docker/"+id+"\n1:b:/docker/"+strings.Repeat("1234", 16)+"\n")
	other := strings.Repeat("1234", 16)
	env := fakeGetenv(map[string]string{"HOSTNAME": other})
	got := NewFingerprintReader(root4, env).Candidates()[3]
	if got.Available || got.UnavailableReason != ReasonCgroupIDAmbiguous {
		t.Fatalf("ambiguous ids: %+v", got)
	}
}

func TestPodUIDAndContainerIDEnv(t *testing.T) {
	// pod-uid: upper → lower.
	root := t.TempDir()
	cs := NewFingerprintReader(root, fakeGetenv(map[string]string{"POD_UID": "AbC-123-XY"})).Candidates()
	pod := cs[4]
	if !pod.Available || pod.Fingerprint == "" {
		t.Fatalf("pod-uid must be available: %+v", pod)
	}

	// Невалидные символы / длина 7 / 129.
	for _, bad := range []string{"bad_underscore", "1234567", strings.Repeat("a", 129)} {
		got := NewFingerprintReader(t.TempDir(), fakeGetenv(map[string]string{"POD_UID": bad})).Candidates()[4]
		if got.Available || got.UnavailableReason != ReasonInvalidFormat {
			t.Fatalf("pod-uid %q: %+v", bad, got)
		}
	}
	// Пустой env → env_not_set.
	got := NewFingerprintReader(t.TempDir(), fakeGetenv(nil)).Candidates()[4]
	if got.Available || got.UnavailableReason != ReasonEnvNotSet {
		t.Fatalf("pod-uid unset: %+v", got)
	}

	// container-id-env: строго 64 hex.
	id := "ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789"
	cs2 := NewFingerprintReader(t.TempDir(), fakeGetenv(map[string]string{"LICENSE_CONTAINER_ID": id})).Candidates()
	env := cs2[5]
	if !env.Available || env.Fingerprint != HashBinding("container", "container-id-env", strings.ToLower(id)) {
		t.Fatalf("container-id-env hash mismatch: %+v", env)
	}
	for _, bad := range []string{"xyz", id[:63]} {
		got := NewFingerprintReader(t.TempDir(), fakeGetenv(map[string]string{"LICENSE_CONTAINER_ID": bad})).Candidates()[5]
		if got.Available || got.UnavailableReason != ReasonInvalidFormat {
			t.Fatalf("container-id-env %q: %+v", bad, got)
		}
	}
	got = NewFingerprintReader(t.TempDir(), fakeGetenv(nil)).Candidates()[5]
	if got.Available || got.UnavailableReason != ReasonEnvNotSet {
		t.Fatalf("container-id-env unset: %+v", got)
	}
}

func TestCheckBinding(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/sys/class/dmi/id/product_uuid", "550E8400-E29B-41D4-A716-446655440000")
	writeFile(t, root, "/etc/machine-id", "ffffffffffffffffffffffffffffffff")
	r := NewFingerprintReader(root, fakeGetenv(nil))

	dmiHash := "sha256:f6a448e51994e9c186f0d1aeb40c25df26f97c6c301aa98e8eec240bf44e1b68"
	machineHash := HashBinding("host", "machine-id", "ffffffffffffffffffffffffffffffff")

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// Точное совпадение.
	bc := r.CheckBinding(Binding{Mode: "host", Source: "dmi-product-uuid", Hash: dmiHash}, now)
	if bc.Status != StatusMatch || bc.UnavailableReason != "" || !bc.CheckedAt.Equal(now) {
		t.Fatalf("match: %+v", bc)
	}
	if bc.CurrentHash == "" {
		t.Fatal("CurrentHash must be set on match")
	}

	// mismatch: hash токена от machine-id, но source=dmi.
	bc = r.CheckBinding(Binding{Mode: "host", Source: "dmi-product-uuid", Hash: machineHash}, now)
	if bc.Status != StatusMismatch || bc.CurrentHash == "" {
		t.Fatalf("mismatch: %+v", bc)
	}

	// unavailable: source-файл отсутствует (dbus).
	bc = r.CheckBinding(Binding{Mode: "host", Source: "dbus-machine-id", Hash: dmiHash}, now)
	if bc.Status != StatusUnavailable || bc.CurrentHash != "" {
		t.Fatalf("unavailable: %+v", bc)
	}
	if bc.UnavailableReason != ReasonFileNotFound {
		t.Fatalf("unavailable reason: %s", bc.UnavailableReason)
	}

	// Инварианты: при Available==true UnavailableReason == "" и наоборот.
	for _, c := range r.Candidates() {
		if c.Available && c.UnavailableReason != "" {
			t.Fatalf("available candidate has reason: %+v", c)
		}
		if !c.Available && c.Fingerprint != "" {
			t.Fatalf("unavailable candidate has fingerprint: %+v", c)
		}
	}
}

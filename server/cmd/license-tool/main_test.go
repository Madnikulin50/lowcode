package main

// Интеграционные тесты CLI license-tool (contracts/license-token.md §4.1–4.5,
// quickstart.md §2). Вызывают факторизованную run() напрямую (без сборки
// бинаря на каждый кейс) + один smoke-тест реального бинаря.

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	license "github.com/madnikulin50/lowcode/server/pkg/license"
)

// runCLI вызывает run с захватом stdout/stderr.
func runCLI(t *testing.T, args []string, stdin string) (code int, stdout, stderr string) {
	t.Helper()
	var so, se strings.Builder
	code = run(args, strings.NewReader(stdin), &so, &se)
	return code, so.String(), se.String()
}

func TestExitCodes(t *testing.T) {
	code, _, se := runCLI(t, []string{}, "")
	if code != 2 || !strings.HasPrefix(se, "license-tool: ") {
		t.Fatalf("no subcommand: code=%d stderr=%q", code, se)
	}

	code, _, se = runCLI(t, []string{"unknown-cmd"}, "")
	if code != 2 {
		t.Fatalf("unknown subcommand: code=%d", code)
	}

	code, _, se = runCLI(t, []string{"keygen", "--force"}, "")
	if code != 2 {
		t.Fatalf("bad flag must be 2: code=%d stderr=%q", code, se)
	}
}

func TestKeygen(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "vendor.pem")
	pub := filepath.Join(dir, "vendor.pub")

	code, so, se := runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")
	if code != 0 {
		t.Fatalf("keygen: code=%d stderr=%s", code, se)
	}

	// Права private — 0600.
	fi, err := os.Stat(priv)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("private key perms: %o", fi.Mode().Perm())
	}

	// PKCS#8 парсится в ed25519.PrivateKey.
	blk, _ := pem.Decode(mustRead(t, priv))
	if blk == nil {
		t.Fatal("private key not PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		t.Fatalf("ParsePKCS8PrivateKey: %v", err)
	}
	if _, ok := key.(ed25519.PrivateKey); !ok {
		t.Fatalf("not ed25519: %T", key)
	}

	// kid детерминирован из публичного ключа.
	var out map[string]string
	if err := json.Unmarshal([]byte(so), &out); err != nil {
		t.Fatalf("keygen output: %v (%s)", err, so)
	}
	kid := out["kid"]
	if len(kid) != 16 || kid[0] != 'k' {
		t.Fatalf("kid format: %q", kid)
	}
	if out["publicKeyBase64"] == "" || out["vendorPublicKeysB64"] == "" {
		t.Fatalf("keygen fields: %v", out)
	}

	// Повторный keygen → exit 1, файлы не изменились.
	privBefore := mustRead(t, priv)
	pubBefore := mustRead(t, pub)
	code, _, _ = runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")
	if code != 1 {
		t.Fatalf("overwrite must fail: code=%d", code)
	}
	if string(mustRead(t, priv)) != string(privBefore) || string(mustRead(t, pub)) != string(pubBefore) {
		t.Fatal("files changed on failed keygen")
	}

	// pubkey-ldflags формы --kid/--public совпадает с vendorPublicKeysB64.
	code, so, _ = runCLI(t, []string{"pubkey-ldflags", "--kid", kid, "--public", pub}, "")
	if code != 0 {
		t.Fatalf("pubkey-ldflags: code=%d", code)
	}
	if strings.TrimSpace(so) != out["vendorPublicKeysB64"] {
		t.Fatal("pubkey-ldflags mismatch with keygen vendorPublicKeysB64")
	}
}

func TestPubkeyLdflagsPairs(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "v.pem")
	pub := filepath.Join(dir, "v.pub")
	runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")

	code, so, _ := runCLI(t, []string{
		"pubkey-ldflags",
		"--pair", "prod-1=" + pub,
		"--pair", "old-1=" + pub,
	}, "")
	if code != 0 {
		t.Fatalf("pairs: code=%d", code)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(so))
	if err != nil {
		t.Fatalf("ldflags output not base64: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 {
		t.Fatalf("pairs map: %v", m)
	}

	// Конфликт флагов и 0/33 пар → exit 2.
	for _, args := range [][]string{
		{"pubkey-ldflags"},
		{"pubkey-ldflags", "--kid", "x", "--public", pub, "--pair", "a=" + pub},
		{"pubkey-ldflags", "--kid", "x"},
	} {
		code, _, _ = runCLI(t, args, "")
		if code != 2 {
			t.Fatalf("%v: code=%d", args, code)
		}
	}
}

func TestRequestInfo(t *testing.T) {
	fp := "sha256:" + strings.Repeat("ab", 32)
	req := license.LicenseRequest{
		V: 1, Product: "lowcode", Mode: "host", Source: "machine-id",
		Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z",
	}
	enc, err := license.EncodeLicenseRequest(req)
	if err != nil {
		t.Fatal(err)
	}

	code, so, se := runCLI(t, []string{"request-info", "--request", enc}, "")
	if code != 0 {
		t.Fatalf("request-info: code=%d stderr=%s", code, se)
	}
	var info map[string]any
	if err := json.Unmarshal([]byte(so), &info); err != nil {
		t.Fatal(err)
	}
	if info["requiresSourceWarningAck"] != false {
		t.Fatalf("no warning: %v", info)
	}

	req.WarningCode = license.WarningMachineIDNotHostMounted
	enc, _ = license.EncodeLicenseRequest(req)
	code, _, se = runCLI(t, []string{"request-info", "--request", enc}, "")
	if code != 0 {
		t.Fatalf("warning request-info: %d", code)
	}
	if !strings.Contains(se, license.WarningMachineIDNotHostMounted) {
		t.Fatalf("warning to stderr: %q", se)
	}

	code, _, _ = runCLI(t, []string{"request-info", "--request", "LICREQ1.broken"}, "")
	if code != 1 {
		t.Fatalf("broken request: code=%d", code)
	}
}

func TestIssueFromExplicitBinding(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "v.pem")
	pub := filepath.Join(dir, "v.pub")
	runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")

	out := filepath.Join(dir, "test.lic")
	fp := "sha256:" + strings.Repeat("cd", 32)

	code, _, se := runCLI(t, []string{
		"issue",
		"--private", priv,
		"--mode", "host", "--source", "machine-id", "--fingerprint", fp,
		"--serial", "LIC-AAAA-BBBB-CCCC",
		"--license-id", "6F9619FF-8B86-D011-B42D-00CF4FC964FF",
		"--customer", "Тест",
		"--days", "365",
		"--max-namespaces", "2",
		"--namespace-slugs", "backup,cmdb",
		"--agent", "backup=*",
		"--grace-hours", "48",
		"--out", out,
	}, "")
	if code != 0 {
		t.Fatalf("issue: code=%d stderr=%s", code, se)
	}

	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("out perms: %v", err)
	}

	// inspect с pubkey: verified=true.
	code, so, _ := runCLI(t, []string{"inspect", "--in", out, "--pubkey", pub}, "")
	if code != 0 {
		t.Fatalf("inspect: code=%d", code)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(so), &rep); err != nil {
		t.Fatal(err)
	}
	if rep["verified"] != true || rep["signatureChecked"] != true {
		t.Fatalf("inspect: %v", rep)
	}

	// license-id upper-case нормализован в канонический lower.
	code, so, _ = runCLI(t, []string{"inspect", "--in", out}, "")
	if err := json.Unmarshal([]byte(so), &rep); err != nil {
		t.Fatal(err)
	}
	if rep["schemaValid"] != true {
		t.Fatalf("schemaValid: %v", rep)
	}
	claims, _ := rep["claims"].(map[string]any)
	if claims["licenseId"] != "6f9619ff-8b86-d011-b42d-00cf4fc964ff" {
		t.Fatalf("licenseId not normalized: %v", claims["licenseId"])
	}

	// Существующий файл без --force → exit 1.
	code, _, _ = runCLI(t, []string{
		"issue",
		"--private", priv,
		"--mode", "host", "--source", "machine-id", "--fingerprint", fp,
		"--serial", "LIC-AAAA-BBBB-CCCC",
		"--license-id", "6f9619ff-8b86-d011-b42d-00cf4fc964ff",
		"--customer", "Тест", "--days", "365", "--unlimited-namespaces",
		"--out", out,
	}, "")
	if code != 1 {
		t.Fatalf("overwrite without --force: code=%d", code)
	}
}

func TestIssueFromRequestAndReissue(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "v.pem")
	pub := filepath.Join(dir, "v.pub")
	runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")

	fp := "sha256:" + strings.Repeat("ef", 32)
	req := license.LicenseRequest{
		V: 1, Product: "lowcode", Mode: "container", Source: "pod-uid",
		Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z",
	}
	enc, _ := license.EncodeLicenseRequest(req)
	reqPath := filepath.Join(dir, "req.lreq")
	if err := os.WriteFile(reqPath, []byte(enc), 0o644); err != nil {
		t.Fatal(err)
	}

	out1 := filepath.Join(dir, "first.lic")
	code, _, se := runCLI(t, []string{
		"issue",
		"--private", priv,
		"--request", "@" + reqPath,
		"--customer", "ООО Реquest",
		"--days", "30",
		"--unlimited-namespaces",
		"--out", out1,
	}, "")
	if code != 0 {
		t.Fatalf("issue --request: code=%d stderr=%s", code, se)
	}

	code, so, _ := runCLI(t, []string{"inspect", "--in", out1, "--pubkey", pub}, "")
	if code != 0 {
		t.Fatalf("inspect first: %d", code)
	}
	var rep map[string]any
	json.Unmarshal([]byte(so), &rep)
	c1, _ := rep["claims"].(map[string]any)
	if c1["revision"] != float64(1) {
		t.Fatalf("revision: %v", c1["revision"])
	}

	// Перевыпуск --previous: revision 2, тот же licenseId/serial.
	out2 := filepath.Join(dir, "second.lic")
	prevTok := strings.TrimSpace(string(mustRead(t, out1)))
	code, _, se = runCLI(t, []string{
		"issue",
		"--private", priv,
		"--previous", prevTok,
		"--days", "60",
		"--out", out2,
	}, "")
	if code != 0 {
		t.Fatalf("reissue: code=%d stderr=%s", code, se)
	}
	code, so, _ = runCLI(t, []string{"inspect", "--in", out2, "--pubkey", pub}, "")
	json.Unmarshal([]byte(so), &rep)
	c2, _ := rep["claims"].(map[string]any)
	if c2["revision"] != float64(2) {
		t.Fatalf("reissue revision: %v", c2["revision"])
	}
	if c2["licenseId"] != c1["licenseId"] || c2["serial"] != c1["serial"] {
		t.Fatalf("reissue must keep licenseId/serial: %v vs %v", c2, c1)
	}

	// Откат revision: явный --revision 1 с previous rev 2 → exit 1.
	code, _, _ = runCLI(t, []string{
		"issue",
		"--private", priv,
		"--previous", strings.TrimSpace(string(mustRead(t, out2))),
		"--revision", "1",
		"--days", "60",
		"--out", filepath.Join(dir, "third.lic"),
	}, "")
	if code != 1 {
		t.Fatalf("rollback revision must fail: code=%d", code)
	}
}

func TestInspectWithoutPubkey(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "v.pem")
	pub := filepath.Join(dir, "v.pub")
	runCLI(t, []string{"keygen", "--private", priv, "--public", pub}, "")

	fp := "sha256:" + strings.Repeat("ab", 32)
	out := filepath.Join(dir, "t.lic")
	runCLI(t, []string{
		"issue", "--private", priv,
		"--mode", "host", "--source", "machine-id", "--fingerprint", fp,
		"--serial", "LIC-AAAA-BBBB-CCCC",
		"--license-id", "6f9619ff-8b86-d011-b42d-00cf4fc964ff",
		"--customer", "c", "--days", "10", "--unlimited-namespaces",
		"--out", out,
	}, "")

	code, so, _ := runCLI(t, []string{"inspect", "--in", out}, "")
	if code != 0 {
		t.Fatalf("inspect: %d", code)
	}
	var rep map[string]any
	json.Unmarshal([]byte(so), &rep)
	if rep["verified"] != false || rep["signatureChecked"] != false || rep["schemaValid"] != true {
		t.Fatalf("inspect without pubkey: %v", rep)
	}
	if strings.Contains(so, "LIC1.") {
		t.Fatal("inspect leaks raw token")
	}

	// Чужой pubkey → verified=false, exit 1.
	dir2 := t.TempDir()
	priv2 := filepath.Join(dir2, "v2.pem")
	pub2 := filepath.Join(dir2, "v2.pub")
	runCLI(t, []string{"keygen", "--private", priv2, "--public", pub2}, "")
	code, _, _ = runCLI(t, []string{"inspect", "--in", out, "--pubkey", pub2}, "")
	if code != 1 {
		t.Fatalf("wrong pubkey: code=%d", code)
	}
}

func TestMainSmokeBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	bin := filepath.Join(t.TempDir(), "license-tool")
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(goBin, "build", "-o", bin, ".")
	cmd.Dir = "."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("binary not built: %v", err)
	}

	// Реальный бинарь стартует и возвращает код 2 на пустые аргументы.
	cmd = exec.Command(bin)
	out, _ = cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 2 {
		t.Fatalf("binary exit code: %d out=%s", cmd.ProcessState.ExitCode(), out)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

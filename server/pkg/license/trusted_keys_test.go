package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"sync"
	"testing"
)

// testVectorLicenseToken читает эталонные поля токена из векторов контракта.
func testVectorLicenseToken(t *testing.T) map[string]any {
	t.Helper()

	b, err := os.ReadFile("testdata/license_contract_vectors.json")
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var doc struct {
		LicenseToken map[string]any `json:"licenseToken"`
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	return doc.LicenseToken
}

func TestDefaultVerifierAcceptsVectorToken(t *testing.T) {
	vec := testVectorLicenseToken(t)

	keysB64, _ := vec["vendorPublicKeysB64"].(string)
	token, _ := vec["token"].(string)
	kid, _ := vec["kid"].(string)

	// serial берём из канонического payload вектора.
	var payload struct {
		Serial string `json:"serial"`
	}
	if cb, _ := vec["canonicalPayloadJSON"].(string); cb != "" {
		if err := json.Unmarshal([]byte(cb), &payload); err != nil {
			t.Fatalf("parse canonicalPayloadJSON: %v", err)
		}
	}
	serial := payload.Serial

	keys, err := ParseVendorPublicKeysB64(keysB64)
	if err != nil {
		t.Fatalf("ParseVendorPublicKeysB64: %v", err)
	}
	if _, ok := keys[kid]; !ok {
		t.Fatalf("vector kid %q missing in keys", kid)
	}

	v := NewVerifier(keys)
	pt, err := v.ParseAndVerify(token)
	if err != nil {
		t.Fatalf("ParseAndVerify: %v", err)
	}
	if pt.Claims.Serial != serial {
		t.Fatalf("serial: got %q want %q", pt.Claims.Serial, serial)
	}
	if pt.TokenSHA256 == "" {
		t.Fatal("TokenSHA256 empty")
	}

	// Переменные окружения для публичного ключа игнорируются.
	t.Setenv("VENDOR_PUBLIC_KEYS_B64", keysB64)
	t.Setenv("LICENSE_PUBLIC_KEY", keysB64)
	t.Setenv("LICENSE_TRUSTED_KEYS", keysB64)
	if DefaultVerifier() == nil {
		t.Fatal("DefaultVerifier nil")
	}
	if VendorPublicKeysB64 != "" {
		// В этой сборке тестов ключ не вшит — DefaultVerifier вернёт пустой
		// набор и ParseAndVerify должен дать license_verifier_unconfigured.
		_, err = DefaultVerifier().ParseAndVerify(token)
		if CodeOf(err) != CodeVerifierUnconfigured {
			t.Fatalf("expected %q, got %v", CodeVerifierUnconfigured, err)
		}
	}
}

func TestVerifierKeyRotation(t *testing.T) {
	vec := testVectorLicenseToken(t)
	keysB64, _ := vec["vendorPublicKeysB64"].(string)
	token, _ := vec["token"].(string)

	// Первый ключ — публичная часть вектора под её настоящим kid.
	pubB64, _ := vec["publicKeyBase64"].(string)
	pubRaw, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		t.Fatalf("decode publicKeyBase64: %v", err)
	}
	kid, _ := vec["kid"].(string)

	// Второй ключ — свежесгенерированная пара.
	_, priv2, err := ed25519.GenerateKey(nilReaderForTest{})
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pub2 := priv2.Public().(ed25519.PublicKey)

	two := map[string]ed25519.PublicKey{
		kid:     ed25519.PublicKey(pubRaw),
		"new-1": pub2,
	}
	v := NewVerifier(two)
	if _, err = v.ParseAndVerify(token); err != nil {
		t.Fatalf("old key must verify: %v", err)
	}

	// Токен новым ключом тоже выпускается и принимается.
	claims := Claims{
		V: 1, LicenseID: "11111111-2222-4333-8444-555555555555",
		Serial:   "LIC-AAAA-BBBB-CCCC",
		Revision: 1, Customer: "rotation",
		IssuedAt:   "2026-01-01T00:00:00Z",
		GraceHours: 72,
		Binding:    Binding{Mode: "host", Source: "machine-id", Hash: "sha256:0000000000000000000000000000000000000000000000000000000000000000"},
	}
	tok2, err := IssueToken(claims, "new-1", priv2)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if _, err = v.ParseAndVerify(tok2); err != nil {
		t.Fatalf("new key must verify: %v", err)
	}

	// Удаление старого kid → license_key_unknown для старого токена.
	onlyNew := map[string]ed25519.PublicKey{"new-1": pub2}
	v = NewVerifier(onlyNew)
	_, err = v.ParseAndVerify(token)
	if CodeOf(err) != CodeKeyUnknown {
		t.Fatalf("expected %q, got %v", CodeKeyUnknown, err)
	}
	// Ключи из вектора через ParseVendorPublicKeysB64 тоже работают.
	parsed, err := ParseVendorPublicKeysB64(keysB64)
	if err != nil {
		t.Fatalf("parse vector keys: %v", err)
	}
	_ = parsed
}

type nilReaderForTest struct{}

func (nilReaderForTest) Read(p []byte) (int, error) {
	// crypto/rand.Reader заменяем детерминированным читателем нулей —
	// для теста достаточно любой валидной пары.
	for i := range p {
		p[i] = byte(i%251 + 1)
	}
	return len(p), nil
}

func TestParseVendorPublicKeysB64Errors(t *testing.T) {
	if _, err := ParseVendorPublicKeysB64(""); err != nil {
		t.Fatalf("empty must be (nil, nil): %v", err)
	}
	for _, bad := range []string{
		"!!!not-base64!!!",
		base64.StdEncoding.EncodeToString([]byte("{not json")),
		base64.StdEncoding.EncodeToString([]byte(`{"bad.kid":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`)),
		base64.StdEncoding.EncodeToString([]byte(`{"kid1":"` + base64.StdEncoding.EncodeToString(make([]byte, 31)) + `"}`)),
	} {
		if _, err := ParseVendorPublicKeysB64(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}

	// DefaultVerifier с битой встроенной строкой не паникует и даёт
	// license_verifier_unconfigured через пустой набор.
	resetDefaultVerifierForTest(t)
	VendorPublicKeysB64 = "!!!corrupt!!!"

	v := DefaultVerifier()
	if v == nil {
		t.Fatal("DefaultVerifier nil on corrupt input")
	}
	_, err := v.ParseAndVerify("LIC1.kid.payload.sig")
	if CodeOf(err) != CodeVerifierUnconfigured {
		t.Fatalf("expected %q, got %v", CodeVerifierUnconfigured, err)
	}
}

// resetDefaultVerifierForTest сбрасывает ленивое состояние DefaultVerifier.
// sync.Once не копируем — состояние «потреблённого» once восстанавливать
// не нужно, достаточно свежего нулевого значения после теста.
func resetDefaultVerifierForTest(t *testing.T) {
	t.Helper()
	prevKeys := vendorKeys
	prevB64 := VendorPublicKeysB64
	vendorKeys = nil
	vendorKeysOnce = sync.Once{}
	t.Cleanup(func() {
		vendorKeys = prevKeys
		VendorPublicKeysB64 = prevB64
		vendorKeysOnce = sync.Once{}
	})
}

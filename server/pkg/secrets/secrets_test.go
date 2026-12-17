package secrets

import (
	"encoding/base64"
	"strings"
	"testing"
)

func testKey(t *testing.T, b byte) string {
	t.Helper()
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	return base64.StdEncoding.EncodeToString(k)
}

func TestEncryptDecryptRoundtrip(t *testing.T) {
	if err := SetKeysForTest([]string{testKey(t, 1)}); err != nil {
		t.Fatal(err)
	}
	defer SetKeysForTest(nil)

	enc, err := Encrypt(42, "super-secret-password")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "enc1.") {
		t.Fatalf("format: %s", enc)
	}
	if enc == "super-secret-password" {
		t.Fatal("plaintext leak")
	}
	dec, err := Decrypt(42, enc)
	if err != nil {
		t.Fatal(err)
	}
	if dec != "super-secret-password" {
		t.Fatalf("got %q", dec)
	}
	// Другой namespace (AAD) не расшифровывает.
	if _, err := Decrypt(43, enc); err == nil {
		t.Fatal("AAD mismatch must fail")
	}
	// Пустое остаётся пустым.
	if got, _ := Encrypt(42, ""); got != "" {
		t.Fatalf("empty: %q", got)
	}
}

func TestLlmServerAADBinding(t *testing.T) {
	if err := SetKeysForTest([]string{testKey(t, 3)}); err != nil {
		t.Fatal(err)
	}
	defer SetKeysForTest(nil)

	enc, err := EncryptLlmServer(11, "sk-ollama-token")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecryptLlmServer(11, enc); err != nil || got != "sk-ollama-token" {
		t.Fatalf("roundtrip = %q, %v", got, err)
	}
	if _, err := DecryptLlmServer(12, enc); err == nil {
		t.Fatal("ciphertext must not decrypt for another server ID")
	}
	if _, err := DecryptVault(11, enc); err == nil {
		t.Fatal("ciphertext must not decrypt in vault scope")
	}
	if _, err := EncryptLlmServer(11, ""); err != nil {
		t.Fatal(err)
	}
}

func TestRotationOldKeyDecrypts(t *testing.T) {
	oldK := testKey(t, 7)
	if err := SetKeysForTest([]string{oldK}); err != nil {
		t.Fatal(err)
	}
	enc, err := Encrypt(7, "secret")
	if err != nil {
		t.Fatal(err)
	}
	// Ротация: новый ключ первым, старый — для расшифровки.
	if err := SetKeysForTest([]string{testKey(t, 9), oldK}); err != nil {
		t.Fatal(err)
	}
	dec, err := Decrypt(7, enc)
	if err != nil {
		t.Fatal(err)
	}
	if dec != "secret" {
		t.Fatalf("got %q", dec)
	}
	// Новые значения шифруются новым ключом и читаются им же.
	enc2, err := Encrypt(7, "secret2")
	if err != nil {
		t.Fatal(err)
	}
	if enc2 == enc {
		t.Fatal("nonce must differ")
	}
	if dec, err := Decrypt(7, enc2); err != nil || dec != "secret2" {
		t.Fatalf("rotate encrypt: %v %q", err, dec)
	}
	defer SetKeysForTest(nil)
}

func TestNoKeys(t *testing.T) {
	SetKeysForTest(nil)
	if _, err := Encrypt(1, "x"); err == nil {
		t.Fatal("expected error without keys")
	}
	if _, err := Decrypt(1, "enc1.0.abc.def"); err == nil {
		t.Fatal("expected error without keys")
	}
	// Нешифрованное — честный ErrNotEncrypted, а не падение по ключам.
	if _, err := Decrypt(1, "plain"); err != ErrNotEncrypted {
		t.Fatalf("want ErrNotEncrypted, got %v", err)
	}
}

func TestMaskSentinel(t *testing.T) {
	if Mask == "" || IsEncrypted(Mask) {
		t.Fatal("mask constant")
	}
}

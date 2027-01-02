package license

// Доверенные публичные ключи вендора (contracts/license-token.md §4.6):
// вшиваются в бинарник при сборке через -ldflags -X
// github.com/madnikulin50/lowcode/server/pkg/license.VendorPublicKeysB64=...
// Переопределение публичного ключа переменной окружения в production
// запрещено и читаться не должно.

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log"
	"regexp"
	"sync"
)

// VendorPublicKeysB64 — base64(JSON map kid → base64(32-byte public key)).
// Значение подставляется на этапе сборки серверного бинарника.
var VendorPublicKeysB64 = ""

var (
	vendorKeysOnce sync.Once
	vendorKeys     *Verifier

	b64MapRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ParseVendorPublicKeysB64 разбирает строку в набор ключей (чистая функция
// для тестов). Пустая строка → (nil, nil): пустой набор, интерпретация
// license_verifier_unconfigured — на стороне Verifier.ParseAndVerify.
func ParseVendorPublicKeysB64(raw string) (map[string]ed25519.PublicKey, error) {
	if raw == "" {
		return nil, nil
	}

	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}

	var m map[string]string
	if err = json.Unmarshal(decoded, &m); err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, &CodeError{Code: CodeSchemaInvalid, Message: "empty vendor key set"}
	}

	out := make(map[string]ed25519.PublicKey, len(m))
	for kid, keyB64 := range m {
		if !b64MapRe.MatchString(kid) {
			return nil, &CodeError{Code: CodeSchemaInvalid, Message: "invalid kid in vendor keys"}
		}
		kb, err := base64.StdEncoding.DecodeString(keyB64)
		if err != nil || len(kb) != ed25519.PublicKeySize {
			return nil, &CodeError{Code: CodeSchemaInvalid, Message: "invalid vendor public key"}
		}
		out[kid] = ed25519.PublicKey(kb)
	}

	return out, nil
}

// DefaultVerifier лениво (ровно один раз) разбирает VendorPublicKeysB64.
// При ошибке разбора логирует vendor_public_keys_build_config_invalid и
// возвращает verifier с пустым набором (license_verifier_unconfigured);
// процесс не падает.
func DefaultVerifier() *Verifier {
	vendorKeysOnce.Do(func() {
		keys, err := ParseVendorPublicKeysB64(VendorPublicKeysB64)
		if err != nil {
			log.Printf("vendor_public_keys_build_config_invalid: %v", err)
			vendorKeys = NewVerifier(nil)
			return
		}
		vendorKeys = NewVerifier(keys)
	})
	return vendorKeys
}

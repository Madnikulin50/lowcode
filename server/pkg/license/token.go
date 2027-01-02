package license

// Формат подписанного токена LIC1 и кода запроса LICREQ1
// (contracts/license-token.md §1, §3). Подпись Ed25519, base64url без padding.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	tokenPrefix      = "LIC1"
	maxTokenLen      = 32768
	maxPayloadBytes  = 16384
	requestPrefix    = "LICREQ1"
	maxRequestLen    = 8192
	signatureByteLen = ed25519.SignatureSize
)

var kidRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type (
	// Verifier — неизменяемый набор доверенных публичных ключей вендора.
	Verifier struct {
		keys map[string]ed25519.PublicKey
	}

	// ParsedToken — результат успешной проверки подписи и схемы токена.
	ParsedToken struct {
		Claims          Claims
		NormalizedToken string
		TokenSHA256     string
	}

	// LicenseRequest — код запроса лицензии LICREQ1 (публичный хеш отпечатка,
	// без сырого идентификатора железа; не подписывается).
	LicenseRequest struct {
		V           int    `json:"v"`
		Product     string `json:"product"`
		Mode        string `json:"mode"`
		Source      string `json:"source"`
		Fingerprint string `json:"fingerprint"`
		GeneratedAt string `json:"generatedAt"`
		WarningCode string `json:"warningCode,omitempty"`
	}
)

// NewVerifier создаёт Verifier с глубокой копией набора ключей.
func NewVerifier(keys map[string]ed25519.PublicKey) *Verifier {
	cp := make(map[string]ed25519.PublicKey, len(keys))
	for k, v := range keys {
		cp[k] = v
	}
	return &Verifier{keys: cp}
}

func normalizeTokenString(raw string) string {
	return strings.Join(strings.Fields(raw), "")
}

// ParseAndVerify проверяет подпись и схему токена. Не зависит от текущего
// времени и локального отпечатка (contracts/license-token.md §1.2, шаги 1–8).
func (v *Verifier) ParseAndVerify(raw string) (*ParsedToken, error) {
	normalized := normalizeTokenString(raw)
	if normalized == "" || len(normalized) > maxTokenLen {
		return nil, schemaErr("token", "invalid token length")
	}

	parts := strings.Split(normalized, ".")
	if len(parts) != 4 || parts[0] != tokenPrefix || !kidRe.MatchString(parts[1]) {
		return nil, schemaErr("token", "invalid token format")
	}

	// Шаг 2: пустой набор ключей — до проверки kid токена.
	if len(v.keys) == 0 {
		return nil, &CodeError{
			Code:    CodeVerifierUnconfigured,
			Message: "no trusted vendor public keys configured",
		}
	}

	pub, ok := v.keys[parts[1]]
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, &CodeError{
			Code:    CodeKeyUnknown,
			Message: "unknown signing key id",
		}
	}

	sig, err := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if err != nil || len(sig) != signatureByteLen {
		return nil, &CodeError{
			Code:    CodeSignatureInvalid,
			Message: "invalid signature encoding or length",
		}
	}

	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]+"."+parts[2]), sig) {
		return nil, &CodeError{
			Code:    CodeSignatureInvalid,
			Message: "signature verification failed",
		}
	}

	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(payload) == 0 || len(payload) > maxPayloadBytes {
		return nil, schemaErr("payload", "invalid payload encoding or length")
	}

	claims, err := decodeClaimsStrict(payload)
	if err != nil {
		return nil, err
	}

	if err = claims.Validate(); err != nil {
		return nil, err
	}

	sum := sha256.Sum256([]byte(normalized))

	return &ParsedToken{
		Claims:          claims,
		NormalizedToken: normalized,
		TokenSHA256:     hex.EncodeToString(sum[:]),
	}, nil
}

// IssueToken подписывает claims закрытым ключом вендора (contracts/license-token.md §1.1).
func IssueToken(claims Claims, kid string, priv ed25519.PrivateKey) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", &CodeError{
			Code:    CodeSchemaInvalid,
			Message: "invalid private key length",
		}
	}
	if !kidRe.MatchString(kid) {
		return "", schemaErr("kid", "invalid key id")
	}
	if err := claims.Validate(); err != nil {
		return "", err
	}

	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)
	sig := ed25519.Sign(priv, []byte(tokenPrefix+"."+kid+"."+payloadB64))

	return tokenPrefix + "." + kid + "." + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// EncodeLicenseRequest кодирует код запроса LICREQ1.
func EncodeLicenseRequest(r LicenseRequest) (string, error) {
	if r.V != 1 {
		return "", schemaErr("v", "unsupported request version")
	}
	if r.Product != "lowcode" {
		return "", schemaErr("product", "invalid product")
	}
	if !validBindingPairs[r.Mode][r.Source] {
		return "", schemaErr("source", "invalid mode/source pair")
	}
	if !hashRe.MatchString(r.Fingerprint) {
		return "", schemaErr("fingerprint", "invalid fingerprint")
	}
	if _, err := time.Parse(time.RFC3339, r.GeneratedAt); err != nil {
		return "", schemaErr("generatedAt", "invalid RFC3339 timestamp")
	}
	if r.WarningCode != "" && r.WarningCode != "machine_id_not_host_mounted" {
		return "", schemaErr("warningCode", "invalid warning code")
	}

	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}

	return requestPrefix + "." + base64.RawURLEncoding.EncodeToString(b), nil
}

// ParseLicenseRequest разбирает и валидирует код запроса LICREQ1.
func ParseLicenseRequest(raw string) (*LicenseRequest, error) {
	normalized := normalizeTokenString(raw)
	if normalized == "" || len(normalized) > maxRequestLen {
		return nil, schemaErr("request", "invalid request length")
	}

	if !strings.HasPrefix(normalized, requestPrefix+".") {
		return nil, schemaErr("request", "invalid request prefix")
	}

	payload, err := base64.RawURLEncoding.Strict().DecodeString(normalized[len(requestPrefix)+1:])
	if err != nil {
		return nil, schemaErr("request", "invalid request encoding")
	}

	rawMap := map[string]json.RawMessage{}
	if err = json.Unmarshal(payload, &rawMap); err != nil {
		return nil, schemaErr("request", "invalid JSON object")
	}
	for _, k := range []string{"v", "product", "mode", "source", "fingerprint", "generatedAt"} {
		if _, ok := rawMap[k]; !ok {
			return nil, schemaErr(k, "missing mandatory field")
		}
	}

	var out LicenseRequest
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&out); err != nil {
		return nil, schemaErr("request", "invalid request JSON")
	}
	var trailing any
	if err = dec.Decode(&trailing); err != io.EOF {
		return nil, schemaErr("request", "trailing data after JSON value")
	}

	if out.V != 1 {
		return nil, schemaErr("v", "unsupported request version")
	}
	if out.Product != "lowcode" {
		return nil, schemaErr("product", "invalid product")
	}
	if !validBindingPairs[out.Mode][out.Source] {
		return nil, schemaErr("source", "invalid mode/source pair")
	}
	if !hashRe.MatchString(out.Fingerprint) {
		return nil, schemaErr("fingerprint", "invalid fingerprint")
	}
	gt, err := time.Parse(time.RFC3339, out.GeneratedAt)
	if err != nil {
		return nil, schemaErr("generatedAt", "invalid RFC3339 timestamp")
	}
	out.GeneratedAt = gt.UTC().Format(time.RFC3339)
	if out.WarningCode != "" && out.WarningCode != "machine_id_not_host_mounted" {
		return nil, schemaErr("warningCode", "invalid warning code")
	}

	return &out, nil
}

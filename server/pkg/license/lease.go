package license

// Разрешения вызова агентов (permit, LICLEASE1) — криптография и схема
// (contracts/agent-permit.md §1–3, §5.1, data-model.md §9.1). HMAC-SHA256,
// производный ключ из AGENT_SHARED_SECRET/LICENSE_LEASE_SECRET, без внешних
// зависимостей.

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	// HeaderLicenseLease — заголовок передачи permit агенту.
	HeaderLicenseLease = "X-License-Lease"

	// MaxBodyHashBytes — предел буферизации тела при проверке SHA-256;
	// больше (или неизвестная длина) — потоковый режим ST.
	MaxBodyHashBytes = 8 << 20

	leaseTokenPrefix      = "LICLEASE1"
	leaseKDFContext       = "lowcode-license-lease:v1"
	maxLeaseTokenLen      = 4096
	maxLeasePayloadB64Len = 4096
	defaultLeaseTTL       = 120 * time.Second
	maxLeaseTTL           = 600 * time.Second
)

// LeaseClaims — claims permit (порядок полей фиксирован для канонического
// JSON векторов, contracts/agent-permit.md §2.1).
type LeaseClaims struct {
	V   int    `json:"v"`
	H   string `json:"h"`
	M   string `json:"m"`
	P   string `json:"p"`
	NS  string `json:"ns"`
	BH  string `json:"bh"`
	ST  bool   `json:"st"`
	IAT int64  `json:"iat"`
	EXP int64  `json:"exp"`
	JTI string `json:"jti"`
}

var (
	leaseHandleRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	leaseMethodRe  = regexp.MustCompile(`^[A-Z][A-Z0-9-]{0,15}$`)
	leaseB64Re     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	leaseNSRe      = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	leaseBHRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	leaseJTIRe     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	leasePathBadRe = regexp.MustCompile(`[?#]`)
)

// DeriveLeaseKey — HMAC-SHA256(key=UTF8(secret), msg=UTF8(context)).
func DeriveLeaseKey(secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(leaseKDFContext))
	return mac.Sum(nil)
}

// IsStreamBody — детерминированный предикат потокового режима по фактическому
// ContentLength: неизвестная длина (<0) или строго больше лимита.
func IsStreamBody(contentLength int64) bool {
	return contentLength < 0 || contentLength > MaxBodyHashBytes
}

func isStream(contentLength int64) bool { return IsStreamBody(contentLength) }

func leaseErr(msg string) *CodeError {
	return &CodeError{Code: CodeLeaseInvalid, Message: msg}
}

// validateLeaseClaims — полная схема таблицы §2.1.
func validateLeaseClaims(c LeaseClaims) error {
	if c.V != 1 {
		return leaseErr("invalid permit version")
	}
	if !leaseHandleRe.MatchString(c.H) {
		return leaseErr("invalid permit handle")
	}
	if !leaseMethodRe.MatchString(c.M) {
		return leaseErr("invalid permit method")
	}
	if c.P == "" || len(c.P) > 2048 || !strings.HasPrefix(c.P, "/") || leasePathBadRe.MatchString(c.P) {
		return leaseErr("invalid permit path")
	}
	if c.NS != "" {
		if !leaseNSRe.MatchString(c.NS) || c.NS == "0" || !canonicalUintString(c.NS) {
			return leaseErr("invalid permit namespace")
		}
	}
	if c.ST {
		if c.BH != "" {
			return leaseErr("stream permit must not carry body hash")
		}
	} else {
		if !leaseBHRe.MatchString(c.BH) {
			return leaseErr("invalid permit body hash")
		}
	}
	if c.IAT <= 0 {
		return leaseErr("invalid permit iat")
	}
	if c.EXP <= c.IAT || c.EXP-c.IAT > int64(maxLeaseTTL.Seconds()) {
		return leaseErr("invalid permit expiry")
	}
	if !leaseJTIRe.MatchString(c.JTI) {
		return leaseErr("invalid permit jti")
	}
	return nil
}

// canonicalUintString — строка равна каноническому десятичному uint64 без
// ведущих нулей.
func canonicalUintString(s string) bool {
	n, err := parseUintStrict(s)
	if err != nil {
		return false
	}
	return n > 0
}

func parseUintStrict(s string) (uint64, error) {
	var n uint64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, leaseErr("not a number")
		}
		n = n*10 + uint64(r-'0')
	}
	return n, nil
}

// IssueLease подписывает claims производным ключом (формат §2).
func IssueLease(derivedKey []byte, claims LeaseClaims) (string, error) {
	if len(derivedKey) != 32 {
		return "", leaseErr("invalid lease key length")
	}
	if err := validateLeaseClaims(claims); err != nil {
		// Выпуск невалидного permit запрещён: схемные нарушения маппятся в
		// license_schema_invalid (verify-сторона маппит их в license_lease_invalid).
		return "", &CodeError{Code: CodeSchemaInvalid, Message: err.Error()}
	}

	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)

	mac := hmac.New(sha256.New, derivedKey)
	mac.Write([]byte(leaseTokenPrefix + "." + payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return leaseTokenPrefix + "." + payloadB64 + "." + macB64, nil
}

// VerifyLeaseToken проверяет формат и подпись permit (без временной проверки —
// время проверяет middleware на стороне агента по конкретному now).
func VerifyLeaseToken(derivedKey []byte, token string) (*LeaseClaims, error) {
	if len(derivedKey) != 32 {
		return nil, leaseErr("invalid lease key length")
	}
	if token == "" || len(token) > maxLeaseTokenLen {
		return nil, leaseErr("invalid permit length")
	}
	for _, r := range token {
		if unicode.IsSpace(r) {
			return nil, leaseErr("permit must not contain whitespace")
		}
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != leaseTokenPrefix {
		return nil, leaseErr("invalid permit format")
	}
	if !leaseB64Re.MatchString(parts[1]) || len(parts[1]) > maxLeasePayloadB64Len || !leaseB64Re.MatchString(parts[2]) {
		return nil, leaseErr("invalid permit encoding")
	}

	mac := hmac.New(sha256.New, derivedKey)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := mac.Sum(nil)

	got, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || !hmac.Equal(expected, got) {
		return nil, leaseErr("permit signature mismatch")
	}

	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return nil, leaseErr("invalid permit payload")
	}

	var claims LeaseClaims
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&claims); err != nil {
		return nil, leaseErr("invalid permit payload JSON")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, leaseErr("trailing data after permit payload")
	}

	if err := validateLeaseClaims(claims); err != nil {
		return nil, err
	}

	return &claims, nil
}

// NewPlatformLeaseClaims формирует claims выпуска платформы (§5.1).
func NewPlatformLeaseClaims(handle, method, escapedPath, ns string, contentLength int64, body []byte, now time.Time, ttl time.Duration) (LeaseClaims, error) {
	if ttl <= 0 || ttl > maxLeaseTTL {
		ttl = defaultLeaseTTL
	}
	if escapedPath == "" {
		escapedPath = "/"
	}

	var bh string
	st := isStream(contentLength)
	if !st {
		sum := sha256.Sum256(body)
		bh = hex.EncodeToString(sum[:])
	}

	var jtiBytes [16]byte
	if _, err := rand.Read(jtiBytes[:]); err != nil {
		return LeaseClaims{}, err
	}

	iat := now.UTC().Unix()
	claims := LeaseClaims{
		V:   1,
		H:   strings.ToLower(strings.TrimSpace(handle)),
		M:   strings.ToUpper(method),
		P:   escapedPath,
		NS:  ns,
		BH:  bh,
		ST:  st,
		IAT: iat,
		EXP: iat + int64(ttl.Seconds()),
		JTI: hex.EncodeToString(jtiBytes[:]),
	}

	if err := validateLeaseClaims(claims); err != nil {
		return LeaseClaims{}, err
	}
	return claims, nil
}

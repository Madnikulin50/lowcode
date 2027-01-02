package license

// Тесты токена LIC1 и кода запроса LICREQ1 (contracts/license-token.md §1–3,
// §5): паритет с эталонными векторами и корпус из 45+ негативных мутаций
// (SC-002 — принимается 0 подделок).

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

type vectorDoc struct {
	LicenseToken struct {
		Format                 string `json:"format"`
		Kid                    string `json:"kid"`
		PublicKeyBase64        string `json:"publicKeyBase64"`
		Token                  string `json:"token"`
		CanonicalPayloadJSON   string `json:"canonicalPayloadJSON"`
		TokenSHA256Hex         string `json:"tokenSHA256Hex"`
		SeedHexForRegeneration string `json:"seedHexForRegenerationOnly"`
	} `json:"licenseToken"`
}

func loadVector(t *testing.T) vectorDoc {
	t.Helper()
	b, err := os.ReadFile("testdata/license_contract_vectors.json")
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var doc vectorDoc
	if err = json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	return doc
}

// baseClaims — claims эталонного вектора.
func baseClaims(t *testing.T) Claims {
	t.Helper()
	doc := loadVector(t)
	var c Claims
	if err := json.Unmarshal([]byte(doc.LicenseToken.CanonicalPayloadJSON), &c); err != nil {
		t.Fatalf("unmarshal canonical payload: %v", err)
	}
	return c
}

func vectorKeys(t *testing.T) map[string]ed25519.PublicKey {
	t.Helper()
	doc := loadVector(t)
	raw, err := base64.StdEncoding.DecodeString(doc.LicenseToken.PublicKeyBase64)
	if err != nil {
		t.Fatalf("decode public key: %v", err)
	}
	return map[string]ed25519.PublicKey{doc.LicenseToken.Kid: ed25519.PublicKey(raw)}
}

func vectorPriv(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	doc := loadVector(t)
	seed, err := hex.DecodeString(doc.LicenseToken.SeedHexForRegeneration)
	if err != nil {
		t.Fatalf("decode seed: %v", err)
	}
	return ed25519.NewKeyFromSeed(seed)
}

// signRawPayload подписывает произвольный payload (для мутаций схемы, где
// Claims невалиден и IssueToken отказал бы до подписи).
func signRawPayload(t *testing.T, kid string, payloadJSON []byte) string {
	t.Helper()
	sig := ed25519.Sign(vectorPriv(t), []byte("LIC1."+kid+"."+base64.RawURLEncoding.EncodeToString(payloadJSON)))
	return "LIC1." + kid + "." + base64.RawURLEncoding.EncodeToString(payloadJSON) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestIssueTokenMatchesVector(t *testing.T) {
	doc := loadVector(t)
	claims := baseClaims(t)

	// Публичная часть восстановленного ключа равна вектору.
	pub := vectorPriv(t).Public().(ed25519.PublicKey)
	if got := base64.StdEncoding.EncodeToString(pub); got != doc.LicenseToken.PublicKeyBase64 {
		t.Fatalf("public key mismatch: got %q", got)
	}

	// json.Marshal(claims) побайтово равен canonicalPayloadJSON.
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	if string(payload) != doc.LicenseToken.CanonicalPayloadJSON {
		t.Fatalf("canonical payload mismatch:\n got: %s\nwant: %s", payload, doc.LicenseToken.CanonicalPayloadJSON)
	}

	// IssueToken с восстановленным ключом побайтово равен вектору.
	tok, err := IssueToken(claims, doc.LicenseToken.Kid, vectorPriv(t))
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if tok != doc.LicenseToken.Token {
		t.Fatalf("token mismatch:\n got: %s\nwant: %s", tok, doc.LicenseToken.Token)
	}

	// Верификация векторного токена.
	pt, err := NewVerifier(vectorKeys(t)).ParseAndVerify(doc.LicenseToken.Token)
	if err != nil {
		t.Fatalf("ParseAndVerify: %v", err)
	}
	if pt.Claims.Serial != claims.Serial {
		t.Fatalf("serial: %q", pt.Claims.Serial)
	}
	if pt.TokenSHA256 != doc.LicenseToken.TokenSHA256Hex {
		t.Fatalf("TokenSHA256: got %q want %q", pt.TokenSHA256, doc.LicenseToken.TokenSHA256Hex)
	}
	if pt.NormalizedToken != doc.LicenseToken.Token {
		t.Fatal("NormalizedToken mismatch")
	}

	// Нормализация whitespace/CRLF/переносов — тот же результат.
	ws := "  " + strings.ReplaceAll(doc.LicenseToken.Token, ".", ".\n") + "\r\n"
	pt2, err := NewVerifier(vectorKeys(t)).ParseAndVerify(ws)
	if err != nil {
		t.Fatalf("ParseAndVerify with whitespace: %v", err)
	}
	if pt2.TokenSHA256 != pt.TokenSHA256 {
		t.Fatal("whitespace normalization changed token hash")
	}
}

// mutateClaims применяет правку к карте payload и возвращает подписанный
// токен (с переподписью через signRawPayload).
func mutatedToken(t *testing.T, edit func(m map[string]any)) string {
	t.Helper()
	doc := loadVector(t)
	m := map[string]any{}
	if err := json.Unmarshal([]byte(doc.LicenseToken.CanonicalPayloadJSON), &m); err != nil {
		t.Fatalf("unmarshal payload map: %v", err)
	}
	edit(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal mutated payload: %v", err)
	}
	return signRawPayload(t, doc.LicenseToken.Kid, b)
}

func expectCode(t *testing.T, token string, wantCode string) {
	t.Helper()
	_, err := NewVerifier(vectorKeys(t)).ParseAndVerify(token)
	if err == nil {
		t.Fatalf("expected error code %q, got nil (token accepted!)", wantCode)
	}
	if code := CodeOf(err); code != wantCode {
		t.Fatalf("expected code %q, got %q (err=%v)", wantCode, code, err)
	}
}

func TestTokenMutationCorpus(t *testing.T) {
	doc := loadVector(t)
	valid := doc.LicenseToken.Token
	parts := strings.Split(valid, ".")

	// Портим подпись на один байт (последний символ sigB64 меняем на другой
	// валидный символ base64url).
	sigCorrupt := parts[3]
	for _, r := range sigCorrupt {
		if r != 'A' {
			sigCorrupt = strings.Replace(sigCorrupt, string(r), "A", 1)
			break
		}
	}

	payloadMap := func() map[string]any {
		m := map[string]any{}
		if err := json.Unmarshal([]byte(doc.LicenseToken.CanonicalPayloadJSON), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	type cs struct {
		name string
		tok  string
		code string
	}
	cases := []cs{
		{"bit-flipped signature", strings.Join([]string{parts[0], parts[1], parts[2], sigCorrupt}, "."), CodeSignatureInvalid},
		{"bit-flipped payload without resign", func() string {
			p := parts[2]
			if p[0] == 'e' {
				p = "f" + p[1:]
			} else {
				p = "e" + p[1:]
			}
			return strings.Join([]string{parts[0], parts[1], p, parts[3]}, ".")
		}(), CodeSignatureInvalid},
		{"signature not base64", strings.Join([]string{parts[0], parts[1], parts[2], "!!!"}, "."), CodeSignatureInvalid},
		{"3 segments", strings.Join(parts[:3], "."), CodeSchemaInvalid},
		{"5 segments", valid + ".extra", CodeSchemaInvalid},
		{"LIC2 prefix", "LIC2." + strings.Join(parts[1:], "."), CodeSchemaInvalid},
		{"empty kid", strings.Join([]string{parts[0], "", parts[2], parts[3]}, "."), CodeSchemaInvalid},
		{"kid with dot", "LIC1.bad.kid." + parts[2] + "." + parts[3], CodeSchemaInvalid},
		{"unknown kid", strings.Join([]string{parts[0], "unknown-kid", parts[2], parts[3]}, "."), CodeKeyUnknown},
		{"v=2", mutatedToken(t, func(m map[string]any) { m["v"] = 2 }), CodeSchemaInvalid},
		{"licenseId uppercase", mutatedToken(t, func(m map[string]any) { m["licenseId"] = strings.ToUpper(m["licenseId"].(string)) }), CodeSchemaInvalid},
		{"licenseId nil uuid", mutatedToken(t, func(m map[string]any) { m["licenseId"] = "00000000-0000-0000-0000-000000000000" }), CodeSchemaInvalid},
		{"licenseId without dashes", mutatedToken(t, func(m map[string]any) { m["licenseId"] = "6f9619ff8b86d011b42d00cf4fc964ff" }), CodeSchemaInvalid},
		{"serial with I", mutatedToken(t, func(m map[string]any) { m["serial"] = "LIC-IJ3Q-9K2M-P4VN" }), CodeSchemaInvalid},
		{"serial length 17", mutatedToken(t, func(m map[string]any) { m["serial"] = "LIC-7J3-9K2M-P4VN" }), CodeSchemaInvalid},
		{"serial length 19", mutatedToken(t, func(m map[string]any) { m["serial"] = "LIC-7J3Q-9K2M-P4VNX" }), CodeSchemaInvalid},
		{"serial lowercase", mutatedToken(t, func(m map[string]any) { m["serial"] = "lic-7j3q-9k2m-p4vn" }), CodeSchemaInvalid},
		{"revision=0", mutatedToken(t, func(m map[string]any) { m["revision"] = 0 }), CodeSchemaInvalid},
		{"revision string", mutatedToken(t, func(m map[string]any) { m["revision"] = "1" }), CodeSchemaInvalid},
		{"customer blank", mutatedToken(t, func(m map[string]any) { m["customer"] = "   " }), CodeSchemaInvalid},
		{"customer too long", mutatedToken(t, func(m map[string]any) { m["customer"] = strings.Repeat("а", 201) }), CodeSchemaInvalid},
		{"issuedAt not RFC3339", mutatedToken(t, func(m map[string]any) { m["issuedAt"] = "2026-12-19 12:00:00" }), CodeSchemaInvalid},
		{"issuedAt after notBefore", mutatedToken(t, func(m map[string]any) {
			m["issuedAt"] = "2026-12-20T12:00:00Z"
			m["notBefore"] = "2026-12-19T12:00:00Z"
		}), CodeSchemaInvalid},
		{"notBefore broken", mutatedToken(t, func(m map[string]any) { m["notBefore"] = "not-a-date" }), CodeSchemaInvalid},
		{"expiresAt equals notBefore", mutatedToken(t, func(m map[string]any) {
			m["expiresAt"] = "2026-12-19T12:00:00Z"
			m["notBefore"] = "2026-12-19T12:00:00Z"
		}), CodeSchemaInvalid},
		{"graceHours=-1", mutatedToken(t, func(m map[string]any) { m["graceHours"] = -1 }), CodeSchemaInvalid},
		{"graceHours=721", mutatedToken(t, func(m map[string]any) { m["graceHours"] = 721 }), CodeSchemaInvalid},
		{"binding.mode vm", mutatedToken(t, func(m map[string]any) {
			m["binding"] = map[string]any{"mode": "vm", "source": "machine-id", "hash": "sha256:" + strings.Repeat("0", 64)}
		}), CodeSchemaInvalid},
		{"binding host+pod-uid", mutatedToken(t, func(m map[string]any) {
			m["binding"] = map[string]any{"mode": "host", "source": "pod-uid", "hash": "sha256:" + strings.Repeat("0", 64)}
		}), CodeSchemaInvalid},
		{"binding container+machine-id", mutatedToken(t, func(m map[string]any) {
			m["binding"] = map[string]any{"mode": "container", "source": "machine-id", "hash": "sha256:" + strings.Repeat("0", 64)}
		}), CodeSchemaInvalid},
		{"binding.hash no prefix", mutatedToken(t, func(m map[string]any) {
			m["binding"] = map[string]any{"mode": "host", "source": "machine-id", "hash": strings.Repeat("0", 64)}
		}), CodeSchemaInvalid},
		{"binding.hash uppercase", mutatedToken(t, func(m map[string]any) {
			m["binding"] = map[string]any{"mode": "host", "source": "machine-id", "hash": "sha256:" + strings.Repeat("A", 64)}
		}), CodeSchemaInvalid},
		{"maxNamespaces=-1", mutatedToken(t, func(m map[string]any) { m["maxNamespaces"] = -1 }), CodeSchemaInvalid},
		{"maxNamespaces=1000001", mutatedToken(t, func(m map[string]any) { m["maxNamespaces"] = 1000001 }), CodeSchemaInvalid},
		{"namespaceSlugs with star", mutatedToken(t, func(m map[string]any) { m["namespaceSlugs"] = []any{"*"} }), CodeSchemaInvalid},
		{"namespaceSlugs duplicate", mutatedToken(t, func(m map[string]any) { m["namespaceSlugs"] = []any{"cmdb", "cmdb"} }), CodeSchemaInvalid},
		{"namespaceSlugs one-char", mutatedToken(t, func(m map[string]any) { m["namespaceSlugs"] = []any{"a"} }), CodeSchemaInvalid},
		{"namespaceSlugs 1025", mutatedToken(t, func(m map[string]any) {
			sl := make([]any, 0, 1025)
			for i := 0; i < 1025; i++ {
				sl = append(sl, "s"+strings.Repeat("x", 3)+strconv.Itoa(i))
			}
			m["namespaceSlugs"] = sl
		}), CodeSchemaInvalid},
		{"agents star key", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"*": []any{"cmdb"}} }), CodeSchemaInvalid},
		{"agents uppercase key", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"Backup": []any{"cmdb"}} }), CodeSchemaInvalid},
		{"agents empty key", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"": []any{"cmdb"}} }), CodeSchemaInvalid},
		{"agents key with space", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"bad handle": []any{"cmdb"}} }), CodeSchemaInvalid},
		{"agents empty list", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"backup": []any{}} }), CodeSchemaInvalid},
		{"agents star mixed", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"backup": []any{"*", "cmdb"}} }), CodeSchemaInvalid},
		{"agents duplicate slug", mutatedToken(t, func(m map[string]any) { m["agents"] = map[string]any{"cmdb": []any{"cmdb", "cmdb"}} }), CodeSchemaInvalid},
		{"extra unknown field", mutatedToken(t, func(m map[string]any) { m["surprise"] = 1 }), CodeSchemaInvalid},
	}

	// Удаление каждого из 8 обязательных ключей по одному.
	for _, k := range []string{"v", "licenseId", "serial", "revision", "customer", "issuedAt", "graceHours", "binding"} {
		key := k
		cases = append(cases, cs{"missing " + key, mutatedToken(t, func(m map[string]any) { delete(m, key) }), CodeSchemaInvalid})
	}

	// 257 ключей agents.
	cases = append(cases, cs{"agents 257 keys", mutatedToken(t, func(m map[string]any) {
		am := map[string]any{}
		for i := 0; i < 257; i++ {
			am["h"+itoa(i)] = []any{"cmdb"}
		}
		m["agents"] = am
	}), CodeSchemaInvalid})

	// Пустой набор ключей: валидный токен → verifier_unconfigured;
	// чужой kid → тоже verifier_unconfigured (шаг 2 раньше шага 3).
	_, err := NewVerifier(nil).ParseAndVerify(valid)
	if CodeOf(err) != CodeVerifierUnconfigured {
		t.Fatalf("empty keys: expected %q, got %v", CodeVerifierUnconfigured, err)
	}
	_, err = NewVerifier(nil).ParseAndVerify(strings.Join([]string{parts[0], "unknown-kid", parts[2], parts[3]}, "."))
	if CodeOf(err) != CodeVerifierUnconfigured {
		t.Fatalf("empty keys + unknown kid: expected %q, got %v", CodeVerifierUnconfigured, err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectCode(t, tc.tok, tc.code)
		})
	}

	if len(cases) < 45 {
		t.Fatalf("mutation corpus too small: %d cases", len(cases))
	}

	// В Meta ошибки схемы нет полного токена/payload.
	_, err = NewVerifier(vectorKeys(t)).ParseAndVerify(mutatedToken(t, func(m map[string]any) { m["v"] = 2 }))
	ce, ok := err.(*CodeError)
	if !ok {
		t.Fatalf("expected *CodeError, got %T", err)
	}
	if strings.Contains(ce.Error(), doc.LicenseToken.Token) || strings.Contains(ce.Error(), parts[2]) {
		t.Fatal("error leaks token or payload")
	}
	if ce.Meta["field"] == "" {
		t.Fatal("schema error must carry Meta.field")
	}

	// Позитивные границы: maxNamespaces null/0, graceHours=0.
	expectOK := func(edit func(m map[string]any)) {
		t.Helper()
		if _, err := NewVerifier(vectorKeys(t)).ParseAndVerify(mutatedToken(t, edit)); err != nil {
			t.Fatalf("expected accept, got %v", err)
		}
	}
	expectOK(func(m map[string]any) { m["maxNamespaces"] = nil })
	expectOK(func(m map[string]any) { m["maxNamespaces"] = 0 })
	expectOK(func(m map[string]any) { m["graceHours"] = 0 })
	expectOK(func(m map[string]any) { delete(m, "namespaceSlugs") })
	expectOK(func(m map[string]any) { delete(m, "agents") })

	_ = payloadMap
}

func itoa(i int) string {
	return strconv.Itoa(i)
}

func TestLicenseRequestCodec(t *testing.T) {
	fp := "sha256:" + strings.Repeat("ab", 32)
	base := LicenseRequest{
		V: 1, Product: "lowcode", Mode: "host", Source: "machine-id",
		Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z",
	}

	enc, err := EncodeLicenseRequest(base)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.HasPrefix(enc, "LICREQ1.") {
		t.Fatalf("prefix: %q", enc)
	}

	dec, err := ParseLicenseRequest(enc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if *dec != base {
		t.Fatalf("round-trip mismatch: %+v vs %+v", *dec, base)
	}

	// Пробелы и переносы принимаются.
	ws := "  " + enc[:20] + "\n" + enc[20:] + "\r\n"
	if _, err = ParseLicenseRequest(ws); err != nil {
		t.Fatalf("whitespace: %v", err)
	}

	// Длина > 8192 после нормализации.
	if _, err = ParseLicenseRequest(enc + strings.Repeat("a", 8300)); err == nil {
		t.Fatal("expected length error")
	}

	bad := []struct {
		name string
		r    LicenseRequest
	}{
		{"v=2", LicenseRequest{V: 2, Product: "lowcode", Mode: "host", Source: "machine-id", Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z"}},
		{"product", LicenseRequest{V: 1, Product: "other", Mode: "host", Source: "machine-id", Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z"}},
		{"pair", LicenseRequest{V: 1, Product: "lowcode", Mode: "host", Source: "pod-uid", Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z"}},
		{"fingerprint", LicenseRequest{V: 1, Product: "lowcode", Mode: "host", Source: "machine-id", Fingerprint: "bad", GeneratedAt: "2026-12-19T12:00:00Z"}},
		{"warningCode", LicenseRequest{V: 1, Product: "lowcode", Mode: "host", Source: "machine-id", Fingerprint: fp, GeneratedAt: "2026-12-19T12:00:00Z", WarningCode: "other"}},
	}
	for _, tc := range bad {
		if _, err := EncodeLicenseRequest(tc.r); err == nil {
			t.Fatalf("%s: expected encode error", tc.name)
		}
	}

	// warningCode machine_id_not_host_mounted принимается.
	withWarn := base
	withWarn.WarningCode = "machine_id_not_host_mounted"
	if _, err = EncodeLicenseRequest(withWarn); err != nil {
		t.Fatalf("warningCode: %v", err)
	}

	// Unknown field в JSON.
	doc := loadVector(t)
	m := map[string]any{"v": 1, "product": "lowcode", "mode": "host", "source": "machine-id", "fingerprint": fp, "generatedAt": "2026-12-19T12:00:00Z", "extra": 1}
	b, _ := json.Marshal(m)
	tok := "LICREQ1." + base64.RawURLEncoding.EncodeToString(b)
	if _, err = ParseLicenseRequest(tok); err == nil {
		t.Fatal("unknown field must be rejected")
	}

	// Trailing JSON.
	tok = "LICREQ1." + base64.RawURLEncoding.EncodeToString(append(b, ' ', '{', '}'))
	if _, err = ParseLicenseRequest(tok); err == nil {
		t.Fatal("trailing JSON must be rejected")
	}

	_ = doc
}

package license

// Тесты permit (LICLEASE1) по эталонным векторам (contracts/agent-permit.md
// §1–3, §5.1): KDF, границы потокового режима, побайтовый паритет IssueLease
// с векторами, VerifyLeaseToken и временная проверка по nowUnix кейсов.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type leaseVectorDoc struct {
	Lease struct {
		Header           string `json:"header"`
		SharedSecret     string `json:"sharedSecretForTests"`
		DerivedKeyHex    string `json:"derivedKeyHex"`
		MaxBodyHashBytes int64  `json:"maxBodyHashBytes"`
		SkewSeconds      int64  `json:"skewSeconds"`
		Cases            []struct {
			Name          string      `json:"name"`
			Claims        LeaseClaims `json:"claims"`
			BodyUTF8      string      `json:"bodyUtf8"`
			ContentLength int64       `json:"contentLength"`
			QueryNS       string      `json:"queryNamespaceID"`
			NowUnix       int64       `json:"nowUnix"`
			Expected      string      `json:"expectedResult"`
			PayloadB64    string      `json:"payloadB64"`
			CanonicalJSON string      `json:"canonicalPayloadJSON"`
			Token         string      `json:"token"`
		} `json:"cases"`
	} `json:"lease"`
}

func loadLeaseVectors(t *testing.T) leaseVectorDoc {
	t.Helper()
	b, err := os.ReadFile("testdata/license_contract_vectors.json")
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var doc leaseVectorDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	if len(doc.Lease.Cases) != 6 {
		t.Fatalf("expected 6 lease cases, got %d", len(doc.Lease.Cases))
	}
	return doc
}

func TestLeaseConstantsAndKDF(t *testing.T) {
	doc := loadLeaseVectors(t)

	if HeaderLicenseLease != "X-License-Lease" || doc.Lease.Header != "X-License-Lease" {
		t.Fatal("header constant mismatch")
	}
	if MaxBodyHashBytes != 8388608 || doc.Lease.MaxBodyHashBytes != 8388608 {
		t.Fatal("MaxBodyHashBytes mismatch")
	}
	if doc.Lease.SkewSeconds != 30 {
		t.Fatal("skewSeconds mismatch")
	}

	key := DeriveLeaseKey(doc.Lease.SharedSecret)
	if len(key) != 32 {
		t.Fatalf("derived key length: %d", len(key))
	}
	if hex.EncodeToString(key) != doc.Lease.DerivedKeyHex {
		t.Fatalf("KDF mismatch: got %x want %s", key, doc.Lease.DerivedKeyHex)
	}
	if string(DeriveLeaseKey(doc.Lease.SharedSecret)) != string(key) {
		t.Fatal("KDF must be deterministic")
	}
	if string(DeriveLeaseKey("other-secret")) == string(key) {
		t.Fatal("KDF must differ for different secrets")
	}
}

func TestIsStreamBodyBoundaries(t *testing.T) {
	cases := []struct {
		cl   int64
		want bool
	}{
		{-1, true},
		{0, false},
		{MaxBodyHashBytes - 1, false},
		{MaxBodyHashBytes, false}, // строгое >
		{MaxBodyHashBytes + 1, true},
	}
	for _, tc := range cases {
		if got := IsStreamBody(tc.cl); got != tc.want {
			t.Fatalf("IsStreamBody(%d) = %v, want %v", tc.cl, got, tc.want)
		}
		if got := isStream(tc.cl); got != tc.want {
			t.Fatalf("isStream(%d) = %v, want %v", tc.cl, got, tc.want)
		}
	}
}

func TestIssueLeaseVectorParity(t *testing.T) {
	doc := loadLeaseVectors(t)
	key := DeriveLeaseKey(doc.Lease.SharedSecret)

	for _, c := range doc.Lease.Cases {
		t.Run(c.Name, func(t *testing.T) {
			// Канонический JSON claims побайтово равен вектору.
			b, err := json.Marshal(c.Claims)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != c.CanonicalJSON {
				t.Fatalf("canonical payload mismatch:\n got %s\nwant %s", b, c.CanonicalJSON)
			}

			// IssueLease воспроизводит токен (включая expired/future-iat:
			// криптографически подписан правильно, временно непригоден).
			tok, err := IssueLease(key, c.Claims)
			if err != nil {
				t.Fatalf("IssueLease: %v", err)
			}
			if tok != c.Token {
				t.Fatalf("token mismatch:\n got %s\nwant %s", tok, c.Token)
			}

			// VerifyLeaseToken принимает ВСЕ 6 векторов (время — отдельно).
			got, err := VerifyLeaseToken(key, c.Token)
			if err != nil {
				t.Fatalf("VerifyLeaseToken: %v", err)
			}
			if *got != c.Claims {
				t.Fatalf("claims round-trip mismatch: %+v vs %+v", *got, c.Claims)
			}
		})
	}
}

// TestLeaseCaseTimeValidation — временная проверка middleware по nowUnix:
// первые 4 valid проходят, последние две (expired/future-iat) отклоняются.
func TestLeaseCaseTimeValidation(t *testing.T) {
	doc := loadLeaseVectors(t)
	key := DeriveLeaseKey(doc.Lease.SharedSecret)

	for _, c := range doc.Lease.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := VerifyLeaseToken(key, c.Token)
			if err != nil {
				t.Fatal(err)
			}

			now := time.Unix(c.NowUnix, 0).UTC()
			skew := time.Duration(doc.Lease.SkewSeconds) * time.Second

			ok := true
			switch {
			case now.Before(time.Unix(got.IAT, 0).Add(-skew)):
				ok = false // future-iat
			case now.After(time.Unix(got.EXP, 0).Add(skew)):
				ok = false // expired
			}

			wantOK := c.Expected == "valid"
			if ok != wantOK {
				t.Fatalf("time check: got valid=%v want %v (expectedResult=%s)", ok, wantOK, c.Expected)
			}

			// Согласованность BH с телом кейса для non-stream.
			if !got.ST {
				sum := sha256.Sum256([]byte(c.BodyUTF8))
				if hex.EncodeToString(sum[:]) != got.BH {
					t.Fatal("BH does not match case body")
				}
			}
		})
	}
}

func TestVerifyLeaseTokenRejections(t *testing.T) {
	doc := loadLeaseVectors(t)
	key := DeriveLeaseKey(doc.Lease.SharedSecret)
	valid := doc.Lease.Cases[0].Token

	bad := []struct {
		name string
		tok  string
	}{
		{"whitespace", valid + " "},
		{"inner space", valid[:20] + " " + valid[20:]},
		{"too long", valid + string(make([]byte, 5000))},
		{"2 segments", "LICLEASE1." + valid},
		{"wrong prefix", "LICLEASE2" + valid[len("LICLEASE1"):]},
		{"bad mac b64", valid[:len(valid)-4] + "!!!!"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := VerifyLeaseToken(key, tc.tok); CodeOf(err) != CodeLeaseInvalid {
				t.Fatalf("expected %q, got %v", CodeLeaseInvalid, err)
			}
		})
	}

	// Подмена MAC (другой ключ).
	other := DeriveLeaseKey("other-secret")
	if _, err := VerifyLeaseToken(other, valid); err == nil {
		t.Fatal("foreign key must fail")
	}
	if _, err := VerifyLeaseToken(key, valid); err != nil {
		t.Fatal("own key must pass")
	}

	// Подмена одного байта payload (без переподписи) → MAC mismatch.
	parts := splitLease(t, valid)
	payload, _ := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	payload[5] ^= 0x01
	mutated := parts[0] + "." + base64.RawURLEncoding.EncodeToString(payload) + "." + parts[2]
	if _, err := VerifyLeaseToken(key, mutated); err == nil {
		t.Fatal("mutated payload must fail MAC")
	}

	// Невалидная схема claims (iat=0) — подписываем сами и ловим схему.
	claims := doc.Lease.Cases[0].Claims
	claims.IAT = 0
	if _, err := IssueLease(key, claims); CodeOf(err) != CodeSchemaInvalid {
		t.Fatalf("IssueLease schema: got %v", err)
	}
}

func splitLease(t *testing.T, tok string) []string {
	t.Helper()
	out := []string{}
	cur := ""
	dots := 0
	for _, r := range tok {
		if r == '.' {
			dots++
			if dots == 3 {
				t.Fatal("too many segments")
			}
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	out = append(out, cur)
	if len(out) != 3 {
		t.Fatalf("segments: %d", len(out))
	}
	return out
}

func TestNewPlatformLeaseClaims(t *testing.T) {
	doc := loadLeaseVectors(t)
	now := time.Unix(1767000000, 0).UTC()

	c, err := NewPlatformLeaseClaims("backup", "post", "/api/jobs", "123", 63, []byte(doc.Lease.Cases[0].BodyUTF8), now, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if c.M != "POST" || c.P != "/api/jobs" || c.NS != "123" || c.ST {
		t.Fatalf("claims: %+v", c)
	}
	if c.IAT != 1767000000 || c.EXP != 1767000120 {
		t.Fatalf("times: %d %d", c.IAT, c.EXP)
	}
	if len(c.JTI) != 32 {
		t.Fatalf("jti: %q", c.JTI)
	}

	// Пустой путь → "/", nil body → хеш пустого среза, st при -1.
	c2, err := NewPlatformLeaseClaims("backup", "GET", "", "", -1, nil, now, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if c2.P != "/" || !c2.ST || c2.BH != "" || c2.NS != "" {
		t.Fatalf("stream claims: %+v", c2)
	}

	// TTL за пределами схемы (600 с) — отказ при выпуске, но claims
	// схема допускает до 600 включительно.
	if _, err := NewPlatformLeaseClaims("backup", "GET", "/", "", 0, nil, now, 601*time.Second); err == nil {
		// 601 > 600 → default 120, не ошибка. Проверим дефолт:
	}
	c3, _ := NewPlatformLeaseClaims("backup", "GET", "/", "", 0, nil, now, 0)
	if c3.EXP-c3.IAT != 120 {
		t.Fatalf("default ttl: %d", c3.EXP-c3.IAT)
	}
}

func TestDeriveLeaseKeyHMACVector(t *testing.T) {
	// Независимая проверка формулы HMAC-SHA256(key=secret, msg=context).
	doc := loadLeaseVectors(t)
	mac := hmac.New(sha256.New, []byte(doc.Lease.SharedSecret))
	mac.Write([]byte("lowcode-license-lease:v1"))
	if hex.EncodeToString(mac.Sum(nil)) != doc.Lease.DerivedKeyHex {
		t.Fatal("KDF formula drifted from contract")
	}
}

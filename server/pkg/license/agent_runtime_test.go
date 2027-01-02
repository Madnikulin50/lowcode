package license

// Тесты Runtime проверок агентов и выпуска/подстановки permit
// (contracts/agent-permit.md §5.2, §7.1, D-14): секреты и fallback,
// отсутствие sync.Once кэша, гранты/слоты/slug, namespace-less правила,
// PrepareAgentHTTPCall (Del заголовка, query namespaceID, claim.NS).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func setupAgentRT(t *testing.T, mode string, agents map[string][]string, slots map[uint64]SlotInfo) *Runtime {
	t.Helper()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	clk := NewClock(func() time.Time { return now }, nil, now)
	rt := NewRuntime(mode, clk)
	exp := now.Add(24 * time.Hour)
	rt.Replace(&Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour), ExpiresAt: &exp, GraceHours: 1,
		Claims: &Claims{
			Agents:         agents,
			MaxNamespaces:  nil,
			NamespaceSlugs: nil,
		},
		Slots:             slots,
		Agents:            agents,
		NamespaceSlugList: []string{},
	})
	return rt
}

func withEndpoints(t *testing.T, entries []AgentEndpoint) {
	t.Helper()
	SetAgentEndpointProvider(func() []AgentEndpoint { return entries })
	t.Cleanup(func() { SetAgentEndpointProvider(nil) })
}

func mkReq(t *testing.T, method, raw string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, raw, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestCheckAgentOperationModes(t *testing.T) {
	rt := setupAgentRT(t, "enforce",
		map[string][]string{"backup": {"*"}, "cmdb": {"cmdb"}},
		map[uint64]SlotInfo{
			101: {NamespaceID: 101, Slug: "cmdb"},
			102: {NamespaceID: 102, Slug: "other"},
		})

	// Грант "*" — любое лицензированное пространство, namespace-less ок.
	if err := rt.CheckAgentOperation("backup", "http://backup:8085", 0); err != nil {
		t.Fatalf("backup ns-less: %v", err)
	}
	if err := rt.CheckAgentOperation("backup", "http://backup:8085", 101); err != nil {
		t.Fatalf("backup ns: %v", err)
	}
	if err := rt.CheckAgentOperation("backup", "http://backup:8085", 999); err == nil {
		t.Fatal("backup into unlicensed ns must fail")
	}

	// Конкретный список: ns-less отказ, чужой slug отказ, свой slug ок.
	if err := rt.CheckAgentOperation("cmdb", "http://cmdb:8085/api", 0); err == nil || CodeOf(err) != CodeAgentNamespaceNotLicensed {
		t.Fatalf("cmdb ns-less: %v", err)
	}
	if err := rt.CheckAgentOperation("cmdb", "http://cmdb:8085/api", 102); err == nil || CodeOf(err) != CodeAgentNamespaceNotLicensed {
		t.Fatalf("cmdb wrong slug: %v", err)
	}
	if err := rt.CheckAgentOperation("cmdb", "http://cmdb:8085/api", 101); err != nil {
		t.Fatalf("cmdb own slug: %v", err)
	}

	// Нет гранта.
	if err := rt.CheckAgentOperation("unknown", "http://x:1", 0); CodeOf(err) != CodeAgentNotLicensed {
		t.Fatalf("unknown handle: %v", err)
	}

	// off/warn не блокируют.
	rtOff := setupAgentRT(t, "off", nil, nil)
	if err := rtOff.CheckAgentOperation("any", "http://x:1", 0); err != nil {
		t.Fatalf("off: %v", err)
	}
	rtWarn := setupAgentRT(t, "warn", nil, nil)
	if err := rtWarn.CheckAgentOperation("any", "http://x:1", 0); err != nil {
		t.Fatalf("warn: %v", err)
	}
}

func TestCheckAgentBaseURLAndCatalog(t *testing.T) {
	withEndpoints(t, []AgentEndpoint{
		{Handle: "backup", BaseURL: "http://backup:8085/api/", Enabled: true, Source: "env"},
		{Handle: "cmdb", BaseURL: "http://cmdb:8085/api", Enabled: true, Source: "env"},
	})
	rt := setupAgentRT(t, "enforce",
		map[string][]string{"backup": {"*"}, "cmdb": {"cmdb"}},
		nil)

	// Совпадение пары (трейлинг-слэш нормализуется).
	h, err := rt.CheckAgentBaseURL("BACKUP ", "http://backup:8085/api")
	if err != nil || h != "backup" {
		t.Fatalf("backup base: %q %v", h, err)
	}

	// Адрес другого handle → отказ в enforce.
	if _, err := rt.CheckAgentBaseURL("backup", "http://cmdb:8085/api"); CodeOf(err) != CodeAgentEndpointNotLicensed {
		t.Fatalf("wrong endpoint: %v", err)
	}
	// Неизвестный адрес.
	if _, err := rt.CheckAgentBaseURL("backup", "http://unknown:9"); CodeOf(err) != CodeAgentEndpointNotLicensed {
		t.Fatalf("unknown endpoint: %v", err)
	}

	// Catalog: грант + адрес из реестра.
	if !rt.CheckAgentCatalog("backup", "http://backup:8085/api") {
		t.Fatal("backup catalog must pass")
	}
	if rt.CheckAgentCatalog("cmdb", "http://backup:8085/api") {
		t.Fatal("cmdb at backup URL must fail")
	}
	if rt.CheckAgentCatalog("unknown", "http://backup:8085/api") {
		t.Fatal("unknown handle catalog must fail")
	}

	// off — каталог всегда открыт.
	rtOff := setupAgentRT(t, "off", nil, nil)
	if !rtOff.CheckAgentCatalog("any", "http://any:1") {
		t.Fatal("off catalog must pass")
	}
}

func TestResolveAgentEndpointRuntime(t *testing.T) {
	withEndpoints(t, []AgentEndpoint{
		{Handle: "cmdb", BaseURL: "http://cmdb:8085/api"},
		{Handle: "cmdbv2", BaseURL: "http://cmdb:8085/api"},
	})

	rtOff := setupAgentRT(t, "off", nil, nil)
	_, _, known, amb := rtOff.ResolveAgentEndpoint("http://cmdb:8085/api/jobs")
	if !known || !amb {
		t.Fatalf("off resolve: known=%v amb=%v", known, amb)
	}

	rt := setupAgentRT(t, "enforce", nil, nil)
	h, base, known, amb := rt.ResolveAgentEndpoint("http://cmdb:8085/api/scan")
	if !known || !amb || h == "" || base == "" {
		t.Fatalf("enforce resolve: %q %q %v %v", h, base, known, amb)
	}
	if _, _, known, _ := rt.ResolveAgentEndpoint("http://unknown:9/x"); known {
		t.Fatal("unknown must not resolve")
	}
}

func TestPrepareAgentHTTPCallSecretsAndNoCache(t *testing.T) {
	withEndpoints(t, []AgentEndpoint{
		{Handle: "backup", BaseURL: "http://backup:8085"},
	})
	rt := setupAgentRT(t, "enforce", map[string][]string{"backup": {"*"}}, nil)

	// LICENSE_LEASE_SECRET побеждает AGENT_SHARED_SECRET; ключа без кэша:
	// два подтеста с разными секретами независимы.
	t.Setenv("AGENT_SHARED_SECRET", "shared-secret-one")
	t.Setenv("LICENSE_LEASE_SECRET", "dedicated-lease-secret")

	body := []byte(`{"operation":"backup"}`)
	req := mkReq(t, "POST", "http://backup:8085/jobs", body)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req, body, "backup", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	tok := req.Header.Get(HeaderLicenseLease)
	if tok == "" {
		t.Fatal("permit header expected")
	}
	if _, err := VerifyLeaseToken(DeriveLeaseKey("dedicated-lease-secret"), tok); err != nil {
		t.Fatalf("dedicated secret must verify: %v", err)
	}
	if _, err := VerifyLeaseToken(DeriveLeaseKey("shared-secret-one"), tok); err == nil {
		t.Fatal("shared secret must NOT verify when LICENSE_LEASE_SECRET set")
	}

	// Пустой секрет: права проверены, заголовок не ставится, ошибки нет.
	t.Setenv("LICENSE_LEASE_SECRET", "")
	t.Setenv("AGENT_SHARED_SECRET", "")
	req2 := mkReq(t, "POST", "http://backup:8085/jobs", body)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req2, body, "backup", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	if req2.Header.Get(HeaderLicenseLease) != "" {
		t.Fatal("no permit on empty secret")
	}

	// Fallback: без LICENSE_LEASE_SECRET ключ из AGENT_SHARED_SECRET.
	t.Setenv("AGENT_SHARED_SECRET", "fallback-shared")
	req3 := mkReq(t, "POST", "http://backup:8085/jobs", body)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req3, body, "backup", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	tok3 := req3.Header.Get(HeaderLicenseLease)
	if _, err := VerifyLeaseToken(DeriveLeaseKey("fallback-shared"), tok3); err != nil {
		t.Fatalf("fallback secret must verify: %v", err)
	}
}

func TestPrepareAgentHTTPCallBehavior(t *testing.T) {
	withEndpoints(t, []AgentEndpoint{
		{Handle: "cmdb", BaseURL: "http://cmdb:8085/api"},
	})
	rt := setupAgentRT(t, "enforce",
		map[string][]string{"cmdb": {"cmdb"}},
		map[uint64]SlotInfo{101: {NamespaceID: 101, Slug: "cmdb"}})
	t.Setenv("AGENT_SHARED_SECRET", "prepare-test-secret")
	t.Setenv("LICENSE_LEASE_SECRET", "")

	// Входящий заголовок всегда удаляется; diagnostic без permit.
	req := mkReq(t, "GET", "http://cmdb:8085/api/jobs/abc", nil)
	req.Header.Set(HeaderLicenseLease, "forged")
	if err := rt.PrepareAgentHTTPCall(context.Background(), req, nil, "cmdb", 0, AgentAccessDiagnostic); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get(HeaderLicenseLease) != "" {
		t.Fatal("diagnostic must not carry permit")
	}

	// body ns → query ns выставляется, claim.NS == body ns, verify по факту.
	body := []byte(`{"operation":"scan","namespaceID":"101"}`)
	req2 := mkReq(t, "POST", "http://cmdb:8085/api/scan", body)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req2, body, "cmdb", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(req2.URL.RawQuery)
	if q.Get("namespaceID") != "101" {
		t.Fatalf("query namespaceID: %q", q.Get("namespaceID"))
	}
	tok := req2.Header.Get(HeaderLicenseLease)
	claims, err := VerifyLeaseToken(DeriveLeaseKey("prepare-test-secret"), tok)
	if err != nil {
		t.Fatal(err)
	}
	if claims.NS != "101" || claims.P != "/api/scan" || claims.M != "POST" {
		t.Fatalf("claims: %+v", claims)
	}
	if claims.ST {
		t.Fatal("63-byte body must be non-stream")
	}
	sum := sha256Hex(body)
	if claims.BH != sum {
		t.Fatal("BH mismatch")
	}

	// Конфликт body/query → agent_namespace_not_licensed.
	req3 := mkReq(t, "POST", "http://cmdb:8085/api/scan?namespaceID=102", []byte(`{"namespaceID":"101"}`))
	err = rt.PrepareAgentHTTPCall(context.Background(), req3, []byte(`{"namespaceID":"101"}`), "cmdb", 0, AgentAccessOperation)
	if CodeOf(err) != CodeAgentNamespaceNotLicensed {
		t.Fatalf("conflict: %v", err)
	}

	// body ns побеждает: query выставляется из body (target=101).
	req4 := mkReq(t, "POST", "http://cmdb:8085/api/scan?namespaceID=", body)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req4, body, "cmdb", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	if q4, _ := url.ParseQuery(req4.URL.RawQuery); q4.Get("namespaceID") != "101" {
		t.Fatalf("body ns must set query: %q", req4.URL.RawQuery)
	}

	// Полностью без ns: query чистится, claim.NS пуст.
	plainBody := []byte(`{"operation":"scan"}`)
	req4b := mkReq(t, "POST", "http://cmdb:8085/api/scan", plainBody)
	if err := rt.PrepareAgentHTTPCall(context.Background(), req4b, plainBody, "cmdb", 101, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	if q4b, _ := url.ParseQuery(req4b.URL.RawQuery); q4b.Get("namespaceID") != "101" {
		t.Fatalf("contextNS must set query: %q", req4b.URL.RawQuery)
	}
	c4b, err := VerifyLeaseToken(DeriveLeaseKey("prepare-test-secret"), req4b.Header.Get(HeaderLicenseLease))
	if err != nil {
		t.Fatal(err)
	}
	if c4b.NS != "101" {
		t.Fatalf("claim.NS: %q", c4b.NS)
	}

	// Ошибка прав до сети: нет гранта → agent_not_licensed.
	rtNoGrant := setupAgentRT(t, "enforce", map[string][]string{}, nil)
	req5 := mkReq(t, "POST", "http://cmdb:8085/api/scan", body)
	if err := rtNoGrant.PrepareAgentHTTPCall(context.Background(), req5, body, "cmdb", 0, AgentAccessOperation); CodeOf(err) != CodeAgentNotLicensed {
		t.Fatalf("no grant: %v", err)
	}
}

func TestPrepareAgentHTTPCallStream(t *testing.T) {
	withEndpoints(t, []AgentEndpoint{{Handle: "pto", BaseURL: "http://pto:8101"}})
	rt := setupAgentRT(t, "enforce", map[string][]string{"pto": {"*"}}, nil)
	t.Setenv("AGENT_SHARED_SECRET", "stream-secret")
	t.Setenv("LICENSE_LEASE_SECRET", "")

	// Неизвестная длина тела (-1) — потоковый режим, BH пуст, ST=true.
	req := &http.Request{
		Method: "POST",
		URL:    &url.URL{Scheme: "http", Host: "pto:8101", Path: "/files"},
		Header: http.Header{},
		Body:   io.NopCloser(strings.NewReader("x")),
	}
	req.ContentLength = -1
	if err := rt.PrepareAgentHTTPCall(context.Background(), req, nil, "pto", 0, AgentAccessOperation); err != nil {
		t.Fatal(err)
	}
	tok := req.Header.Get(HeaderLicenseLease)
	claims, err := VerifyLeaseToken(DeriveLeaseKey("stream-secret"), tok)
	if err != nil {
		t.Fatal(err)
	}
	if !claims.ST || claims.BH != "" {
		t.Fatalf("stream claims: %+v", claims)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

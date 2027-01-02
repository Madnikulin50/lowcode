package license

// Тесты грантов ИИ-работников (openspec add-ai-workers, capability
// ai-worker-licensing): схема claims, совместимость токенов, коды отказов и
// Runtime.CheckWorker во всех режимах.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestClaimsWorkersValidation(t *testing.T) {
	long := make([]string, 0, maxAgentSlugs+1)
	for i := 0; i <= maxAgentSlugs; i++ {
		long = append(long, "ns"+itoa(i))
	}
	tooMany := map[string][]string{}
	for i := 0; i <= maxWorkerKeys; i++ {
		tooMany["k"+itoa(i)] = []string{"*"}
	}

	cases := []struct {
		name    string
		workers map[string][]string
		wantErr bool
	}{
		{"nil", nil, false},
		{"slug list", map[string][]string{"engineer": {"stroyka", "other"}}, false},
		{"wildcard", map[string][]string{"custom": {"*"}}, false},
		{"star key", map[string][]string{"*": {"stroyka"}}, true},
		{"uppercase key", map[string][]string{"Engineer": {"stroyka"}}, true},
		{"empty key", map[string][]string{"": {"stroyka"}}, true},
		{"key with space", map[string][]string{"bad key": {"stroyka"}}, true},
		{"empty list", map[string][]string{"engineer": {}}, true},
		{"star mixed", map[string][]string{"engineer": {"*", "stroyka"}}, true},
		{"star not first", map[string][]string{"engineer": {"stroyka", "*"}}, true},
		{"duplicate slug", map[string][]string{"engineer": {"stroyka", "stroyka"}}, true},
		{"one char slug", map[string][]string{"engineer": {"a"}}, true},
		{"too long list", map[string][]string{"engineer": long}, true},
		{"too many keys", tooMany, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseClaims(t)
			c.Workers = tc.workers
			err := c.Validate()
			if tc.wantErr {
				if CodeOf(err) != CodeSchemaInvalid {
					t.Fatalf("expected %q, got %v", CodeSchemaInvalid, err)
				}
				ce := err.(*CodeError)
				if ce.Meta["field"] != "workers" {
					t.Fatalf("expected Meta.field=workers, got %v", ce.Meta["field"])
				}
				return
			}
			if err != nil {
				t.Fatalf("expected valid, got %v", err)
			}
		})
	}
}

// Токены без workers сериализуются прежними байтами, а токен с workers
// выпускается и проходит строгий разбор.
func TestWorkersTokenCompatibility(t *testing.T) {
	doc := loadVector(t)

	payload, err := json.Marshal(baseClaims(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "workers") {
		t.Fatal("claims without workers must not serialize the field")
	}
	if string(payload) != doc.LicenseToken.CanonicalPayloadJSON {
		t.Fatal("canonical payload of the old vector changed")
	}

	if _, err = NewVerifier(vectorKeys(t)).ParseAndVerify(doc.LicenseToken.Token); err != nil {
		t.Fatalf("old token must still verify: %v", err)
	}

	claims := baseClaims(t)
	claims.Workers = map[string][]string{"engineer": {"*"}, "estimator": {"stroyka"}}
	tok, err := IssueToken(claims, doc.LicenseToken.Kid, vectorPriv(t))
	if err != nil {
		t.Fatalf("IssueToken with workers: %v", err)
	}
	pt, err := NewVerifier(vectorKeys(t)).ParseAndVerify(tok)
	if err != nil {
		t.Fatalf("token with workers must verify: %v", err)
	}
	if got := pt.Claims.Workers["estimator"]; len(got) != 1 || got[0] != "stroyka" {
		t.Fatalf("workers grant lost: %v", pt.Claims.Workers)
	}
}

func TestWorkerCodes(t *testing.T) {
	for _, code := range []string{CodeWorkerNotLicensed, CodeWorkerNamespaceNotLicensed} {
		if !IsLicenseCode(code) || !IsKnownCode(code) {
			t.Fatalf("code %q must be a known deny code", code)
		}
	}
	if CodeWorkerNotLicensed != "worker_not_licensed" || CodeWorkerNamespaceNotLicensed != "worker_namespace_not_licensed" {
		t.Fatal("worker code values are a stable contract")
	}
}

func workerRuntime(mode string, hasToken bool, expired bool, workers map[string][]string) *Runtime {
	now := time.Now().UTC()
	rt := NewRuntime(mode, nil)
	s := &Snapshot{
		Mode: mode, HasToken: hasToken,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour),
		Workers: workers,
	}
	if expired {
		exp := now.Add(-time.Minute)
		s.ExpiresAt = &exp
	}
	rt.Replace(s)
	return rt
}

func TestCheckWorker(t *testing.T) {
	grants := map[string][]string{
		"engineer":  {"*"},
		"estimator": {"stroyka"},
	}

	cases := []struct {
		name     string
		mode     string
		token    bool
		expired  bool
		workers  map[string][]string
		key, ns  string
		wantCode string
		wantWarn uint64
	}{
		{"off ignores everything", "off", false, false, nil, "engineer", "x", "", 0},
		{"enforce wildcard", "enforce", true, false, grants, "engineer", "anything", "", 0},
		{"enforce listed slug", "enforce", true, false, grants, "estimator", "stroyka", "", 0},
		{"enforce slug outside", "enforce", true, false, grants, "estimator", "other", CodeWorkerNamespaceNotLicensed, 0},
		{"enforce no grant for key", "enforce", true, false, grants, "lawyer", "stroyka", CodeWorkerNotLicensed, 0},
		{"enforce old license without workers", "enforce", true, false, nil, "engineer", "stroyka", CodeWorkerNotLicensed, 0},
		{"enforce no token", "enforce", false, false, grants, "engineer", "stroyka", CodeMissing, 0},
		{"enforce expired license", "enforce", true, true, grants, "engineer", "stroyka", CodeExpired, 0},
		{"warn no grant does not block", "warn", true, false, nil, "engineer", "stroyka", "", 1},
		{"warn slug outside does not block", "warn", true, false, grants, "estimator", "other", "", 1},
		{"warn licensed has no violation", "warn", true, false, grants, "estimator", "stroyka", "", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := workerRuntime(tc.mode, tc.token, tc.expired, tc.workers)
			var observed []string
			rt.SetWarnObserver(func(kind string, _ uint64, code string) {
				observed = append(observed, kind+":"+code)
			})

			err := rt.CheckWorker(tc.key, tc.ns)
			if CodeOf(err) != tc.wantCode {
				t.Fatalf("code: got %q (%v), want %q", CodeOf(err), err, tc.wantCode)
			}
			if rt.WarnWorkerCount() != tc.wantWarn {
				t.Fatalf("warn count: got %d, want %d", rt.WarnWorkerCount(), tc.wantWarn)
			}
			if tc.wantWarn > 0 && (len(observed) != 1 || !strings.HasPrefix(observed[0], "worker:")) {
				t.Fatalf("warn observer must receive kind worker, got %v", observed)
			}
		})
	}
}

func TestAllowsWorkerInList(t *testing.T) {
	grants := map[string][]string{"estimator": {"stroyka"}}

	if !workerRuntime("off", false, false, nil).AllowsWorkerInList("estimator", "x") {
		t.Fatal("off shows every worker")
	}
	if !workerRuntime("warn", true, false, nil).AllowsWorkerInList("estimator", "x") {
		t.Fatal("warn shows every worker")
	}

	rt := workerRuntime("enforce", true, false, grants)
	if !rt.AllowsWorkerInList("estimator", "stroyka") {
		t.Fatal("licensed worker must be listed")
	}
	if rt.AllowsWorkerInList("estimator", "other") || rt.AllowsWorkerInList("lawyer", "stroyka") {
		t.Fatal("unlicensed worker must be hidden in enforce")
	}
}

func TestWorkerKeyLicensed(t *testing.T) {
	grants := map[string][]string{"estimator": {"stroyka"}}

	if !workerRuntime("off", false, false, nil).WorkerKeyLicensed("lawyer") {
		t.Fatal("off marks nothing as unlicensed")
	}
	if !workerRuntime("warn", true, false, nil).WorkerKeyLicensed("lawyer") {
		t.Fatal("warn marks nothing as unlicensed")
	}

	rt := workerRuntime("enforce", true, false, grants)
	if !rt.WorkerKeyLicensed("estimator") {
		t.Fatal("a key with a grant is licensed, whichever namespace it covers")
	}
	if rt.WorkerKeyLicensed("lawyer") {
		t.Fatal("a key without a grant is not licensed")
	}
	if workerRuntime("enforce", true, false, nil).WorkerKeyLicensed("estimator") {
		t.Fatal("an old license without workers licenses no key")
	}
	if workerRuntime("enforce", true, true, grants).WorkerKeyLicensed("estimator") {
		t.Fatal("an expired license licenses no key")
	}
}

func TestReplaceDeepCopiesWorkers(t *testing.T) {
	rt := NewRuntime("enforce", nil)
	src := map[string][]string{"engineer": {"stroyka"}}
	claimsWorkers := map[string][]string{"custom": {"*"}}
	rt.Replace(&Snapshot{Mode: "enforce", Workers: src, Claims: &Claims{Workers: claimsWorkers}})

	src["engineer"][0] = "changed"
	src["new"] = []string{"x"}
	claimsWorkers["custom"][0] = "changed"

	pub := rt.Snapshot()
	if pub.Workers["engineer"][0] != "stroyka" || len(pub.Workers) != 1 {
		t.Fatal("Workers not deep-copied")
	}
	if pub.Claims.Workers["custom"][0] != "*" {
		t.Fatal("Claims.Workers not deep-copied")
	}
}

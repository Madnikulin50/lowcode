package aiworker

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/license"
)

func allowAll(context.Context, Definition) bool  { return true }
func allowNone(context.Context, Definition) bool { return false }

// off keeps the matrix tests about RBAC and namespaces only
func licenseOff() LicenseChecker { return license.NewRuntime("off", nil) }

func licenseRuntime(mode string, hasToken, expired bool, workers map[string][]string) *license.Runtime {
	now := time.Now().UTC()
	rt := license.NewRuntime(mode, nil)
	snap := &license.Snapshot{
		Mode: mode, HasToken: hasToken,
		IssuedAt: now.Add(-time.Hour), NotBefore: now.Add(-time.Hour),
		Workers: workers,
	}
	if expired {
		exp := now.Add(-time.Minute)
		snap.ExpiresAt = &exp
	}
	rt.Replace(snap)
	return rt
}

func worker(handle string, enabled bool, namespaces ...string) Definition {
	return Definition{Handle: handle, SystemPrompt: "p", Enabled: enabled, Namespaces: namespaces}
}

// the scenarios of ai-worker-access-audit: a call needs the RBAC right AND the
// namespace in the worker's list, and an empty list means nowhere
func TestAuthorizeMatrix(t *testing.T) {
	caller := Caller{UserID: 7, NamespaceID: 42, NamespaceSlug: "stroyka"}

	cases := []struct {
		name string
		can  CallPermission
		def  Definition
		want string
	}{
		{"right and namespace listed", allowAll, worker("w", true, "42"), ""},
		{"right and wildcard", allowAll, worker("w", true, "*"), ""},
		{"right, namespace among several", allowAll, worker("w", true, "1", "42", "3"), ""},
		{"right but other namespace", allowAll, worker("w", true, "43"), DenyNamespace},
		{"right but empty list", allowAll, worker("w", true), DenyNamespace},
		{"right but nil list", allowAll, Definition{Handle: "w", Enabled: true}, DenyNamespace},
		{"namespace listed but no right", allowNone, worker("w", true, "42"), DenyNoPermission},
		{"wildcard but no right", allowNone, worker("w", true, "*"), DenyNoPermission},
		{"neither", allowNone, worker("w", true, "43"), DenyNoPermission},
		{"nil permission denies everyone", nil, worker("w", true, "*"), DenyNoPermission},
		{"disabled worker", allowAll, worker("w", false, "42"), DenyDisabled},
		// no right: the answer must not reveal the worker is disabled
		{"disabled worker without right", allowNone, worker("w", false, "42"), DenyNoPermission},
		// wrong namespace comes before the disabled flag
		{"disabled worker in other namespace", allowAll, worker("w", false, "43"), DenyNamespace},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := Gate{CanCall: tc.can, License: licenseOff()}
			err := gate.Authorize(context.Background(), tc.def, caller)
			if got := DenyCodeOf(err); got != tc.want {
				t.Fatalf("code = %q (%v), want %q", got, err, tc.want)
			}
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestAuthorizePassesTheWorkerToThePermissionCheck(t *testing.T) {
	var seen []string
	gate := Gate{
		CanCall: func(_ context.Context, def Definition) bool {
			seen = append(seen, def.Handle)
			return def.Handle == "yes"
		},
		License: licenseOff(),
	}
	caller := Caller{NamespaceID: 1}

	if err := gate.Authorize(context.Background(), worker("yes", true, "*"), caller); err != nil {
		t.Errorf("worker yes: %v", err)
	}
	if err := gate.Authorize(context.Background(), worker("no", true, "*"), caller); DenyCodeOf(err) != DenyNoPermission {
		t.Errorf("worker no: %v", err)
	}
	if len(seen) != 2 || seen[0] != "yes" || seen[1] != "no" {
		t.Errorf("permission check saw %v", seen)
	}
}

func TestAuthorizeNamespaceIsolation(t *testing.T) {
	gate := Gate{CanCall: allowAll, License: licenseOff()}
	def := worker("w", true, "42")

	if err := gate.Authorize(context.Background(), def, Caller{NamespaceID: 42}); err != nil {
		t.Errorf("listed namespace denied: %v", err)
	}
	if err := gate.Authorize(context.Background(), def, Caller{NamespaceID: 420}); DenyCodeOf(err) != DenyNamespace {
		t.Errorf("namespace 420 must not match 42: %v", err)
	}
	if err := gate.Authorize(context.Background(), def, Caller{NamespaceID: 0}); DenyCodeOf(err) != DenyNamespace {
		t.Errorf("a call outside any namespace must not match a specific list: %v", err)
	}
}

func TestAuthorizeLicenseModes(t *testing.T) {
	grants := map[string][]string{"estimator": {"stroyka"}}
	estimator := Definition{Handle: "w", SystemPrompt: "p", Enabled: true, Namespaces: []string{"*"}, TemplateKey: "estimator"}
	custom := Definition{Handle: "c", SystemPrompt: "p", Enabled: true, Namespaces: []string{"*"}}
	caller := Caller{NamespaceID: 1, NamespaceSlug: "stroyka"}
	other := Caller{NamespaceID: 1, NamespaceSlug: "other"}

	cases := []struct {
		name     string
		rt       *license.Runtime
		def      Definition
		caller   Caller
		wantCode string
		wantWarn uint64
	}{
		{"off ignores licensing", licenseRuntime("off", false, false, nil), estimator, caller, "", 0},
		{"enforce granted", licenseRuntime("enforce", true, false, grants), estimator, caller, "", 0},
		{"enforce key without grant", licenseRuntime("enforce", true, false, grants), custom, caller, license.CodeWorkerNotLicensed, 0},
		{"enforce namespace outside grant", licenseRuntime("enforce", true, false, grants), estimator, other, license.CodeWorkerNamespaceNotLicensed, 0},
		{"enforce old license without workers", licenseRuntime("enforce", true, false, nil), estimator, caller, license.CodeWorkerNotLicensed, 0},
		{"enforce no token", licenseRuntime("enforce", false, false, grants), estimator, caller, license.CodeMissing, 0},
		{"enforce expired", licenseRuntime("enforce", true, true, grants), estimator, caller, license.CodeExpired, 0},
		{"warn does not block, counts", licenseRuntime("warn", true, false, nil), estimator, caller, "", 1},
		{"warn licensed does not count", licenseRuntime("warn", true, false, grants), estimator, caller, "", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := Gate{CanCall: allowAll, License: tc.rt}
			err := gate.Authorize(context.Background(), tc.def, tc.caller)
			if got := DenyCodeOf(err); got != tc.wantCode {
				t.Fatalf("code = %q (%v), want %q", got, err, tc.wantCode)
			}
			if tc.rt.WarnWorkerCount() != tc.wantWarn {
				t.Fatalf("warn count = %d, want %d", tc.rt.WarnWorkerCount(), tc.wantWarn)
			}
		})
	}
}

// the licensed key is the template, not the handle, and it survives edits
func TestAuthorizeLicensesByTemplateKeyNotHandle(t *testing.T) {
	rt := licenseRuntime("enforce", true, false, map[string][]string{"lawyer": {"*"}})
	gate := Gate{CanCall: allowAll, License: rt}

	renamed, _ := NewFromTemplate("lawyer", "my-legal-bot")
	renamed.Namespaces = []string{"*"}
	renamed.SystemPrompt = "полностью переписанный промпт"
	if err := gate.Authorize(context.Background(), renamed, Caller{NamespaceID: 1, NamespaceSlug: "s"}); err != nil {
		t.Errorf("a worker of the licensed template must pass whatever its handle and prompt: %v", err)
	}

	custom := Definition{Handle: "lawyer", SystemPrompt: "p", Enabled: true, Namespaces: []string{"*"}}
	if err := gate.Authorize(context.Background(), custom, Caller{NamespaceID: 1, NamespaceSlug: "s"}); DenyCodeOf(err) != license.CodeWorkerNotLicensed {
		t.Errorf("a custom worker named like a licensed template must not inherit its grant: %v", err)
	}
}

func TestAuthorizeDefaultsToGlobalLicenseRuntime(t *testing.T) {
	prev := license.Default()
	t.Cleanup(func() { license.SetDefault(prev) })

	license.SetDefault(licenseRuntime("enforce", true, false, nil))
	gate := Gate{CanCall: allowAll} // License left nil
	def := worker("w", true, "*")

	if err := gate.Authorize(context.Background(), def, Caller{NamespaceID: 1, NamespaceSlug: "s"}); DenyCodeOf(err) != license.CodeWorkerNotLicensed {
		t.Errorf("the global enforce runtime was not consulted: %v", err)
	}
}

func handles(defs []Definition) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Handle)
	}
	return out
}

func TestCallableListsOnlyWhatTheUserMayCall(t *testing.T) {
	defs := []Definition{
		worker("allowed", true, "42"),
		worker("wildcard", true, "*"),
		worker("other-ns", true, "43"),
		worker("nowhere", true),
		worker("disabled", false, "42"),
		worker("no-right", true, "42"),
	}
	gate := Gate{
		CanCall: func(_ context.Context, def Definition) bool { return def.Handle != "no-right" },
		License: licenseOff(),
	}

	got := handles(gate.Callable(context.Background(), defs, Caller{NamespaceID: 42, NamespaceSlug: "stroyka"}))
	if len(got) != 2 || got[0] != "allowed" || got[1] != "wildcard" {
		t.Errorf("callable = %v, want [allowed wildcard]", got)
	}

	if got := gate.Callable(context.Background(), defs, Caller{NamespaceID: 99}); len(got) != 1 || got[0].Handle != "wildcard" {
		t.Errorf("in an unlisted namespace only the wildcard worker is callable: %v", handles(got))
	}
	if got := (Gate{License: licenseOff()}).Callable(context.Background(), defs, Caller{NamespaceID: 42}); len(got) != 0 {
		t.Errorf("without a permission check nothing is offered: %v", handles(got))
	}
}

func TestCallableHidesUnlicensedInEnforceOnly(t *testing.T) {
	estimator := Definition{Handle: "est", SystemPrompt: "p", Enabled: true, Namespaces: []string{"*"}, TemplateKey: "estimator"}
	lawyer := Definition{Handle: "law", SystemPrompt: "p", Enabled: true, Namespaces: []string{"*"}, TemplateKey: "lawyer"}
	defs := []Definition{estimator, lawyer}
	caller := Caller{NamespaceID: 1, NamespaceSlug: "stroyka"}
	grants := map[string][]string{"estimator": {"stroyka"}}

	enforce := Gate{CanCall: allowAll, License: licenseRuntime("enforce", true, false, grants)}
	if got := handles(enforce.Callable(context.Background(), defs, caller)); len(got) != 1 || got[0] != "est" {
		t.Errorf("enforce offers %v, want only the licensed worker", got)
	}

	for _, mode := range []string{"off", "warn"} {
		gate := Gate{CanCall: allowAll, License: licenseRuntime(mode, true, false, grants)}
		if got := gate.Callable(context.Background(), defs, caller); len(got) != 2 {
			t.Errorf("%s offers %v, want both", mode, handles(got))
		}
	}

	old := Gate{CanCall: allowAll, License: licenseRuntime("enforce", true, false, nil)}
	if got := old.Callable(context.Background(), defs, caller); len(got) != 0 {
		t.Errorf("an old license without workers offers %v", handles(got))
	}
}

func TestManagedShowsUnlicensedWithMark(t *testing.T) {
	estimator := Definition{Handle: "est", TemplateKey: "estimator", Enabled: true}
	lawyer := Definition{Handle: "law", TemplateKey: "lawyer", Enabled: true}
	disabled := Definition{Handle: "off"} // not callable, still manageable

	gate := Gate{License: licenseRuntime("enforce", true, false, map[string][]string{"estimator": {"stroyka"}})}
	got := gate.Managed([]Definition{estimator, lawyer, disabled})

	if len(got) != 3 {
		t.Fatalf("the management list must keep every worker, got %d", len(got))
	}
	marks := map[string]bool{}
	for _, e := range got {
		marks[e.Definition.Handle] = e.Unlicensed
	}
	if marks["est"] || !marks["law"] || !marks["off"] {
		t.Errorf("unlicensed marks = %v, want est licensed, law and off (custom key) unlicensed", marks)
	}

	off := Gate{License: licenseRuntime("off", false, false, nil)}
	for _, e := range off.Managed([]Definition{lawyer}) {
		if e.Unlicensed {
			t.Error("no marks when licensing is off")
		}
	}
}

func TestCloneDoesNotShareSlices(t *testing.T) {
	orig := Definition{
		Namespaces: []string{"1"},
		Tools:      ToolSet{Modules: []ModuleRef{{NamespaceID: 1, ModuleID: 2}}, Agents: []string{"a"}},
	}
	snap := orig.Clone()

	orig.Namespaces[0] = "2"
	orig.Tools.Modules[0].ModuleID = 99
	orig.Tools.Agents[0] = "b"

	if snap.Namespaces[0] != "1" || snap.Tools.Modules[0].ModuleID != 2 || snap.Tools.Agents[0] != "a" {
		t.Errorf("clone shares memory with the original: %+v", snap)
	}
}

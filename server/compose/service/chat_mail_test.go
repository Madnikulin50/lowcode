package service

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
)

func TestChatMailTools_MutatingFlags(t *testing.T) {
	// sending mail is an external side effect without a create_/delete_ prefix,
	// so confirmation must come from the explicit Mutating flag (principle VII)
	defs := chatMailToolDefs()
	needsConfirm := aiagent.NeedsConfirmFromToolDefs(defs)

	found := false
	for _, d := range defs {
		if d.Name != "send_mail" {
			continue
		}
		found = true
		if !d.Mutating {
			t.Errorf("send_mail: Mutating = false, want true")
		}
		if !needsConfirm([]aiagent.Call{{Name: d.Name}}) {
			t.Errorf("send_mail: NeedsConfirmFromToolDefs = false, want true")
		}
	}
	if !found {
		t.Fatalf("send_mail not found among %d mail tools", len(defs))
	}
}

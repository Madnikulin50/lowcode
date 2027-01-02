package aiworker

import (
	"context"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

func moduleTool(name string, calls *int, reply string) chat.ToolDef {
	return chat.ToolDef{
		Name:   name,
		Params: []chat.ParamDef{{Name: "moduleID", Type: "string", Required: true}},
		Handler: func(context.Context, map[string]string) string {
			*calls++
			return reply
		},
	}
}

func TestRestrictToModules(t *testing.T) {
	refs := []ModuleRef{{NamespaceID: 1, ModuleID: 10}, {NamespaceID: 2, ModuleID: 20}}

	t.Run("module outside the list is refused without calling the tool", func(t *testing.T) {
		calls := 0
		tools := RestrictToModules([]chat.ToolDef{moduleTool("search_records", &calls, "ok")}, refs, 1)
		got := tools[0].Handler(context.Background(), map[string]string{"moduleID": "99"})
		if got != ModuleDenied || calls != 0 {
			t.Errorf("got %q, calls=%d; want denial and no call", got, calls)
		}
	})

	t.Run("module of another namespace is refused", func(t *testing.T) {
		calls := 0
		tools := RestrictToModules([]chat.ToolDef{moduleTool("search_records", &calls, "ok")}, refs, 1)
		if got := tools[0].Handler(context.Background(), map[string]string{"moduleID": "20"}); got != ModuleDenied || calls != 0 {
			t.Errorf("got %q, calls=%d", got, calls)
		}
	})

	t.Run("listed module reaches the tool, which applies the user's rights", func(t *testing.T) {
		calls := 0
		tools := RestrictToModules([]chat.ToolDef{moduleTool("search_records", &calls, "no read permission")}, refs, 1)
		got := tools[0].Handler(context.Background(), map[string]string{"moduleID": "10"})
		if got != "no read permission" || calls != 1 {
			t.Errorf("got %q, calls=%d; want the tool's own answer", got, calls)
		}
	})

	t.Run("missing or malformed moduleID is refused", func(t *testing.T) {
		calls := 0
		tools := RestrictToModules([]chat.ToolDef{moduleTool("search_records", &calls, "ok")}, refs, 1)
		for _, id := range []string{"", "abc", "0"} {
			if got := tools[0].Handler(context.Background(), map[string]string{"moduleID": id}); got != ModuleDenied {
				t.Errorf("moduleID %q: got %q", id, got)
			}
		}
		if calls != 0 {
			t.Errorf("tool called %d times", calls)
		}
	})

	t.Run("tools without moduleID are not issued", func(t *testing.T) {
		plain := chat.ToolDef{Name: "list_modules", Handler: func(context.Context, map[string]string) string { return "" }}
		if got := RestrictToModules([]chat.ToolDef{plain}, refs, 1); len(got) != 0 {
			t.Errorf("got %d tools, want none", len(got))
		}
	})

	t.Run("empty list allows nothing", func(t *testing.T) {
		calls := 0
		tools := RestrictToModules([]chat.ToolDef{moduleTool("search_records", &calls, "ok")}, nil, 1)
		if got := tools[0].Handler(context.Background(), map[string]string{"moduleID": "10"}); got != ModuleDenied {
			t.Errorf("got %q", got)
		}
	})
}

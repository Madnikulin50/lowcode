package service

// Vault tools for compose chat (see MCP handlers/vault.go for the same set
// over MCP). Secrets are masked everywhere except vault_reveal — an
// audited, confirmation-gated call.

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
)

func chatVaultTools() []chat.ToolDef {
	return []chat.ToolDef{
		{
			Name:        "vault_list",
			Description: "List vault (password/secrets store) items accessible to the user. Secrets are masked.",
			Params: []chat.ParamDef{
				{Name: "kind", Type: "string", Description: "Filter: password, secret, note, token, key, other"},
				{Name: "query", Type: "string", Description: "Search in item name"},
			},
			Handler: chatVaultList,
		},
		{
			Name:        "vault_get",
			Description: "Get one vault item (metadata + masked secret)",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
			},
			Handler: chatVaultGet,
		},
		{
			Name:        "vault_reveal",
			Description: "Reveal the secret value of a vault item. Requires reveal access; every call is audited and needs the user's confirmation.",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
			},
			Mutating: true,
			Handler:  chatVaultReveal,
		},
		{
			Name:        "vault_create",
			Description: "Create a vault item (password, key, token, note)",
			Params: []chat.ParamDef{
				{Name: "name", Type: "string", Required: true, Description: "Item name"},
				{Name: "secret", Type: "string", Required: true, Description: "The secret value"},
				{Name: "kind", Type: "string", Description: "password | secret | note | token | key | other (default password)"},
				{Name: "username", Type: "string", Description: "Login/user name"},
				{Name: "url", Type: "string", Description: "Related URL"},
				{Name: "notes", Type: "string", Description: "Notes"},
				{Name: "tags", Type: "string", Description: "Comma-separated tags"},
			},
			Mutating: true,
			Handler:  chatVaultCreate,
		},
		{
			Name:        "vault_update",
			Description: "Update a vault item. Pass secret to change the value (old one is kept as a version); omit other fields to keep them.",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
				{Name: "name", Type: "string", Description: "Item name"},
				{Name: "secret", Type: "string", Description: "New secret value (empty = keep current)"},
				{Name: "kind", Type: "string", Description: "Kind"},
				{Name: "username", Type: "string", Description: "Login/user name"},
				{Name: "url", Type: "string", Description: "Related URL"},
				{Name: "notes", Type: "string", Description: "Notes"},
				{Name: "tags", Type: "string", Description: "Comma-separated tags"},
			},
			Mutating: true,
			Handler:  chatVaultUpdate,
		},
		{
			Name:        "vault_delete",
			Description: "Delete a vault item (owner or admin only)",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
			},
			Mutating: true,
			Handler:  chatVaultDelete,
		},
		{
			Name:        "vault_share",
			Description: "Share a vault item with a user or a role. Level: read (see metadata) | reveal (+ read the secret) | manage (+ edit)",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
				{Name: "userID", Type: "string", Description: "User ID (mutually exclusive with roleID)"},
				{Name: "roleID", Type: "string", Description: "Role ID"},
				{Name: "level", Type: "string", Required: true, Description: "read | reveal | manage"},
			},
			Mutating: true,
			Handler:  chatVaultShare,
		},
		{
			Name:        "vault_versions",
			Description: "List value versions of a vault item (metadata only; values are never exposed)",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
			},
			Handler: chatVaultVersions,
		},
		{
			Name:        "vault_restore",
			Description: "Restore a vault item value from a previous version (creates a new version)",
			Params: []chat.ParamDef{
				{Name: "itemID", Type: "string", Required: true, Description: "Vault item ID"},
				{Name: "versionID", Type: "string", Required: true, Description: "Version ID"},
			},
			Mutating: true,
			Handler:  chatVaultRestore,
		},
	}
}

func chatVaultItemJSON(i *systemType.VaultItem) map[string]interface{} {
	return map[string]interface{}{
		"vaultItemID": i.ID,
		"ownerID":     i.OwnerID,
		"kind":        i.Kind,
		"name":        i.Name,
		"username":    i.Username,
		"secret":      i.Secret,
		"url":         i.URL,
		"notes":       i.Notes,
		"tags":        i.Tags,
		"updatedAt":   i.UpdatedAt,
	}
}

func chatVaultJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(b)
}

func chatVaultUint(m map[string]string, key string) uint64 {
	v, _ := strconv.ParseUint(strings.TrimSpace(m[key]), 10, 64)
	return v
}

func chatVaultList(ctx context.Context, params map[string]string) string {
	set, _, err := systemService.DefaultVault.List(ctx, systemType.VaultItemFilter{
		Kind:  strings.TrimSpace(params["kind"]),
		Query: strings.TrimSpace(params["query"]),
	})
	if err != nil {
		return "Error: " + err.Error()
	}
	if len(set) == 0 {
		return "No vault items found"
	}

	out := make([]map[string]interface{}, 0, len(set))
	for _, i := range set {
		out = append(out, chatVaultItemJSON(i))
	}
	return chatVaultJSON(map[string]interface{}{"items": out})
}

func chatVaultGet(ctx context.Context, params map[string]string) string {
	i, err := systemService.DefaultVault.FindByID(ctx, chatVaultUint(params, "itemID"))
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(chatVaultItemJSON(i))
}

func chatVaultReveal(ctx context.Context, params map[string]string) string {
	secret, err := systemService.DefaultVault.Reveal(ctx, chatVaultUint(params, "itemID"))
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(map[string]string{"secret": secret})
}

func chatVaultCreate(ctx context.Context, params map[string]string) string {
	kind := strings.TrimSpace(params["kind"])
	if kind == "" {
		kind = "password"
	}

	i, err := systemService.DefaultVault.Create(ctx, &systemType.VaultItem{
		Kind:     kind,
		Name:     params["name"],
		Secret:   params["secret"],
		Username: params["username"],
		URL:      params["url"],
		Notes:    params["notes"],
		Tags:     params["tags"],
	})
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(chatVaultItemJSON(i))
}

func chatVaultUpdate(ctx context.Context, params map[string]string) string {
	itemID := chatVaultUint(params, "itemID")

	cur, err := systemService.DefaultVault.FindByID(ctx, itemID)
	if err != nil {
		return "Error: " + err.Error()
	}

	upd := &systemType.VaultItem{
		ID:       itemID,
		Kind:     cur.Kind,
		Name:     cur.Name,
		Username: cur.Username,
		URL:      cur.URL,
		Notes:    cur.Notes,
		Tags:     cur.Tags,
		Secret:   cur.Secret, // маска = «не менять»
	}

	if v, ok := params["name"]; ok {
		upd.Name = v
	}
	if v, ok := params["kind"]; ok {
		upd.Kind = v
	}
	if v, ok := params["username"]; ok {
		upd.Username = v
	}
	if v, ok := params["url"]; ok {
		upd.URL = v
	}
	if v, ok := params["notes"]; ok {
		upd.Notes = v
	}
	if v, ok := params["tags"]; ok {
		upd.Tags = v
	}
	if v := strings.TrimSpace(params["secret"]); v != "" {
		upd.Secret = v
	}

	i, err := systemService.DefaultVault.Update(ctx, upd)
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(chatVaultItemJSON(i))
}

func chatVaultDelete(ctx context.Context, params map[string]string) string {
	if err := systemService.DefaultVault.Delete(ctx, chatVaultUint(params, "itemID")); err != nil {
		return "Error: " + err.Error()
	}
	return "Vault item deleted"
}

func chatVaultShare(ctx context.Context, params map[string]string) string {
	s, err := systemService.DefaultVault.SetShare(ctx, chatVaultUint(params, "itemID"), &systemType.VaultShare{
		UserID: chatVaultUint(params, "userID"),
		RoleID: chatVaultUint(params, "roleID"),
		Level:  strings.TrimSpace(params["level"]),
	})
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(map[string]interface{}{
		"shareID": s.ID,
		"itemID":  s.ItemID,
		"userID":  s.UserID,
		"roleID":  s.RoleID,
		"level":   s.Level,
	})
}

func chatVaultVersions(ctx context.Context, params map[string]string) string {
	set, err := systemService.DefaultVault.ListVersions(ctx, chatVaultUint(params, "itemID"))
	if err != nil {
		return "Error: " + err.Error()
	}
	if len(set) == 0 {
		return "No versions found"
	}

	out := make([]map[string]interface{}, 0, len(set))
	for _, v := range set {
		out = append(out, map[string]interface{}{
			"versionID": v.ID,
			"itemID":    v.ItemID,
			"createdBy": v.CreatedBy,
			"createdAt": v.CreatedAt,
		})
	}
	return chatVaultJSON(map[string]interface{}{"versions": out})
}

func chatVaultRestore(ctx context.Context, params map[string]string) string {
	i, err := systemService.DefaultVault.RestoreVersion(ctx, chatVaultUint(params, "itemID"), chatVaultUint(params, "versionID"))
	if err != nil {
		return "Error: " + err.Error()
	}
	return chatVaultJSON(chatVaultItemJSON(i))
}

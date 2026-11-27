package handlers

// Vault tools: the built-in secrets store (system/service/vault.go).
//
// Секрет (Secret) — всегда маска •••••••• в ответах; открытое значение
// отдаёт только vault_reveal — отдельный аудированный вызов (actionlog).

import (
	"context"
	"strings"

	systemService "github.com/madnikulin50/lowcode/server/system/service"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func initVault(ctx context.Context, s *server.MCPServer) {
	s.AddTool(mcp.NewTool("vault_list",
		mcp.WithDescription("List vault items accessible to the current user. Secrets are masked."),
		mcp.WithString("kind", mcp.Description("Filter by kind: password, secret, note, token, key, other")),
		mcp.WithString("query", mcp.Description("Search in item name")),
		mcp.WithNumber("limit", mcp.Description("Max items (default 50)")),
	), handleVaultList)

	s.AddTool(mcp.NewTool("vault_get",
		mcp.WithDescription("Get one vault item (metadata + masked secret)"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
	), handleVaultGet)

	s.AddTool(mcp.NewTool("vault_reveal",
		mcp.WithDescription("Reveal the secret value of a vault item. Requires reveal access; every call is written to the audit log."),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
	), handleVaultReveal)

	s.AddTool(mcp.NewTool("vault_create",
		mcp.WithDescription("Create a vault item (password, key, token, ...)"),
		mcp.WithString("name", mcp.Description("Item name"), mcp.Required()),
		mcp.WithString("secret", mcp.Description("The secret value"), mcp.Required()),
		mcp.WithString("kind", mcp.Description("password | secret | note | token | key | other (default: password)")),
		mcp.WithString("username", mcp.Description("Login/user name if any")),
		mcp.WithString("url", mcp.Description("Related URL if any")),
		mcp.WithString("notes", mcp.Description("Notes")),
		mcp.WithString("tags", mcp.Description("Comma-separated tags")),
	), handleVaultCreate)

	s.AddTool(mcp.NewTool("vault_update",
		mcp.WithDescription("Update a vault item. Pass secret to change the value (a new version is kept); omit it (or send the mask) to keep the current one."),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
		mcp.WithString("name", mcp.Description("Item name")),
		mcp.WithString("secret", mcp.Description("New secret value (empty = keep current)")),
		mcp.WithString("kind", mcp.Description("Kind")),
		mcp.WithString("username", mcp.Description("Login/user name")),
		mcp.WithString("url", mcp.Description("Related URL")),
		mcp.WithString("notes", mcp.Description("Notes")),
		mcp.WithString("tags", mcp.Description("Comma-separated tags")),
	), handleVaultUpdate)

	s.AddTool(mcp.NewTool("vault_delete",
		mcp.WithDescription("Delete a vault item (only the owner or an admin can)"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
	), handleVaultDelete)

	s.AddTool(mcp.NewTool("vault_share",
		mcp.WithDescription("Share a vault item with a user or a role. Level: read (metadata) | reveal (+ read the secret) | manage (+ edit)"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
		mcp.WithString("userID", mcp.Description("User ID to share with (mutually exclusive with roleID)")),
		mcp.WithString("roleID", mcp.Description("Role ID to share with")),
		mcp.WithString("level", mcp.Description("read | reveal | manage"), mcp.Required()),
	), handleVaultShare)

	s.AddTool(mcp.NewTool("vault_unshare",
		mcp.WithDescription("Remove a share from a vault item"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
		mcp.WithString("shareID", mcp.Description("Share ID"), mcp.Required()),
	), handleVaultUnshare)

	s.AddTool(mcp.NewTool("vault_versions",
		mcp.WithDescription("List value versions of a vault item (metadata only; values are never exposed)"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
	), handleVaultVersions)

	s.AddTool(mcp.NewTool("vault_restore",
		mcp.WithDescription("Restore a vault item value from a previous version (creates a new version)"),
		mcp.WithString("itemID", mcp.Description("Vault item ID"), mcp.Required()),
		mcp.WithString("versionID", mcp.Description("Version ID"), mcp.Required()),
	), handleVaultRestore)
}

// vaultItemJSON — явный payload: у VaultItem.Secret json:"-", поэтому
// сериализация типа отдала бы элемент без значения вовсе; для MCP показываем
// маску, чтобы было видно, что значение задано.
func vaultItemJSON(i *systemType.VaultItem) map[string]interface{} {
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
		"createdAt":   i.CreatedAt,
		"updatedAt":   i.UpdatedAt,
	}
}

func vaultShareJSON(s *systemType.VaultShare) map[string]interface{} {
	return map[string]interface{}{
		"shareID":   s.ID,
		"itemID":    s.ItemID,
		"userID":    s.UserID,
		"roleID":    s.RoleID,
		"level":     s.Level,
		"createdAt": s.CreatedAt,
	}
}

func handleVaultList(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	f := systemType.VaultItemFilter{
		Kind:  strings.TrimSpace(getString(args, "kind")),
		Query: strings.TrimSpace(getString(args, "query")),
	}
	if l := getInt(args, "limit"); l > 0 {
		f.Limit = uint(l)
	}

	set, _, err := systemService.DefaultVault.List(ctx, f)
	if err != nil {
		return errorResult(err), nil
	}
	if len(set) == 0 {
		return textResult("No vault items found"), nil
	}

	out := make([]map[string]interface{}, 0, len(set))
	for _, i := range set {
		out = append(out, vaultItemJSON(i))
	}
	return jsonResult(map[string]interface{}{"items": out}), nil
}

func handleVaultGet(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)

	i, err := systemService.DefaultVault.FindByID(ctx, parseUint64(argsMap(request), "itemID"))
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(vaultItemJSON(i)), nil
}

func handleVaultReveal(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)

	secret, err := systemService.DefaultVault.Reveal(ctx, parseUint64(argsMap(request), "itemID"))
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(map[string]string{"secret": secret}), nil
}

func handleVaultCreate(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	kind := strings.TrimSpace(getString(args, "kind"))
	if kind == "" {
		kind = "password"
	}

	i, err := systemService.DefaultVault.Create(ctx, &systemType.VaultItem{
		Kind:     kind,
		Name:     getString(args, "name"),
		Secret:   getString(args, "secret"),
		Username: getString(args, "username"),
		URL:      getString(args, "url"),
		Notes:    getString(args, "notes"),
		Tags:     getString(args, "tags"),
	})
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(vaultItemJSON(i)), nil
}

func handleVaultUpdate(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	itemID := parseUint64(args, "itemID")

	// частичное обновление: загружаем текущий элемент и наложим переданные
	// поля (сервисный Update — полная замена полей)
	cur, err := systemService.DefaultVault.FindByID(ctx, itemID)
	if err != nil {
		return errorResult(err), nil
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

	if _, ok := args["name"]; ok {
		upd.Name = getString(args, "name")
	}
	if _, ok := args["kind"]; ok {
		upd.Kind = getString(args, "kind")
	}
	if _, ok := args["username"]; ok {
		upd.Username = getString(args, "username")
	}
	if _, ok := args["url"]; ok {
		upd.URL = getString(args, "url")
	}
	if _, ok := args["notes"]; ok {
		upd.Notes = getString(args, "notes")
	}
	if _, ok := args["tags"]; ok {
		upd.Tags = getString(args, "tags")
	}
	if s := getString(args, "secret"); s != "" {
		upd.Secret = s
	}

	i, err := systemService.DefaultVault.Update(ctx, upd)
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(vaultItemJSON(i)), nil
}

func handleVaultDelete(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)

	if err := systemService.DefaultVault.Delete(ctx, parseUint64(argsMap(request), "itemID")); err != nil {
		return errorResult(err), nil
	}
	return textResult("Vault item deleted"), nil
}

func handleVaultShare(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	s, err := systemService.DefaultVault.SetShare(ctx, parseUint64(args, "itemID"), &systemType.VaultShare{
		UserID: parseUint64(args, "userID"),
		RoleID: parseUint64(args, "roleID"),
		Level:  strings.TrimSpace(getString(args, "level")),
	})
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(vaultShareJSON(s)), nil
}

func handleVaultUnshare(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	if err := systemService.DefaultVault.RemoveShare(ctx, parseUint64(args, "itemID"), parseUint64(args, "shareID")); err != nil {
		return errorResult(err), nil
	}
	return textResult("Share removed"), nil
}

func handleVaultVersions(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)

	set, err := systemService.DefaultVault.ListVersions(ctx, parseUint64(argsMap(request), "itemID"))
	if err != nil {
		return errorResult(err), nil
	}
	if len(set) == 0 {
		return textResult("No versions found"), nil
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
	return jsonResult(map[string]interface{}{"versions": out}), nil
}

func handleVaultRestore(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)

	i, err := systemService.DefaultVault.RestoreVersion(ctx, parseUint64(args, "itemID"), parseUint64(args, "versionID"))
	if err != nil {
		return errorResult(err), nil
	}
	return jsonResult(vaultItemJSON(i)), nil
}

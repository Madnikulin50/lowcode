package handlers

// Ransomware tools over MCP (specs/009): тот же набор, что и chat-инструменты
// (compose/service/chat_ransom.go) — регистрация пробрасывает вызовы в те же
// хендлеры под авторизацией вызывающего (withAuth).

import (
	"context"

	"github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func initRansom(ctx context.Context, s *server.MCPServer) {
	for _, def := range service.RansomChatTools() {
		def := def
		opts := []mcp.ToolOption{mcp.WithDescription(def.Description)}
		for _, p := range def.Params {
			p := p
			prop := []mcp.PropertyOption{mcp.Description(p.Description)}
			if p.Required {
				prop = append(prop, mcp.Required())
			}
			var opt mcp.ToolOption
			switch p.Type {
			case "integer", "number":
				opt = mcp.WithNumber(p.Name, prop...)
			case "boolean":
				opt = mcp.WithBoolean(p.Name, prop...)
			default:
				opt = mcp.WithString(p.Name, prop...)
			}
			opts = append(opts, opt)
		}
		handler := def.Handler
		s.AddTool(mcp.NewTool(def.Name, opts...), func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			ctx = withAuth(ctx)
			out := handler(ctx, argsToStrings(argsMap(request)))
			if len(out) > 0 && (out[0] == '{' || out[0] == '[') {
				return mcp.NewToolResultText(out), nil
			}
			return textResult(out), nil
		})
	}
}

// argsToStrings — плоский map[string]string для chat-хендлеров.
func argsToStrings(m map[string]interface{}) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
			continue
		}
		out[k] = chat.ParamString(v)
	}
	return out
}

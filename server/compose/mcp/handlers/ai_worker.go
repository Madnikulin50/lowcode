package handlers

import (
	"context"
	"strconv"

	"github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// initAiWorkers — инструменты запуска ИИ-работников и конвейеров (spec
// ai-worker-definitions: вызов по handle из чата, MCP и API платформы).
func initAiWorkers(ctx context.Context, s *server.MCPServer) {
	s.AddTool(mcp.NewTool("ai_worker_call",
		mcp.WithDescription("Call an AI worker (expert persona) by handle. Access is checked: the caller needs the call grant and the namespace must be in the worker's list."),
		mcp.WithString("worker", mcp.Description("Worker handle"), mcp.Required()),
		mcp.WithString("input", mcp.Description("Question or task for the worker"), mcp.Required()),
		mcp.WithString("namespaceID", mcp.Description("Namespace ID for the call"), mcp.Required()),
	), handleAiWorkerCall)

	s.AddTool(mcp.NewTool("ai_worker_pipeline_start",
		mcp.WithDescription("Start an AI worker pipeline by handle. Runs asynchronously; poll the run via the ai-worker-runs API."),
		mcp.WithString("pipeline", mcp.Description("Pipeline handle"), mcp.Required()),
		mcp.WithString("topic", mcp.Description("Topic or question for the pipeline"), mcp.Required()),
		mcp.WithString("namespaceID", mcp.Description("Namespace ID for the run"), mcp.Required()),
	), handleAiWorkerPipelineStart)
}

// aiWorkerCaller собирает вызывающего: identity из ctx MCP, slug namespace из
// compose-сервиса (лицензия работников работает по slug).
func aiWorkerCaller(ctx context.Context, namespaceIDStr string) aiworker.Caller {
	c := aiworker.Caller{}
	if id := namespaceIDStr; id != "" {
		if n, err := strconv.ParseUint(id, 10, 64); err == nil {
			c.NamespaceID = n
		}
	}
	if id := auth.GetIdentityFromContext(ctx); id != nil && id.Valid() {
		c.UserID = id.Identity()
	}
	if c.NamespaceID != 0 && service.DefaultNamespace != nil {
		if ns, err := service.DefaultNamespace.FindByID(ctx, c.NamespaceID); err == nil && ns != nil {
			c.NamespaceSlug = ns.Slug
		}
	}
	return c
}

func handleAiWorkerCall(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)
	runner := systemService.DefaultAiWorkerRunner
	if runner == nil {
		return textResult("AI worker runtime not initialized"), nil
	}

	res, err := runner.Run(ctx, aiworker.Request{
		Handle: getString(args, "worker"),
		Input:  getString(args, "input"),
		Caller: aiWorkerCaller(ctx, getString(args, "namespaceID")),
	})
	if err != nil {
		if code := aiworker.DenyCodeOf(err); code != "" {
			return textResult("denied (" + code + "): " + err.Error()), nil
		}
		return errorResult(err), nil
	}
	return jsonResult(map[string]interface{}{
		"runID":  res.Record.ID,
		"output": res.Agent.Output,
		"model":  res.Agent.Model,
	}), nil
}

func handleAiWorkerPipelineStart(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx = withAuth(ctx)
	args := argsMap(request)
	manager := systemService.DefaultAiWorkerManager
	if manager == nil {
		return textResult("AI worker pipeline runtime not initialized"), nil
	}

	p, err := systemService.DefaultAiWorkerPipelines.FindByHandle(ctx, getString(args, "pipeline"))
	if err != nil {
		return errorResult(err), nil
	}
	domain, err := systemService.DefaultAiWorkerPipelines.ToDomain(ctx, p)
	if err != nil {
		return errorResult(err), nil
	}
	runID, err := manager.Start(ctx, domain, getString(args, "topic"), aiWorkerCaller(ctx, getString(args, "namespaceID")))
	if err != nil {
		if code := aiworker.DenyCodeOf(err); code != "" {
			return textResult("denied (" + code + "): " + err.Error()), nil
		}
		return errorResult(err), nil
	}
	return jsonResult(map[string]interface{}{"runID": runID}), nil
}

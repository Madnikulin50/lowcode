package service

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func TestAiWorkerRbacOperationsRegistered(t *testing.T) {
	have := map[string]bool{}
	for _, d := range (accessControl{}).List() {
		have[d["type"]+"|"+d["op"]] = true
	}

	req := require.New(t)
	for _, rt := range []string{types.AiWorkerResourceType, types.AiWorkerPipelineResourceType} {
		for _, op := range []string{"read", "update", "delete", "call"} {
			req.True(have[rt+"|"+op], rt+" "+op)
		}
	}
	for _, op := range []string{"ai-workers.search", "ai-worker.create", "ai-worker-pipelines.search", "ai-worker-pipeline.create", "ai-worker-runs.read"} {
		req.True(have[types.ComponentResourceType+"|"+op], op)
	}
}

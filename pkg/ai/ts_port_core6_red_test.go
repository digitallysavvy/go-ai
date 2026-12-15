//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Red cases (findings, see the report): TS executeToolCall returns undefined
// when the tool list is undefined or lacks the called tool; Go's executeTools
// returns a "tool not found" error result for the same non-invalid call.

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tools is undefined > should return undefined
func TestTSPortCore6_RedExecToolsUndefined(t *testing.T) {
	if res := tsp6RunTools(t, tsp6ExecCall(nil), nil, nil, toolCallEventCallbacks{}); len(res) != 0 {
		t.Errorf("results = %+v, want none", res)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool is not found in tools > should return undefined
func TestTSPortCore6_RedExecToolNotFound(t *testing.T) {
	res := tsp6RunTools(t, tsp6ExecCall(func(c *types.ToolCall) { c.ToolName = "nonexistent" }), []types.Tool{tsp6ExecTool(tsp6Echo)}, nil, toolCallEventCallbacks{})
	if len(res) != 0 {
		t.Errorf("results = %+v, want none", res)
	}
}

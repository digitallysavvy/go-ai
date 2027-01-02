//go:build tsportred

package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Test the executor directly, like TS executeToolCall. The full generation
// pipeline marks unknown tool calls invalid before reaching this function.
func TestTSPortCodexTailExecuteToolCallMissingTool(t *testing.T) {
	tool := types.Tool{
		Name:       "testTool",
		Parameters: json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"],"additionalProperties":false}`),
		Execute: func(_ context.Context, args map[string]any, _ types.ToolExecutionOptions) (any, error) {
			return args["value"].(string) + "-result", nil
		},
	}
	cases := []struct {
		name, toolName string
		tools          []types.Tool
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tools is undefined > should return undefined
		{"undefined_tools", "testTool", nil},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool is not found in tools > should return undefined
		{"tool_not_found", "nonexistent", []types.Tool{tool}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := []types.ToolCall{{ID: "call-1", ToolName: tc.toolName, Arguments: map[string]any{"value": "test"}}}
			results, err := executeToolsConfigured(t.Context(), calls, tc.tools, nil, map[string]any{}, nil, nil, toolCallEventCallbacks{}, 1)
			if err != nil || len(results) != 0 {
				t.Fatalf("executor results = %+v, err = %v, want no result or error", results, err)
			}
		})
	}
}

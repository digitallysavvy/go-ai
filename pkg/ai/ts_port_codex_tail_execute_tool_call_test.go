package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestTSPortCodexTailExecuteToolCallMissingTool(t *testing.T) {
	tool := types.Tool{Name: "testTool", Parameters: map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}, "required": []string{"value"}}}
	executable := tool
	executable.Execute = func(context.Context, map[string]any, types.ToolExecutionOptions) (any, error) {
		t.Error("an unrequested tool was executed")
		return nil, nil
	}
	cases := []struct {
		name, toolName string
		tools          []types.Tool
		invalid        bool
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tools is undefined > should return undefined
		{"undefined_tools", "testTool", nil, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool is not found in tools > should return undefined
		{"tool_not_found", "nonexistent", []types.Tool{executable}, true},
		{"no_executor", "testTool", []types.Tool{tool}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: tc.toolName, RawArguments: `{"value":"test"}`}}}, nil
			}}
			result, err := GenerateText(t.Context(), GenerateTextOptions{Model: model, Prompt: "test-input", Tools: tc.tools, StopWhen: []StopCondition{IsStepCount(1)}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.ToolResults) != 0 || len(result.ToolCalls) != 1 || result.ToolCalls[0].Invalid != tc.invalid {
				t.Fatalf("calls=%+v results=%+v", result.ToolCalls, result.ToolResults)
			}
			toolErrors := r71integToolErrors(result.Content)
			if tc.invalid {
				if len(toolErrors) != 1 || !IsNoSuchToolError(result.ToolCalls[0].Error) {
					t.Fatalf("call=%+v, error parts=%+v, want one NoSuchToolError", result.ToolCalls[0], toolErrors)
				}
			} else if len(toolErrors) != 0 {
				t.Fatalf("error parts=%+v, want none for a tool without an executor", toolErrors)
			}
		})
	}
}

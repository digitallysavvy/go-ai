package tool

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/provider-utils/src/types/executable-tool.test.ts :: isExecutableTool > returns true for tools with an execute function
func TestCodexPutilsExecutableWithFunction(t *testing.T) {
	weather := &types.Tool{
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}},
		Execute:    func(context.Context, map[string]any, types.ToolExecutionOptions) (any, error) { return "sunny", nil },
	}
	if !IsExecutableTool(weather) {
		t.Fatal("tool with execute was rejected")
	}
}

// TS: packages/provider-utils/src/types/executable-tool.test.ts :: isExecutableTool > returns false for tools without an execute function
func TestCodexPutilsExecutableWithoutFunction(t *testing.T) {
	weather := &types.Tool{Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}
	if IsExecutableTool(weather) {
		t.Fatal("schema-only tool is executable")
	}
}

// TS: packages/provider-utils/src/types/executable-tool.test.ts :: isExecutableTool > returns false for undefined
func TestCodexPutilsExecutableAbsent(t *testing.T) {
	if IsExecutableTool(nil) {
		t.Fatal("nil tool is executable")
	}
}

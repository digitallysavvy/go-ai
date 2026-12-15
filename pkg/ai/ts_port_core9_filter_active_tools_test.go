package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/generate-text/filter-active-tools.test.ts :: filterActiveTools > should return all tools when activeTools is not provided
func TestTSPortCore9_FilterActiveToolsReturnsAllWithoutActiveTools(t *testing.T) {
	tools := []types.Tool{
		{Name: "tool1", Description: "Tool 1 description", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "tool2", Description: "Tool 2 description", Parameters: map[string]interface{}{"type": "object"}},
		{Name: "providerTool", ProviderExecuted: false, Parameters: map[string]interface{}{"type": "object"}},
	}
	got := FilterActiveTools(tools, nil)
	// TS toBe: the very same tools value comes back (same backing slice here).
	if len(got) != 3 || &got[0] != &tools[0] {
		t.Fatalf("FilterActiveTools(nil activeTools) = %+v, want the same tools", got)
	}
}

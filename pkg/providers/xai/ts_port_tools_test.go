package xai

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/xai/src/tool/x-search.test.ts and
// packages/xai/src/responses/xai-responses-prepare-tools.test.ts.

func tsXAIHandles(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("handle%d", i)
	}
	return out
}

func tsXAIXSearchTool(field string, handles []string) types.Tool {
	cfg := XSearchConfig{}
	if field == "allowedXHandles" {
		cfg.AllowedXHandles = handles
	} else {
		cfg.ExcludedXHandles = handles
	}
	return types.Tool{Name: "xai.x_search", Type: types.ToolTypeProviderDefined, ProviderID: "xai.x_search", ProviderOptions: cfg}
}

// TS: packages/xai/src/tool/x-search.test.ts :: xSearchArgsSchema > accepts 20 %s
func TestTSPortXAIXSearchAccepts20Handles(t *testing.T) {
	for _, field := range []string{"allowedXHandles", "excludedXHandles"} {
		t.Run(field, func(t *testing.T) {
			if err := validateXAIResponsesToolArgs([]types.Tool{tsXAIXSearchTool(field, tsXAIHandles(20))}); err != nil {
				t.Fatalf("20 %s rejected: %v", field, err)
			}
		})
	}
}

// TS: packages/xai/src/tool/x-search.test.ts :: xSearchArgsSchema > rejects 21 %s
func TestTSPortXAIXSearchRejects21Handles(t *testing.T) {
	for _, field := range []string{"allowedXHandles", "excludedXHandles"} {
		t.Run(field, func(t *testing.T) {
			if err := validateXAIResponsesToolArgs([]types.Tool{tsXAIXSearchTool(field, tsXAIHandles(21))}); err == nil {
				t.Fatalf("21 %s accepted, want a validation error", field)
			}
		})
	}
}

// TS: packages/xai/src/responses/xai-responses-prepare-tools.test.ts :: prepareResponsesTools > function tools strict mode > should not include strict when strict is undefined
func TestTSPortXAIPrepareToolsOmitsUnsetStrict(t *testing.T) {
	result := prepareXAIResponsesTools([]types.Tool{{
		Name: "testFunction", Description: "A test function",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
	}})
	if len(result) != 1 {
		t.Fatalf("tools = %d, want 1", len(result))
	}
	m, ok := result[0].(map[string]interface{})
	if !ok {
		t.Fatalf("tool is %T", result[0])
	}
	if _, present := m["strict"]; present {
		t.Fatalf("strict present in %v, want absent", m)
	}
}

package groq

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/groq/src/groq-prepare-tools.test.ts (browser search tool).

// TS: packages/groq/src/groq-prepare-tools.test.ts :: prepareTools > browser search tool > should validate all browser search supported models
func TestTSPortGroqPrepareToolsValidatesBrowserSearchSupportedModels(t *testing.T) {
	for _, modelID := range []string{"openai/gpt-oss-20b", "openai/gpt-oss-120b"} {
		t.Run(modelID, func(t *testing.T) {
			tools, _, warnings := prepareTools(modelID, []types.Tool{BrowserSearchTool()}, types.ToolChoice{})
			if want := []map[string]interface{}{{"type": "browser_search"}}; !reflect.DeepEqual(tools, want) {
				t.Errorf("tools = %#v, want %#v", tools, want)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings = %#v", warnings)
			}
		})
	}
}

// TS: packages/groq/src/groq-prepare-tools.test.ts :: prepareTools > browser search tool > keeps browser search and function tools for unknown model %s
func TestTSPortGroqPrepareToolsKeepsToolsForUnknownModel(t *testing.T) {
	for _, modelID := range []string{"openai/gpt-oss-240b", "future/browser-model", "new-model"} {
		t.Run(modelID, func(t *testing.T) {
			// TS names the provider tool "search" here; the Go tool identifies by id.
			search := BrowserSearchTool()
			search.Name = "search"
			lookup := types.Tool{Name: "lookup", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
			tools, choice, warnings := prepareTools(modelID, []types.Tool{search, lookup}, types.ToolChoice{Type: types.ToolChoiceRequired})
			want := []map[string]interface{}{
				{"type": "browser_search"},
				{"type": "function", "function": map[string]interface{}{
					"name": "lookup", "parameters": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
				}},
			}
			if !reflect.DeepEqual(tools, want) {
				t.Errorf("tools = %#v\nwant %#v", tools, want)
			}
			if choice != "required" {
				t.Errorf("toolChoice = %v, want required", choice)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings = %#v", warnings)
			}
		})
	}
}

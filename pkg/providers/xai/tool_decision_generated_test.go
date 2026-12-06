package xai

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: a tool is sent as the xAI
// built-in tool, and its response name mapped, if and only if its Type is
// "provider" (xai-responses-prepare-tools.ts:45). Any other Type is a function
// tool under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	ids := map[string]string{ // id -> response item type naming it
		"xai.code_execution": "code_interpreter_call",
		"xai.view_image":     "view_image_call",
		"xai.web_search":     "web_search_call",
		"xai.x_search":       "x_search_call",
	}
	cells := 0
	for id, outputType := range ids {
		for _, sh := range toolshapes.Generate(id, xaiKnownProviderTools) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
				tool := sh.Tool
				wire, warnings := prepareXAIResponsesToolsWithWarnings([]types.Tool{tool})
				names := resolveProviderToolNames([]types.Tool{tool})
				resp := resolvedToolName(outputType, "", names)
				switch {
				case sh.Hosted:
					m, _ := wire[0].(map[string]interface{})
					if len(wire) != 1 || m["type"] == "function" || len(warnings) != 0 {
						t.Fatalf("want the built-in tool, got %v (warnings %v)", wire, warnings)
					}
					if tool.Name != "" && id != "xai.view_image" && resp != tool.Name {
						t.Errorf("response name %q, want %q", resp, tool.Name)
					}
				case sh.ProviderTypeUnknownID:
					if len(wire) != 0 || len(warnings) != 1 {
						t.Fatalf("want one unsupported warning and no tool, got %v / %v", wire, warnings)
					}
				default:
					m, _ := wire[0].(map[string]interface{})
					if len(wire) != 1 || len(warnings) != 0 || m["type"] != "function" || m["name"] != tool.Name {
						b, _ := json.Marshal(wire)
						t.Fatalf("want a function tool named %q, got %s (warnings %v)", tool.Name, b, warnings)
					}
					if len(names) != 0 {
						t.Errorf("function tool mapped a response name: %v", names)
					}
					// a forced tool choice names the function (not dropped as server-side)
					if tool.Name != "" {
						choice, w := resolveXAIResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, []types.Tool{tool})
						if len(w) != 0 || choice == nil {
							t.Errorf("tool choice for the function tool: %v / %v", choice, w)
						}
					}
				}
			})
		}
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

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
	bases := []types.Tool{
		CodeExecution(), ViewImage(), ViewXVideo(), WebSearch(WebSearchConfig{}), XSearch(XSearchConfig{}),
		ImageGeneration(ImageGenerationConfig{}), FileSearch(FileSearchConfig{VectorStoreIDs: []string{"vs"}}),
		MCPServer(MCPServerConfig{ServerURL: "https://example.com/mcp"}),
	}
	for id := range xaiKnownProviderTools {
		found := false
		for _, b := range bases {
			found = found || toolshapes.IDOf(b) == id
		}
		if !found {
			t.Errorf("known id %q has no constructor in the test", id)
		}
	}
	cells := 0
	for _, sh := range toolshapes.GenerateAll(bases) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, warnings := prepareXAIResponsesToolsWithWarnings([]types.Tool{tool})
			names := resolveProviderToolNames([]types.Tool{tool})
			switch {
			case sh.Hosted:
				m, _ := wire[0].(map[string]interface{})
				if len(wire) != 1 || m["type"] == "function" || len(warnings) != 0 {
					t.Fatalf("want the built-in tool, got %v (warnings %v)", wire, warnings)
				}
				if tool.Name != "" && names[sh.ID] != tool.Name {
					t.Errorf("response name of %s = %q, want %q", sh.ID, names[sh.ID], tool.Name)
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
				// every hosted output item keeps its canonical name (nothing is mapped to the function tool)
				for _, outputType := range []string{"web_search_call", "x_search_call", "code_interpreter_call", "file_search_call", "image_generation_call"} {
					if got := resolvedToolName(outputType, "", names); got == tool.Name && tool.Name != providerToolNameFromType(outputType) {
						t.Errorf("hosted %s item surfaced under the function tool's name %q", outputType, got)
					}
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
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

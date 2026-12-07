package openai

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// The one rule, generated over every tool shape: a tool is sent as the OpenAI
// hosted tool, and its response name mapped, if and only if its Type is
// "provider" (openai-responses-prepare-tools.ts:149,235). Any other Type is a
// function tool under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	cells := 0
	for _, sh := range toolshapes.GenerateAll(toolshapes.RealToolsWithPrefix("openai.")) {
		cells++
		bare := toolshapes.Bare(sh.ID)
		id := sh.ID
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			tools := []types.Tool{tool}
			wire, err := responses.PrepareToolsWithError(tools)
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			var items []map[string]interface{}
			b, _ := json.Marshal(wire)
			_ = json.Unmarshal(b, &items)
			display := openAIProviderToolDisplayName(tools, id, bare)
			declared := openAIDeclaredToolName(tools, id, bare)
			switch {
			case sh.Hosted:
				if len(items) != 1 || items[0]["type"] == "function" {
					t.Fatalf("want the hosted tool, got %s", b)
				}
				if !hasTool(tools, id) {
					t.Errorf("hasTool(%q) false for the hosted tool", id)
				}
				if tool.Name != "" && display != tool.Name {
					t.Errorf("display name %q, want %q", display, tool.Name)
				}
				if tool.Name != "" && declared != tool.Name {
					t.Errorf("declared name %q, want %q", declared, tool.Name)
				}
			case sh.ProviderTypeUnknownID:
				// a Type "provider" tool that describes itself (a typed custom tool)
				// is sent whatever its id; any other unknown id is not sent
				if _, selfDescribing := tool.ProviderOptions.(openaitool.CustomTool); !selfDescribing && len(items) != 0 {
					t.Fatalf("an unsupported provider tool was sent: %s", b)
				}
			default:
				if len(items) != 1 || items[0]["type"] != "function" || items[0]["name"] != tool.Name {
					t.Fatalf("want a function tool named %q, got %s", tool.Name, b)
				}
				if hasTool(tools, id) || openAIProviderToolNames(tools) != nil {
					t.Errorf("function tool counted as the hosted tool: hasTool=%v names=%v", hasTool(tools, id), openAIProviderToolNames(tools))
				}
				if display != bare || declared != bare {
					t.Errorf("function tool lent its name to the hosted tool: display=%q declared=%q", display, declared)
				}
				if tool.Name != "" && openAIResponsesCustomToolName(tools, bare) != bare {
					t.Errorf("a hosted item %q was reported under the function tool's name %q", bare, openAIResponsesCustomToolName(tools, bare))
				}
				// the forced tool choice: the prefixed id spelling names the function tool
				if tool.Name == id {
					choice, _ := convertResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, tools).(map[string]interface{})
					if choice["type"] != "function" || choice["name"] != tool.Name {
						t.Errorf("tool choice = %v", choice)
					}
				}
				// a name that is not a bare hosted name is chosen as the function
				if tool.Name != "" && tool.Name != bare && tool.Name != id {
					choice, _ := convertResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, tools).(map[string]interface{})
					if choice["type"] != "function" || choice["name"] != tool.Name {
						t.Errorf("tool choice = %v", choice)
					}
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

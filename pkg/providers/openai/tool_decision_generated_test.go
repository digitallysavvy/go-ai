package openai

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
)

// The one rule, generated over every tool shape: a tool is sent as the OpenAI
// hosted tool, and its response name mapped, if and only if its Type is
// "provider" (openai-responses-prepare-tools.ts:149,235). Any other Type is a
// function tool under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	ids := []string{"openai.local_shell", "openai.apply_patch", "openai.computer", "openai.web_search", "openai.code_interpreter"}
	known := map[string]bool{}
	for _, id := range ids {
		known[id] = true
	}
	cells := 0
	for _, id := range ids {
		bare := id[len("openai."):]
		for _, sh := range toolshapes.Generate(id, known) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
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
				choiceName, _ := resolveResponsesToolChoiceName(tool.Name, tools)
				switch {
				case sh.Hosted:
					if len(items) != 1 || items[0]["type"] != bare {
						t.Fatalf("want the hosted tool %q, got %s", bare, b)
					}
					if !hasTool(tools, id) {
						t.Errorf("hasTool(%q) false for the hosted tool", id)
					}
					if tool.Name != "" && tool.Name != id && display != tool.Name {
						t.Errorf("display name %q, want %q", display, tool.Name)
					}
					if tool.Name != "" && declared != tool.Name {
						t.Errorf("declared name %q, want %q", declared, tool.Name)
					}
				case sh.ProviderTypeUnknownID:
					if len(items) != 0 {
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
					// a forced tool choice names the function as given, unless the
					// name itself is a bare hosted name (TS maps the name string)
					if tool.Name != "" && tool.Name != bare && tool.Name != id {
						choice, _ := convertResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, tools).(map[string]interface{})
						if choice["type"] != "function" || choice["name"] != tool.Name {
							t.Errorf("tool choice = %v (resolved %q)", choice, choiceName)
						}
					}
					if tool.Name == id {
						// the prefixed id spelling names the function tool, not the hosted one
						choice, _ := convertResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, tools).(map[string]interface{})
						if choice["type"] != "function" || choice["name"] != tool.Name {
							t.Errorf("tool choice = %v", choice)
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

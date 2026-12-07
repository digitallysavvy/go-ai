package gateway

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: only a tool of Type
// "provider" is sent to the gateway as {type: "provider", id, name, args}; any
// other Type is a function tool under its own name whatever the name or
// ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	const id = "gateway.perplexity_search"
	cells := 0
	for _, sh := range toolshapes.GenerateAll(toolshapes.RealToolsWithPrefix("gateway.")) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			body, err := newTestGatewayLanguageModel("openai/gpt-5").buildRequestBody(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{tool},
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			wire, _ := body["tools"].([]map[string]interface{})
			if len(wire) != 1 {
				t.Fatalf("tools = %v", body["tools"])
			}
			if sh.IsFunction() {
				if wire[0]["type"] != "function" || wire[0]["name"] != tool.Name || wire[0]["id"] != nil {
					t.Fatalf("want a function tool named %q, got %v", tool.Name, wire[0])
				}
			} else if wire[0]["type"] != types.ToolTypeProviderDefined || wire[0]["name"] != tool.Name {
				t.Fatalf("want a provider tool, got %v", wire[0])
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

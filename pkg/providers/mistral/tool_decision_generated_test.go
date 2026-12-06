package mistral

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: a tool is sent as the Mistral
// Conversations built-in tool, and its response name mapped, if and only if its
// Type is "provider" (mistral-prepare-tools.ts:49). Any other Type is a
// function tool under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	known := map[string]bool{ToolIDWebSearch: true, ToolIDWebSearchPremium: true}
	cells := 0
	for id, wire := range mistralProviderToolNames {
		for _, sh := range toolshapes.Generate(id, known) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
				tool := sh.Tool
				wireTools, _, warnings := prepareConversationTools([]types.Tool{tool}, types.ToolChoice{})
				names := newConversationToolNames([]types.Tool{tool})
				switch {
				case sh.Hosted:
					if len(wireTools) != 1 || wireTools[0]["type"] != wire || len(warnings) != 0 {
						t.Fatalf("want the built-in tool %q, got %v (warnings %v)", wire, wireTools, warnings)
					}
					if tool.Name != "" && names.customName(wire) != tool.Name {
						t.Errorf("response name %q maps to %q, want %q", wire, names.customName(wire), tool.Name)
					}
				case sh.ProviderTypeUnknownID:
					if len(wireTools) != 0 || len(warnings) != 1 {
						t.Fatalf("want one unsupported warning and no tool, got %v / %v", wireTools, warnings)
					}
				default:
					fn, _ := wireTools[0]["function"].(map[string]interface{})
					if len(wireTools) != 1 || len(warnings) != 0 || wireTools[0]["type"] != "function" || fn["name"] != tool.Name {
						t.Fatalf("want a function tool named %q, got %v (warnings %v)", tool.Name, wireTools, warnings)
					}
					if names.customName(wire) != wire || names.providerName(tool.Name) != tool.Name {
						t.Errorf("function tool mapped: %v", names)
					}
				}
			})
		}
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

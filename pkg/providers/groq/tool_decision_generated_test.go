package groq

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: only a tool of Type
// "provider" is a provider tool (TS tool.type === 'provider'); any other Type is
// a function tool under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	cells := 0
	for _, sh := range toolshapes.Generate("groq.browser_search", map[string]bool{"groq.browser_search": true}) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, _, warnings := prepareTools("openai/gpt-oss-20b", []types.Tool{tool}, types.ToolChoice{})
			switch {
			case sh.Hosted:
				if len(wire) != 1 || wire[0]["type"] != "browser_search" || len(warnings) != 0 {
					t.Fatalf("want the browser_search tool, got %v / %v", wire, warnings)
				}
			case sh.ProviderTypeUnknownID:
				if len(wire) != 0 || len(warnings) != 1 {
					t.Fatalf("want one warning and no tool, got %v / %v", wire, warnings)
				}
			default:
				fn, _ := wire[0]["function"].(map[string]interface{})
				if len(wire) != 1 || len(warnings) != 0 || wire[0]["type"] != "function" || fn["name"] != tool.Name {
					t.Fatalf("want a function tool named %q, got %v / %v", tool.Name, wire, warnings)
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

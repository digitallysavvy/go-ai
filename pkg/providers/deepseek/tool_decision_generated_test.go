package deepseek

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
	for _, sh := range toolshapes.Generate("deepseek.web_search", map[string]bool{"deepseek.web_search": true}) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, _, warnings := prepareDeepSeekResponsesTools([]types.Tool{tool}, types.ToolChoice{})
			switch {
			case sh.Hosted:
				m, _ := wire[0].(map[string]interface{})
				if len(wire) != 1 || m["type"] != "web_search" || len(warnings) != 0 {
					t.Fatalf("want the web_search tool, got %v / %v", wire, warnings)
				}
			case sh.ProviderTypeUnknownID:
				if len(wire) != 0 || len(warnings) != 1 {
					t.Fatalf("want one warning and no tool, got %v / %v", wire, warnings)
				}
			default:
				m, _ := wire[0].(map[string]interface{})
				if len(wire) != 1 || len(warnings) != 0 || m["type"] != "function" || m["name"] != tool.Name {
					t.Fatalf("want a function tool named %q, got %v / %v", tool.Name, wire, warnings)
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

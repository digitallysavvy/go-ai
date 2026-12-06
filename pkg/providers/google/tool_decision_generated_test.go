package google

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
	for _, sh := range toolshapes.Generate("google.code_execution", map[string]bool{"google.code_execution": true}) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, _, warnings := prepareInteractionsTools([]types.Tool{tool}, types.ToolChoice{})
			switch {
			case sh.Hosted:
				if len(wire) != 1 || wire[0]["type"] != "code_execution" || len(warnings) != 0 {
					t.Fatalf("want the code_execution tool, got %v / %v", wire, warnings)
				}
			case sh.ProviderTypeUnknownID:
				if len(wire) != 0 || len(warnings) != 1 {
					t.Fatalf("want one warning and no tool, got %v / %v", wire, warnings)
				}
			default:
				if len(wire) != 1 || len(warnings) != 0 || wire[0]["type"] != "function" || wire[0]["name"] != tool.Name {
					t.Fatalf("want a function tool named %q, got %v / %v", tool.Name, wire, warnings)
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

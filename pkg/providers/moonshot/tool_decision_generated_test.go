package moonshot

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
	for _, sh := range toolshapes.Generate("moonshot.tool", map[string]bool{"moonshot.tool": false}) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, _, warnings, err := prepareMoonshotTools([]types.Tool{tool}, types.ToolChoice{}, false, "kimi-k2")
			if err != nil {
				t.Fatal(err)
			}
			if sh.IsFunction() {
				if len(wire) != 1 || len(warnings) != 0 || wire[0].Function.Name != tool.Name {
					t.Fatalf("want a function tool named %q, got %v / %v", tool.Name, wire, warnings)
				}
			} else if len(wire) != 0 || len(warnings) != 1 {
				t.Fatalf("a provider tool must warn and not be sent: %v / %v", wire, warnings)
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

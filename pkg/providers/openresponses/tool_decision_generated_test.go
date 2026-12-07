package openresponses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: only a tool of Type
// "provider" can be the caller-executed custom tool (Config.CustomToolID) or an
// extension tool; any other Type is a function tool under its own name whatever
// the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	const customID = "acme.custom"
	cells := 0
	for _, sh := range toolshapes.GenerateAll([]types.Tool{{Type: types.ToolTypeProviderDefined, ProviderID: customID, Name: "render", ProviderArgs: map[string]interface{}{}}}) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, encoded, warnings, _ := convertToolsToOpenResponses([]types.Tool{tool}, nil, customID)
			switch {
			case sh.Hosted:
				if _, isCustom := encoded[tool.Name]; len(wire) != 1 || !isCustom || len(warnings) != 0 {
					t.Fatalf("want the custom tool, got %v / %v / %v", wire, encoded, warnings)
				}
			case sh.ProviderTypeUnknownID:
				if len(wire) != 0 || len(warnings) != 1 {
					t.Fatalf("want one warning and no tool, got %v / %v", wire, warnings)
				}
			default:
				ft, ok := wire[0].(FunctionTool)
				if len(wire) != 1 || !ok || ft.Name != tool.Name || len(warnings) != 0 || len(encoded) != 0 {
					t.Fatalf("want a function tool named %q, got %v / %v / %v", tool.Name, wire, encoded, warnings)
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

// The real built-in ids of the other providers: Open Responses knows none of
// them (its extension registry is empty here), so a Type "provider" tool with
// one is unsupported and any other Type is a function tool.
func TestToolDecisionGeneratedRealIDs(t *testing.T) {
	cells := 0
	for _, sh := range toolshapes.GenerateNone(toolshapes.RealTools()) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			wire, _, warnings, _ := convertToolsToOpenResponses([]types.Tool{tool}, nil, "")
			if sh.IsFunction() {
				ft, ok := wire[0].(FunctionTool)
				if len(wire) != 1 || !ok || ft.Name != tool.Name || len(warnings) != 0 {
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

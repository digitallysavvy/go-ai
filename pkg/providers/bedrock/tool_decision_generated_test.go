package bedrock

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: on a Bedrock Anthropic model
// a tool is an Anthropic provider tool (sent as the toolSpec of its wire name
// and mapped back) if and only if its Type is "provider"
// (amazon-bedrock-prepare-tools.ts). Any other Type is a function tool under
// its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	known := map[string]bool{"anthropic.bash_20250124": true, "anthropic.memory_20250818": true}
	cells := 0
	for id, wire := range map[string]string{"anthropic.bash_20250124": "bash", "anthropic.memory_20250818": "memory"} {
		for _, sh := range toolshapes.Generate(id, known) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
				tool := sh.Tool
				res := prepareBedrockTools([]types.Tool{tool}, types.ToolChoice{}, false, "anthropic.claude-opus-5", "", nil, nil, false)
				if res.Err != nil {
					t.Fatalf("err: %v", res.Err)
				}
				var specName string
				if len(res.ToolConfig.Tools) == 1 {
					spec, _ := res.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})
					specName, _ = spec["name"].(string)
				}
				switch {
				case sh.Hosted:
					wantSpec := wire
					if tool.Name != "" && tool.Name != id {
						wantSpec = tool.Name
					}
					if tool.Name == "" {
						wantSpec = "" // TS sends tool.name as given
					}
					if len(res.ToolConfig.Tools) != 1 || specName != wantSpec || len(res.Warnings) != 0 {
						t.Fatalf("toolSpec name %q (warnings %v), want %q", specName, res.Warnings, wantSpec)
					}
				case sh.ProviderTypeUnknownID:
					if len(res.ToolConfig.Tools) != 0 || len(res.Warnings) == 0 {
						t.Fatalf("want a warning and no tool, got %v / %v", res.ToolConfig.Tools, res.Warnings)
					}
				default:
					if specName != tool.Name || len(res.Warnings) != 0 || len(res.ToolNames) != 0 {
						t.Fatalf("function tool: toolSpec name %q want %q (warnings %v, names %v)", specName, tool.Name, res.Warnings, res.ToolNames)
					}
				}
				_ = anthropic.ProviderToolID(tool) // the id is "" for every function shape
				if sh.IsFunction() && anthropic.ProviderToolID(tool) != "" {
					t.Errorf("function tool has the provider id %q", anthropic.ProviderToolID(tool))
				}
			})
		}
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

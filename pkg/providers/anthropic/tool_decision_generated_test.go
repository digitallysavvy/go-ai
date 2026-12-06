package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: a tool is sent as the
// Anthropic provider tool, and its response name mapped back, if and only if
// its Type is "provider" (TS tool.type === 'provider'). Any other Type is a
// function tool under its own name whatever the name or ProviderID looks like
// (anthropic-prepare-tools.ts:92,153).
func TestToolDecisionGenerated(t *testing.T) {
	ids := map[string]string{ // id -> Anthropic wire name
		"anthropic.bash_20250124":             "bash",
		"anthropic.text_editor_20250429":      "str_replace_based_edit_tool",
		"anthropic.code_execution_20250825":   "code_execution",
		"anthropic.memory_20250818":           "memory",
		"anthropic.tool_search_bm25_20251119": "tool_search_tool_bm25",
	}
	known := map[string]bool{}
	for id := range anthropicBuiltinToolTypes {
		known[id] = true
	}
	cells := 0
	for id, wire := range ids {
		for _, sh := range toolshapes.Generate(id, known) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
				tool := sh.Tool
				got := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
				if got.err != nil {
					t.Fatalf("err: %v", got.err)
				}
				names := newAnthropicToolNames([]types.Tool{tool})
				switch {
				case sh.Hosted:
					if len(got.tools) != 1 || got.tools[0]["type"] == nil || got.tools[0]["input_schema"] != nil {
						t.Fatalf("want the hosted tool, got %v (warnings %v)", got.tools, got.warnings)
					}
					if tool.Name != "" && names.customNames()[wire] != tool.Name {
						t.Errorf("response name %q maps to %q, want %q", wire, names.customNames()[wire], tool.Name)
					}
					if tool.Name != "" && names.providerName(tool.Name) != wire {
						t.Errorf("history name %q maps to %q, want %q", tool.Name, names.providerName(tool.Name), wire)
					}
				case sh.ProviderTypeUnknownID:
					if len(got.tools) != 0 || len(got.warnings) != 1 {
						t.Fatalf("want one unsupported warning and no tool, got %v / %v", got.tools, got.warnings)
					}
				default:
					if len(got.warnings) != 0 || len(got.tools) != 1 {
						t.Fatalf("function tool dropped or warned: %v / %v", got.tools, got.warnings)
					}
					if got.tools[0]["name"] != tool.Name || got.tools[0]["input_schema"] == nil || got.tools[0]["type"] != nil {
						b, _ := json.Marshal(got.tools)
						t.Fatalf("want a function tool named %q, got %s", tool.Name, b)
					}
					if len(got.betas) != 0 {
						t.Errorf("function tool added betas %v", got.betas)
					}
					if m := names.customNames(); m != nil {
						t.Errorf("function tool mapped a response name: %v", m)
					}
					if names.providerName(tool.Name) != tool.Name {
						t.Errorf("history name %q mapped to %q", tool.Name, names.providerName(tool.Name))
					}
					// a forced tool choice names the function as given
					if tool.Name != "" && forcedToolWireName([]types.Tool{tool}, tool.Name) != tool.Name {
						t.Errorf("forced tool choice %q sent as %q", tool.Name, forcedToolWireName([]types.Tool{tool}, tool.Name))
					}
				}
			})
		}
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}

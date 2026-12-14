package tool

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// DropProviderDefinedTools is the decision of every chat provider that has no
// hosted tools (together, fireworks, alibaba, zai, ollama, mistral chat, ...):
// only a tool of Type "provider" is dropped with a warning; a tool of any other
// Type is kept as a function tool, whatever its Name or ProviderID looks like.
func TestDropProviderDefinedToolsGenerated(t *testing.T) {
	for _, typ := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic, types.ToolTypeProviderExecuted, types.ToolTypeProviderDefined} {
		for _, name := range []string{"my_tool", "openai.code_interpreter", "xai.code_execution", "anthropic.bash_20250124", "google.code_execution"} {
			for _, pid := range []string{"", name} {
				tl := types.Tool{Type: typ, Name: name, ProviderID: pid}
				kept, warnings := DropProviderDefinedTools([]types.Tool{tl}, nil)
				if typ == types.ToolTypeProviderDefined {
					if len(kept) != 0 || len(warnings) != 1 {
						t.Errorf("Type %q Name %q ProviderID %q: kept %v warnings %v", typ, name, pid, kept, warnings)
					}
					continue
				}
				if len(kept) != 1 || kept[0].Name != name || len(warnings) != 0 {
					t.Errorf("Type %q Name %q ProviderID %q: a function tool was dropped or warned: kept %v warnings %v", typ, name, pid, kept, warnings)
				}
			}
		}
	}
}

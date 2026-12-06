package anthropic

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Anthropic is the provider whose tool-name table is exercised here
// (anthropicToolNames is its createToolNameMapping). The TS ids
// "anthropic.computer-use" and "openai.code-interpreter" are not in the Go
// table, so the same shapes use real Anthropic ids: bash_20250124 maps to
// "bash" and text_editor_20250728 to "str_replace_based_edit_tool".

func providerTool(id, name string) types.Tool {
	return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: name}
}

func functionTool(name string) types.Tool {
	return types.Tool{Type: "function", Name: name, Description: "A function tool"}
}

func toCustomToolName(n anthropicToolNames, name string) string {
	if custom, ok := n.customNames()[name]; ok {
		return custom
	}
	return name
}

func expectMapping(t *testing.T, n anthropicToolNames, call, in, want string) {
	t.Helper()
	var got string
	if call == "toProviderToolName" {
		got = n.providerName(in)
	} else {
		got = toCustomToolName(n, in)
	}
	if got != want {
		t.Errorf("%s(%q) = %q, want %q", call, in, got, want)
	}
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should create mappings for provider-defined tools
func TestTSCreateToolNameMappingProviderDefinedTools(t *testing.T) {
	n := newAnthropicToolNames([]types.Tool{
		providerTool("anthropic.bash_20250124", "custom-computer-tool"),
		providerTool("anthropic.text_editor_20250728", "custom-code-tool"),
	})
	expectMapping(t, n, "toProviderToolName", "custom-computer-tool", "bash")
	expectMapping(t, n, "toProviderToolName", "custom-code-tool", "str_replace_based_edit_tool")
	expectMapping(t, n, "toCustomToolName", "bash", "custom-computer-tool")
	expectMapping(t, n, "toCustomToolName", "str_replace_based_edit_tool", "custom-code-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should ignore function tools
func TestTSCreateToolNameMappingIgnoresFunctionTools(t *testing.T) {
	n := newAnthropicToolNames([]types.Tool{functionTool("my-function-tool")})
	expectMapping(t, n, "toProviderToolName", "my-function-tool", "my-function-tool")
	expectMapping(t, n, "toCustomToolName", "my-function-tool", "my-function-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should return input name when tool is not in providerToolNames
func TestTSCreateToolNameMappingUnknownToolReturnsInput(t *testing.T) {
	n := newAnthropicToolNames([]types.Tool{providerTool("unknown.tool", "custom-tool")})
	expectMapping(t, n, "toProviderToolName", "custom-tool", "custom-tool")
	expectMapping(t, n, "toCustomToolName", "unknown-name", "unknown-name")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should return input name when mapping does not exist
func TestTSCreateToolNameMappingMissingMappingReturnsInput(t *testing.T) {
	n := newAnthropicToolNames([]types.Tool{providerTool("anthropic.bash_20250124", "custom-computer-tool")})
	expectMapping(t, n, "toProviderToolName", "non-existent-tool", "non-existent-tool")
	expectMapping(t, n, "toCustomToolName", "non-existent-provider-tool", "non-existent-provider-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should handle empty tools array
func TestTSCreateToolNameMappingEmptyTools(t *testing.T) {
	n := newAnthropicToolNames(nil)
	expectMapping(t, n, "toProviderToolName", "any-tool", "any-tool")
	expectMapping(t, n, "toCustomToolName", "any-tool", "any-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should handle mixed function and provider-defined tools
func TestTSCreateToolNameMappingMixedTools(t *testing.T) {
	n := newAnthropicToolNames([]types.Tool{
		functionTool("function-tool"),
		providerTool("anthropic.bash_20250124", "provider-tool"),
	})
	expectMapping(t, n, "toProviderToolName", "function-tool", "function-tool")
	expectMapping(t, n, "toCustomToolName", "function-tool", "function-tool")
	expectMapping(t, n, "toProviderToolName", "provider-tool", "bash")
	expectMapping(t, n, "toCustomToolName", "bash", "provider-tool")
}

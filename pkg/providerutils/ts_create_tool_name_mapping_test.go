package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func providerTool(id, name string) types.Tool {
	return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: name}
}

func functionTool(name string) types.Tool {
	return types.Tool{Type: "function", Name: name, Description: "A function tool"}
}

// table is the providerToolNames of the cases: two ids with names and one the
// test leaves out.
func table(id string) (string, bool) {
	switch id {
	case "anthropic.computer-use":
		return "computer_use", true
	case "openai.code-interpreter":
		return "code_interpreter", true
	}
	return "", false
}

func newMapping(tools []types.Tool) *ToolNameMapping { return NewToolNameMapping(tools, table) }

func expectMapping(t *testing.T, n *ToolNameMapping, call, in, want string) {
	t.Helper()
	var got string
	if call == "toProviderToolName" {
		got = n.ToProviderToolName(in)
	} else {
		got = n.ToCustomToolName(in)
	}
	if got != want {
		t.Errorf("%s(%q) = %q, want %q", call, in, got, want)
	}
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should create mappings for provider-defined tools
func TestTSCreateToolNameMappingProviderDefinedTools(t *testing.T) {
	n := newMapping([]types.Tool{
		providerTool("anthropic.computer-use", "custom-computer-tool"),
		providerTool("openai.code-interpreter", "custom-code-tool"),
	})
	expectMapping(t, n, "toProviderToolName", "custom-computer-tool", "computer_use")
	expectMapping(t, n, "toProviderToolName", "custom-code-tool", "code_interpreter")
	expectMapping(t, n, "toCustomToolName", "computer_use", "custom-computer-tool")
	expectMapping(t, n, "toCustomToolName", "code_interpreter", "custom-code-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should ignore function tools
func TestTSCreateToolNameMappingIgnoresFunctionTools(t *testing.T) {
	n := newMapping([]types.Tool{functionTool("my-function-tool")})
	expectMapping(t, n, "toProviderToolName", "my-function-tool", "my-function-tool")
	expectMapping(t, n, "toCustomToolName", "my-function-tool", "my-function-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should return input name when tool is not in providerToolNames
func TestTSCreateToolNameMappingUnknownToolReturnsInput(t *testing.T) {
	n := newMapping([]types.Tool{providerTool("unknown.tool", "custom-tool")})
	expectMapping(t, n, "toProviderToolName", "custom-tool", "custom-tool")
	expectMapping(t, n, "toCustomToolName", "unknown-name", "unknown-name")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should return input name when mapping does not exist
func TestTSCreateToolNameMappingMissingMappingReturnsInput(t *testing.T) {
	n := newMapping([]types.Tool{providerTool("anthropic.computer-use", "custom-computer-tool")})
	expectMapping(t, n, "toProviderToolName", "non-existent-tool", "non-existent-tool")
	expectMapping(t, n, "toCustomToolName", "non-existent-provider-tool", "non-existent-provider-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should handle empty tools array
func TestTSCreateToolNameMappingEmptyTools(t *testing.T) {
	n := newMapping(nil)
	expectMapping(t, n, "toProviderToolName", "any-tool", "any-tool")
	expectMapping(t, n, "toCustomToolName", "any-tool", "any-tool")
}

// TS: packages/provider-utils/src/create-tool-name-mapping.test.ts :: createToolNameMapping > should handle mixed function and provider-defined tools
func TestTSCreateToolNameMappingMixedTools(t *testing.T) {
	n := newMapping([]types.Tool{
		functionTool("function-tool"),
		providerTool("anthropic.computer-use", "provider-tool"),
	})
	expectMapping(t, n, "toProviderToolName", "function-tool", "function-tool")
	expectMapping(t, n, "toCustomToolName", "function-tool", "function-tool")
	expectMapping(t, n, "toProviderToolName", "provider-tool", "computer_use")
	expectMapping(t, n, "toCustomToolName", "computer_use", "provider-tool")
}

// A function tool is never a provider tool, whatever its name: TS checks
// tool.type === 'provider'.
func TestToolNameMappingFunctionToolNamedLikeAProviderIDIsIgnored(t *testing.T) {
	n := newMapping([]types.Tool{functionTool("anthropic.computer-use")})
	expectMapping(t, n, "toProviderToolName", "anthropic.computer-use", "anthropic.computer-use")
	expectMapping(t, n, "toCustomToolName", "computer_use", "computer_use")
	if n.CustomToolNames() != nil {
		t.Fatalf("CustomToolNames = %v, want nil", n.CustomToolNames())
	}
}

// With no tools nothing maps (also a nil mapping), even a provider id.
func TestToolNameMappingNoToolsMapsNothing(t *testing.T) {
	for _, n := range []*ToolNameMapping{newMapping(nil), nil} {
		expectMapping(t, n, "toProviderToolName", "anthropic.computer-use", "anthropic.computer-use")
		expectMapping(t, n, "toCustomToolName", "computer_use", "computer_use")
	}
}

// A Go provider tool with a Name and no ProviderID is identified by its Name.
func TestToolNameMappingProviderToolWithoutProviderIDUsesName(t *testing.T) {
	n := newMapping([]types.Tool{{Type: types.ToolTypeProviderDefined, Name: "anthropic.computer-use"}})
	expectMapping(t, n, "toProviderToolName", "anthropic.computer-use", "computer_use")
	expectMapping(t, n, "toCustomToolName", "computer_use", "anthropic.computer-use")
}

// Two tools with the same id: the last one names it (TS assigns in order).
func TestToolNameMappingDuplicateIDLastWins(t *testing.T) {
	n := newMapping([]types.Tool{providerTool("anthropic.computer-use", "first"), providerTool("anthropic.computer-use", "second")})
	expectMapping(t, n, "toCustomToolName", "computer_use", "second")
	expectMapping(t, n, "toProviderToolName", "first", "computer_use")
}

// A tool that is not Type "provider" (no Type, "function", "dynamic") is a
// function tool and never maps, whatever its name or ProviderID looks like: a
// name chosen by a caller or by an MCP server must not select a provider tool.
func TestToolNameMappingOnlyTypeProviderMaps(t *testing.T) {
	for _, typ := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic, types.ToolTypeProviderExecuted} {
		n := newMapping([]types.Tool{{Type: typ, Name: "anthropic.computer-use"}, {Type: typ, Name: "x", ProviderID: "anthropic.computer-use"}})
		expectMapping(t, n, "toProviderToolName", "anthropic.computer-use", "anthropic.computer-use")
		expectMapping(t, n, "toCustomToolName", "computer_use", "computer_use")
		if n.CustomToolNames() != nil {
			t.Fatalf("Type %q: CustomToolNames = %v, want nil", typ, n.CustomToolNames())
		}
	}
	// A typeless tool with an ordinary name adds nothing either.
	n := newMapping([]types.Tool{{Name: "my-tool"}})
	expectMapping(t, n, "toProviderToolName", "my-tool", "my-tool")
}

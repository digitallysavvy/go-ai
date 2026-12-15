package responses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The TS web search tool of the allowedTools describe is registered under the
// custom name "search"; its canonical provider name is "web_search".
func tsportWebSearchTool() types.Tool {
	return types.Tool{Type: types.ToolTypeProviderDefined, Name: "search", ProviderID: "openai.web_search"}
}

func TestTSPortAllowedToolsCanonicalNames(t *testing.T) {
	// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > allowedTools provider option > should resolve a built-in tool by its canonical provider name
	t.Run("should resolve a built-in tool by its canonical provider name", func(t *testing.T) {
		choice, _, err := ResolveAllowedTools([]types.Tool{tsportWebSearchTool()}, []string{"web_search"}, "")
		if err != nil {
			t.Fatal(err)
		}
		want := &AllowedToolsToolChoice{Type: "allowed_tools", Mode: "auto", Tools: []AllowedToolsToolEntry{{Type: "web_search"}}}
		if !reflect.DeepEqual(choice, want) {
			t.Fatalf("choice = %#v, want %#v", choice, want)
		}
	})

	// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > allowedTools provider option > should prefer the user tool name over a canonical name alias on collision
	t.Run("should prefer the user tool name over a canonical name alias on collision", func(t *testing.T) {
		tools := []types.Tool{{Type: types.ToolTypeFunction, Name: "web_search", Description: "A function that happens to be named web_search",
			Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}, tsportWebSearchTool()}
		choice, warnings, err := ResolveAllowedTools(tools, []string{"web_search"}, "")
		if err != nil {
			t.Fatal(err)
		}
		want := &AllowedToolsToolChoice{Type: "allowed_tools", Mode: "auto", Tools: []AllowedToolsToolEntry{{Type: "function", Name: "web_search"}}}
		if !reflect.DeepEqual(choice, want) {
			t.Fatalf("choice = %#v, want %#v", choice, want)
		}
		wantWarnings := []types.Warning{{Type: "unsupported", Feature: `allowedTools entry "web_search"`,
			Details: "this name is both a tool name and the provider tool name of another tool in this request; the tool with this name is allowed"}}
		if !reflect.DeepEqual(warnings, wantWarnings) {
			t.Fatalf("warnings = %#v, want %#v", warnings, wantWarnings)
		}
	})
}

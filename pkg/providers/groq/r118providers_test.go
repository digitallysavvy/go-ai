package groq

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: a provider tool chosen by an id spelling reaches the wire under its Name.
func TestR118providersGroqProviderToolChoiceUsesName(t *testing.T) {
	tool := BrowserSearchTool()
	for _, name := range []string{tool.Name, tool.ProviderID, "browser_search"} {
		_, choice, _ := prepareTools("openai/gpt-oss-20b", []types.Tool{tool}, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name})
		b, _ := json.Marshal(choice)
		if !strings.Contains(string(b), `"name":"`+tool.Name+`"`) {
			t.Errorf("%q: tool_choice %s does not name %q", name, b, tool.Name)
		}
	}
}

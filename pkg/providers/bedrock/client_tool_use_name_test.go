package bedrock

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
)

// The toolSpec name of a typed Anthropic tool ("bash") is mapped back to the
// tool's Name for the model's calls, unless a function tool of the request has
// that exact name: that call belongs to the function tool.
func TestClientToolUseNotRedirectedToTypedTool(t *testing.T) {
	fn := types.Tool{Type: types.ToolTypeDynamic, Name: "bash", Description: "mcp", Parameters: map[string]interface{}{"type": "object"}}
	typed := anthropictools.Bash20250124()
	with := prepareBedrockTools([]types.Tool{fn, typed}, types.ToolChoice{}, false, "anthropic.claude-opus-5", "", nil, nil, false)
	if got := bedrockToolName("bash", with.ToolNames); got != "bash" {
		t.Fatalf("with a function tool bash: call surfaced as %q, want bash", got)
	}
	without := prepareBedrockTools([]types.Tool{typed}, types.ToolChoice{}, false, "anthropic.claude-opus-5", "", nil, nil, false)
	if got := bedrockToolName("bash", without.ToolNames); got != typed.Name {
		t.Fatalf("typed tool only: call surfaced as %q, want %q", got, typed.Name)
	}
}

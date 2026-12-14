package prompt

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS getAnthropicToolsetNames selects toolset tools by id (tool.type ===
// 'provider') and keys the result by the caller's tool name; a tool of any
// other Type is a function tool whatever its name.
func TestR74Integ_AnthropicToolsetNamesByID(t *testing.T) {
	got := AnthropicToolsetNames([]types.Tool{
		{Name: "anthropic.computer_toolset_20260801"},
		{Name: "desktop", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.computer_toolset_20260801"},
		{Name: "anthropic.bash_20250124"},
		{Name: "other", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.bash_20250124"},
	})
	want := map[string]string{"desktop": "computer"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toolset names = %v, want %v", got, want)
	}
}

package replicate

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: the language model sends no tools; the call says so.
func TestR118providersReplicateToolWarnings(t *testing.T) {
	tools := []types.Tool{{Name: "t1"}}
	for _, c := range []struct {
		name string
		opts provider.GenerateOptions
		want []string
	}{
		{"none", provider.GenerateOptions{}, nil},
		{"tools", provider.GenerateOptions{Tools: tools}, []string{"tools"}},
		{"choice", provider.GenerateOptions{Tools: tools, ToolChoice: types.ToolChoice{Type: types.ToolChoiceRequired}}, []string{"tools", "toolChoice"}},
		{"choice-only", provider.GenerateOptions{ToolChoice: types.ToolChoice{Type: types.ToolChoiceNone}}, []string{"toolChoice"}},
	} {
		got := unsupportedToolWarnings(&c.opts)
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i].Feature != c.want[i] || got[i].Type != "unsupported" {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
			}
		}
	}
}

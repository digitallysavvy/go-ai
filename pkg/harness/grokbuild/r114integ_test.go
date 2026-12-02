package grokbuild

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r114integPanicker struct{}

func (r114integPanicker) MarshalJSON() ([]byte, error) { panic("r114 marshal boom") }

// Round 114 integrator (revcore CR 3): a question tool result whose value has
// a panicking MarshalJSON is an error, not a panic.
func TestR114integParseQuestionsOutputMarshalPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	out := types.ToolResultContent{Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: r114integPanicker{}}}
	if _, err := parseQuestionsOutput(out); err == nil {
		t.Fatal("want an error")
	}
}

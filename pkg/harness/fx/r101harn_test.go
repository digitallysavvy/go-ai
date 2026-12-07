package fx

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS toFxToolResult: `output.reason ?? 'Tool execution was denied.'` keeps a
// given "" and defaults only an unset reason.
func TestR101harnToToolResultDeniedReasonDefaultsOnlyWhenUnset(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  types.ToolResultOutput
		want string
	}{
		{"unset", types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}, "Tool execution was denied."},
		{"given empty", types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, ReasonSet: true}, ""},
		{"given text", types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "no"}, "no"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := toToolResult(harness.ToolResultSubmission{ToolCallID: "c1", ToolResult: &harness.ModelToolResult{Type: "tool-result", ToolCallID: "c1", Output: tc.out}})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != tc.want {
				t.Fatalf("text = %q, want %q", res.Text, tc.want)
			}
		})
	}
}

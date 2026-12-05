package harness

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS run-prompt.ts denies an approved-false host tool with
// `{ type: 'execution-denied', reason: continuation.reason }`, and
// JSON.stringify keeps a given "" there: a given empty reason (ReasonSet) is
// in the output the runtime receives and in the model tool result; an unset
// reason is in neither.
func TestR101harnDeniedHostToolContinuationKeepsGivenEmptyReason(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cont    types.ToolApprovalResponseContent
		wantKey bool
		want    string
	}{
		{"given empty", types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c1", ReasonSet: true}, true, ""},
		{"unset", types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c1"}, false, ""},
		{"given text", types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c1", Reason: "no"}, true, "no"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{})
			clientTool := types.Tool{Name: "ask", Parameters: map[string]interface{}{"type": "object"}}
			tools := map[string]types.Tool{"ask": clientTool}
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
				Tools: tools, ActiveTools: tools,
				PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "a1", ToolCallID: "c1", ToolName: "ask", Input: `{}`, Kind: PendingToolApprovalCustom}},
				ToolApprovalContinuations: []types.ToolApprovalResponseContent{tc.cont},
			})
			drainRunPrompt(t, out)
			if len(mock.toolResults) != 1 {
				t.Fatalf("toolResults = %+v", mock.toolResults)
			}
			got, _ := mock.toolResults[0].Output.(map[string]interface{})
			reason, has := got["reason"]
			if got["type"] != "execution-denied" || has != tc.wantKey || (has && reason != tc.want) {
				t.Fatalf("Output = %#v, want key present=%v value %q", mock.toolResults[0].Output, tc.wantKey, tc.want)
			}
			mr, ok := mock.toolResults[0].ToolResult.(*ModelToolResult)
			if !ok || mr.Output.HasReason() != tc.wantKey || mr.Output.Reason != tc.want {
				t.Fatalf("ToolResult = %#v", mock.toolResults[0].ToolResult)
			}
		})
	}
}

// TS unwrapToolResultOutput keeps `reason` of an execution-denied output as
// given, so a client-supplied `reason: ""` stays on the output.
func TestR101harnUnwrapExecutionDeniedKeepsGivenEmptyReason(t *testing.T) {
	out, isErr := unwrapToolResultOutput(types.ToolResultContent{Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, ReasonSet: true}})
	m, _ := out.(map[string]interface{})
	if v, has := m["reason"]; !has || v != "" || isErr {
		t.Fatalf("output = %#v isError=%v", out, isErr)
	}
	out, _ = unwrapToolResultOutput(types.ToolResultContent{Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}})
	if m, _ := out.(map[string]interface{}); len(m) != 1 {
		t.Fatalf("output = %#v, want only the type", out)
	}
}

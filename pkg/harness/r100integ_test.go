package harness

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS run-prompt.ts forwards the continuation's `reason` to
// submitToolApproval and to the tool-approval-response chunk: a given empty
// reason (ReasonSet) stays given on both.
func TestR100integBuiltinApprovalContinuationKeepsGivenEmptyReason(t *testing.T) {
	yes := true
	for _, tc := range []struct {
		name string
		cont types.ToolApprovalResponseContent
		want bool
	}{
		{"given empty", types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c1", Approved: false, ReasonSet: true}, true},
		{"unset", types.ToolApprovalResponseContent{ApprovalID: "a1", ToolCallID: "c1", Approved: false}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{
				continueScript: func(submit func(string, interface{})) []StreamPart {
					stop := FinishReason{Unified: FinishReasonStop}
					return []StreamPart{
						&FinishStepPart{FinishReason: stop, Usage: stringUsage(1, 1)},
						&FinishPart{FinishReason: stop, TotalUsage: stringUsage(1, 1)},
					}
				},
			})
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
				PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "a1", ToolCallID: "c1", ToolName: "bash", Input: `{}`, Kind: PendingToolApprovalBuiltin, ProviderExecuted: &yes}},
				ToolApprovalContinuations: []types.ToolApprovalResponseContent{tc.cont},
			})
			chunks := drainRunPrompt(t, out)
			if len(mock.toolApprovals) != 1 || mock.toolApprovals[0].ReasonSet != tc.want || mock.toolApprovals[0].Reason != "" {
				t.Fatalf("submitted approvals = %+v", mock.toolApprovals)
			}
			responses := chunksOfType(chunks, provider.ChunkTypeToolApprovalResponse)
			if len(responses) != 1 || responses[0].ToolApprovalResponse.HasReason() != tc.want {
				t.Fatalf("approval-response chunks = %+v", responses)
			}
		})
	}
}

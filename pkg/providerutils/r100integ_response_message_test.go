package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS toResponseMessages keeps the approval request's `reason`, a given ""
// included.
func TestR100integResponseMessagesKeepApprovalRequestEmptyReason(t *testing.T) {
	for _, given := range []bool{true, false} {
		msgs := ConvertToResponseMessages(nil, []types.ContentPart{
			types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"},
			types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1", ReasonSet: given},
		}, nil)
		found := false
		for _, m := range msgs {
			for _, p := range m.Content {
				if req, ok := p.(types.ToolApprovalRequestContent); ok {
					found = true
					if req.HasReason() != given {
						t.Fatalf("given=%v: request = %+v", given, req)
					}
				}
			}
		}
		if !found {
			t.Fatalf("no approval request in %+v", msgs)
		}
	}
}

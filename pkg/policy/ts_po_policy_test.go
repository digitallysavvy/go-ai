package policy

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: opaPolicy with several tool calls in one response > counts an earlier tool call whose ID a completed tool call already used
func TestTSPOCountsEarlierCallWhoseIDACompletedCallUsed(t *testing.T) {
	// Some providers number the tool calls of every response from zero.
	approval := OPAPolicy(portcarryBudget(100, false), OPAPolicyOptions{Path: "p"})
	conversation := append(portcarryMessages(),
		types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-0", ToolName: "charge", Arguments: map[string]interface{}{"amount": 60.0}},
		}},
		types.Message{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "call-0", ToolName: "charge", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}},
		}})
	a := portcarryApprove(approval, portcarryCharge("call-0", 30), conversation)
	b := portcarryApprove(approval, portcarryCharge("call-1", 30), conversation)
	if portcarryStatus(a) != "approved/" || portcarryStatus(b) != "denied/conversation budget exceeded" {
		t.Fatalf("decisions %v %v", a, b)
	}
}

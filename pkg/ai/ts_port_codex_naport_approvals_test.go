package ai

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/stretchr/testify/require"
)

// TS key: 57fe3c68e789
// TS: packages/ai/src/generate-text/validate-tool-approvals.node.test.ts :: should keep approvals for structurally equal cross-realm inputs
func TestTSPortCodexNaportStructurallyEqualApprovalInput(t *testing.T) {
	input := map[string]interface{}{
		"name": "Joris Janssens", "birthDate": "1980-02-10", "aliases": []string{"JJ"},
	}
	tool := types.Tool{
		Name: "addPerson",
		Parameters: schema.NewSimpleJSONSchema(map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name":      map[string]interface{}{"type": "string"},
				"birthDate": map[string]interface{}{"type": []string{"string", "null"}},
				"aliases": map[string]interface{}{
					"type": "array", "items": map[string]interface{}{"type": "string"},
				},
			},
			"required": []string{"name", "aliases"},
		}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
	result, err := ValidateApprovedToolApprovals(t.Context(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{{
			ApprovalRequest:  types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"},
			ApprovalResponse: types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
			ToolCall:         types.ToolCall{ID: "call-1", ToolName: "addPerson", Arguments: input},
		}},
		Tools: []types.Tool{tool}, Messages: []types.Message{},
		ToolsContext: map[string]interface{}{}, RuntimeContext: map[string]interface{}{},
	})
	require.NoError(t, err)
	require.Len(t, result.ApprovedToolApprovals, 1)
	require.Empty(t, result.InvalidToolApprovals)
}

// TS key: b345c7d250ff
// TS: packages/ai/src/util/is-deep-equal-data.test.ts :: should handle date object comparisons correctly
func TestTSPortCodexNaportDeepEqualDateValues(t *testing.T) {
	date1 := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	date2 := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	date3 := time.Date(2000, time.January, 2, 0, 0, 0, 0, time.UTC)
	require.True(t, isDeepEqualJSONData(date1, date2))
	require.False(t, isDeepEqualJSONData(date1, date3))
}

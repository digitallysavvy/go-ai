package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsp7VTATool(execute bool) types.Tool {
	tool := types.Tool{Name: "tool1", Parameters: valueStringSchema()}
	if execute {
		tool.Execute = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}
	}
	return tool
}

func tsp7VTAApproval(id string, input map[string]interface{}, sig string) CollectedToolApproval {
	return CollectedToolApproval{
		ApprovalRequest:  types.ToolApprovalRequestContent{ApprovalID: id, ToolCallID: "call-1", Signature: sig},
		ApprovalResponse: types.ToolApprovalResponseContent{ApprovalID: id, Approved: true},
		ToolCall:         types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: input},
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > should move approvals to denied when the approval policy denies them
func TestTSPortCore7_ValidateApprovalsPolicyDenies(t *testing.T) {
	res, err := ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-1", map[string]interface{}{"value": "test"}, "")},
		Tools:                 []types.Tool{tsp7VTATool(true)},
		// server-side policy denies the call regardless of the client's response
		ToolApproval: map[string]interface{}{"tool1": "denied"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ApprovedToolApprovals) != 0 || len(res.DeniedToolApprovals) != 1 || res.DeniedToolApprovals[0].ApprovalResponse.Approved {
		t.Fatalf("result = %+v", res)
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > signature verification (experimental_toolApprovalSecret) > should pass when the signature is valid
func TestTSPortCore7_ValidateApprovalsValidSignature(t *testing.T) {
	secret := []byte("test-secret-for-signature")
	input := map[string]interface{}{"value": "test"}
	sig, err := SignToolApproval(secret, "approval-signed", "call-1", "tool1", input)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-signed", input, sig)},
		Tools:                 []types.Tool{tsp7VTATool(true)},
		ToolApprovalSecret:    secret,
	})
	if err != nil || len(res.ApprovedToolApprovals) != 1 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > signature verification (experimental_toolApprovalSecret) > should throw when the signature is missing and secret is configured
func TestTSPortCore7_ValidateApprovalsMissingSignature(t *testing.T) {
	_, err := ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-1", map[string]interface{}{"value": "test"}, "")},
		Tools:                 []types.Tool{tsp7VTATool(true)},
		ToolApprovalSecret:    []byte("test-secret-for-signature"),
	})
	if err == nil || !strings.Contains(err.Error(), "missing signature") || !IsInvalidToolApprovalSignatureError(err) {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > signature verification (experimental_toolApprovalSecret) > should throw when the signature is invalid (tampered input)
func TestTSPortCore7_ValidateApprovalsTamperedInput(t *testing.T) {
	secret := []byte("test-secret-for-signature")
	sig, err := SignToolApproval(secret, "approval-1", "call-1", "tool1", map[string]interface{}{"value": "original"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-1", map[string]interface{}{"value": "tampered"}, sig)},
		Tools:                 []types.Tool{tsp7VTATool(true)},
		ToolApprovalSecret:    secret,
	})
	if err == nil || !strings.Contains(err.Error(), "invalid signature") || !IsInvalidToolApprovalSignatureError(err) {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > signature verification (experimental_toolApprovalSecret) > should ignore signature when no secret is configured (forward compatible)
func TestTSPortCore7_ValidateApprovalsSignatureIgnoredWithoutSecret(t *testing.T) {
	res, err := ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-1", map[string]interface{}{"value": "test"}, "some-random-signature")},
		Tools:                 []types.Tool{tsp7VTATool(true)},
	})
	if err != nil || len(res.ApprovedToolApprovals) != 1 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

// TS: packages/ai/src/generate-text/validate-tool-approvals.test.ts :: validateApprovedToolApprovals > signature verification (experimental_toolApprovalSecret) > should not transform a signed input after verification when schema input metadata is missing
func TestTSPortCore7_ValidateApprovalsSignedInputNotTransformedWithoutSchemaInput(t *testing.T) {
	secret := []byte("test-secret-for-signature")
	// z.object({ value: z.number().transform(value => value + 1) })
	tool := types.Tool{
		Name:       "tool1",
		Parameters: map[string]interface{}{"type": "object"},
		ValidateInput: func(v interface{}) (interface{}, error) {
			m, _ := v.(map[string]interface{})
			n, ok := m["value"].(float64)
			if !ok {
				return nil, errors.New("value must be a number")
			}
			return map[string]interface{}{"value": n + 1}, nil
		},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
	input := map[string]interface{}{"value": float64(1)}
	sig, err := SignToolApproval(secret, "approval-signed", "call-1", "tool1", input)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ValidateApprovedToolApprovals(context.Background(), ValidateApprovedToolApprovalsOptions{
		ApprovedToolApprovals: []CollectedToolApproval{tsp7VTAApproval("approval-signed", input, sig)},
		Tools:                 []types.Tool{tool},
		ToolApprovalSecret:    secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ApprovedToolApprovals) != 0 || len(res.InvalidToolApprovals) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got := res.InvalidToolApprovals[0].ToolCall.Arguments; !reflect.DeepEqual(got, map[string]interface{}{"value": float64(1)}) {
		t.Fatalf("invalid approval input = %#v", got)
	}
	if msg := res.InvalidToolApprovals[0].Error.Error(); !strings.Contains(msg, "does not match the validated schema output") {
		t.Fatalf("error = %q", msg)
	}
}

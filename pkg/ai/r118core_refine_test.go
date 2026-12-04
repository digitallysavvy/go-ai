package ai

// Round 118 core: panic / Goexit / error / block cells for the two tool input
// refiner fields the callback lint listed as uncovered:
// ValidateApprovedToolApprovalsOptions.RefineToolInput and
// ValidateUIMessagesOptions.ExperimentalRefineToolInput. Both entries call
// the refiner on the CALLER's goroutine (ruling: a foreground panic keeps
// propagating). Oracle: a panic reaches the caller (recoverable) and is never
// taken for a refiner that approved; Goexit ends only the caller's goroutine;
// an error fails the approval / validation; a refiner blocked on the ctx ends
// with the caller's cancel; no goroutine is left.

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r118coreRefiner(kind string) ToolInputRefiner {
	return func(ctx context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
		switch kind {
		case "return-error":
			return nil, errors.New("refiner failed")
		case "block":
			<-ctx.Done()
			return nil, ctx.Err()
		case "goexit":
			runtime.Goexit()
		case "panic-error":
			panic(errors.New("refiner panic"))
		case "panic-string":
			panic("refiner panic")
		case "panic-nil":
			panic(nil)
		}
		return o.ToolCall.Arguments, nil
	}
}

func TestR118coreRefineToolInputCells(t *testing.T) {
	kinds := []string{"none", "return-error", "block", "goexit", "panic-error", "panic-string", "panic-nil"}
	entries := []string{"ValidateApprovedToolApprovals.RefineToolInput", "ValidateUIMessages.ExperimentalRefineToolInput", "SafeValidateUIMessages.ExperimentalRefineToolInput"}
	for _, entry := range entries {
		for _, kind := range kinds {
			entry, kind := entry, kind
			t.Run(entry+"/"+kind, func(t *testing.T) {
				snap := gosnap.Take()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if kind == "block" {
					time.AfterFunc(50*time.Millisecond, cancel)
				}
				refiners := map[string]ToolInputRefiner{"tool1": r118coreRefiner(kind)}
				tool := types.Tool{Name: "tool1", Parameters: valueStringSchema(), Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "ok", nil
				}}
				var (
					accepted  bool
					err       error
					recovered bool
					finished  bool
				)
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer func() {
						if r := recover(); r != nil {
							recovered = true
						}
					}()
					switch entry {
					case "ValidateApprovedToolApprovals.RefineToolInput":
						a := CollectedToolApproval{
							ApprovalRequest:  types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1", InputSchemaInput: map[string]interface{}{"value": "v"}},
							ApprovalResponse: types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true},
							ToolCall:         types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "v"}},
						}
						var res ValidateApprovedToolApprovalsResult
						res, err = ValidateApprovedToolApprovals(ctx, ValidateApprovedToolApprovalsOptions{ApprovedToolApprovals: []CollectedToolApproval{a}, Tools: []types.Tool{tool}, RefineToolInput: refiners})
						accepted = len(res.ApprovedToolApprovals) == 1
						if len(res.InvalidToolApprovals) > 0 && err == nil {
							err = res.InvalidToolApprovals[0].Error
						}
					default:
						opts := ValidateUIMessagesOptions{
							Messages: json.RawMessage(`[{"id":"1","role":"assistant","parts":[{"type":"tool-tool1","toolCallId":"call-1","state":"approval-responded","input":{"value":"v"},"approval":{"id":"approval-1","approved":true,"inputSchemaInput":{"value":"v"}}}]}]`),
							Tools:    []types.Tool{tool}, ExperimentalRefineToolInput: refiners,
						}
						if entry == "SafeValidateUIMessages.ExperimentalRefineToolInput" {
							r := SafeValidateUIMessages(ctx, opts)
							accepted, err = r.Success, r.Error
						} else {
							var msgs []UIMessage
							msgs, err = ValidateUIMessages(ctx, opts)
							accepted = err == nil && len(msgs) == 1
						}
					}
					finished = true
				}()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
					t.Fatal("hang")
				}
				switch kind {
				case "none":
					if !finished || !accepted || err != nil {
						t.Errorf("a refiner that returns the input must accept: finished=%v accepted=%v err=%v", finished, accepted, err)
					}
				case "return-error", "block":
					if !finished || accepted || err == nil {
						t.Errorf("must fail with an error: finished=%v accepted=%v err=%v", finished, accepted, err)
					}
				case "goexit":
					if finished || recovered || accepted {
						t.Errorf("goexit must end only the caller's goroutine: finished=%v recovered=%v accepted=%v", finished, recovered, accepted)
					}
				default:
					// a panic reaches the caller, or becomes an error; it is never an acceptance
					if accepted || (!recovered && err == nil) {
						t.Errorf("panic taken for success: recovered=%v accepted=%v err=%v", recovered, accepted, err)
					}
				}
				snap.Settled(t)
			})
		}
	}
}

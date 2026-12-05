package workflow

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Resume of a replayed approval response, over the generated call-level
// spellings of r116rpSpellings:
//   - the user DENIED: the tool never runs, whatever the configuration is
//     (even one that no package understands), and the model receives an
//     execution-denied result carrying the user's reason (TS
//     processToolApprovals: denied approvals become execution-denied
//     tool results);
//   - the user APPROVED but the configuration denies: the tool never runs and
//     the model sees a non-empty error text (the policy's reason, else the
//     approval response's, else "Tool approval denied", TS `policyDenied[0]
//     .approvalResponse.reason ?? 'Tool approval denied'`; an unsupported
//     configuration shows its error) or the resume fails; a configuration that no package
//     understands never lets the replay run.
func r116rpResumeMessages(approved bool, reason string) []types.Message {
	resp := types.ToolApprovalResponseContent{ApprovalID: "approval-c1", Approved: approved}
	if reason != "" {
		resp.Reason = reason
		resp.ReasonSet = true
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-c1", ToolCallID: "c1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{resp}},
	}
}

func r116rpResultOutput(msgs []types.Message) *types.ToolResultOutput {
	for _, m := range msgs {
		for _, p := range m.Content {
			if r, ok := p.(types.ToolResultContent); ok && r.ToolCallID == "c1" {
				return r.Output
			}
		}
	}
	return nil
}

func TestR116revpolicyResumeAfterDenialAndAfterPolicyDenial(t *testing.T) {
	var problems []string
	for _, sp := range r116rpSpellings() {
		for _, mode := range []string{"user-denied", "user-approved"} {
			executed := false
			tool := types.Tool{Name: "t", ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed = true
					return "ran", nil
				}}
			msgs := r116rpResumeMessages(mode == "user-approved", "because")
			var out []types.Message
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("PANIC %v", r)
					}
				}()
				out, _, err = processWorkflowApprovalResume(context.Background(), workflowApprovalResumeOptions{
					messages: msgs, tools: []types.Tool{tool}, toolApproval: sp.cfg,
				})
			}()
			bad := func(s string) { problems = append(problems, fmt.Sprintf("%s %s: %s", sp.name, mode, s)) }
			if err != nil && strings.HasPrefix(err.Error(), "PANIC") {
				bad(err.Error())
				continue
			}
			switch mode {
			case "user-denied":
				if executed {
					bad("the tool ran after the user denied it")
				}
				o := r116rpResultOutput(out)
				if err != nil || o == nil || o.Type != types.ToolResultOutputExecutionDenied || o.Reason != "because" {
					bad(fmt.Sprintf("want an execution-denied result with the user's reason, got err=%v output=%+v", err, o))
				}
			case "user-approved":
				if r116rpBlocks(sp.intent) && sp.intent != r116rpUser && executed {
					bad("the tool ran although the configuration denies it (" + string(sp.intent) + ")")
				}
				if sp.intent == r116rpDenied && !executed && err == nil {
					o := r116rpResultOutput(out)
					if o == nil || o.Type != types.ToolResultOutputErrorText || fmt.Sprint(o.Value) == "" {
						bad(fmt.Sprintf("the model does not see the denial: %+v", o))
					}
				}
			}
		}
	}
	if len(problems) > 0 {
		t.Fatalf("%d mismatches:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

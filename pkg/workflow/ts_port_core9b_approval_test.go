package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// workflow-agent-approval.test.ts. The TS mock model is wfScriptModel (first
// response, then lastContent); run is tsp9bRun; Zod transforms are Go
// ExperimentalRefineToolInput refiners (the Go form of a schema transform).

var tsp9bPrompt = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Perform the action."}}}}

func tsp9bApprovalCall(id, name string) types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: id, ToolName: name, Input: `{"value":"requested"}`}
}

func tsp9bModel(first []types.ContentPart, last ...types.ContentPart) *wfScriptModel {
	if last == nil {
		last = []types.ContentPart{types.TextContent{Text: "Done"}}
	}
	var calls []types.ToolCall
	for _, p := range first {
		if c, ok := p.(types.ToolCallContent); ok {
			calls = append(calls, types.ToolCall{ID: c.ToolCallID, ToolName: c.ToolName, RawArguments: c.Input, ProviderExecuted: c.ProviderExecuted})
		}
	}
	return &wfScriptModel{responses: []types.GenerateResult{
		{Content: first, ToolCalls: calls, FinishReason: types.FinishReasonToolCalls},
		{Content: last, FinishReason: types.FinishReasonStop},
	}}
}

func tsp9bValueSchema(kind string) map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": kind}}, "required": []interface{}{"value"}}
}

type tsp9bRunResult struct {
	Messages    []types.Message
	Content     []types.ContentPart
	Text        string
	ToolResults []types.ToolResult
	ChunkTypes  []string
}

// tsp9bRunErr is the TS run(mode, agent, messages, chunks?): generate, or
// stream drained to the end; with a writable the model-call parts are kept.
func tsp9bRunErr(mode string, a *WorkflowAgent, messages []types.Message, writable *tsp9bWritable) (tsp9bRunResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out tsp9bRunResult
	var steps []types.StepResult
	if mode == "generate" {
		r, err := a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Messages: messages})
		if err != nil {
			return out, err
		}
		out.Messages, out.Text, steps = r.ResponseMessages, r.Text, r.Steps
		for _, s := range steps {
			out.Content = append(out.Content, s.Content...)
			out.ToolResults = append(out.ToolResults, s.ToolResults...)
		}
		return out, nil
	}
	opts := WorkflowStreamOptions{Messages: messages}
	if writable != nil {
		opts.Writable = writable
	}
	r, err := a.StreamWithOptions(ctx, opts)
	if err != nil {
		return out, err
	}
	if err := r.ConsumeStream(); err != nil {
		return out, err
	}
	if err := r.WaitWritable(ctx); err != nil {
		return out, err
	}
	steps = r.Steps()
	for _, s := range steps {
		out.Messages = append(out.Messages, s.Response.Messages...)
		out.Content = append(out.Content, s.Content...)
		out.ToolResults = append(out.ToolResults, s.ToolResults...)
	}
	if len(steps) > 0 {
		out.Text = steps[len(steps)-1].Text
	}
	return out, nil
}

func tsp9bRun(t *testing.T, mode string, a *WorkflowAgent, messages []types.Message, writable *tsp9bWritable) tsp9bRunResult {
	t.Helper()
	r, err := tsp9bRunErr(mode, a, messages, writable)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return r
}

type tsp9bWritable struct {
	mu    sync.Mutex
	parts []ModelCallStreamPart
}

func (w *tsp9bWritable) Write(_ context.Context, p ModelCallStreamPart) error {
	w.mu.Lock()
	w.parts = append(w.parts, p)
	w.mu.Unlock()
	return nil
}
func (w *tsp9bWritable) Close() error { return nil }

func tsp9bApprove(issued []types.Message, approved bool) []types.Message {
	out := append(append([]types.Message{}, tsp9bPrompt...), issued...)
	return append(out, types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: approved}}})
}

type tsp9bCounter struct {
	mu    sync.Mutex
	calls []map[string]interface{}
}

func (c *tsp9bCounter) exec(result interface{}) types.ToolExecutor {
	return func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		c.mu.Lock()
		c.calls = append(c.calls, in)
		c.mu.Unlock()
		return result, nil
	}
}

func (c *tsp9bCounter) n() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func tsp9bApprovalRequests(parts []types.ContentPart) []types.ToolApprovalRequestContent {
	var out []types.ToolApprovalRequestContent
	for _, p := range parts {
		if r, ok := p.(types.ToolApprovalRequestContent); ok {
			out = append(out, r)
		}
	}
	return out
}

func tsp9bToolResultParts(messages []types.Message) []types.ToolResultContent {
	var out []types.ToolResultContent
	for _, m := range messages {
		if m.Role != types.RoleTool {
			continue
		}
		for _, p := range m.Content {
			if r, ok := p.(types.ToolResultContent); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

func tsp9bCheckOutput(t *testing.T, r types.ToolResultContent, approved bool) {
	t.Helper()
	if r.Output == nil {
		t.Fatalf("tool result %+v has no output", r)
	}
	if approved && (r.Output.Type != types.ToolResultOutputText || r.Output.Value != "executed") {
		t.Fatalf("output = %+v, want text executed", r.Output)
	}
	if !approved && r.Output.Type != types.ToolResultOutputExecutionDenied {
		t.Fatalf("output = %+v, want execution-denied", r.Output)
	}
}

// tsp9bExclaim is the TS z.string().transform(value => `${value}!`).
var tsp9bExclaim = map[string]ai.ToolInputRefiner{"action": func(_ context.Context, o ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
	return map[string]interface{}{"value": fmt.Sprint(o.ToolCall.Arguments["value"]) + "!"}, nil
}}

func TestTSPortCore9b_WorkflowApprovals(t *testing.T) {
	secret := []byte("approval-test-secret")
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > issues signed data and resumes without a writable (approved: %s)
			t.Run("signed data resumes without writable", func(t *testing.T) {
				for _, approved := range []bool{true, false} {
					t.Run(fmt.Sprint(approved), func(t *testing.T) {
						var c tsp9bCounter
						a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel([]types.ContentPart{tsp9bApprovalCall("call-1", "action")}),
							Tools:                          []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: c.exec("executed")}},
							ExperimentalToolApprovalSecret: secret})
						if err != nil {
							t.Fatal(err)
						}
						issued := tsp9bRun(t, mode, a, tsp9bPrompt, nil)
						reqs := tsp9bApprovalRequests(issued.Content)
						if len(reqs) != 1 || reqs[0].ApprovalID != "approval-call-1" || reqs[0].Signature == "" || reqs[0].ToolCall.ID != "call-1" {
							t.Fatalf("approval requests = %+v", reqs)
						}
						if c.n() != 0 {
							t.Fatal("executed before approval")
						}
						raw, _ := json.Marshal(issued)
						if strings.Contains(string(raw), string(secret)) {
							t.Fatal("the secret leaked into the run result")
						}
						if ok, err := ai.VerifyToolApprovalSignature(secret, reqs[0].Signature, reqs[0].ApprovalID, "call-1", "action", map[string]interface{}{"value": "requested"}); err != nil || !ok {
							t.Fatalf("signature: ok=%v err=%v", ok, err)
						}
						resumed := tsp9bRun(t, mode, a, tsp9bApprove(issued.Messages, approved), nil)
						if resumed.Text != "Done" {
							t.Fatalf("text = %q", resumed.Text)
						}
						if want := map[bool]int{true: 1, false: 0}[approved]; c.n() != want {
							t.Fatalf("executed %d times, want %d", c.n(), want)
						}
						if mode == "generate" {
							first := resumed.Messages[0]
							if first.Role != types.RoleTool || len(first.Content) == 0 {
								t.Fatalf("first message = %+v", first)
							}
							r, ok := first.Content[0].(types.ToolResultContent)
							if !ok {
								t.Fatalf("first part = %+v", first.Content[0])
							}
							tsp9bCheckOutput(t, r, approved)
						}
					})
				}
			})

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > resumes only the first of repeated approval responses (approved: %s)
			t.Run("first of repeated responses", func(t *testing.T) {
				for _, approved := range []bool{true, false} {
					t.Run(fmt.Sprint(approved), func(t *testing.T) {
						var c tsp9bCounter
						a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel([]types.ContentPart{tsp9bApprovalCall("call-1", "action")}),
							Tools: []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: c.exec("executed")}}})
						if err != nil {
							t.Fatal(err)
						}
						issued := tsp9bRun(t, mode, a, tsp9bPrompt, nil)
						resp := types.ToolApprovalResponseContent{ApprovalID: "approval-call-1", Approved: approved}
						flipped := resp
						flipped.Approved = !approved
						messages := append(append(append([]types.Message{}, tsp9bPrompt...), issued.Messages...),
							types.Message{Role: types.RoleTool, Content: []types.ContentPart{resp, resp, flipped}})
						resumed := tsp9bRun(t, mode, a, messages, nil)
						if want := map[bool]int{true: 1, false: 0}[approved]; c.n() != want {
							t.Fatalf("executed %d times, want %d", c.n(), want)
						}
						if mode == "generate" {
							results := tsp9bToolResultParts(resumed.Messages)
							if len(results) != 1 || results[0].ToolCallID != "call-1" {
								t.Fatalf("tool results = %+v", results)
							}
							tsp9bCheckOutput(t, results[0], approved)
						}
					})
				}
			})

			// transformedCase runs the two transform rows: refine maps the
			// raw value, want is the value the policy and execute see.
			transformedCase := func(t *testing.T, raw string, refine ai.ToolInputRefiner, want interface{}) {
				var c tsp9bCounter
				var policyInputs []map[string]interface{}
				var mu sync.Mutex
				policy := types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
					mu.Lock()
					policyInputs = append(policyInputs, in)
					mu.Unlock()
					return true
				})
				call := tsp9bApprovalCall("call-1", "action")
				call.Input = `{"value":` + raw + `}`
				a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel([]types.ContentPart{call}),
					Tools:                       []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: policy, Execute: c.exec("executed")}},
					ExperimentalRefineToolInput: map[string]ai.ToolInputRefiner{"action": refine}})
				if err != nil {
					t.Fatal(err)
				}
				issued := tsp9bRun(t, mode, a, tsp9bPrompt, nil)
				mu.Lock()
				if len(policyInputs) == 0 || policyInputs[0]["value"] != want {
					t.Fatalf("needsApproval inputs = %v, want value %v", policyInputs, want)
				}
				mu.Unlock()
				var rawValue interface{}
				_ = json.Unmarshal([]byte(raw), &rawValue)
				found := false
				for _, p := range issued.Messages[0].Content {
					if r, ok := p.(types.ToolApprovalRequestContent); ok && r.ApprovalID == "approval-call-1" && r.ToolCallID == "call-1" {
						in, _ := r.InputSchemaInput.(map[string]interface{})
						found = in["value"] == rawValue
					}
				}
				if issued.Messages[0].Role != types.RoleAssistant || !found {
					t.Fatalf("assistant message = %+v, want the request with inputSchemaInput {value: %v}", issued.Messages[0], rawValue)
				}
				tsp9bRun(t, mode, a, tsp9bApprove(issued.Messages, true), nil)
				if c.n() != 1 || c.calls[0]["value"] != want {
					t.Fatalf("execute calls = %v, want one with value %v", c.calls, want)
				}
			}

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > resumes approved tools with transformed input without transforming twice
			t.Run("transformed input not transformed twice", func(t *testing.T) {
				transformedCase(t, `"requested"`, tsp9bExclaim["action"], "requested!")
			})

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > resumes approved tools when transformed input serializes like raw input
			t.Run("transformed input serializes like raw input", func(t *testing.T) {
				const dateInput = "2026-10-09T00:00:00.000Z"
				date, _ := time.Parse(time.RFC3339Nano, dateInput)
				transformedCase(t, `"`+dateInput+`"`, func(_ context.Context, o ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
					s, _ := o.ToolCall.Arguments["value"].(string)
					d, err := time.Parse(time.RFC3339Nano, s)
					if err != nil {
						return nil, err
					}
					return map[string]interface{}{"value": d}, nil
				}, date)
			})

			if mode == "stream" {
				// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > preserves normalized approval input through the writable UI stream
				t.Run("normalized input through writable UI stream", func(t *testing.T) {
					var c tsp9bCounter
					tools := []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: c.exec("executed")}}
					a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel([]types.ContentPart{tsp9bApprovalCall("call-1", "action")}), Tools: tools, ExperimentalRefineToolInput: tsp9bExclaim})
					if err != nil {
						t.Fatal(err)
					}
					w := &tsp9bWritable{}
					tsp9bRun(t, mode, a, tsp9bPrompt, w)
					tr, err := CreateModelCallToUIChunkTransform()
					if err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					in := make(chan ModelCallStreamPart, len(w.parts))
					for _, p := range w.parts {
						in <- p
					}
					close(in)
					msgs, errs := ai.ReadUIMessages(ctx, ai.ReadUIMessagesOptions{Stream: tr.Pipe(ctx, in)})
					var message ai.UIMessage
					for m := range msgs {
						message = m
					}
					for e := range errs {
						t.Fatalf("read: %v", e)
					}
					raw, _ := json.Marshal(message)
					var decoded map[string]interface{}
					_ = json.Unmarshal(raw, &decoded)
					var part map[string]interface{}
					parts, _ := decoded["parts"].([]interface{})
					for _, p := range parts {
						if pm, _ := p.(map[string]interface{}); pm["type"] == "tool-action" {
							part = pm
						}
					}
					approval, _ := part["approval"].(map[string]interface{})
					input, _ := part["input"].(map[string]interface{})
					schemaInput, _ := approval["inputSchemaInput"].(map[string]interface{})
					if part["state"] != "approval-requested" || input["value"] != "requested!" || approval["id"] != "approval-call-1" || schemaInput["value"] != "requested" {
						t.Fatalf("tool-action part = %s", raw)
					}
					res := ai.SafeValidateUIMessages(ctx, ai.ValidateUIMessagesOptions{Messages: []ai.UIMessage{message}, Tools: tools, ExperimentalRefineToolInput: tsp9bExclaim})
					if !res.Success {
						t.Fatalf("validate: %v", res.Error)
					}
				})
			}

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > rejects tampered approval input before executing the tool
			t.Run("tampered input rejected", func(t *testing.T) {
				var c tsp9bCounter
				a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel([]types.ContentPart{tsp9bApprovalCall("call-1", "action")}),
					Tools:                          []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: c.exec("executed")}},
					ExperimentalToolApprovalSecret: secret})
				if err != nil {
					t.Fatal(err)
				}
				issued := tsp9bRun(t, mode, a, tsp9bPrompt, nil)
				messages := tsp9bApprove(issued.Messages, true)
				for i, m := range messages {
					if m.Role != types.RoleAssistant {
						continue
					}
					content := append([]types.ContentPart(nil), m.Content...)
					for j, p := range content {
						if call, ok := p.(types.ToolCallContent); ok {
							call.Input = `{"value":"tampered"}`
							call.Arguments = map[string]interface{}{"value": "tampered"}
							content[j] = call
						}
					}
					messages[i].Content = content
				}
				_, _ = tsp9bRunErr(mode, a, messages, nil)
				if c.n() != 0 {
					t.Fatalf("tampered approval executed the tool: %v", c.calls)
				}
			})

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > does not execute an approved tool after its %s changes
			t.Run("approved tool changed", func(t *testing.T) {
				for _, change := range []string{"schema", "policy", "removed"} {
					t.Run(change, func(t *testing.T) {
						var c tsp9bCounter
						m := tsp9bModel([]types.ContentPart{tsp9bApprovalCall("call-1", "action")})
						original := types.Tool{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: c.exec("executed")}
						a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{original}})
						if err != nil {
							t.Fatal(err)
						}
						issued := tsp9bRun(t, mode, a, tsp9bPrompt, nil)
						changed := []types.Tool{}
						switch change {
						case "schema":
							changed = []types.Tool{{Name: "action", Parameters: tsp9bValueSchema("number"), ToolApproval: true, Execute: c.exec("executed")}}
						case "policy":
							p := original
							p.ToolApproval = false
							changed = []types.Tool{p}
						}
						b, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: changed})
						if err != nil {
							t.Fatal(err)
						}
						_, err = tsp9bRunErr(mode, b, tsp9bApprove(issued.Messages, true), nil)
						if change == "removed" {
							if err == nil || !strings.Contains(err.Error(), "Tool result is missing") {
								t.Fatalf("err = %v, want Tool result is missing", err)
							}
						} else if err != nil {
							t.Fatalf("run: %v", err)
						}
						if c.n() != 0 {
							t.Fatalf("executed after the tool %s changed", change)
						}
					})
				}
			})

			// TS: packages/workflow/src/workflow-agent-approval.test.ts :: %s transport-independent approvals > retains executable siblings and unresolved client tools with approval data
			t.Run("executable siblings and client tools", func(t *testing.T) {
				var sibling, approval tsp9bCounter
				first := []types.ContentPart{tsp9bApprovalCall("call-1", "action"), tsp9bApprovalCall("sibling", "sibling"), tsp9bApprovalCall("client", "client")}
				a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp9bModel(first), Tools: []types.Tool{
					{Name: "action", Parameters: tsp9bValueSchema("string"), ToolApproval: true, Execute: approval.exec(nil)},
					{Name: "sibling", Parameters: tsp9bValueSchema("string"), Execute: sibling.exec("completed")},
					{Name: "client", Parameters: tsp9bValueSchema("string")},
				}})
				if err != nil {
					t.Fatal(err)
				}
				w := &tsp9bWritable{}
				issued := tsp9bRun(t, mode, a, tsp9bPrompt, w)
				if sibling.n() != 1 || approval.n() != 0 {
					t.Fatalf("sibling executed %d, approval tool executed %d", sibling.n(), approval.n())
				}
				if len(issued.ToolResults) != 1 || issued.ToolResults[0].ToolCallID != "sibling" || issued.ToolResults[0].Result != "completed" {
					t.Fatalf("tool results = %+v", issued.ToolResults)
				}
				calls := 0
				for _, p := range issued.Content {
					if p.ContentType() == "tool-call" {
						calls++
					}
				}
				if calls != 3 {
					t.Fatalf("tool-call parts = %d, want 3", calls)
				}
				found := false
				for _, p := range issued.Messages[0].Content {
					if r, ok := p.(types.ToolApprovalRequestContent); ok && r.ApprovalID == "approval-call-1" && r.ToolCallID == "call-1" {
						found = true
					}
				}
				if issued.Messages[0].Role != types.RoleAssistant || !found {
					t.Fatalf("assistant message = %+v", issued.Messages[0])
				}
				if mode == "stream" {
					var kinds []string
					for _, p := range w.parts {
						kinds = append(kinds, string(p.Type))
					}
					idx := func(k string) int {
						for i, v := range kinds {
							if v == k {
								return i
							}
						}
						return -1
					}
					if r, q := idx("tool-result"), idx("tool-approval-request"); r < 0 || q < 0 || r > q {
						t.Fatalf("writable parts = %v, want tool-result before tool-approval-request", kinds)
					}
					if kinds[len(kinds)-1] != "finish" {
						t.Fatalf("last writable part = %s, want finish", kinds[len(kinds)-1])
					}
				}
			})
		})
	}
}

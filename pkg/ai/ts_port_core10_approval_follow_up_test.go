package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tool-approval-follow-up.test.ts: three describe.each(api) cases for
// generateText and streamText. Each runs for both APIs as subtests named
// "<api>/<case parameters>", with the TS parameters and inputs.

type tafuResult struct {
	responseMessages []types.Message
	err              error
	onErrors         []error
}

func tafuRun(t *testing.T, api string, model *recordingModel, tools []types.Tool, messages []types.Message, secret []byte, approval types.ToolApprovalConfig) tafuResult {
	t.Helper()
	var out tafuResult
	if api == "generateText" {
		res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Tools: tools, Messages: messages,
			ExperimentalToolApprovalSecret: secret, ToolApproval: approval})
		out.err = err
		if err == nil {
			out.responseMessages = res.ResponseMessages
		}
		return out
	}
	var mu sync.Mutex
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Tools: tools, Messages: messages,
		ExperimentalToolApprovalSecret: secret, ToolApproval: approval,
		OnError: func(_ context.Context, e error) { mu.Lock(); out.onErrors = append(out.onErrors, e); mu.Unlock() }})
	if err != nil {
		out.err = err
		return out
	}
	_ = res.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if len(out.onErrors) == 0 {
		out.responseMessages = res.ResponseMessages()
	}
	return out
}

func tafuToolResults(messages []types.Message) []types.ToolResultContent {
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

// TS: packages/ai/src/generate-text/tool-approval-follow-up.test.ts :: %s approved tool continuation > should enforce the current $field policy on continuation (secret: $secret)
func TestTSPortCore10_ApprovalFollowUp_EnforcesCurrentFieldPolicy(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		for _, field := range []string{"toolMetadata", "dynamic", "title"} {
			for _, secret := range []string{"", "test-secret"} {
				name := api + "/" + field + "/secret=" + secret
				t.Run(name, func(t *testing.T) {
					var mu sync.Mutex
					executions, policyCalls := 0, 0
					tool := types.Tool{Name: "readTheme", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
						Metadata: map[string]interface{}{"restricted": true}, Title: "Read theme",
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							mu.Lock()
							executions++
							mu.Unlock()
							return "dark", nil
						}}
					if field == "dynamic" {
						tool.Type = types.ToolTypeDynamic
					}
					signature := ""
					if secret != "" {
						sig, err := SignToolApproval([]byte(secret), "approval", "call", "readTheme", map[string]interface{}{})
						if err != nil {
							t.Fatal(err)
						}
						signature = sig
					}
					approved := true
					ui := []UIMessage{{ID: "m1", Role: UIMessageRoleAssistant, Parts: []UIMessagePart{&ToolUIPart{
						Type: "tool-readTheme", ToolCallID: "call", State: ToolStateApprovalResponded, Input: map[string]interface{}{},
						Approval: &ToolUIPartApproval{ID: "approval", Approved: &approved, Signature: signature},
					}}}}
					messages, err := ConvertToModelMessages(context.Background(), ui, ConvertToModelMessagesOptions{Tools: []types.Tool{tool}})
					if err != nil {
						t.Fatal(err)
					}
					original, _ := ConvertToModelMessages(context.Background(), ui, ConvertToModelMessagesOptions{Tools: []types.Tool{tool}})
					policy := types.GenericToolApprovalFunc(func(o types.ToolApprovalOptions) types.ToolApprovalResult {
						mu.Lock()
						policyCalls++
						mu.Unlock()
						var denied bool
						switch field {
						case "toolMetadata":
							denied = o.ToolCall.ToolMetadata["restricted"] == true
						case "dynamic":
							denied = o.ToolCall.Dynamic
						default:
							denied = o.ToolCall.Title == "Read theme"
						}
						if denied {
							reason := "Current policy denies this tool"
							return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
						}
						return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
					})
					var sec []byte
					if secret != "" {
						sec = []byte(secret)
					}
					res := tafuRun(t, api, newRecordingModel("OK"), []types.Tool{tool}, messages, sec, policy)
					if res.err != nil || len(res.onErrors) != 0 {
						t.Fatalf("err = %v, onError = %v", res.err, res.onErrors)
					}
					if executions != 0 || policyCalls != 1 {
						t.Fatalf("executions = %d, policy calls = %d, want 0 and 1", executions, policyCalls)
					}
					if !reflect.DeepEqual(messages, original) {
						t.Fatal("input messages were mutated")
					}
					results := tafuToolResults(res.responseMessages)
					if len(results) != 1 || results[0].ToolCallID != "call" || results[0].Output == nil ||
						results[0].Output.Type != types.ToolResultOutputExecutionDenied || results[0].Output.Reason != "Current policy denies this tool" {
						t.Fatalf("tool results = %+v", results)
					}
				})
			}
		}
	}
}

// TS: packages/ai/src/generate-text/tool-approval-follow-up.test.ts :: %s approved tool continuation > should process only the first of repeated approval responses: %j
func TestTSPortCore10_ApprovalFollowUp_ProcessesOnlyFirstRepeatedResponse(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		for _, c := range []struct{ approved, replayApproved bool }{{true, true}, {false, false}, {true, false}, {false, true}} {
			name := api + "/approved=" + map[bool]string{true: "true", false: "false"}[c.approved] + ",replayApproved=" + map[bool]string{true: "true", false: "false"}[c.replayApproved]
			t.Run(name, func(t *testing.T) {
				var mu sync.Mutex
				executions := 0
				tool := types.Tool{Name: "set_theme", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						mu.Lock()
						executions++
						mu.Unlock()
						return "saved", nil
					}}
				build := func() []types.Message {
					return []types.Message{
						{Role: types.RoleAssistant, Content: []types.ContentPart{
							types.ToolCallContent{ToolCallID: "call", ToolName: "set_theme", Arguments: map[string]interface{}{}},
							types.ToolApprovalRequestContent{ApprovalID: "approval", ToolCallID: "call"},
						}},
						{Role: types.RoleTool, Content: []types.ContentPart{
							types.ToolApprovalResponseContent{ApprovalID: "approval", Approved: c.approved, Reason: "test-reason"},
							types.ToolApprovalResponseContent{ApprovalID: "approval", Approved: c.replayApproved, Reason: "test-reason"},
						}},
					}
				}
				messages, original := build(), build()
				model := newRecordingModel("OK")
				res := tafuRun(t, api, model, []types.Tool{tool}, messages, nil, map[string]types.ToolApprovalValue{"set_theme": types.ToolApprovalStatusUserApproval})
				if res.err != nil || len(res.onErrors) != 0 {
					t.Fatalf("err = %v, onError = %v", res.err, res.onErrors)
				}
				wantExec := 0
				if c.approved {
					wantExec = 1
				}
				if executions != wantExec {
					t.Fatalf("executions = %d, want %d", executions, wantExec)
				}
				if !reflect.DeepEqual(messages, original) {
					t.Fatal("input messages were mutated")
				}
				results := tafuToolResults(res.responseMessages)
				if len(results) != 1 || results[0].Output == nil {
					t.Fatalf("tool results = %+v", results)
				}
				if c.approved {
					if results[0].Output.Type != types.ToolResultOutputText || results[0].Output.Value != "saved" {
						t.Fatalf("output = %+v", results[0].Output)
					}
				} else if results[0].Output.Type != types.ToolResultOutputExecutionDenied || results[0].Output.Reason != "test-reason" {
					t.Fatalf("output = %+v", results[0].Output)
				}
				model.mu.Lock()
				defer model.mu.Unlock()
				if len(model.prompts) != 1 {
					t.Fatalf("model calls = %d, want 1", len(model.prompts))
				}
				if n := len(tafuToolResults(model.prompts[0])); n != 1 {
					t.Fatalf("tool results in the model prompt = %d, want 1", n)
				}
			})
		}
	}
}

// TS: packages/ai/src/generate-text/tool-approval-follow-up.test.ts :: %s approved tool continuation > should validate %s before calling the provider
func TestTSPortCore10_ApprovalFollowUp_ValidatesBeforeCallingProvider(t *testing.T) {
	for _, api := range []string{"generateText", "streamText"} {
		for _, sequence := range []string{"unresolved-follow-up", "immediate", "completed-follow-up"} {
			t.Run(api+"/"+sequence, func(t *testing.T) {
				var mu sync.Mutex
				executions := 0
				tool := types.Tool{Name: "set_theme", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						mu.Lock()
						executions++
						mu.Unlock()
						return "saved", nil
					}}
				approved := true
				part := &ToolUIPart{Type: "tool-set_theme", ToolCallID: "call", Input: map[string]interface{}{},
					Approval: &ToolUIPartApproval{ID: "approval", Approved: &approved}}
				if sequence == "completed-follow-up" {
					part.State, part.Output = ToolStateOutputAvailable, "saved"
				} else {
					part.State = ToolStateApprovalResponded
				}
				ui := []UIMessage{{ID: "assistant", Role: UIMessageRoleAssistant, Parts: []UIMessagePart{part}}}
				if sequence != "immediate" {
					ui = append(ui, UIMessage{ID: "user", Role: UIMessageRoleUser, Parts: []UIMessagePart{TextUIPart{Text: "Reply with OK."}}})
				}
				messages, err := ConvertToModelMessages(context.Background(), ui, ConvertToModelMessagesOptions{Tools: []types.Tool{tool}, IgnoreIncompleteToolCalls: true})
				if err != nil {
					t.Fatal(err)
				}
				model := newRecordingModel("OK")
				res := tafuRun(t, api, model, []types.Tool{tool}, messages, nil, map[string]types.ToolApprovalValue{"set_theme": types.ToolApprovalStatusUserApproval})
				shouldReject := sequence == "unresolved-follow-up"
				var failure error
				if api == "generateText" {
					failure = res.err
				} else {
					if res.err != nil {
						t.Fatalf("StreamText error: %v", res.err)
					}
					if shouldReject {
						if len(res.onErrors) != 1 {
							t.Fatalf("onError calls = %d, want exactly 1", len(res.onErrors))
						}
						failure = res.onErrors[0]
					} else if len(res.onErrors) != 0 {
						t.Fatalf("onError = %v", res.onErrors)
					}
				}
				if shouldReject {
					var missing *types.MissingToolResultsError
					if !errors.As(failure, &missing) || len(missing.ToolCallIDs) != 1 || missing.ToolCallIDs[0] != "call" {
						t.Fatalf("failure = %v, want MissingToolResultsError for [call]", failure)
					}
				} else if failure != nil {
					t.Fatal(failure)
				}
				wantExec := 0
				if sequence == "immediate" {
					wantExec = 1
				}
				if executions != wantExec {
					t.Fatalf("executions = %d, want %d", executions, wantExec)
				}
				model.mu.Lock()
				defer model.mu.Unlock()
				if shouldReject {
					if len(model.prompts) != 0 {
						t.Fatalf("model calls = %d, want 0", len(model.prompts))
					}
					return
				}
				if len(model.prompts) != 1 || len(model.prompts[0]) < 2 {
					t.Fatalf("model prompts = %v", model.prompts)
				}
				second := model.prompts[0][1]
				if second.Role != types.RoleTool || len(second.Content) != 1 {
					t.Fatalf("prompt[1] = %+v", second)
				}
				if r, ok := second.Content[0].(types.ToolResultContent); !ok || r.ToolCallID != "call" {
					t.Fatalf("prompt[1] content = %#v", second.Content[0])
				}
			})
		}
	}
}

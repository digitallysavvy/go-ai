package workflow

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-concurrency.test.ts (the rows
// not already covered by r81_carry_test.go). Every TS case runs generate and
// stream; the ports run both as subtests.

var wf2ConcIDs = []string{"first", "second", "third"}

// wf2ConcWatchdog bounds every wait of these tests.
const wf2ConcWatchdog = 20 * time.Second

func wf2ConcCalls(extra ...provider.StreamChunk) []provider.StreamChunk {
	var out []provider.StreamChunk
	for _, id := range wf2ConcIDs {
		out = append(out, portcarrywfCall(id, "action", map[string]interface{}{"id": id}))
	}
	return append(out, extra...)
}

func wf2ConcApprovalMessages() []types.Message {
	var calls []types.ContentPart
	for _, id := range wf2ConcIDs {
		calls = append(calls,
			types.ToolCallContent{ToolCallID: id, ToolName: "action", Arguments: map[string]interface{}{"id": id}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-" + id, ToolCallID: id})
	}
	// Execution order follows model calls, even if responses arrive reversed.
	var responses []types.ContentPart
	for i := len(wf2ConcIDs) - 1; i >= 0; i-- {
		responses = append(responses, types.ToolApprovalResponseContent{ApprovalID: "approval-" + wf2ConcIDs[i], Approved: true})
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Run the tools."}}},
		{Role: types.RoleAssistant, Content: calls},
		{Role: types.RoleTool, Content: responses},
	}
}

// wf2ConcRun runs the agent in the mode and returns the tool-result call ids
// of the response messages, in order.
func wf2ConcRun(ctx context.Context, a *WorkflowAgent, mode string, messages []types.Message, prompt string, limit *int) ([]string, error) {
	var msgs []types.Message
	if mode == "generate" {
		res, err := a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Messages: messages, Prompt: prompt, ToolCallConcurrency: limit})
		if err != nil {
			return nil, err
		}
		msgs = res.ResponseMessages
	} else {
		res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: messages, Prompt: prompt, ToolCallConcurrency: limit})
		if err != nil {
			return nil, err
		}
		if _, err := res.ReadAll(); err != nil {
			return nil, err
		}
		if err := res.Err(); err != nil {
			return nil, err
		}
		for _, s := range res.Steps() {
			msgs = append(msgs, s.Response.Messages...)
		}
	}
	var out []string
	for _, m := range msgs {
		if m.Role != types.RoleTool {
			continue
		}
		for _, p := range m.Content {
			switch r := p.(type) {
			case types.ToolResultContent:
				out = append(out, r.ToolCallID)
			case *types.ToolResultContent:
				out = append(out, r.ToolCallID)
			}
		}
	}
	return out, nil
}

func wf2ConcWaitStarted(t *testing.T, started <-chan string, want ...string) {
	t.Helper()
	for _, w := range want {
		select {
		case got := <-started:
			if got != w {
				t.Fatalf("started %q, want %q", got, w)
			}
		case <-time.After(wf2ConcWatchdog):
			t.Fatalf("watchdog: tool %q did not start", w)
		}
	}
}

// TS: packages/workflow/src/workflow-agent-concurrency.test.ts :: WorkflowAgent.${mode} toolCallConcurrency > ${path}: limits execution to %s and preserves result order
func TestTSPortWf2ConcurrencyLimitsExecutionAndKeepsResultOrder(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		for _, path := range []string{"normal", "paused", "approved"} {
			for _, limit := range []*int{nil, wf2Int(1), wf2Int(2)} {
				name := fmt.Sprintf("%s/%s/limit=%v", mode, path, "unset")
				if limit != nil {
					name = fmt.Sprintf("%s/%s/limit=%d", mode, path, *limit)
				}
				t.Run(name, func(t *testing.T) {
					gates := make([]chan struct{}, len(wf2ConcIDs))
					for i := range gates {
						gates[i] = make(chan struct{})
					}
					started := make(chan string, len(wf2ConcIDs))
					var active, peak atomic.Int32
					action := types.Tool{
						Name: "action", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"id": map[string]interface{}{"type": "string"}}, "required": []interface{}{"id"}},
						ToolApproval: path == "approved",
						Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
							id, _ := in["id"].(string)
							n := active.Add(1)
							for {
								p := peak.Load()
								if n <= p || peak.CompareAndSwap(p, n) {
									break
								}
							}
							defer active.Add(-1)
							started <- id
							for i, want := range wf2ConcIDs {
								if want == id {
									select {
									case <-gates[i]:
									case <-ctx.Done():
										return nil, ctx.Err()
									case <-time.After(wf2ConcWatchdog):
										return nil, errors.New("watchdog: gate never opened")
									}
								}
							}
							return id, nil
						},
					}
					paused := types.Tool{Name: "paused", Parameters: map[string]interface{}{"type": "object"}}
					var model provider.LanguageModel
					var messages []types.Message
					prompt := ""
					switch path {
					case "approved":
						model = portcarrywfModel(portcarrywfTextStep("done"))
						messages = wf2ConcApprovalMessages()
					case "paused":
						model = portcarrywfModel(portcarrywfToolStep(wf2ConcCalls(portcarrywfCall("paused", "paused", map[string]interface{}{}))...))
						prompt = "Run the tools."
					default:
						model = portcarrywfModel(portcarrywfToolStep(wf2ConcCalls()...))
						prompt = "Run the tools."
					}
					a, err := NewWorkflowAgent(WorkflowAgent{Model: model, ToolCallConcurrency: limit, StopWhen: []ai.StopCondition{ai.IsStepCount(1)}, Tools: []types.Tool{action, paused}})
					if err != nil {
						t.Fatal(err)
					}
					type result struct {
						ids []string
						err error
					}
					done := make(chan result, 1)
					ctx, cancel := context.WithTimeout(context.Background(), wf2ConcWatchdog)
					defer cancel()
					go func() {
						ids, err := wf2ConcRun(ctx, a, mode, messages, prompt, nil)
						done <- result{ids, err}
					}()
					initial := len(wf2ConcIDs)
					if limit != nil {
						initial = *limit
					}
					wf2ConcWaitStarted(t, started, wf2ConcIDs[:initial]...)
					// Finish the most recently started call first. Each completion
					// opens exactly one slot and results must keep the model's order.
					if initial == 1 {
						close(gates[0])
						wf2ConcWaitStarted(t, started, wf2ConcIDs[1])
					}
					close(gates[1])
					if initial < len(wf2ConcIDs) {
						wf2ConcWaitStarted(t, started, wf2ConcIDs[max(initial, 2):]...)
					}
					close(gates[2])
					if initial != 1 {
						close(gates[0])
					}
					r := <-done
					if r.err != nil {
						t.Fatal(r.err)
					}
					if fmt.Sprint(r.ids) != fmt.Sprint(wf2ConcIDs) {
						t.Fatalf("result order = %v, want %v", r.ids, wf2ConcIDs)
					}
					if int(peak.Load()) != initial {
						t.Fatalf("peak concurrent executions = %d, want %d", peak.Load(), initial)
					}
				})
			}
		}
	}
}

func wf2Int(v int) *int { return &v }

// TS: packages/workflow/src/workflow-agent-concurrency.test.ts :: WorkflowAgent.${mode} toolCallConcurrency > resolves constructor < prepareCall < call: %j
func TestTSPortWf2ConcurrencyResolvesConstructorPrepareCallCall(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		for _, c := range []struct {
			name              string
			constructor       int
			prepared, call    *int
			wantSeen, wantMax int
		}{
			{"constructor", 1, nil, nil, 1, 1},
			{"prepareCall over constructor", 1, wf2Int(2), nil, 1, 2},
			{"call over prepareCall", 1, wf2Int(2), wf2Int(3), 3, 3},
		} {
			t.Run(mode+"/"+c.name, func(t *testing.T) {
				var active, peak atomic.Int32
				full := make(chan struct{})
				var once sync.Once
				action := types.Tool{
					Name: "action", Parameters: map[string]interface{}{"type": "object"},
					Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
						n := active.Add(1)
						for {
							p := peak.Load()
							if n <= p || peak.CompareAndSwap(p, n) {
								break
							}
						}
						if int(n) >= c.wantMax {
							once.Do(func() { close(full) })
						}
						select {
						case <-full:
						case <-ctx.Done():
						case <-time.After(wf2ConcWatchdog):
						}
						active.Add(-1)
						return "done", nil
					},
				}
				var prepared atomic.Int32
				var seen atomic.Int32
				a, err := NewWorkflowAgent(WorkflowAgent{
					Model:               portcarrywfModel(portcarrywfToolStep(wf2ConcCalls()...)),
					StopWhen:            []ai.StopCondition{ai.IsStepCount(1)},
					ToolCallConcurrency: wf2Int(c.constructor),
					Tools:               []types.Tool{action},
					PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
						prepared.Add(1)
						if o.ToolCallConcurrency != nil {
							seen.Store(int32(*o.ToolCallConcurrency))
						}
						return LanguageModelCallOptions{ToolCallConcurrency: c.prepared}, nil
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), wf2ConcWatchdog)
				defer cancel()
				if _, err := wf2ConcRun(ctx, a, mode, nil, "Run tools.", c.call); err != nil {
					t.Fatal(err)
				}
				if int(peak.Load()) != c.wantMax {
					t.Fatalf("peak concurrent executions = %d, want %d", peak.Load(), c.wantMax)
				}
				if prepared.Load() != 1 {
					t.Fatalf("PrepareCall calls = %d, want 1", prepared.Load())
				}
				if int(seen.Load()) != c.wantSeen {
					t.Fatalf("PrepareCall saw ToolCallConcurrency %d, want %d", seen.Load(), c.wantSeen)
				}
			})
		}
	}
}

// TS: packages/workflow/src/workflow-agent-concurrency.test.ts :: WorkflowAgent.${mode} toolCallConcurrency > rejects invalid concurrency %s before executing approved tools or calling the model
//
// TS also tries 1.5, NaN and Infinity; a Go *int cannot hold them, so only the
// integer values below 1 are representable.
func TestTSPortWf2ConcurrencyRejectsInvalidValues(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		for _, bad := range []int{0, -1} {
			t.Run(fmt.Sprintf("%s/%d", mode, bad), func(t *testing.T) {
				var executed atomic.Int32
				model := &r81carryThreeCallModel{}
				a, err := NewWorkflowAgent(WorkflowAgent{
					Model:               model,
					ToolCallConcurrency: wf2Int(bad),
					Tools: []types.Tool{{
						Name: "action", Parameters: map[string]interface{}{"type": "object"}, ToolApproval: true,
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							executed.Add(1)
							return "done", nil
						},
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				_, err = wf2ConcRun(context.Background(), a, mode, wf2ConcApprovalMessages(), "", nil)
				var invalid *providererrors.InvalidArgumentError
				if !errors.As(err, &invalid) || invalid.Field != "toolCallConcurrency" {
					t.Fatalf("err = %v, want an InvalidArgumentError for toolCallConcurrency", err)
				}
				if executed.Load() != 0 {
					t.Fatalf("approved tool executed %d times, want 0", executed.Load())
				}
				if model.turns != 0 {
					t.Fatalf("model calls = %d, want 0", model.turns)
				}
			})
		}
	}
}

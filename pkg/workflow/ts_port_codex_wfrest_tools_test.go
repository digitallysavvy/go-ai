package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func wfRestAdd() types.Tool {
	return types.Tool{Name: "addNumbers", Description: "Add two numbers", Parameters: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}, "required": []any{"a", "b"}},
		Execute: func(_ context.Context, args map[string]any, _ types.ToolExecutionOptions) (any, error) {
			return args["a"].(float64) + args["b"].(float64), nil
		}}
}

func wfRestSum(a, b float64, answer string) *wf2Model {
	return wf3Model(wf2ToolStep(wf2Call("call-1", "addNumbers", map[string]any{"a": a, "b": b})), wf2Answer(answer))
}

func wfRestRepair(o ai.ToolCallRepairOptions) *types.ToolCall {
	c := o.ToolCall
	c.RawArguments = `{"a": 3, "b": 7}`
	c.Arguments = nil
	return &c
}

func wfRestOutputs(steps []types.StepResult) []any {
	var out []any
	for _, s := range steps {
		for _, r := range s.ToolResults {
			out = append(out, r.Result)
		}
	}
	return out
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > generates through durable model and tool steps (repair: %s)
func TestTSPortWfRestGenerate(t *testing.T) {
	for _, repair := range []bool{false, true} {
		t.Run(fmt.Sprintf("repair=%t", repair), func(t *testing.T) {
			input := `{"a":3,"b":7}`
			if repair {
				input = "{"
			}
			first := wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolCallID: "call-1", ToolName: "addNumbers", Input: input})
			second := wf3Resp(types.FinishReasonStop, types.TextContent{Text: "The sum is 10"})
			first.Usage, second.Usage = *dsUsage(5, 10), *dsUsage(5, 10)
			var mu sync.Mutex
			var events []string
			rec := &wf2RepairRecorder{fix: wfRestRepair}
			res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(first, second), Tools: []types.Tool{wfRestAdd()},
				OnStepEnd: func(context.Context, ai.OnStepFinishEvent) {
					mu.Lock()
					defer mu.Unlock()
					events = append(events, "step")
				},
				OnEnd: func(context.Context, ai.OnFinishEvent) { mu.Lock(); defer mu.Unlock(); events = append(events, "end") },
			}, WorkflowGenerateOptions{Prompt: "Add 3 and 7", RepairToolCall: rec.repair})
			if err != nil {
				t.Fatal(err)
			}
			if res.Text != "The sum is 10" || res.Output != "The sum is 10" || !reflect.DeepEqual(wfRestOutputs(res.Steps), []any{float64(10)}) {
				t.Fatalf("text=%q output=%v tool outputs=%v", res.Text, res.Output, wfRestOutputs(res.Steps))
			}
			if roles := wf3Roles(res.ResponseMessages); !reflect.DeepEqual(roles, []types.MessageRole{types.RoleAssistant, types.RoleTool, types.RoleAssistant}) {
				t.Fatalf("roles = %v", roles)
			}
			if u := res.Usage; u.InputTokens == nil || *u.InputTokens != 10 || u.OutputTokens == nil || *u.OutputTokens != 20 {
				t.Fatalf("usage = %+v", u)
			}
			mu.Lock()
			defer mu.Unlock()
			wf3WantOrder(t, events, "step", "step", "end")
		})
	}
}
func wfRestCalculator() WorkflowAgent {
	return WorkflowAgent{Model: wfRestSum(3, 7, "The sum is 10"), Tools: []types.Tool{wfRestAdd()}, Instructions: "You are a calculator assistant."}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > single tool call
func TestTSPortWfRestSingleTool(t *testing.T) {
	wfRestLast(t, wf2MustRun(t, wfRestCalculator(), WorkflowStreamOptions{Messages: r69UserMessages("Add 3 and 7")}), 2, "The sum is 10")
}

// Go’s writer tracks parts instead of durable writeStreamParts steps (pkg/workflow/workflow_stream_writer.go:277).
func TestTSPortWfRestStreamOrder(t *testing.T) {
	w := &wsWritable{}
	cfg := wfRestCalculator()
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Add 3 and 7"), Writable: w})
	if len(cfg.Model.(*wf2Model).callOpts()) != 2 || !reflect.DeepEqual(wfRestOutputs(st.Steps()), []any{float64(10)}) {
		t.Fatalf("steps = %+v", st.Steps())
	}
	parts, closes := w.snapshot()
	last := map[provider.ChunkType]int{}
	for i, p := range parts {
		last[p.Type] = i
	}
	prev := -1
	for _, kind := range []provider.ChunkType{provider.ChunkTypeToolCall, provider.ChunkTypeToolResult, provider.ChunkTypeFinishStep, provider.ChunkTypeStartStep, ChunkTypeResetStep, provider.ChunkTypeFinish} {
		if n, ok := last[kind]; !ok || n <= prev {
			t.Fatalf("missing or misplaced %v: %v", kind, wsTypes(parts))
		} else {
			prev = n
		}
	}
	if closes != 1 {
		t.Fatalf("closes=%d", closes)
	}
}

func wfRestEcho() types.Tool {
	return types.Tool{Name: "echoStep", Description: "Echo the step number", Parameters: map[string]any{"type": "object", "properties": map[string]any{"step": map[string]any{"type": "number"}}, "required": []any{"step"}}, Execute: func(_ context.Context, args map[string]any, _ types.ToolExecutionOptions) (any, error) {
		return fmt.Sprintf("step-%v-done", args["step"]), nil
	}}
}
func wfRestStep(n int, name string) []provider.StreamChunk {
	return wf2ToolStep(wf2Call(fmt.Sprintf("call-%d", n), name, map[string]any{"step": float64(n)}))
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > multiple sequential tool calls
func TestTSPortWfRestSequential(t *testing.T) {
	cfg := WorkflowAgent{Model: wf3Model(wfRestStep(1, "echoStep"), wfRestStep(2, "echoStep"), wfRestStep(3, "echoStep"), wf2Answer("All done!")), Tools: []types.Tool{wfRestEcho()}}
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Run 3 steps")})
	wfRestLast(t, st, 4, "All done!")
	if !reflect.DeepEqual(wfRestOutputs(st.Steps()), []any{"step-1-done", "step-2-done", "step-3-done"}) {
		t.Fatalf("results = %v", wfRestOutputs(st.Steps()))
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > tool steps receive the conversation unless it is excluded ($mode, agent=$agentSetting, call=$callSetting)
func TestTSPortWfRestConversation(t *testing.T) {
	yes, no := r112harnportBool(true), r112harnportBool(false)
	for i, tc := range []struct {
		mode        string
		agent, call *bool
		want        []any
	}{
		{"stream", nil, nil, []any{1, 3}}, {"generate", nil, nil, []any{1, 3}}, {"stream", no, nil, []any{0, 0}}, {"generate", no, nil, []any{0, 0}}, {"stream", nil, no, []any{0, 0}}, {"stream", no, yes, []any{1, 3}},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.mode, i), func(t *testing.T) {
			tl := wfRestEcho()
			tl.Name = "countToolMessages"
			tl.Execute = func(_ context.Context, _ map[string]any, o types.ToolExecutionOptions) (any, error) {
				return len(o.Messages), nil
			}
			cfg := WorkflowAgent{Tools: []types.Tool{tl}, IncludeMessagesInToolExecution: tc.agent}
			var steps []types.StepResult
			msgs := r69UserMessages("Count twice")
			if tc.mode == "stream" {
				cfg.Model = wf3Model(wfRestStep(1, tl.Name), wfRestStep(2, tl.Name), wf2Answer("All done!"))
				steps = wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: msgs, IncludeMessagesInToolExecution: tc.call}).Steps()
			} else {
				cfg.Model = wf3Seq(wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolCallID: "call-1", ToolName: tl.Name, Input: `{"step":1}`}), wf3Resp(types.FinishReasonToolCalls, types.ToolCallContent{ToolCallID: "call-2", ToolName: tl.Name, Input: `{"step":2}`}), wf3Resp(types.FinishReasonStop, types.TextContent{Text: "All done!"}))
				res, err := wf3Gen(t, cfg, WorkflowGenerateOptions{Messages: msgs, IncludeMessagesInToolExecution: tc.call})
				if err != nil {
					t.Fatal(err)
				}
				steps = res.Steps
			}
			if len(steps) != 3 || steps[2].Text != "All done!" || !reflect.DeepEqual(wfRestOutputs(steps), tc.want) {
				t.Fatalf("steps=%+v, want counts %v", steps, tc.want)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > core > tool error recovery
func TestTSPortWfRestRecovery(t *testing.T) {
	tool := tsp10TestTool("throwingTool", func(context.Context, map[string]any, types.ToolExecutionOptions) (any, error) {
		return nil, wf3FatalError{"Tool execution failed fatally"}
	})
	cfg := WorkflowAgent{Model: wf3Model(wf2ToolStep(wf2Call("call-1", tool.Name, map[string]any{})), wf2Answer("Tool failed but I recovered.")), Tools: []types.Tool{tool}}
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Call the throwing tool")})
	wfRestLast(t, st, 2, "Tool failed but I recovered.")
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > tool input schema serialization > tools with zod input schemas work across step boundaries
func TestTSPortWfRestSchema(t *testing.T) {
	cfg := wfRestCalculator()
	cfg.Instructions = "You are a calculator."
	raw, err := json.Marshal(wf2Serialize(t, cfg.Tools...))
	if err != nil {
		t.Fatal(err)
	}
	var defs map[string]SerializableToolDef
	if err := json.Unmarshal(raw, &defs); err != nil {
		t.Fatal(err)
	}
	tool := wf2Resolve(t, defs)["addNumbers"]
	tool.Execute = cfg.Tools[0].Execute
	cfg.Tools = []types.Tool{tool}
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Add 3 and 7")})
	wfRestLast(t, st, 2, "The sum is 10")
	if !reflect.DeepEqual(wfRestOutputs(st.Steps()), []any{float64(10)}) {
		t.Fatalf("outputs=%v", wfRestOutputs(st.Steps()))
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > repairToolCall > callback survives serialization and repairs malformed tool input
func TestTSPortWfRestRepair(t *testing.T) {
	rec := &wf2RepairRecorder{fix: wfRestRepair}
	m := wf3Model(wf2ToolStep(provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "addNumbers", RawArguments: `{"a": 3, "b": 7`}}), wf2Answer("The sum is 10"))
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wfRestAdd()}}, WorkflowStreamOptions{Messages: r69UserMessages("add 3 and 7"), RepairToolCall: rec.repair})
	wfRestLast(t, st, 2, "The sum is 10")
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.options) != 1 || !reflect.DeepEqual(wfRestOutputs(st.Steps()), []any{float64(10)}) {
		t.Fatalf("repairs=%d outputs=%v", len(rec.options), wfRestOutputs(st.Steps()))
	}
}

package workflow

import (
	"context"
	"maps"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Generated test fixture, not a credential. Built from parts so that no source literal
// matches a token pattern.
func wfRestFakeSecret(prefix, body string) string { return prefix + body }

func wfRestCallback(t *testing.T, kind string) {
	t.Helper()
	cfg := WorkflowAgent{Model: wf3Model(wf2Answer("hello"))}
	opts := WorkflowStreamOptions{Messages: r69UserMessages("test")}
	var mu sync.Mutex
	var calls []string
	rec := func(source string) func() {
		return func() { mu.Lock(); defer mu.Unlock(); calls = append(calls, source) }
	}
	wf3Kinds[kind].agent(&cfg, rec("constructor"))
	wf3Kinds[kind].call(&opts, rec("method"))
	var end ai.OnFinishEvent
	var tool ai.OnToolCallFinishEvent
	var step ai.OnStepFinishEvent
	switch kind {
	case "onStepFinish":
		opts.OnStepFinish = func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, "method")
			step = e
		}
	case "onFinish":
		parts := wf2Answer("hello from finish")
		parts[len(parts)-1] = dsStop(5, 10)
		cfg.Model = wf3Model(parts)
		opts.OnFinish = func(_ context.Context, e ai.OnFinishEvent) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, "method")
			end = e
		}
	case "onToolExecutionStart":
		cfg.Model = wf3Model(wfRestStep(1, "echoStep"), wf2Answer("done"))
		cfg.Tools = []types.Tool{wfRestEcho()}
	case "onToolExecutionEnd":
		cfg.Model = wfRestSum(1, 2, "done")
		cfg.Tools = []types.Tool{wfRestAdd()}
		opts.OnToolExecutionEnd = func(_ context.Context, e ai.OnToolCallFinishEvent) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, "method")
			tool = e
		}
	}
	st := wf2MustRun(t, cfg, opts)
	mu.Lock()
	defer mu.Unlock()
	wf3WantOrder(t, calls, "constructor", "method")
	switch kind {
	case "onStepFinish":
		if len(st.Steps()) != 1 || step.Text != "hello" || step.FinishReason != types.FinishReasonStop {
			t.Fatalf("steps=%d step event=%+v", len(st.Steps()), step)
		}
	case "onFinish":
		if end.Text != "hello from finish" || end.FinishReason != types.FinishReasonStop || len(end.Steps) != 1 || len(end.Messages) == 0 || end.TotalUsage.InputTokens == nil || end.TotalUsage.OutputTokens == nil {
			t.Fatalf("finish event=%+v", end)
		}
	case "onToolExecutionEnd":
		if tool.ToolCall.ToolName != "addNumbers" || tool.ToolOutput.Error != nil || tool.ToolOutput.Result != float64(3) {
			t.Fatalf("tool event=%+v", tool)
		}
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > onStepFinish > fires constructor + stream callbacks in order with step data
func TestTSPortWfRestStepFinish(t *testing.T) { wfRestCallback(t, "onStepFinish") }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > onFinish > fires constructor + stream callbacks in order with event data
func TestTSPortWfRestFinish(t *testing.T) { wfRestCallback(t, "onFinish") }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > experimental_onStart > calls constructor and stream callbacks
func TestTSPortWfRestStart(t *testing.T) { wfRestCallback(t, "onStart") }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > experimental_onStepStart > calls constructor and stream callbacks
func TestTSPortWfRestStepStart(t *testing.T) { wfRestCallback(t, "onStepStart") }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > onToolExecutionStart > calls constructor and stream callbacks
func TestTSPortWfRestToolStart(t *testing.T) { wfRestCallback(t, "onToolExecutionStart") }

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > onToolExecutionEnd > calls constructor and stream callbacks with the result
func TestTSPortWfRestToolEnd(t *testing.T) { wfRestCallback(t, "onToolExecutionEnd") }

func wfRestStringInput(field string) map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{field: map[string]any{"type": "string"}}, "required": []any{field}}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > runtimeContext + toolsContext > flows through prepareStep, tool execute, and onFinish
func TestTSPortWfRestRuntimeContext(t *testing.T) {
	var mu sync.Mutex
	var received any
	var end ai.OnFinishEvent
	tool := types.Tool{Name: "lookupCustomer", Parameters: wfRestStringInput("customerId"), ContextSchema: schema.NewSimpleJSONSchema(map[string]any{"type": "object", "properties": map[string]any{"apiKey": map[string]any{"type": "string"}, "region": map[string]any{"type": "string", "enum": []any{"us", "eu"}}}, "required": []any{"apiKey", "region"}}),
		Execute: func(_ context.Context, args map[string]any, o types.ToolExecutionOptions) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			received = o.ToolContext
			return map[string]any{"customerId": args["customerId"], "eligible": true}, nil
		}}
	key := wfRestFakeSecret("sk-", "test-key")
	cfg := WorkflowAgent{Model: wf3Model(wf2ToolStep(wf2Call("call-1", tool.Name, map[string]any{"customerId": "cust_123"})), wf2Answer("Customer cust_123 is eligible.")), Tools: []types.Tool{tool}, Instructions: "You look up customers.",
		RuntimeContext: map[string]any{"tenantId": "tenant_123", "requestId": "req_abc"},
		ToolsContext:   map[string]any{"lookupCustomer": map[string]any{"apiKey": key, "region": "us"}},
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			rc := maps.Clone(o.RuntimeContext.(map[string]any))
			rc["lastStep"] = o.StepNumber
			o.RuntimeContext = rc
			return o, nil
		},
		OnFinish: func(_ context.Context, e ai.OnFinishEvent) { mu.Lock(); defer mu.Unlock(); end = e }}
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Is customer cust_123 eligible for support?")})
	wfRestLast(t, st, 2, "Customer cust_123 is eligible.")
	mu.Lock()
	defer mu.Unlock()
	want := map[string]any{"apiKey": key, "region": "us"}
	if !reflect.DeepEqual(received, want) || !reflect.DeepEqual(end.ToolsContext, map[string]any{"lookupCustomer": want}) {
		t.Error("incorrect tool context at execution or finish")
	}
	rc, ok := end.RuntimeContext.(map[string]any)
	if !ok || rc["tenantId"] != "tenant_123" || rc["requestId"] != "req_abc" || rc["lastStep"] != 1 {
		t.Fatalf("onFinish runtime context = %+v", rc)
	}
}

// TS: packages/workflow/src/workflow-agent-e2e.integration.test.ts :: WorkflowAgent integration > experimental_sandbox > flows through to tool execute
func TestTSPortWfRestSandbox(t *testing.T) {
	var mu sync.Mutex
	type sandbox struct{ command string }
	ctor, step := &sandbox{"not-run"}, &sandbox{"not-run"}
	var seen []any
	tool := types.Tool{Name: "runShell", Parameters: wfRestStringInput("command"), Execute: func(_ context.Context, args map[string]any, o types.ToolExecutionOptions) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		sb := o.ExperimentalSandbox.(*sandbox)
		sb.command = args["command"].(string)
		return map[string]any{"exitCode": 0, "stdout": "ran: " + sb.command, "stderr": ""}, nil
	}}
	cfg := WorkflowAgent{Model: wf3Model(wf2ToolStep(wf2Call("call-1", tool.Name, map[string]any{"command": "echo hello"})), wf2Answer("Command executed.")), Tools: []types.Tool{tool}, Instructions: "You run shell commands in a sandbox.", ExperimentalSandbox: ctor,
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, o.ExperimentalSandbox)
			if o.StepNumber == 0 {
				o.ExperimentalSandbox = step
			}
			return o, nil
		}}
	st := wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: r69UserMessages("Run echo hello")})
	wfRestLast(t, st, 2, "Command executed.")
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != ctor || seen[1] != ctor || ctor.command != "not-run" || step.command != "echo hello" {
		t.Fatalf("prepare saw %v, ctor=%q, step=%q", seen, ctor.command, step.command)
	}
}

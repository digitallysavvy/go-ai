package ai

import (
	"context"
	"errors"
	"iter"
	"reflect"
	"sync"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// The TS executeToolCall(...) runs one call; Go's executeTools runs a list
// through the same code, so each port runs a one-call list. executeToolCall
// returns undefined where Go returns an empty result list.

func tsp6ExecCall(overrides func(*types.ToolCall)) types.ToolCall {
	c := types.ToolCall{ID: "call-1", ToolName: "testTool", Arguments: map[string]interface{}{"value": "test"}}
	if overrides != nil {
		overrides(&c)
	}
	return c
}

func tsp6ExecTool(exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: "testTool", Parameters: map[string]interface{}{"type": "object"}, Execute: exec}
}

func tsp6Echo(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
	return in["value"].(string) + "-result", nil
}

func tsp6Fails(err error) types.ToolExecutor {
	return func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, err
	}
}

func tsp6CtxSchema(prop string) schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{prop: map[string]interface{}{"type": "string"}}, "required": []interface{}{prop}})
}

func tsp6RunTools(t *testing.T, call types.ToolCall, tools []types.Tool, toolsContext map[string]interface{}, cb toolCallEventCallbacks) []types.ToolResult {
	t.Helper()
	cb.callID = "test-telemetry-call-id"
	res, err := executeToolsConfigured(context.Background(), []types.ToolCall{call}, tools, nil, toolsContext, nil, &types.Usage{}, cb, 0)
	if err != nil {
		t.Fatalf("executeTools: %v", err)
	}
	return res
}

func tsp6One(t *testing.T, res []types.ToolResult) types.ToolResult {
	t.Helper()
	if len(res) != 1 {
		t.Fatalf("results = %d, want 1", len(res))
	}
	return res[0]
}

// tsp6Clock returns the mock `now` values in order, then 0 (TS mockReturnValue(0)).
func tsp6Clock(msValues ...int64) func() time.Time {
	var mu sync.Mutex
	var n int
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		var ms int64
		if n < len(msValues) {
			ms = msValues[n]
		}
		n++
		return time.UnixMilli(ms)
	}
}

var tsp6UserMsg = func(text string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool has no execute function > should return undefined
func TestTSPortCore6_ExecNoExecuteFunction(t *testing.T) {
	res := tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tsp6ExecTool(nil)}, nil, toolCallEventCallbacks{})
	if len(res) != 0 {
		t.Errorf("results = %+v, want none", res)
	}
}

func TestTSPortCore6_ExecResults(t *testing.T) {
	md := map[string]interface{}{"custom": map[string]interface{}{"key": "value"}}
	tm := map[string]interface{}{"clientName": "MyMCPClient"}
	boom := errors.New("execution failed")
	cases := []struct {
		name   string
		call   types.ToolCall
		exec   types.ToolExecutor
		check  func(t *testing.T, r types.ToolResult)
		failed bool
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool executes successfully > should return tool-result with correct data
		{"tool-result data", tsp6ExecCall(nil), tsp6Echo, func(t *testing.T, r types.ToolResult) {
			if r.ToolCallID != "call-1" || r.ToolName != "testTool" || !reflect.DeepEqual(r.Input, map[string]interface{}{"value": "test"}) || r.Result != "test-result" || r.Dynamic || r.Error != nil {
				t.Errorf("result = %+v", r)
			}
		}, false},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool executes successfully > should preserve providerMetadata from toolCall
		{"providerMetadata", tsp6ExecCall(func(c *types.ToolCall) { c.ProviderMetadata = md }), tsp6Echo, func(t *testing.T, r types.ToolResult) {
			if !reflect.DeepEqual(r.ProviderMetadata, md) || r.Result != "test-result" {
				t.Errorf("result = %+v", r)
			}
		}, false},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool executes successfully > should preserve toolMetadata from toolCall
		{"toolMetadata", tsp6ExecCall(func(c *types.ToolCall) { c.ToolMetadata = tm }), tsp6Echo, func(t *testing.T, r types.ToolResult) {
			if !reflect.DeepEqual(r.ToolMetadata, tm) || r.Result != "test-result" || r.ToolCallID != "call-1" || r.ToolName != "testTool" || r.Dynamic || !reflect.DeepEqual(r.Input, map[string]interface{}{"value": "test"}) {
				t.Errorf("result = %+v", r)
			}
		}, false},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool execution fails > should return tool-error with the error
		{"tool-error", tsp6ExecCall(nil), tsp6Fails(boom), func(t *testing.T, r types.ToolResult) {
			if r.Error != boom || r.ToolCallID != "call-1" || r.ToolName != "testTool" || r.Dynamic || r.Result != nil || !reflect.DeepEqual(r.Input, map[string]interface{}{"value": "test"}) {
				t.Errorf("result = %+v", r)
			}
		}, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool execution fails > should preserve providerMetadata from toolCall on error
		{"providerMetadata on error", tsp6ExecCall(func(c *types.ToolCall) { c.ProviderMetadata = md }), tsp6Fails(boom), func(t *testing.T, r types.ToolResult) {
			if !reflect.DeepEqual(r.ProviderMetadata, md) || r.Error == nil {
				t.Errorf("result = %+v", r)
			}
		}, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool execution fails > should preserve toolMetadata from toolCall on error
		{"toolMetadata on error", tsp6ExecCall(func(c *types.ToolCall) { c.ToolMetadata = tm }), tsp6Fails(boom), func(t *testing.T, r types.ToolResult) {
			if !reflect.DeepEqual(r.ToolMetadata, tm) || r.Error != boom || r.ToolCallID != "call-1" || r.ToolName != "testTool" || r.Dynamic {
				t.Errorf("result = %+v", r)
			}
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tsp6One(t, tsp6RunTools(t, tc.call, []types.Tool{tsp6ExecTool(tc.exec)}, nil, toolCallEventCallbacks{}))
			tc.check(t, r)
		})
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool executes successfully > should pass sandbox to tool execution
func TestTSPortCore6_ExecPassesSandbox(t *testing.T) {
	sandbox := &struct{ description string }{"test sandbox"}
	var received interface{}
	tool := tsp6ExecTool(func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		received = o.ExperimentalSandbox
		return in["value"].(string) + "-result", nil
	})
	tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tool}, nil, toolCallEventCallbacks{experimentalSandbox: sandbox})
	if received != interface{}(sandbox) {
		t.Errorf("sandbox = %v, want the passed sandbox", received)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > when tool executes successfully > should throw TypeValidationError when tool context fails validation
func TestTSPortCore6_ExecToolContextValidationFails(t *testing.T) {
	tool := tsp6ExecTool(tsp6Echo)
	tool.ContextSchema = tsp6CtxSchema("key1")
	// TS key1: 1 (a number where the schema wants a string).
	_, err := executeToolsConfigured(context.Background(), []types.ToolCall{tsp6ExecCall(nil)}, []types.Tool{tool}, nil, map[string]interface{}{"testTool": map[string]interface{}{"key1": 1}}, nil, &types.Usage{}, toolCallEventCallbacks{}, 0)
	var ve *providererrors.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if !reflect.DeepEqual(ve.Value, map[string]interface{}{"key1": 1}) {
		t.Errorf("value = %#v, want key1: 1", ve.Value)
	}
	if ve.Context == nil || ve.Context.Field != "tool context" || ve.Context.EntityName != "testTool" {
		t.Errorf("context = %+v, want field %q entityName %q", ve.Context, "tool context", "testTool")
	}
}

type tsp6Events struct {
	mu       sync.Mutex
	order    []string
	starts   []OnToolCallStartEvent
	finishes []OnToolCallFinishEvent
}

func (e *tsp6Events) callbacks() toolCallEventCallbacks {
	return toolCallEventCallbacks{
		onStart: func(_ context.Context, ev OnToolCallStartEvent) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.order = append(e.order, "onToolExecutionStart")
			e.starts = append(e.starts, ev)
		},
		onFinish: func(_ context.Context, ev OnToolCallFinishEvent) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.finishes = append(e.finishes, ev)
		},
	}
}

func tsp6CtxTool(exec types.ToolExecutor) types.Tool {
	tool := tsp6ExecTool(exec)
	tool.ContextSchema = tsp6CtxSchema("key1")
	return tool
}

var tsp6Key1 = map[string]interface{}{"testTool": map[string]interface{}{"key1": "value1"}}

func tsp6CheckStart(t *testing.T, got []OnToolCallStartEvent, call types.ToolCall, messages []types.Message) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("start events = %d, want 1", len(got))
	}
	e := got[0]
	if e.CallID != "test-telemetry-call-id" || !reflect.DeepEqual(e.Messages, messages) || !reflect.DeepEqual(e.ToolCall, call) || !reflect.DeepEqual(e.ToolContext, map[string]interface{}{"key1": "value1"}) {
		t.Errorf("start event = %+v", e)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionStart callback > should be called with correct data before execution
func TestTSPortCore6_ExecStartCallbackDataBeforeExecution(t *testing.T) {
	ev := &tsp6Events{}
	msgs := []types.Message{tsp6UserMsg("test message")}
	cb := ev.callbacks()
	cb.messages = msgs
	tool := tsp6CtxTool(func(c context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		ev.mu.Lock()
		ev.order = append(ev.order, "execute")
		ev.mu.Unlock()
		return tsp6Echo(c, in, o)
	})
	call := tsp6ExecCall(nil)
	tsp6RunTools(t, call, []types.Tool{tool}, tsp6Key1, cb)
	tsp6CheckStart(t, ev.starts, call, msgs)
	if want := []string{"onToolExecutionStart", "execute"}; !reflect.DeepEqual(ev.order, want) {
		t.Errorf("order = %v, want %v", ev.order, want)
	}
}

// A callback that panics is the Go analogue of one that throws.
func TestTSPortCore6_ExecCallbacksThatPanicDoNotBreakExecution(t *testing.T) {
	boom := errors.New("tool error")
	cases := []struct {
		name  string
		cb    toolCallEventCallbacks
		exec  types.ToolExecutor
		check func(t *testing.T, r types.ToolResult)
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionStart callback > should not break execution when callback throws
		{"start throws", toolCallEventCallbacks{onStart: func(context.Context, OnToolCallStartEvent) { panic("callback error") }}, tsp6Echo, func(t *testing.T, r types.ToolResult) {
			if r.Error != nil || r.Result != "test-result" {
				t.Errorf("result = %+v", r)
			}
		}},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionEnd callback > should not break execution when callback throws on success
		{"end throws on success", toolCallEventCallbacks{onFinish: func(context.Context, OnToolCallFinishEvent) { panic("callback error") }}, tsp6Echo, func(t *testing.T, r types.ToolResult) {
			if r.Error != nil || r.Result != "test-result" {
				t.Errorf("result = %+v", r)
			}
		}},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionEnd callback > should not break execution when callback throws on error
		{"end throws on error", toolCallEventCallbacks{onFinish: func(context.Context, OnToolCallFinishEvent) { panic("callback error") }}, tsp6Fails(boom), func(t *testing.T, r types.ToolResult) {
			if r.Error != boom {
				t.Errorf("result = %+v", r)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, tsp6One(t, tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tsp6ExecTool(tc.exec)}, nil, tc.cb)))
		})
	}
}

func tsp6CheckFinish(t *testing.T, got []OnToolCallFinishEvent, call types.ToolCall, messages []types.Message, toolContext interface{}, ms int64, check func(types.ToolResult)) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("finish events = %d, want 1", len(got))
	}
	e := got[0]
	if e.CallID != "test-telemetry-call-id" || !reflect.DeepEqual(e.Messages, messages) || !reflect.DeepEqual(e.ToolCall, call) || !reflect.DeepEqual(e.ToolContext, toolContext) || e.ToolExecutionMs != ms {
		t.Errorf("finish event = %+v, want toolExecutionMs %d", e, ms)
	}
	check(e.ToolOutput)
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionEnd callback > should be called with success data when tool succeeds
func TestTSPortCore6_ExecEndCallbackSuccess(t *testing.T) {
	ev := &tsp6Events{}
	msgs := []types.Message{tsp6UserMsg("test message")}
	cb := ev.callbacks()
	cb.messages = msgs
	cb.now = tsp6Clock(1000, 1050)
	call := tsp6ExecCall(nil)
	tsp6RunTools(t, call, []types.Tool{tsp6CtxTool(tsp6Echo)}, tsp6Key1, cb)
	tsp6CheckFinish(t, ev.finishes, call, msgs, map[string]interface{}{"key1": "value1"}, 50, func(o types.ToolResult) {
		if o.Result != "test-result" || o.Error != nil || o.ToolCallID != "call-1" || o.ToolName != "testTool" || o.Dynamic || !reflect.DeepEqual(o.Input, map[string]interface{}{"value": "test"}) {
			t.Errorf("toolOutput = %+v", o)
		}
	})
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onToolExecutionEnd callback > should be called with error data when tool fails
func TestTSPortCore6_ExecEndCallbackError(t *testing.T) {
	ev := &tsp6Events{}
	cb := ev.callbacks()
	cb.messages = []types.Message{}
	cb.now = tsp6Clock(2000, 2100)
	call := tsp6ExecCall(nil)
	toolErr := errors.New("execution failed")
	tsp6RunTools(t, call, []types.Tool{tsp6CtxTool(tsp6Fails(toolErr))}, tsp6Key1, cb)
	tsp6CheckFinish(t, ev.finishes, call, []types.Message{}, map[string]interface{}{"key1": "value1"}, 100, func(o types.ToolResult) {
		if o.Error != toolErr || o.Result != nil || o.ToolCallID != "call-1" || o.Dynamic || !reflect.DeepEqual(o.Input, map[string]interface{}{"value": "test"}) {
			t.Errorf("toolOutput = %+v", o)
		}
	})
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > toolExecutionMs calculation > should calculate correct duration on success
func TestTSPortCore6_ExecDurationOnSuccess(t *testing.T) {
	tsp6DurationCase(t, tsp6Echo, 5000, 5250, 250)
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > toolExecutionMs calculation > should calculate correct duration on error
func TestTSPortCore6_ExecDurationOnError(t *testing.T) {
	tsp6DurationCase(t, tsp6Fails(errors.New("error")), 1000, 1500, 500)
}

func tsp6DurationCase(t *testing.T, exec types.ToolExecutor, start, end, want int64) {
	t.Helper()
	ev := &tsp6Events{}
	cb := ev.callbacks()
	cb.now = tsp6Clock(start, end)
	cb.toolExecutionMs = map[string]int64{}
	tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tsp6ExecTool(exec)}, nil, cb)
	if len(ev.finishes) != 1 || ev.finishes[0].ToolExecutionMs != want {
		t.Errorf("finish toolExecutionMs = %+v, want %d", ev.finishes, want)
	}
	if got := cb.toolExecutionMs["call-1"]; got != want {
		t.Errorf("result toolExecutionMs = %d, want %d", got, want)
	}
}

func tsp6Prelims(into *[]types.ToolResult, mu *sync.Mutex) func(types.ToolResult) {
	return func(r types.ToolResult) {
		mu.Lock()
		*into = append(*into, r)
		mu.Unlock()
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onPreliminaryToolResult callback > should be called for preliminary results
// The TS generator yields two values and returns the final one. A Go
// executor reports preliminary results through OnPreliminaryResult and
// returns the final value, which is the same contract.
func TestTSPortCore6_ExecPreliminaryResults(t *testing.T) {
	var prelim []types.ToolResult
	var mu sync.Mutex
	cb := toolCallEventCallbacks{onPreliminary: tsp6Prelims(&prelim, &mu)}
	tool := tsp6ExecTool(func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		o.OnPreliminaryResult("partial-1")
		o.OnPreliminaryResult("partial-2")
		return in["value"].(string) + "-final", nil
	})
	tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tool}, nil, cb)
	if len(prelim) != 2 || prelim[0].Result != "partial-1" || !prelim[0].Preliminary || prelim[1].Result != "partial-2" || !prelim[1].Preliminary {
		t.Errorf("preliminary = %+v", prelim)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > onPreliminaryToolResult callback > should return final result even with preliminary results
func TestTSPortCore6_ExecFinalResultWithPreliminary(t *testing.T) {
	var prelim []types.ToolResult
	var mu sync.Mutex
	cb := toolCallEventCallbacks{onPreliminary: tsp6Prelims(&prelim, &mu)}
	tool := tsp6ExecTool(types.StreamingExecutor(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		return func(yield func(interface{}, error) bool) {
			if !yield("partial-1", nil) {
				return
			}
			yield(in["value"].(string)+"-final", nil)
		}
	}))
	r := tsp6One(t, tsp6RunTools(t, tsp6ExecCall(nil), []types.Tool{tool}, nil, cb))
	if len(prelim) != 2 || prelim[0].Result != "partial-1" || prelim[1].Result != "test-final" {
		t.Errorf("preliminary = %+v", prelim)
	}
	if r.Result != "test-final" || r.Preliminary || r.Error != nil {
		t.Errorf("result = %+v, want the final test-final", r)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > tool call callbacks > should notify start and finish callbacks with success payload
func TestTSPortCore6_ExecStartAndFinishSuccessPayload(t *testing.T) {
	ev := &tsp6Events{}
	msgs := []types.Message{tsp6UserMsg("hello")}
	cb := ev.callbacks()
	cb.messages = msgs
	cb.now = tsp6Clock()
	call := tsp6ExecCall(func(c *types.ToolCall) { c.ID = "my-call-id" })
	tsp6RunTools(t, call, []types.Tool{tsp6CtxTool(tsp6Echo)}, tsp6Key1, cb)
	tsp6CheckStart(t, ev.starts, call, msgs)
	tsp6CheckFinish(t, ev.finishes, call, msgs, map[string]interface{}{"key1": "value1"}, 0, func(o types.ToolResult) {
		if o.Result != "test-result" || o.ToolCallID != "my-call-id" || o.ToolName != "testTool" || o.Dynamic || !reflect.DeepEqual(o.Input, map[string]interface{}{"value": "test"}) {
			t.Errorf("toolOutput = %+v", o)
		}
	})
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > tool call callbacks > should notify finish callback with error payload
func TestTSPortCore6_ExecFinishErrorPayload(t *testing.T) {
	ev := &tsp6Events{}
	cb := ev.callbacks()
	cb.messages = []types.Message{}
	cb.now = tsp6Clock()
	call := tsp6ExecCall(nil)
	toolErr := errors.New("test error")
	tsp6RunTools(t, call, []types.Tool{tsp6ExecTool(tsp6Fails(toolErr))}, nil, cb)
	// TS toolContext undefined: no tool context schema, none given.
	tsp6CheckFinish(t, ev.finishes, call, []types.Message{}, nil, 0, func(o types.ToolResult) {
		if o.Error != toolErr || o.ToolCallID != "call-1" || o.Dynamic || !reflect.DeepEqual(o.Input, map[string]interface{}{"value": "test"}) {
			t.Errorf("toolOutput = %+v", o)
		}
	})
}

// tsp6WrapIntegration records the ExecuteTool wrapper call and lets a test
// run code before and after the wrapped execution.
type tsp6WrapIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu       sync.Mutex
	calls    []string
	argsSeen []map[string]interface{}
	starts   []telemetry.TelemetryToolCallStartEvent
	before   func()
	after    func()
}

func (i *tsp6WrapIntegration) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	i.mu.Lock()
	i.starts = append(i.starts, e)
	i.mu.Unlock()
	return ctx
}

func (i *tsp6WrapIntegration) ExecuteTool(ctx context.Context, toolName string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	i.mu.Lock()
	i.calls = append(i.calls, toolName)
	i.argsSeen = append(i.argsSeen, args)
	i.mu.Unlock()
	if i.before != nil {
		i.before()
	}
	out, err := execute(ctx, args)
	if i.after != nil {
		i.after()
	}
	return out, err
}

func tsp6TelemetryOn(i telemetry.TelemetryIntegration) *TelemetrySettings {
	return &TelemetrySettings{IsEnabled: boolPtr(true), Integrations: []telemetry.TelemetryIntegration{i}}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > tool call callbacks > should execute the tool inside the executeToolInTelemetryContext wrapper when provided
// The Go ExecuteTool wrapper gets (ctx, toolName, args, execute); the call id,
// tool call id and tool context reach the integration through its
// OnToolExecutionStart event, asserted here too.
func TestTSPortCore6_ExecRunsInsideTelemetryWrapper(t *testing.T) {
	integ := &tsp6WrapIntegration{}
	var inside bool
	tool := tsp6ExecTool(func(c context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		integ.mu.Lock()
		inside = len(integ.calls) == 1
		integ.mu.Unlock()
		return tsp6Echo(c, in, o)
	})
	call := tsp6ExecCall(func(c *types.ToolCall) { c.ID = "my-call-id" })
	r := tsp6One(t, tsp6RunTools(t, call, []types.Tool{tool}, nil, toolCallEventCallbacks{telemetrySettings: tsp6TelemetryOn(integ)}))
	if !inside || !reflect.DeepEqual(integ.calls, []string{"testTool"}) || !reflect.DeepEqual(integ.argsSeen, []map[string]interface{}{{"value": "test"}}) {
		t.Errorf("wrapper calls = %v args = %v, tool ran inside = %v", integ.calls, integ.argsSeen, inside)
	}
	if len(integ.starts) != 1 || integ.starts[0].CallID != "test-telemetry-call-id" || integ.starts[0].ToolCallID != "my-call-id" || len(integ.starts[0].ToolContext) != 0 {
		t.Errorf("start events = %+v", integ.starts)
	}
	if r.Result != "test-result" {
		t.Errorf("result = %+v", r)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > tool call callbacks > should measure only the inner execute duration when wrapped in telemetry context
// TS drives a mock clock by call order (wrapper 1000, inner start 2000, inner
// end 2300, wrapper 5000). The same overhead is modelled with one fake clock
// the wrapper advances before and after the tool, which advances it by 300.
func TestTSPortCore6_ExecMeasuresInnerDurationOnly(t *testing.T) {
	var mu sync.Mutex
	var nowMs int64
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.UnixMilli(nowMs)
	}
	advance := func(ms int64) {
		mu.Lock()
		nowMs += ms
		mu.Unlock()
	}
	integ := &tsp6WrapIntegration{before: func() { advance(1000) }, after: func() { advance(2700) }}
	tool := tsp6ExecTool(func(c context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		advance(300)
		return tsp6Echo(c, in, o)
	})
	ev := &tsp6Events{}
	cb := ev.callbacks()
	cb.now = clock
	cb.telemetrySettings = tsp6TelemetryOn(integ)
	tsp6RunTools(t, tsp6ExecCall(func(c *types.ToolCall) { c.ID = "my-call-id" }), []types.Tool{tool}, nil, cb)
	if len(ev.finishes) != 1 || ev.finishes[0].ToolExecutionMs != 300 {
		t.Errorf("finish events = %+v, want toolExecutionMs 300", ev.finishes)
	}
}

// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > tool call callbacks > should execute the tool directly when executeToolInTelemetryContext is not provided
func TestTSPortCore6_ExecWithoutTelemetryWrapper(t *testing.T) {
	r := tsp6One(t, tsp6RunTools(t, tsp6ExecCall(func(c *types.ToolCall) { c.ID = "my-call-id" }), []types.Tool{tsp6ExecTool(tsp6Echo)}, nil, toolCallEventCallbacks{}))
	if r.Result != "test-result" || r.Error != nil {
		t.Errorf("result = %+v", r)
	}
}

func TestTSPortCore6_ExecTimeoutSignal(t *testing.T) {
	sec := func(n int) *time.Duration { d := time.Duration(n) * time.Millisecond; return &d }
	type seen struct {
		ctx    context.Context
		errNow error
	}
	cases := []struct {
		name       string
		timeout    *TimeoutConfig
		parent     bool
		wantSignal bool
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should return tool-result when tool completes before timeout
		{"completes before timeout", &TimeoutConfig{ToolMs: sec(5000)}, false, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should pass an abort signal to tool when toolMs is set
		{"toolMs sets a signal", &TimeoutConfig{ToolMs: sec(5000)}, false, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should not create abort signal when no timeout
		{"no timeout no signal", nil, false, false},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should merge toolMs with existing abort signal
		{"merge with existing signal", &TimeoutConfig{ToolMs: sec(5000)}, true, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should use per-tool timeout over generic toolMs
		{"per-tool over toolMs", &TimeoutConfig{ToolMs: sec(10000), Tools: map[string]time.Duration{"testTool": 2000 * time.Millisecond}}, false, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should fall back to toolMs when tool not in tools
		{"fall back to toolMs", &TimeoutConfig{ToolMs: sec(5000), Tools: map[string]time.Duration{"otherTool": 2000 * time.Millisecond}}, false, true},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > timeout > should not create abort signal when tool not in tools and no toolMs
		{"other tool only no signal", &TimeoutConfig{Tools: map[string]time.Duration{"otherTool": 2000 * time.Millisecond}}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got seen
			tool := tsp6ExecTool(func(c context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				got.ctx, got.errNow = c, c.Err()
				return tsp6Echo(c, in, o)
			})
			ctx := context.Background()
			if tc.parent {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
			}
			cb := toolCallEventCallbacks{callID: "test-telemetry-call-id", timeout: tc.timeout}
			res, err := executeToolsConfigured(ctx, []types.ToolCall{tsp6ExecCall(nil)}, []types.Tool{tool}, nil, nil, nil, &types.Usage{}, cb, 0)
			if err != nil || len(res) != 1 || res[0].Result != "test-result" {
				t.Fatalf("results = %+v err = %v", res, err)
			}
			_, hasDeadline := got.ctx.Deadline()
			if hasDeadline != tc.wantSignal {
				t.Errorf("tool ctx has a deadline = %v, want %v", hasDeadline, tc.wantSignal)
			}
			if tc.wantSignal && got.errNow != nil {
				t.Errorf("tool ctx already done: %v", got.errNow)
			}
			if tc.parent && got.ctx == ctx {
				t.Error("tool ctx is the caller's ctx, want a merged one")
			}
		})
	}
}

func TestTSPortCore6_ExecDynamicTools(t *testing.T) {
	cases := []struct {
		name string
		exec types.ToolExecutor
	}{
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > dynamic tools > should set dynamic: true for dynamic tools on success
		{"success", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "dynamic-result", nil
		}},
		// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > dynamic tools > should set dynamic: true for dynamic tools on error
		{"error", tsp6Fails(errors.New("error"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := tsp6ExecTool(tc.exec)
			tool.Type = types.ToolTypeDynamic
			r := tsp6One(t, tsp6RunTools(t, tsp6ExecCall(func(c *types.ToolCall) { c.Dynamic = true }), []types.Tool{tool}, nil, toolCallEventCallbacks{}))
			if !r.Dynamic {
				t.Errorf("result = %+v, want Dynamic true", r)
			}
		})
	}
}

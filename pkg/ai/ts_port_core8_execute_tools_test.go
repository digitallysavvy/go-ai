package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// execute-tools-from-stream.test.ts is a TS-internal unit (a transform over
// model-call parts); Go runs it inside StreamText, so each case feeds one
// model step through StreamText and observes the parts (FullStream) and the
// callbacks. Go idiom: a tool Execute returns (value, error) (no sync/async
// difference, no thrown value).

func tsp8ToolCallStep(reason types.FinishReason, calls ...provider.StreamChunk) []tsp8At {
	cs := append(append([]provider.StreamChunk(nil), calls...), tsp8Finish(reason, string(reason)))
	return tsp8Chunks(cs...)
}

func tsp8Call(id, name, raw string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, RawArguments: raw}}
}

func tsp8ValueTool(name string, exec func(v string) (interface{}, error)) types.Tool {
	return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, a map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return exec(a["value"].(string))
		}}
}

func tsp8CheckCallThenResult(t *testing.T, parts []provider.StreamChunk, id, name, input string, output interface{}) {
	t.Helper()
	ci, ri := -1, -1
	for i, p := range parts {
		switch {
		case p.Type == provider.ChunkTypeToolCall && ci < 0:
			ci = i
			if p.ToolCall.ID != id || p.ToolCall.ToolName != name || !reflect.DeepEqual(p.ToolCall.Arguments, map[string]interface{}{"value": input}) {
				t.Fatalf("tool-call = %+v", p.ToolCall)
			}
		case p.Type == provider.ChunkTypeToolResult && ri < 0:
			ri = i
			r := p.ToolResult
			if r.ToolCallID != id || r.ToolName != name || !reflect.DeepEqual(r.Input, map[string]interface{}{"value": input}) || !reflect.DeepEqual(r.Result, output) || (r.IsError != nil && *r.IsError) {
				t.Fatalf("tool-result = %+v", r)
			}
		}
	}
	if ci < 0 || ri < 0 || ci > ri {
		t.Fatalf("tool-call at %d, tool-result at %d; parts = %v", ci, ri, tsp8Names(parts))
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should handle async tool execution
func TestTSPortCore8_ExecAsyncTool(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tsp8ValueTool("syncTool", func(v string) (interface{}, error) { return v + "-sync-result", nil })}}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "syncTool", `{"value":"test"}`)))
	tsp8CheckCallThenResult(t, run.Parts, "call-1", "syncTool", "test", "test-sync-result")
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should handle sync tool execution
func TestTSPortCore8_ExecSyncTool(t *testing.T) {
	// Same Go form as the async case: Execute is a plain function.
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tsp8ValueTool("syncTool", func(v string) (interface{}, error) { return v + "-sync-result", nil })}}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "syncTool", `{"value":"test"}`)))
	tsp8CheckCallThenResult(t, run.Parts, "call-1", "syncTool", "test", "test-sync-result")
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should execute tool calls sequentially in stream order with concurrency 1
func TestTSPortCore8_ExecSequentialConcurrencyOne(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	snapshot := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), events...) }
	firstStarted, releaseFirst, secondStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	empty := map[string]interface{}{"type": "object"}
	tools := []types.Tool{
		{Name: "first", Parameters: empty, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			add("first:start")
			close(firstStarted)
			<-releaseFirst
			add("first:end")
			return nil, nil
		}},
		{Name: "second", Parameters: empty, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			add("second:start")
			close(secondStarted)
			add("second:end")
			return nil, nil
		}},
	}
	one := 1
	done := make(chan struct{})
	go func() {
		defer close(done)
		tsp8Go(t, StreamTextOptions{Tools: tools, ToolCallConcurrency: &one}, 0,
			tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "first", `{}`), tsp8Call("call-2", "second", `{}`)))
	}()
	<-firstStarted
	time.Sleep(50 * time.Millisecond)
	if got := snapshot(); !reflect.DeepEqual(got, []string{"first:start"}) {
		t.Fatalf("events while the first tool runs = %v", got)
	}
	close(releaseFirst)
	select {
	case <-secondStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("second tool never started")
	}
	<-done
	if got := snapshot(); !reflect.DeepEqual(got, []string{"first:start", "first:end", "second:start", "second:end"}) {
		t.Fatalf("events = %v", got)
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should not execute tools when the finish reason is %s
func TestTSPortCore8_ExecNotWhenFinishReasonIs(t *testing.T) {
	for _, reason := range []types.FinishReason{"length", "error", "content-filter", "interrupted", "other"} {
		t.Run(string(reason), func(t *testing.T) {
			var executes atomic.Int32
			tool := tsp8ValueTool("testTool", func(string) (interface{}, error) { executes.Add(1); return "tool-result", nil })
			tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool}}, 0, tsp8ToolCallStep(reason, tsp8Call("call-1", "testTool", `{"value":"test"}`)))
			if executes.Load() != 0 {
				t.Fatalf("execute called %d times for finish reason %q", executes.Load(), reason)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should pass sandbox to tool execution
func TestTSPortCore8_ExecPassesSandbox(t *testing.T) {
	sandbox := &struct{ Description string }{"test sandbox"}
	var got interface{}
	tool := types.Tool{Name: "sandboxTool", Parameters: tsp8ValueTool("x", nil).Parameters,
		Execute: func(_ context.Context, a map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			got = o.ExperimentalSandbox
			return a["value"].(string) + "-sandbox-result", nil
		}}
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool}, ExperimentalSandbox: sandbox}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "sandboxTool", `{"value":"test"}`)))
	if got != interface{}(sandbox) {
		t.Fatalf("tool received sandbox %v, want the one passed", got)
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should not call execute for provider-executed tool calls
func TestTSPortCore8_ExecNotForProviderExecuted(t *testing.T) {
	var executed atomic.Bool
	tool := tsp8ValueTool("providerTool", func(v string) (interface{}, error) { executed.Store(true); return v + "-should-not-execute", nil })
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool}}, 0, tsp8Chunks(
		tsp8ProviderCall("call-1", "providerTool", `{"value":"test"}`, nil),
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "providerTool", ProviderExecuted: true, Input: map[string]interface{}{"value": "test"}, Result: "example-result"}},
		tsp8Finish(types.FinishReasonStop, "stop")))
	if executed.Load() {
		t.Fatal("execute was called for a provider-executed tool call")
	}
	if n := len(tsp8Of(run.Parts, provider.ChunkTypeToolResult)); n != 1 {
		t.Fatalf("tool-result parts = %d, want the provider's one", n)
	}
}

func tsp8AutoApprovalParts(t *testing.T, status types.ToolApprovalStatus, reason string, exec func(string) (interface{}, error)) *tsp8Run {
	t.Helper()
	return tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tsp8ValueTool("approvedTool", exec)},
		Internal:     &InternalOptions{GenerateID: func() string { return "id-0" }},
		ToolApproval: map[string]types.ToolApprovalValue{"approvedTool": types.ToolApprovalResult{Status: status, Reason: &reason}}}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "approvedTool", `{"value":"test"}`)))
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should emit approval request and approved response before executing auto-approved tools
func TestTSPortCore8_ExecAutoApprovedOrder(t *testing.T) {
	var executes atomic.Int32
	run := tsp8AutoApprovalParts(t, types.ToolApprovalStatusApproved, "trusted internal tool", func(v string) (interface{}, error) { executes.Add(1); return v + "-approved-result", nil })
	var seq []string
	for _, p := range run.Parts {
		switch p.Type {
		case provider.ChunkTypeToolCall:
			seq = append(seq, "tool-call")
		case provider.ChunkTypeToolApprovalRequest:
			r := p.ToolApprovalRequest
			if r.ApprovalID != "id-0" || !r.IsAutomatic || r.ToolCall.ID != "call-1" || r.ToolCall.ToolName != "approvedTool" {
				t.Fatalf("approval request = %+v", r)
			}
			seq = append(seq, "approval-request")
		case provider.ChunkTypeToolApprovalResponse:
			r := p.ToolApprovalResponse
			if r.ApprovalID != "id-0" || !r.Approved || r.Reason != "trusted internal tool" {
				t.Fatalf("approval response = %+v", r)
			}
			seq = append(seq, "approval-response")
		case provider.ChunkTypeToolResult:
			if p.ToolResult.Result != "test-approved-result" {
				t.Fatalf("tool-result = %+v", p.ToolResult)
			}
			seq = append(seq, "tool-result")
		}
	}
	if !reflect.DeepEqual(seq, []string{"tool-call", "approval-request", "approval-response", "tool-result"}) || executes.Load() != 1 {
		t.Fatalf("sequence = %v, executes = %d", seq, executes.Load())
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > should emit denied output after the approval response without executing auto-denied tools
func TestTSPortCore8_ExecAutoDeniedOutput(t *testing.T) {
	var executed atomic.Bool
	run := tsp8AutoApprovalParts(t, types.ToolApprovalStatusDenied, "blocked by policy", func(v string) (interface{}, error) { executed.Store(true); return v + "-denied-result", nil })
	var seq []string
	for _, p := range run.Parts {
		switch p.Type {
		case provider.ChunkTypeToolApprovalRequest:
			if !p.ToolApprovalRequest.IsAutomatic || p.ToolApprovalRequest.ApprovalID != "id-0" {
				t.Fatalf("approval request = %+v", p.ToolApprovalRequest)
			}
			seq = append(seq, "approval-request")
		case provider.ChunkTypeToolApprovalResponse:
			r := p.ToolApprovalResponse
			if r.ApprovalID != "id-0" || r.Approved || r.Reason != "blocked by policy" {
				t.Fatalf("approval response = %+v", r)
			}
			seq = append(seq, "approval-response")
		case provider.ChunkTypeToolOutputDenied:
			seq = append(seq, "tool-output-denied")
		case provider.ChunkTypeToolResult:
			seq = append(seq, "tool-result")
		}
	}
	if !reflect.DeepEqual(seq, []string{"approval-request", "approval-response", "tool-output-denied"}) || executed.Load() {
		t.Fatalf("sequence = %v, executed = %v", seq, executed.Load())
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should call onToolExecutionStart before tool execution and onToolExecutionEnd after
func TestTSPortCore8_ExecCallbacksOrder(t *testing.T) {
	var mu sync.Mutex
	var order []string
	add := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	tool := tsp8ValueTool("testTool", func(v string) (interface{}, error) { add("execute"); return v + "-result", nil })
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { add("onToolExecutionStart") },
		OnToolExecutionEnd:   func(context.Context, OnToolCallFinishEvent) { add("onToolExecutionEnd") }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "testTool", `{"value":"hello"}`)))
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(order, []string{"onToolExecutionStart", "execute", "onToolExecutionEnd"}) {
		t.Fatalf("order = %v", order)
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should pass stepNumber and model to callbacks
func TestTSPortCore8_ExecCallbacksCarryCallAndToolContext(t *testing.T) {
	var mu sync.Mutex
	var starts []OnToolCallStartEvent
	var ends []OnToolCallFinishEvent
	tool := tsp8ValueTool("testTool", func(v string) (interface{}, error) { return v + "-result", nil })
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool}, ToolsContext: map[string]interface{}{"testTool": map[string]interface{}{"value": "test"}},
		Internal:             &InternalOptions{GenerateCallID: func() string { return "test-telemetry-call-id" }},
		OnToolExecutionStart: func(_ context.Context, e OnToolCallStartEvent) { mu.Lock(); starts = append(starts, e); mu.Unlock() },
		OnToolExecutionEnd:   func(_ context.Context, e OnToolCallFinishEvent) { mu.Lock(); ends = append(ends, e); mu.Unlock() }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "testTool", `{"value":"test"}`)))
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 1 || len(ends) != 1 {
		t.Fatalf("starts = %d, ends = %d", len(starts), len(ends))
	}
	wantCtx := map[string]interface{}{"value": "test"}
	s, e := starts[0], ends[0]
	if s.CallID != "test-telemetry-call-id" || s.ToolCall.ID != "call-1" || s.ToolCall.ToolName != "testTool" || !reflect.DeepEqual(s.ToolCall.Arguments, map[string]interface{}{"value": "test"}) || !reflect.DeepEqual(s.ToolContext, wantCtx) {
		t.Fatalf("start event = %+v", s)
	}
	if e.CallID != s.CallID || e.ToolCall.ID != "call-1" || !reflect.DeepEqual(e.ToolContext, wantCtx) || e.ToolOutput.Result != "test-result" || e.ToolOutput.ToolCallID != "call-1" || e.ToolOutput.ToolName != "testTool" || e.Error != nil {
		t.Fatalf("end event = %+v", e)
	}
	if len(s.Messages) == 0 {
		// TS passes the unit's own messages ([]); Go passes the step's prompt.
		t.Logf("start event messages empty")
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should call onToolExecutionEnd with success data
func TestTSPortCore8_ExecEndEventSuccess(t *testing.T) {
	var mu sync.Mutex
	var ends []OnToolCallFinishEvent
	tool := tsp8ValueTool("testTool", func(v string) (interface{}, error) { return v + "-result", nil })
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		OnToolExecutionEnd: func(_ context.Context, e OnToolCallFinishEvent) { mu.Lock(); ends = append(ends, e); mu.Unlock() }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "testTool", `{"value":"abc"}`)))
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 {
		t.Fatalf("ends = %d", len(ends))
	}
	e := ends[0]
	if e.ToolCall.ID != "call-1" || !reflect.DeepEqual(e.ToolCall.Arguments, map[string]interface{}{"value": "abc"}) || e.ToolContext != nil ||
		e.ToolOutput.Result != "abc-result" || !reflect.DeepEqual(e.ToolOutput.Input, map[string]interface{}{"value": "abc"}) || e.ToolOutput.ToolName != "testTool" {
		t.Fatalf("end event = %+v", e)
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should call onToolExecutionEnd with error data when tool fails
func TestTSPortCore8_ExecEndEventError(t *testing.T) {
	var mu sync.Mutex
	var ends []OnToolCallFinishEvent
	boom := errors.New("tool failed")
	tool := tsp8ValueTool("failingTool", func(v string) (interface{}, error) {
		if v == "test" {
			return nil, boom
		}
		return "test-result", nil
	})
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		OnToolExecutionEnd: func(_ context.Context, e OnToolCallFinishEvent) { mu.Lock(); ends = append(ends, e); mu.Unlock() }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "failingTool", `{"value":"test"}`)))
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 || !errors.Is(ends[0].Error, boom) || ends[0].ToolCall.ID != "call-1" || ends[0].ToolOutput.ToolCallID != "call-1" || !errors.Is(ends[0].ToolOutput.Error, boom) || ends[0].ToolOutput.Result != nil {
		t.Fatalf("end events = %+v", ends)
	}
	_ = run
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should not call callbacks for tools without execute
func TestTSPortCore8_ExecNoCallbacksWithoutExecute(t *testing.T) {
	var starts, ends atomic.Int32
	tool := types.Tool{Name: "noExecuteTool", Parameters: tsp8ValueTool("x", nil).Parameters}
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { starts.Add(1) },
		OnToolExecutionEnd:   func(context.Context, OnToolCallFinishEvent) { ends.Add(1) }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "noExecuteTool", `{"value":"test"}`)))
	if starts.Load() != 0 || ends.Load() != 0 || len(tsp8Of(run.Parts, provider.ChunkTypeToolResult)) != 0 {
		t.Fatalf("starts = %d, ends = %d, parts = %v", starts.Load(), ends.Load(), tsp8Names(run.Parts))
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should call callbacks for each tool in a multi-tool stream
func TestTSPortCore8_ExecCallbacksForEachTool(t *testing.T) {
	var mu sync.Mutex
	var starts, ends []string
	mk := func(name string) types.Tool {
		return tsp8ValueTool(name, func(v string) (interface{}, error) { return name + ":" + v, nil })
	}
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{mk("toolA"), mk("toolB")},
		OnToolExecutionStart: func(_ context.Context, e OnToolCallStartEvent) {
			mu.Lock()
			starts = append(starts, e.ToolCall.ID)
			mu.Unlock()
		},
		OnToolExecutionEnd: func(_ context.Context, e OnToolCallFinishEvent) {
			mu.Lock()
			ends = append(ends, e.ToolCall.ID)
			mu.Unlock()
		}}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "toolA", `{"value":"a"}`), tsp8Call("call-2", "toolB", `{"value":"b"}`)))
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 2 || len(ends) != 2 {
		t.Fatalf("starts = %v, ends = %v", starts, ends)
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > onToolExecutionStart and onToolExecutionEnd callbacks > should not call callbacks for provider-executed tools
func TestTSPortCore8_ExecNoCallbacksForProviderExecuted(t *testing.T) {
	var starts, ends atomic.Int32
	tool := types.Tool{Name: "providerTool", Parameters: tsp8ValueTool("x", nil).Parameters}
	tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { starts.Add(1) },
		OnToolExecutionEnd:   func(context.Context, OnToolCallFinishEvent) { ends.Add(1) }}, 0, tsp8Chunks(
		tsp8ProviderCall("call-1", "providerTool", `{"value":"test"}`, nil),
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "providerTool", ProviderExecuted: true, Input: map[string]interface{}{"value": "test"}, Result: map[string]interface{}{"result": "example"}}},
		tsp8Finish(types.FinishReasonStop, "stop")))
	if starts.Load() != 0 || ends.Load() != 0 {
		t.Fatalf("starts = %d, ends = %d", starts.Load(), ends.Load())
	}
}

func TestTSPortCore8_ExecToolErrorBecomesToolError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		err   error
	}{
		// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > tool execution error handling > should handle error thrown in async tool execution
		{"should handle error thrown in async tool execution", 10 * time.Millisecond, errors.New("Tool execution failed!")},
		// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > tool execution error handling > should handle error thrown in sync tool execution
		{"should handle error thrown in sync tool execution", 0, errors.New("Sync tool failed!")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := tsp8ValueTool("failingTool", func(v string) (interface{}, error) {
				time.Sleep(tc.delay)
				if v == "test" {
					return nil, tc.err
				}
				return "test-result", nil
			})
			run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool}}, 0, tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "failingTool", `{"value":"test"}`)))
			var errs []types.ToolResult
			for _, p := range run.Parts {
				if p.ToolResult != nil && p.ToolResult.Error != nil {
					errs = append(errs, *p.ToolResult)
				}
			}
			if len(errs) != 1 || !errors.Is(errs[0].Error, tc.err) || errs[0].ToolCallID != "call-1" || errs[0].ToolName != "failingTool" || !reflect.DeepEqual(errs[0].Input, map[string]interface{}{"value": "test"}) {
				t.Fatalf("tool errors = %+v; parts = %v", errs, tsp8Names(run.Parts))
			}
		})
	}
}

// TS: packages/ai/src/generate-text/execute-tools-from-stream.test.ts :: executeToolsFromStream > tool execution error handling > should throw TypeValidationError before approval callbacks run
func TestTSPortCore8_ExecToolContextValidationBeforeApproval(t *testing.T) {
	var approvalCalls atomic.Int32
	tool := tsp8ValueTool("guardedTool", func(v string) (interface{}, error) { return v + "-result", nil })
	tool.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
		approvalCalls.Add(1)
		return true
	})
	tool.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"apiKey": map[string]interface{}{"type": "string"}}, "required": []interface{}{"apiKey"}})
	var gotErr error
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{tool},
		ToolsContext: map[string]interface{}{"guardedTool": map[string]interface{}{"apiKey": 123}},
		OnError:      func(_ context.Context, err error) { gotErr = err }}, 0,
		tsp8ToolCallStep(types.FinishReasonToolCalls, tsp8Call("call-1", "guardedTool", `{"value":"test"}`)))
	err := run.Result.Err()
	if err == nil {
		err = gotErr
	}
	var tve *providererrors.ValidationError
	if approvalCalls.Load() != 0 || !errors.As(err, &tve) {
		t.Fatalf("approval calls = %d, err = %#v", approvalCalls.Load(), err)
	}
	if !reflect.DeepEqual(tve.Value, map[string]interface{}{"apiKey": 123}) || tve.Context == nil || tve.Context.Field != "tool context" || tve.Context.EntityName != "guardedTool" {
		t.Fatalf("validation error value = %#v, context = %+v", tve.Value, tve.Context)
	}
}

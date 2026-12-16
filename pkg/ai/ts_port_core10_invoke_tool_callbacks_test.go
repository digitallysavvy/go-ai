package ai

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// invoke-tool-callbacks-from-stream.test.ts. TS wraps a stream and returns it
// unchanged; Go's streamToolInputCallbacks.handle observes each chunk and does
// not return it, so the stream pass-through is not a Go unit (the chunk
// values are asserted unchanged after the run). The abort signal is the ctx
// handed to handle.

type itcCtxKey struct{}

type itcCountingSchema struct{ validations *int }

func (s itcCountingSchema) Validator() schema.Validator { return itcCountingValidator(s) }

type itcCountingValidator struct{ validations *int }

func (v itcCountingValidator) Validate(interface{}) error { *v.validations++; return nil }
func (v itcCountingValidator) JSONSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object"}
}

func itcRun(t *testing.T, ctx context.Context, tools []types.Tool, messages []types.Message, toolsContext map[string]interface{}, chunks []provider.StreamChunk) {
	t.Helper()
	before := fmt.Sprintf("%#v", chunks)
	cb := newStreamToolInputCallbacks(tools, messages, toolsContext)
	for _, c := range chunks {
		if err := cb.handle(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if after := fmt.Sprintf("%#v", chunks); after != before {
		t.Fatalf("chunks changed:\n%s\n%s", before, after)
	}
}

func itcInputChunks(toolName string, deltas ...string) []provider.StreamChunk {
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: toolName}}}
	for _, d := range deltas {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: d})
	}
	return append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"})
}

// TS: packages/ai/src/generate-text/invoke-tool-callbacks-from-stream.test.ts :: invokeToolCallbacksFromStream > should invoke tool callbacks in order with the tool context and pass through the stream
func TestTSPortCore10_InvokeToolCallbacks_OrderContextAndPassThrough(t *testing.T) {
	type call struct {
		kind  string
		opts  interface{}
		abort interface{}
	}
	var calls []call
	ctx := context.WithValue(context.Background(), itcCtxKey{}, "signal")
	msgs := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test-input"}}}}
	tool := types.Tool{Name: "test-tool",
		ContextSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"prefix": map[string]interface{}{"type": "string"}}, "required": []interface{}{"prefix"}}),
		OnInputStart: func(c context.Context, o types.OnInputStartOptions) error {
			calls = append(calls, call{"onInputStart", o, c.Value(itcCtxKey{})})
			return nil
		},
		OnInputDelta: func(c context.Context, o types.OnInputDeltaOptions) error {
			calls = append(calls, call{"onInputDelta", o, c.Value(itcCtxKey{})})
			return nil
		},
		OnInputAvailable: func(c context.Context, o types.OnInputAvailableOptions) error {
			calls = append(calls, call{"onInputAvailable", o, c.Value(itcCtxKey{})})
			return nil
		}}
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "hello"}}
	chunks = append(chunks, itcInputChunks("test-tool", `{"value":"`, `Sparkle Day"}`)...)
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall,
		ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", Arguments: map[string]interface{}{"value": "Sparkle Day"}}})
	toolCtx := map[string]interface{}{"prefix": "tool-context"}
	itcRun(t, ctx, []types.Tool{tool}, msgs, map[string]interface{}{"test-tool": toolCtx}, chunks)

	//nolint:staticcheck // SA1019: the deprecated twins (Delta, Value) are under test
	want := []call{
		{"onInputStart", types.OnInputStartOptions{ToolCallID: "call-1", Messages: msgs, Context: toolCtx}, "signal"},
		{"onInputDelta", types.OnInputDeltaOptions{InputTextDelta: `{"value":"`, Delta: `{"value":"`, ToolCallID: "call-1", Messages: msgs, Context: toolCtx}, "signal"},
		{"onInputDelta", types.OnInputDeltaOptions{InputTextDelta: `Sparkle Day"}`, Delta: `Sparkle Day"}`, ToolCallID: "call-1", Messages: msgs, Context: toolCtx}, "signal"},
		{"onInputAvailable", types.OnInputAvailableOptions{Input: map[string]interface{}{"value": "Sparkle Day"}, Value: map[string]interface{}{"value": "Sparkle Day"}, ToolCallID: "call-1", Messages: msgs, Context: toolCtx}, "signal"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls =\n%#v\nwant\n%#v", calls, want)
	}
}

// TS: packages/ai/src/generate-text/invoke-tool-callbacks-from-stream.test.ts :: invokeToolCallbacksFromStream > should validate context once per tool call and reuse the transformed value for all callbacks
func TestTSPortCore10_InvokeToolCallbacks_ValidatesContextOncePerToolCall(t *testing.T) {
	// Go context schemas validate and apply defaults but never transform, so
	// the TS `validationCount` field added by the transform cannot appear;
	// the single Validate call and the one reused context value are asserted.
	validations := 0
	var contexts []interface{}
	rec := func(c interface{}) { contexts = append(contexts, c) }
	tool := types.Tool{Name: "test-tool", ContextSchema: itcCountingSchema{&validations},
		OnInputStart: func(_ context.Context, o types.OnInputStartOptions) error { rec(o.Context); return nil },
		OnInputDelta: func(_ context.Context, o types.OnInputDeltaOptions) error { rec(o.Context); return nil },
		OnInputAvailable: func(_ context.Context, o types.OnInputAvailableOptions) error {
			rec(o.Context)
			return nil
		}}
	chunks := itcInputChunks("test-tool", `{"value":"`, `Sparkle Day"}`)
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall,
		ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", Arguments: map[string]interface{}{"value": "Sparkle Day"}}})
	toolCtx := map[string]interface{}{"prefix": "tool-context", "validationCount": 0}
	itcRun(t, context.Background(), []types.Tool{tool}, nil, map[string]interface{}{"test-tool": toolCtx}, chunks)
	if validations != 1 {
		t.Fatalf("validations = %d, want 1", validations)
	}
	if len(contexts) != 4 {
		t.Fatalf("callback contexts = %d, want 4", len(contexts))
	}
	first := reflect.ValueOf(contexts[0]).Pointer()
	for i, c := range contexts {
		if reflect.ValueOf(c).Pointer() != first {
			t.Fatalf("context %d is not the value the first callback got", i)
		}
	}
	if !reflect.DeepEqual(contexts[0], toolCtx) {
		t.Fatalf("context = %#v", contexts[0])
	}
}

// TS: packages/ai/src/generate-text/invoke-tool-callbacks-from-stream.test.ts :: invokeToolCallbacksFromStream > should skip onInputAvailable for invalid tool calls
func TestTSPortCore10_InvokeToolCallbacks_SkipsInputAvailableForInvalidCalls(t *testing.T) {
	var recorded []string
	tool := types.Tool{Name: "test-tool",
		OnInputStart: func(context.Context, types.OnInputStartOptions) error {
			recorded = append(recorded, "onInputStart")
			return nil
		},
		OnInputDelta: func(context.Context, types.OnInputDeltaOptions) error {
			recorded = append(recorded, "onInputDelta")
			return nil
		},
		OnInputAvailable: func(context.Context, types.OnInputAvailableOptions) error {
			recorded = append(recorded, "onInputAvailable")
			return nil
		}}
	chunks := itcInputChunks("test-tool", `{"value":42}`)
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall,
		ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", Arguments: map[string]interface{}{"value": 42}, Dynamic: true, Invalid: true, Error: fmt.Errorf("invalid tool input")}})
	itcRun(t, context.Background(), []types.Tool{tool}, nil, map[string]interface{}{}, chunks)
	if want := []string{"onInputStart", "onInputDelta"}; !reflect.DeepEqual(recorded, want) {
		t.Fatalf("recorded = %v, want %v", recorded, want)
	}
}

// TS: packages/ai/src/generate-text/invoke-tool-callbacks-from-stream.test.ts :: invokeToolCallbacksFromStream > should invoke onInputAvailable for the tool named by the completed tool call
func TestTSPortCore10_InvokeToolCallbacks_InputAvailableForCompletedCallTool(t *testing.T) {
	var recorded []string
	type cc struct {
		callback string
		context  interface{}
	}
	var contexts []cc
	srcSchema := func(name string) schema.Schema {
		return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"source": map[string]interface{}{"type": "string", "const": name}}, "required": []interface{}{"source"}})
	}
	original := types.Tool{Name: "originalTool", ContextSchema: srcSchema("original"),
		OnInputStart: func(_ context.Context, o types.OnInputStartOptions) error {
			recorded = append(recorded, "originalTool.onInputStart")
			contexts = append(contexts, cc{"onInputStart", o.Context})
			return nil
		},
		OnInputDelta: func(_ context.Context, o types.OnInputDeltaOptions) error {
			recorded = append(recorded, "originalTool.onInputDelta")
			contexts = append(contexts, cc{"onInputDelta", o.Context})
			return nil
		},
		OnInputAvailable: func(context.Context, types.OnInputAvailableOptions) error {
			recorded = append(recorded, "originalTool.onInputAvailable")
			return nil
		}}
	repaired := types.Tool{Name: "repairedTool", ContextSchema: srcSchema("repaired"),
		OnInputAvailable: func(_ context.Context, o types.OnInputAvailableOptions) error {
			contexts = append(contexts, cc{"onInputAvailable", o.Context})
			recorded = append(recorded, fmt.Sprintf("repairedTool.onInputAvailable:%v", o.Input))
			return nil
		}}
	chunks := itcInputChunks("originalTool", `{"count":3}`)
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall,
		ToolCall: &types.ToolCall{ID: "call-1", ToolName: "repairedTool", Arguments: map[string]interface{}{"count": 3}}})
	itcRun(t, context.Background(), []types.Tool{original, repaired}, nil, map[string]interface{}{
		"originalTool": map[string]interface{}{"source": "original"},
		"repairedTool": map[string]interface{}{"source": "repaired"},
	}, chunks)
	// TS prints the input with JSON.stringify ({"count":3}); Go formats the
	// map with %v, so the expected entry is map[count:3].
	wantRecorded := []string{"originalTool.onInputStart", "originalTool.onInputDelta", "repairedTool.onInputAvailable:map[count:3]"}
	if !reflect.DeepEqual(recorded, wantRecorded) {
		t.Fatalf("recorded = %v, want %v", recorded, wantRecorded)
	}
	wantContexts := []cc{
		{"onInputStart", map[string]interface{}{"source": "original"}},
		{"onInputDelta", map[string]interface{}{"source": "original"}},
		{"onInputAvailable", map[string]interface{}{"source": "repaired"}},
	}
	if !reflect.DeepEqual(contexts, wantContexts) {
		t.Fatalf("contexts = %#v, want %#v", contexts, wantContexts)
	}
}

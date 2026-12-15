package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// parse-tool-call.test.ts ports over the exported ParseToolCall. Go idiom:
// a parse failure is an Invalid call carrying the error (TS: the same), a
// cancelled run returns the context error (TS: AbortError), tool input is a
// JSON schema map (TS: zod), and Metadata maps to ToolCall.ToolMetadata.

func tsp8TwoParamTool() types.Tool {
	return types.Tool{Name: "testTool", Parameters: map[string]interface{}{"type": "object",
		"properties": map[string]interface{}{"param1": map[string]interface{}{"type": "string"}, "param2": map[string]interface{}{"type": "number"}},
		"required":   []interface{}{"param1", "param2"}}}
}

func tsp8Parse(t *testing.T, o ParseToolCallOptions) types.ToolCall {
	t.Helper()
	got, err := ParseToolCall(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should refine input after successfully parsing a valid tool call
func TestTSPortCore8_ParseRefinesInput(t *testing.T) {
	got := tsp8Parse(t, ParseToolCallOptions{
		ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"value": " raw "}`},
		Tools:    []types.Tool{tsp8ValueTool("testTool", nil)},
		RefineToolInput: map[string]ToolInputRefiner{"testTool": func(_ context.Context, o ToolInputRefinementOptions) (map[string]interface{}, error) {
			return map[string]interface{}{"value": strings.TrimSpace(o.ToolCall.Arguments["value"].(string))}, nil
		}},
	})
	if got.Invalid || got.ID != "123" || got.ToolName != "testTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"value": "raw"}) || got.ProviderExecuted || got.Title != "" {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should throw InvalidToolInputError when args are invalid
func TestTSPortCore8_ParseInvalidArgs(t *testing.T) {
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test"}`}, Tools: []types.Tool{tsp8TwoParamTool()}})
	if !got.Invalid || !got.Dynamic || !IsInvalidToolInputError(got.Error) || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"param1": "test"}) || got.ID != "123" || got.ToolName != "testTool" {
		t.Fatalf("call = %+v", got)
	}
	if msg := got.Error.Error(); !strings.HasPrefix(msg, `Invalid input for tool testTool: AI_TypeValidationError: Type validation failed: Value: {"param1":"test"}.`) {
		t.Fatalf("error = %q", msg)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool call repair > should invoke repairTool when provided and use its result
func TestTSPortCore8_ParseRepairUsesResult(t *testing.T) {
	var calls int
	var seen ToolCallRepairOptions
	msgs := []types.Message{tsp8UserText("test message")}
	got := tsp8Parse(t, ParseToolCallOptions{
		ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "invalid json"}, Tools: []types.Tool{tsp8TwoParamTool()},
		Messages: msgs, Instructions: "test instructions",
		RepairToolCall: func(_ context.Context, o ToolCallRepairOptions) (*types.ToolCall, error) {
			calls++
			seen = o
			return &types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test", "param2": 42}`}, nil
		},
	})
	if calls != 1 || seen.ToolCall.ToolName != "testTool" || seen.ToolCall.RawArguments != "invalid json" || !reflect.DeepEqual(seen.Messages, msgs) ||
		seen.Instructions != "test instructions" || seen.System != "test instructions" || !IsInvalidToolInputError(seen.Error) || seen.InputSchema == nil || len(seen.Tools) != 1 {
		t.Fatalf("repair calls = %d, options = %+v", calls, seen)
	}
	if got.Invalid || got.ToolName != "testTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"param1": "test", "param2": float64(42)}) {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool call repair > should pass instructions to repairToolCall
func TestTSPortCore8_ParseRepairGetsInstructions(t *testing.T) {
	var seen ToolCallRepairOptions
	got := tsp8Parse(t, ParseToolCallOptions{
		ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "invalid json"}, Tools: []types.Tool{tsp8TwoParamTool()}, Instructions: "test instructions",
		RepairToolCall: func(_ context.Context, o ToolCallRepairOptions) (*types.ToolCall, error) {
			seen = o
			return &types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test", "param2": 42}`}, nil
		},
	})
	if seen.Instructions != "test instructions" || seen.System != "test instructions" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"param1": "test", "param2": float64(42)}) {
		t.Fatalf("options = %+v, call = %+v", seen, got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool call repair > should re-throw error if tool call repair returns null
func TestTSPortCore8_ParseRepairNullKeepsOriginalError(t *testing.T) {
	got := tsp8Parse(t, ParseToolCallOptions{
		ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "invalid json"}, Tools: []types.Tool{tsp8TwoParamTool()},
		RepairToolCall: func(context.Context, ToolCallRepairOptions) (*types.ToolCall, error) { return nil, nil },
	})
	if !got.Invalid || !got.Dynamic || got.RawArguments != "invalid json" || !IsInvalidToolInputError(got.Error) || got.ID != "123" || got.ToolName != "testTool" {
		t.Fatalf("call = %+v", got)
	}
	if msg := got.Error.Error(); !strings.HasPrefix(msg, "Invalid input for tool testTool: AI_JSONParseError: JSON parsing failed: Text: invalid json.") {
		t.Fatalf("error = %q", msg)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool call repair > should stop waiting for repair when aborted
func TestTSPortCore8_ParseStopsWaitingForRepairWhenAborted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	var gotCtx context.Context
	done := make(chan error, 1)
	go func() {
		_, err := ParseToolCall(ctx, ParseToolCallOptions{
			ToolCall: types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: "invalid json"}, Tools: []types.Tool{tsp8TwoParamTool()},
			RepairToolCall: func(c context.Context, _ ToolCallRepairOptions) (*types.ToolCall, error) {
				gotCtx = c
				close(started)
				<-release
				return &types.ToolCall{ID: "123", ToolName: "testTool", RawArguments: `{"param1": "test", "param2": 42}`}, nil
			},
		})
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ParseToolCall kept waiting for the repair after the abort")
	}
	if gotCtx == nil {
		t.Fatal("repair got no context")
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should set dynamic to true for dynamic tools
func TestTSPortCore8_ParseDynamicTool(t *testing.T) {
	tool := types.Tool{Name: "dynamicTool", Type: types.ToolTypeDynamic, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}}}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "123", ToolName: "dynamicTool", RawArguments: `{"value": "test"}`}, Tools: []types.Tool{tool}})
	if got.Invalid || !got.Dynamic || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"value": "test"}) {
		t.Fatalf("call = %+v", got)
	}
}

func tsp8LocationTool(title string, meta map[string]interface{}, dynamic bool) types.Tool {
	tool := types.Tool{Name: "weather", Title: title, Metadata: meta, Parameters: map[string]interface{}{"type": "object",
		"properties": map[string]interface{}{"location": map[string]interface{}{"type": "string"}}, "required": []interface{}{"location"}, "additionalProperties": false}}
	if dynamic {
		tool.Type = types.ToolTypeDynamic
	}
	return tool
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool title > should include title in parsed dynamic tool call
func TestTSPortCore8_ParseTitleDynamic(t *testing.T) {
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-1", ToolName: "weather", RawArguments: `{"location":"Paris"}`}, Tools: []types.Tool{tsp8LocationTool("Weather Information", nil, true)}})
	if got.Title != "Weather Information" || !got.Dynamic {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool title > should include title in parsed static tool call
func TestTSPortCore8_ParseTitleStatic(t *testing.T) {
	tool := types.Tool{Name: "calculator", Title: "Calculator", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}, "b": map[string]interface{}{"type": "number"}}, "required": []interface{}{"a", "b"}}}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-2", ToolName: "calculator", RawArguments: `{"a":5,"b":3}`}, Tools: []types.Tool{tool}})
	if got.Title != "Calculator" || got.Dynamic {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool title > should include title in invalid tool call
func TestTSPortCore8_ParseTitleInvalid(t *testing.T) {
	tool := types.Tool{Name: "invalidTool", Title: "Invalid Tool", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"required": map[string]interface{}{"type": "string"}}, "required": []interface{}{"required"}}}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-4", ToolName: "invalidTool", RawArguments: "invalid json"}, Tools: []types.Tool{tool}})
	if !got.Invalid || got.Title != "Invalid Tool" {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool metadata propagation > should propagate tool metadata onto a parsed dynamic tool call
func TestTSPortCore8_ParseMetadataDynamic(t *testing.T) {
	meta := map[string]interface{}{"clientName": "MyMCPClient"}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-1", ToolName: "weather", RawArguments: `{"location":"Paris"}`}, Tools: []types.Tool{tsp8LocationTool("", meta, true)}})
	if got.Invalid || !got.Dynamic || !reflect.DeepEqual(got.ToolMetadata, meta) || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"location": "Paris"}) {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool metadata propagation > should propagate tool metadata onto a parsed static tool call
func TestTSPortCore8_ParseMetadataStatic(t *testing.T) {
	meta := map[string]interface{}{"clientName": "MyMCPClient"}
	tool := types.Tool{Name: "calculator", Metadata: meta, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}, "b": map[string]interface{}{"type": "number"}}, "required": []interface{}{"a", "b"}}}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-2", ToolName: "calculator", RawArguments: `{"a":5,"b":3}`}, Tools: []types.Tool{tool}})
	if got.Invalid || got.Dynamic || !reflect.DeepEqual(got.ToolMetadata, meta) {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool metadata propagation > should keep tool metadata separate from model-supplied providerMetadata
func TestTSPortCore8_ParseMetadataSeparateFromProviderMetadata(t *testing.T) {
	meta := map[string]interface{}{"clientName": "MyMCPClient"}
	pm := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-3", ToolName: "weather", RawArguments: `{"location":"Paris"}`, ProviderMetadata: pm}, Tools: []types.Tool{tsp8LocationTool("", meta, true)}})
	if !reflect.DeepEqual(got.ProviderMetadata, pm) || !reflect.DeepEqual(got.ToolMetadata, meta) {
		t.Fatalf("providerMetadata = %v, toolMetadata = %v", got.ProviderMetadata, got.ToolMetadata)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > tool metadata propagation > should propagate tool metadata onto an invalid tool call
func TestTSPortCore8_ParseMetadataInvalid(t *testing.T) {
	meta := map[string]interface{}{"clientName": "MyMCPClient"}
	got := tsp8Parse(t, ParseToolCallOptions{ToolCall: types.ToolCall{ID: "call-4", ToolName: "weather", RawArguments: "invalid json"}, Tools: []types.Tool{tsp8LocationTool("", meta, true)}})
	if !got.Invalid || !reflect.DeepEqual(got.ToolMetadata, meta) {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/parse-tool-call.test.ts :: parseToolCall > should not treat an inherited object property as a refinement for a tool whose name collides with it
func TestTSPortCore8_ParseNoInheritedRefinement(t *testing.T) {
	var refined bool
	got := tsp8Parse(t, ParseToolCallOptions{
		ToolCall: types.ToolCall{ID: "123", ToolName: "toString", RawArguments: `{"value": "raw"}`},
		Tools:    []types.Tool{tsp8ValueTool("toString", nil)},
		RefineToolInput: map[string]ToolInputRefiner{"testTool": func(context.Context, ToolInputRefinementOptions) (map[string]interface{}, error) {
			refined = true
			return map[string]interface{}{"value": "refined"}, nil
		}},
	})
	if refined || got.Invalid || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"value": "raw"}) {
		t.Fatalf("refined = %v, call = %+v", refined, got)
	}
}

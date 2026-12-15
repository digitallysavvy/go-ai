package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/ai/src/prompt/create-tool-model-output.test.ts
// (ai@7.0.187). The Go counterpart is createUIToolModelOutput (convert to model
// messages), the one-to-one port of TS createToolModelOutput: same arguments
// (tool call id, input, output, tool, errorMode) and the same four-way choice.
// Idiom: TS `undefined` output is Go nil; `tool: undefined` is a nil *Tool; a
// JSON object is map[string]interface{} and a number a float64 once normalized.

func tsPC16Output(t *testing.T, id string, input, output interface{}, tool *types.Tool, errorMode string) *types.ToolResultOutput {
	t.Helper()
	got, err := createUIToolModelOutput(context.Background(), id, input, output, tool, errorMode)
	if err != nil {
		t.Fatalf("createUIToolModelOutput: %v", err)
	}
	return got
}

func tsPC16Expect(t *testing.T, got *types.ToolResultOutput, wantType types.ToolResultOutputType, wantValue interface{}) {
	t.Helper()
	if got == nil || got.Type != wantType || !reflect.DeepEqual(got.Value, wantValue) {
		t.Errorf("output = %+v, want {type: %s, value: %#v}", got, wantType, wantValue)
	}
}

// tsPC16JSON is JSON.parse: the decoded value of text.
func tsPC16JSON(t *testing.T, text string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type tsPC16ObjectIDLike struct{}

func (tsPC16ObjectIDLike) MarshalJSON() ([]byte, error) {
	return []byte(`"507f1f77bcf86cd799439011"`), nil
}

func TestTSPortCore16_CreateToolModelOutput(t *testing.T) {
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > error cases > should return error type with string value when isError is true and output is string
	t.Run("error: string output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "Error message", nil, "text"), types.ToolResultOutputErrorText, "Error message")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > error cases > should return error type with JSON stringified value when isError is true and output is not string
	t.Run("error: object output is JSON stringified", func(t *testing.T) {
		out := map[string]interface{}{"error": "Something went wrong", "code": 500}
		got := tsPC16Output(t, "123", map[string]interface{}{}, out, nil, "text")
		// TS stringifies in insertion order; Go maps have none, so the Go key
		// order (sorted) is compared as a JSON value, not as text.
		if got.Type != types.ToolResultOutputErrorText {
			t.Fatalf("type = %s", got.Type)
		}
		if !reflect.DeepEqual(tsPC16JSON(t, fmt.Sprint(got.Value)), tsPC16JSON(t, `{"error":"Something went wrong","code":500}`)) {
			t.Errorf("value = %v", got.Value)
		}
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > error cases > should return error type with JSON stringified value for complex objects
	t.Run("error: complex object is JSON stringified", func(t *testing.T) {
		out := map[string]interface{}{"message": "Complex error", "details": map[string]interface{}{"timestamp": "2023-01-01T00:00:00Z", "stack": []interface{}{"line1", "line2"}}}
		got := tsPC16Output(t, "123", map[string]interface{}{}, out, nil, "text")
		if got.Type != types.ToolResultOutputErrorText || !reflect.DeepEqual(tsPC16JSON(t, fmt.Sprint(got.Value)), tsPC16JSON(t, `{"message":"Complex error","details":{"timestamp":"2023-01-01T00:00:00Z","stack":["line1","line2"]}}`)) {
			t.Errorf("output = %+v", got)
		}
	})
	withModelOutput := func(f types.ToModelOutputFunc) *types.Tool { return &types.Tool{Name: "t", ToModelOutput: f} }
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > tool with toModelOutput > should use tool.toModelOutput when available
	t.Run("toModelOutput: text", func(t *testing.T) {
		tool := withModelOutput(func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: fmt.Sprintf("Custom output: %v", o.Output)}, nil
		})
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "test output", tool, "none"), types.ToolResultOutputText, "Custom output: test output")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > tool with toModelOutput > should use tool.toModelOutput with complex output
	t.Run("toModelOutput: complex output", func(t *testing.T) {
		tool := withModelOutput(func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"processed": o.Output, "timestamp": "2023-01-01"}}, nil
		})
		output := map[string]interface{}{"data": []interface{}{1, 2, 3}, "status": "success"}
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, output, tool, "none"), types.ToolResultOutputJSON,
			map[string]interface{}{"processed": output, "timestamp": "2023-01-01"})
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > tool with toModelOutput > should use tool.toModelOutput returning content type
	t.Run("toModelOutput: content type", func(t *testing.T) {
		want := &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.TextContentBlock{Text: "Here is the result:"}, types.TextContentBlock{Text: "Additional information"},
		}}
		tool := withModelOutput(func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) { return want, nil })
		got := tsPC16Output(t, "123", map[string]interface{}{}, "any output", tool, "none")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("output = %+v, want %+v", got, want)
		}
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > string output without toModelOutput > should return text type for string output
	t.Run("string output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "Simple string output", nil, "none"), types.ToolResultOutputText, "Simple string output")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > string output without toModelOutput > should return text type for string output even with tool that has no toModelOutput
	t.Run("string output with a tool without toModelOutput", func(t *testing.T) {
		tool := &types.Tool{Name: "t", Description: "A tool without toModelOutput"}
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "String output", tool, "none"), types.ToolResultOutputText, "String output")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > string output without toModelOutput > should return text type for empty string
	t.Run("empty string output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "", nil, "none"), types.ToolResultOutputText, "")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for object output
	t.Run("object output", func(t *testing.T) {
		got := tsPC16Output(t, "123", map[string]interface{}{}, map[string]interface{}{"result": "success", "data": []interface{}{1, 2, 3}}, nil, "none")
		tsPC16Expect(t, got, types.ToolResultOutputJSON, tsPC16JSON(t, `{"result":"success","data":[1,2,3]}`))
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should JSON serialize object output
	t.Run("object output is JSON serialized", func(t *testing.T) {
		// TS `omitted: undefined` is an absent key in Go (a map entry cannot be
		// undefined); the toJSON class is a json.Marshaler.
		got := tsPC16Output(t, "123", map[string]interface{}{}, map[string]interface{}{"id": tsPC16ObjectIDLike{}}, nil, "none")
		tsPC16Expect(t, got, types.ToolResultOutputJSON, map[string]interface{}{"id": "507f1f77bcf86cd799439011"})
	})
	for name, serialized := range map[string]string{
		"own __proto__":                `{"rows":[{"__proto__":"value"}]}`,
		"nested constructor.prototype": `{"rows":[{"constructor":{"prototype":{"value":true}}}]}`,
	} {
		// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should preserve %s properties
		t.Run("preserves "+name, func(t *testing.T) {
			got := tsPC16Output(t, "123", map[string]interface{}{}, tsPC16JSON(t, serialized), nil, "none")
			if got.Type != types.ToolResultOutputJSON {
				t.Fatalf("type = %s", got.Type)
			}
			encoded, err := json.Marshal(got.Value)
			if err != nil || string(encoded) != serialized {
				t.Errorf("value = %s (%v), want %s (own data keys kept)", encoded, err, serialized)
			}
			// The prototype assertions (Object.getPrototypeOf, an
			// Object.prototype pollution probe) are JS-only and are not made.
		})
	}
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for array output
	t.Run("array output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, []interface{}{1, 2, 3, "test"}, nil, "none"), types.ToolResultOutputJSON, tsPC16JSON(t, `[1,2,3,"test"]`))
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for number output
	t.Run("number output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, 42, nil, "none"), types.ToolResultOutputJSON, float64(42))
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for boolean output
	t.Run("boolean output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, true, nil, "none"), types.ToolResultOutputJSON, true)
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for null output
	t.Run("null output", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, nil, nil, "none"), types.ToolResultOutputJSON, nil)
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > non-string output without toModelOutput > should return json type for complex nested object
	t.Run("complex nested object", func(t *testing.T) {
		in := tsPC16JSON(t, `{"user":{"id":123,"name":"John Doe","preferences":{"theme":"dark","notifications":true}},"metadata":{"timestamp":"2023-01-01T00:00:00Z","version":"1.0.0"},"items":[{"id":1,"name":"Item 1"},{"id":2,"name":"Item 2"}]}`)
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, in, nil, "none"), types.ToolResultOutputJSON, in)
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > edge cases > should prioritize isError over tool.toModelOutput
	t.Run("error mode wins over toModelOutput", func(t *testing.T) {
		tool := withModelOutput(func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			t.Error("toModelOutput called")
			return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "This should not be called"}, nil
		})
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, "Error occurred", tool, "text"), types.ToolResultOutputErrorText, "Error occurred")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > edge cases > should handle undefined output in error text case
	t.Run("undefined output in error text case", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, nil, nil, "text"), types.ToolResultOutputErrorText, "unknown error")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > edge cases > should use null for undefined output in error json case
	t.Run("undefined output in error json case", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, nil, nil, "json"), types.ToolResultOutputErrorJSON, nil)
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > edge cases > should use null for undefined output in non-error case
	t.Run("undefined output in non-error case", func(t *testing.T) {
		tsPC16Expect(t, tsPC16Output(t, "123", map[string]interface{}{}, nil, nil, "none"), types.ToolResultOutputJSON, nil)
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > arguments > should pass toolCallId to tool.toModelOutput
	t.Run("passes toolCallId", func(t *testing.T) {
		tool := withModelOutput(func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Tool call ID: " + o.ToolCallID}, nil
		})
		tsPC16Expect(t, tsPC16Output(t, "2344", map[string]interface{}{}, "test", tool, "none"), types.ToolResultOutputText, "Tool call ID: 2344")
	})
	// TS: packages/ai/src/prompt/create-tool-model-output.test.ts :: createToolModelOutput > arguments > should pass input to tool.toModelOutput
	t.Run("passes input", func(t *testing.T) {
		tool := withModelOutput(func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: fmt.Sprintf("Input: %v", o.Input["number"])}, nil
		})
		tsPC16Expect(t, tsPC16Output(t, "2344", map[string]interface{}{"number": 8877}, "test", tool, "none"), types.ToolResultOutputText, "Input: 8877")
	})
}

package harness

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/harness/src/utils/convert-harness-tool-model-output.test.ts :: convertHarnessToolModelOutput > converts %j
func TestTSConvertHarnessToolModelOutputConverts(t *testing.T) {
	cases := []struct {
		name    string
		output  types.ToolResultOutput
		text    string
		isError bool
	}{
		{"text", types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "hello"}, "hello", false},
		{"json", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]any{"ok": true}}, `{"ok":true}`, false},
		{"error-text", types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "failed"}, "failed", true},
		{"error-json", types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]any{"error": "failed"}}, `{"error":"failed"}`, true},
		{"execution-denied with reason", types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "no permission"}, "no permission", true},
		{"execution-denied without reason", types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied}, "Tool execution denied.", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, isError, err := ConvertToolModelOutput(tc.output)
			if err != nil {
				t.Fatal(err)
			}
			want := []ToolModelOutputContent{{Type: ToolModelOutputContentText, Text: tc.text}}
			if !reflect.DeepEqual(got, want) || isError != tc.isError {
				t.Fatalf("got %+v isError=%v, want %+v isError=%v", got, isError, want, tc.isError)
			}
		})
	}
}

// TS: packages/harness/src/utils/convert-harness-tool-model-output.test.ts :: convertHarnessToolModelOutput > preserves ordered text and multiple images
func TestTSConvertHarnessToolModelOutputPreservesOrderedTextAndImages(t *testing.T) {
	// Go idiom: inline file data is []byte and the converted image data is its
	// standard base64; TS keeps the 'png' / 'jpeg' strings as given.
	got, isError, err := ConvertToolModelOutput(types.ToolResultOutput{
		Type: types.ToolResultOutputContent,
		Content: []types.ToolResultContentBlock{
			types.TextContentBlock{Text: "before"},
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("png")}, MediaType: "image/png"},
			types.TextContentBlock{Text: "after"},
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("jpeg")}, MediaType: "image/jpeg"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []ToolModelOutputContent{
		{Type: ToolModelOutputContentText, Text: "before"},
		{Type: ToolModelOutputContentImage, MediaType: "image/png", Data: "cG5n"},
		{Type: ToolModelOutputContentText, Text: "after"},
		{Type: ToolModelOutputContentImage, MediaType: "image/jpeg", Data: "anBlZw=="},
	}
	if !reflect.DeepEqual(got, want) || isError {
		t.Fatalf("got %+v isError=%v, want %+v", got, isError, want)
	}
}

// TS: packages/harness/src/agent/harness-agent-tool-result-continuation.test.ts :: collectHarnessAgentToolResultContinuations > converts model output wrappers into harness results
func TestTSCollectToolResultContinuationsConvertsModelOutputWrappers(t *testing.T) {
	results := []types.ContentPart{
		types.ToolResultContent{ToolCallID: "text", ToolName: "tool", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "done"}},
		types.ToolResultContent{
			ToolCallID: "json", ToolName: "tool",
			Output:          &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]any{"done": true}},
			ProviderOptions: map[string]interface{}{"fake": map[string]interface{}{"nativeRequest": map[string]interface{}{"requestId": "native-1"}}},
		},
		types.ToolResultContent{ToolCallID: "error-text", ToolName: "tool", Output: &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "failed"}},
		types.ToolResultContent{ToolCallID: "error-json", ToolName: "tool", Output: &types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]any{"message": "failed"}}},
		types.ToolResultContent{ToolCallID: "denied", ToolName: "tool", Output: &types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "not allowed"}},
		types.ToolResultContent{ToolCallID: "content", ToolName: "tool", Output: &types.ToolResultOutput{
			Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{types.TextContentBlock{Text: "structured"}},
		}},
	}
	messages := []types.Message{{Role: types.RoleTool, Content: results}}
	got := CollectToolResultContinuations(messages)
	want := make([]types.ToolResultContent, len(results))
	for i, r := range results {
		want[i] = r.(types.ToolResultContent)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("continuations = %+v, want %+v", got, want)
	}
}

package responses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convert-to-xai-responses-input drops a tool-result file that is not an
// image URL or image bytes without a word. Go keeps the wire output and says
// so with the warning open-responses and OpenAI Responses use for the same case.
func TestCoverage4XAIToolResultDroppedFileWarns(t *testing.T) {
	block := func(b types.FileContentBlock) types.Prompt {
		return types.Prompt{Messages: []types.Message{
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: "{}"}}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t", Output: &types.ToolResultOutput{
				Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{b},
			}}}},
		}}
	}
	cases := []struct {
		name string
		file types.FileContentBlock
		want []types.Warning
	}{
		{"usable reference", types.FileContentBlock{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"xai": "file-1"}}},
			[]types.Warning{{Type: "other", Message: "unsupported tool content part type: file with data type: reference"}}},
		{"pdf bytes", types.FileContentBlock{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("%PDF-")}},
			[]types.Warning{{Type: "other", Message: "unsupported tool content part type: file with data type: data"}}},
		{"image url is sent", types.FileContentBlock{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, warnings, err := ConvertPromptToXAIInput(block(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(warnings, tc.want) {
				t.Fatalf("warnings = %#v, want %#v", warnings, tc.want)
			}
		})
	}
}

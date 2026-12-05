package bedrock

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A typed nil bedrock namespace on an image part, a file part (citations) and
// a tool result's file block is absent like on text and reasoning parts: the
// conversion equals the one without options (it failed "expected object").
func TestR104provTypedNilNamespaceOnImageFileAndToolResultBlocks(t *testing.T) {
	build := func(po map[string]interface{}) []types.Message {
		return []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{
				types.ImageContent{Image: []byte("img"), MimeType: "image/png", ProviderOptions: po},
				types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", Filename: "a.pdf", ProviderOptions: po},
			}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Arguments: map[string]interface{}{}},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
				ToolCallID: "c1", ToolName: "t", ProviderOptions: po,
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
					types.FileContentBlock{MediaType: "application/pdf", Filename: "b.pdf", Data: []byte("%PDF-1.4"), ProviderOptions: po},
				}},
			}}},
		}
	}
	_, want, err := convertToBedrockChatMessages(build(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range r103paNilNamespaces() {
		for _, key := range []string{"amazonBedrock", "bedrock"} {
			_, got, err := convertToBedrockChatMessages(build(map[string]interface{}{key: v}), false)
			if err != nil {
				t.Errorf("%s/%s: %v", name, key, err)
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s/%s: converted %v, want %v", name, key, got, want)
			}
		}
	}
}

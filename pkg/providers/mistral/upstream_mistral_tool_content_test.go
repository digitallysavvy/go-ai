package mistral

// Port of TS beee8e872b (#25766) convert-to-mistral-chat-messages.test.ts
// "should convert PDF and image URLs and data in content tool outputs".

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestUpstream25766MistralToolResultContentChunks(t *testing.T) {
	msgs := []types.Message{{
		Role: types.RoleTool,
		Content: []types.ContentPart{types.ToolResultContent{
			ToolCallID: "tool-call-id-pdf",
			ToolName:   "read-file",
			Output: &types.ToolResultOutput{
				Type: types.ToolResultOutputContent,
				Content: []types.ToolResultContentBlock{
					types.TextContentBlock{Text: "Read the file."},
					types.FileContentBlock{MediaType: "text/plain", URL: "https://example.com/document.txt"},
					types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/document.pdf"}, MediaType: "application/pdf"},
					types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{0, 1, 2, 3}}, MediaType: "application/pdf"},
					types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image.png"}, MediaType: "image/png"},
				},
			},
		}},
	}}
	got, warnings, err := convertMistralChatMessages(msgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || warnings[0].Type != "other" {
		t.Fatalf("warnings = %+v, want one warning for the text file", warnings)
	}
	b, _ := json.Marshal(got)
	want := `[{"content":[{"text":"Read the file.","type":"text"},{"document_url":"https://example.com/document.pdf","type":"document_url"},{"document_url":"data:application/pdf;base64,AAECAw==","type":"document_url"},{"image_url":"https://example.com/image.png","type":"image_url"}],"name":"read-file","role":"tool","tool_call_id":"tool-call-id-pdf"}]`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

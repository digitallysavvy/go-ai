package prompt

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS has no separate image item in a tool-result content output: an image is a
// file item, so a bare "image" media type is completed by sniffing the bytes
// (resolveFullMediaType) on both the Gemini 3 and the legacy path.
func TestR100provg3LegacyImageBlockSniffsBareMediaType(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	msgs := []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "c1", ToolName: "t",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.ImageContentBlock{Data: png, MediaType: "image"},
		}},
	}}}}
	for _, parts := range []bool{true, false} {
		got, err := ConvertToGoogleMessages(msgs, GoogleMessagesOptions{SupportsFunctionResponseParts: parts, IncludeFunctionCallIDs: true})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got.Contents)
		if !strings.Contains(string(b), `"mimeType":"image/png"`) {
			t.Errorf("supportsFunctionResponseParts=%v: %s", parts, b)
		}
	}
}

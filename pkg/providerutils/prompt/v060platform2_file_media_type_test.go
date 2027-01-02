package prompt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ruling 29: a URL file part without a media type keeps none
// (TS convertToLanguageModelV4FilePart returns mediaType undefined,
// file-part-data.ts), is always downloaded (TS downloadAssets plans
// `isUrlSupportedByModel: part.mediaType != null && ...`), takes the
// downloaded media type, and fails with "Media type is missing for file part"
// when there is still none after the download and the image sniffing (TS
// convertPartToLanguageModelPart). The check covers user file parts and
// tool-result "file" items; assistant file parts and the deprecated
// tool-result item types are not checked, as in TS.

func TestV060platform2URLFilePartKeepsNoMediaType(t *testing.T) {
	for _, in := range []types.FileData{
		{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"},
		{Type: types.FileDataTypeURL, URL: "https://example.com/notes"},
	} {
		got, err := NormalizeFileData(in)
		if err != nil {
			t.Fatal(err)
		}
		if got.MediaType != "" {
			t.Errorf("NormalizeFileData(%q).MediaType = %q, want empty", in.URL, got.MediaType)
		}
	}
}

func TestV060platform2MissingMediaTypeFailsInDownloadSupport(t *testing.T) {
	const missing = "Media type is missing for file part"
	noType := func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
		out := make([]*DownloadResult, len(requests))
		for i, request := range requests {
			if request.IsURLSupportedByModel {
				t.Errorf("request %q planned as supported by the model", request.URL)
			}
			out[i] = &DownloadResult{Data: []byte("no signature")}
		}
		return out, nil
	}
	withType := func(_ context.Context, requests []DownloadRequest) ([]*DownloadResult, error) {
		out := make([]*DownloadResult, len(requests))
		for i := range requests {
			out[i] = &DownloadResult{Data: []byte("hello"), MediaType: "text/plain"}
		}
		return out, nil
	}
	supportsAll := func(string, string) bool { return true }
	toolResult := func(block types.FileContentBlock) types.Message {
		return types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
			ToolCallID: "c1", ToolName: "t",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{block}},
		}}}
	}
	assistantCall := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: `{}`}}}
	for _, tc := range []struct {
		name     string
		messages []types.Message
		download DownloadFunction
		wantErr  bool
		wantType string
	}{
		{"user url without type, download without type", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: "https://example.com/report.pdf"}}}}, noType, true, ""},
		{"user inline bytes without type", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{Data: []byte("plain")}}}}, nil, true, ""},
		{"tool-result file item without type", []types.Message{assistantCall, toolResult(types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte("plain")}})}, nil, true, ""},
		{"user url without type takes downloaded type", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: "https://example.com/report.pdf"}}}}, withType, false, "text/plain"},
		{"assistant file part without type is not checked", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}, {Role: types.RoleAssistant, Content: []types.ContentPart{types.FileContent{Data: []byte("plain")}}}}, nil, false, ""},
		{"user inline png bytes are sniffed", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{Data: []byte("\x89PNG\r\n\x1a\n0000")}}}}, nil, false, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: tc.messages}, false, tc.download, supportsAll)
			if tc.wantErr {
				if err == nil || err.Error() != missing {
					t.Fatalf("err = %v, want %q", err, missing)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantType == "" {
				return
			}
			file, ok := got.Messages[0].Content[0].(types.FileContent)
			if !ok {
				t.Fatalf("part = %T, want FileContent", got.Messages[0].Content[0])
			}
			if file.MediaType != tc.wantType {
				t.Fatalf("MediaType = %q, want %q", file.MediaType, tc.wantType)
			}
		})
	}
}

func TestV060platform2LegacyToolResultItemsAreNotChecked(t *testing.T) {
	// A deprecated "file-data" item without a media type reaches the
	// provider as given in TS (mapToolResultOutput case 'file-data').
	var output types.ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"file-data","data":"cGxhaW4="}]}`), &output); err != nil {
		t.Fatal(err)
	}
	block, ok := output.Content[0].(types.FileContentBlock)
	if !ok || block.LegacyContentType() != "file-data" {
		t.Fatalf("block = %#v, want a legacy file-data block", output.Content[0])
	}
	messages := []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c1", ToolName: "t", Input: `{}`}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c1", ToolName: "t",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{block}}}}},
	}
	if _, err := NormalizePromptWithDownloadSupport(context.Background(), types.Prompt{Messages: messages}, false, nil, nil); err != nil && strings.Contains(err.Error(), "Media type is missing") {
		t.Fatalf("err = %v, want no media type check for a legacy item", err)
	}
}

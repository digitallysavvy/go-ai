package openresponses

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/atob"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/stretchr/testify/require"
)

func TestConvertOpenResponsesHistoryUserMedia(t *testing.T) {
	for _, tc := range []struct {
		name string
		part types.ContentPart
		want string
	}{
		{
			name: "legacy image defaults to JPEG with provider detail",
			part: types.ImageContent{Image: []byte{0xff, 0xd8, 0xff}, ProviderOptions: map[string]interface{}{
				"openai": map[string]string{"imageDetail": "high"},
			}},
			want: `{"type":"input_image","image_url":"data:image/jpeg;base64,/9j/","detail":"high"}`,
		},
		{
			name: "empty legacy image omits media",
			part: types.ImageContent{},
		},
		{
			name: "empty image file omits media",
			part: types.FileContent{MediaType: "image/png"},
		},
		{
			name: "legacy image reference uses MIME type",
			part: types.FileContent{MimeType: "image/png", Reference: "file-image"},
			want: `{"type":"input_image","image_url":"file-image","detail":"auto"}`,
		},
		{
			name: "legacy document reference uses file ID",
			part: types.FileContent{MediaType: "application/pdf", Reference: "file-doc"},
			want: `{"type":"input_file","file_id":"file-doc"}`,
		},
		{
			name: "legacy inline text becomes input text",
			part: types.FileContent{Text: "A short document", MediaType: "text/plain"},
			want: `{"type":"input_text","text":"A short document"}`,
		},
		{
			name: "missing document media type defaults to octet-stream",
			part: types.FileContent{Data: []byte("doc")},
			want: `{"type":"input_file","file_data":"data:application/octet-stream;base64,ZG9j","filename":"data"}`,
		},
		{
			name: "base64 with partial media type is sniffed and preserved",
			part: types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "iVBORw0KGgo", MediaType: "image/*"}},
			want: `{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo","detail":"auto"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, instructions, warnings, err := ConvertToOpenResponsesInputForProvider([]types.Message{
				{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Second"}}},
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Describe this."}, tc.part}},
			}, "First", "")
			require.NoError(t, err)
			require.Equal(t, "First\nSecond", instructions)
			require.Empty(t, warnings)
			content := `{"type":"input_text","text":"Describe this."}`
			if tc.want != "" {
				content += "," + tc.want
			}
			wire, err := json.Marshal(input)
			require.NoError(t, err)
			require.JSONEq(t, `[{"type":"message","role":"user","content":[`+content+`]}]`, string(wire))
		})
	}
}

func TestConvertOpenResponsesHistoryMediaErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     types.FileData
		wantFunc string
	}{
		{
			name: "malformed base64 prefix",
			data: types.FileData{Type: types.FileDataTypeData, DataString: "%%%!", MediaType: "image"},
		},
		{
			name:     "valid base64 without a known signature",
			data:     types.FileData{Type: types.FileDataTypeData, DataString: "YWFh", MediaType: "image"},
			wantFunc: `file of media type "image" must specify subtype since it could not be auto-detected`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, role := range []types.MessageRole{types.RoleUser, types.RoleTool} {
				t.Run(string(role), func(t *testing.T) {
					var content types.ContentPart = types.FileContent{FileData: tc.data}
					if role == types.RoleTool {
						content = types.ToolResultContent{ToolCallID: "call_1", Output: &types.ToolResultOutput{
							Type:    types.ToolResultOutputContent,
							Content: []types.ToolResultContentBlock{types.FileContentBlock{FileData: tc.data}},
						}}
					}
					input, instructions, warnings, err := ConvertToOpenResponsesInputForProvider(
						[]types.Message{{Role: role, Content: []types.ContentPart{content}}}, "Instructions", "openai",
					)
					require.Error(t, err)
					require.Nil(t, input)
					require.Empty(t, instructions)
					require.Empty(t, warnings)
					if tc.wantFunc != "" {
						var unsupported *providererrors.UnsupportedFunctionalityError
						require.ErrorAs(t, err, &unsupported)
						require.Equal(t, tc.wantFunc, unsupported.Functionality)
					} else {
						var invalidBase64 *atob.InvalidCharacterError
						require.ErrorAs(t, err, &invalidBase64)
						require.Equal(t, "Invalid character", invalidBase64.Error())
					}
				})
			}
		})
	}
}

func TestConvertOpenResponsesHistoryToolMedia(t *testing.T) {
	output := types.ToolResultOutput{
		Type: types.ToolResultOutputContent,
		Content: []types.ToolResultContentBlock{
			types.ImageContentBlock{Data: []byte{0xff, 0xd8, 0xff}},
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/photo.png", MediaType: "image/png"}},
			types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/report.pdf", MediaType: "application/pdf"}},
			types.CustomContentBlock{},
			types.FileContentBlock{MediaType: "image/png"},
			types.FileContentBlock{Data: []byte("pdf"), MediaType: "application/pdf"},
		},
	}
	input, instructions, warnings, err := ConvertToOpenResponsesInputForProvider([]types.Message{
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "call_1", Output: &output},
		}},
	}, "", "openai")
	require.NoError(t, err)
	require.Empty(t, instructions)
	require.Equal(t, []types.Warning{
		{Type: "other", Message: "unsupported tool content part type: custom"},
		{Type: "other", Message: "unsupported tool content part type: file"},
	}, warnings)
	wire, err := json.Marshal(input)
	require.NoError(t, err)
	require.JSONEq(t, `[{"type":"function_call_output","call_id":"call_1","output":[
		{"type":"input_image","image_url":"data:image/jpeg;base64,/9j/","detail":"auto"},
		{"type":"input_image","image_url":"https://example.com/photo.png","detail":"auto"},
		{"type":"input_file","file_url":"https://example.com/report.pdf"},
		{"type":"input_file","file_data":"data:application/pdf;base64,cGRm","filename":"data"}
	]}]`, string(wire))
}

func TestConvertOpenResponsesHistoryToolArguments(t *testing.T) {
	const customID = "openai.custom"
	for _, tc := range []struct {
		name       string
		tool       types.Tool
		input      string
		outputType string
		field      string
		want       string
	}{
		{"custom JSON string unwraps to the raw input", types.Tool{Name: "tool", Type: "provider", ProviderID: customID}, `"a\nb"`, "custom_tool_call", "input", "a\nb"},
		{"custom plain input remains verbatim", types.Tool{Name: "tool", Type: "provider", ProviderID: customID}, "<a>&b", "custom_tool_call", "input", "<a>&b"},
		{"custom empty input remains empty", types.Tool{Name: "tool", Type: "provider", ProviderID: customID}, "", "custom_tool_call", "input", ""},
		{"function missing arguments uses empty object", types.Tool{Name: "tool", Type: "function"}, "", "function_call", "arguments", "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			part := types.ToolCallContent{ToolName: tc.tool.Name, ToolCallID: "call_1", Input: tc.input}
			got, instructions, warnings, err := ConvertToOpenResponsesInputForProviderStrict(
				[]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{part}}}, "", "openai", false,
				openResponsesExtensionOptions{CustomToolID: customID, Tools: []types.Tool{tc.tool}},
			)
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Empty(t, warnings)
			wire, err := json.Marshal(got)
			require.NoError(t, err)
			var items []map[string]string
			require.NoError(t, json.Unmarshal(wire, &items))
			require.Equal(t, []map[string]string{{
				"type": tc.outputType, "call_id": "call_1", "name": tc.tool.Name, tc.field: tc.want,
			}}, items)
		})
	}
}

func TestConvertOpenResponsesHistoryToolOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		part types.ToolResultContent
		want string
	}{
		{"legacy error wins over result", types.ToolResultContent{Error: "tool failed", Result: "discard"}, "tool failed"},
		{"legacy missing result", types.ToolResultContent{}, ""},
		{"structured text wins over legacy error", types.ToolResultContent{
			Error: "discard", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ready"},
		}, "ready"},
		{"structured empty error text", types.ToolResultContent{
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputErrorText},
		}, ""},
		{"legacy numeric error value converts to text", types.ToolResultContent{
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputError, Value: 42},
		}, "42"},
		{"unrecognized output type with no value", types.ToolResultContent{
			Output: &types.ToolResultOutput{Type: "legacy"},
		}, ""},
		{"unrecognized output type with a value falls back to JSON text", types.ToolResultContent{
			Output: &types.ToolResultOutput{Type: "legacy", Value: map[string]interface{}{"ready": true}},
		}, `{"ready":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.part.ToolCallID = "call_1"
			got, instructions, warnings, err := ConvertToOpenResponsesInputForProvider(
				[]types.Message{{Role: types.RoleTool, Content: []types.ContentPart{tc.part}}}, "", "openai",
			)
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Empty(t, warnings)
			require.Equal(t, []interface{}{FunctionCallOutputItem{
				Type: "function_call_output", CallID: "call_1", Output: tc.want,
			}}, got)
		})
	}
}

package prompt

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// anthropicSystemMessageProviderOptions is z.object with `.optional()` keys
// only: an explicit null fails, an absent key is unset.
func TestR101catbSystemMessageOptionsRejectNull(t *testing.T) {
	for _, key := range []string{"clearAt", "effort", "toolChanges"} {
		_, err := ConvertToAnthropicPrompt([]types.Message{
			systemText("initial", nil),
			userText("hi"),
			systemText("note", map[string]interface{}{"anthropic": map[string]interface{}{key: nil}}),
		}, AnthropicPromptOptions{})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Errorf("%s: want InvalidArgumentError, got %v", key, err)
		}
	}
	if _, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("initial", nil), userText("hi"),
		systemText("note", map[string]interface{}{"anthropic": map[string]interface{}{}}),
	}, AnthropicPromptOptions{}); err != nil {
		t.Fatal(err)
	}
}

// anthropicFilePartProviderOptions keys are `.optional()`: null fails.
func TestR101catbFilePartOptionsRejectNull(t *testing.T) {
	for _, key := range []string{"title", "context", "citations", "containerUpload"} {
		_, err := ConvertToAnthropicPrompt([]types.Message{{
			Role: types.RoleUser,
			Content: []types.ContentPart{types.FileContent{
				Data: []byte("%PDF-1.4"), MediaType: "application/pdf",
				ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{key: nil}},
			}},
		}}, AnthropicPromptOptions{})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Errorf("%s: want InvalidArgumentError, got %v", key, err)
		}
	}
}

// TS `data.type === 'data'` always becomes inlineData, also for an empty
// payload: the legacy image block with no bytes keeps its inlineData (it was
// text after the round-100 file-path mapping).
func TestR101catbEmptyLegacyImageToolResultStaysInlineData(t *testing.T) {
	msgs := []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "c1", ToolName: "t",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.ImageContentBlock{MediaType: "image/png"},
		}},
	}}}}
	for _, parts := range []bool{true, false} {
		got, err := ConvertToGoogleMessages(msgs, GoogleMessagesOptions{SupportsFunctionResponseParts: parts, IncludeFunctionCallIDs: true})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got.Contents)
		if !strings.Contains(string(b), `"inlineData":{"data":"","mimeType":"image/png"}`) {
			t.Errorf("supportsFunctionResponseParts=%v: %s", parts, b)
		}
	}
}

package prompt

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r111tailBadMessages returns a conversation whose tool call argument (call
// "c1") or tool result (call "c2") holds a func, which JSON cannot encode.
func r111tailBadMessages(inResult bool) []types.Message {
	args := map[string]interface{}{"a": 1}
	var res interface{} = map[string]interface{}{"ok": true}
	id := "c1"
	if inResult {
		res = map[string]interface{}{"f": func() {}}
	} else {
		args = map[string]interface{}{"f": func() {}}
	}
	return []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: id, ToolName: "t", Arguments: args}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: id, ToolName: "t", Result: res}}},
	}
}

func r111tailWantEncodeError(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), `"c1"`) || !strings.Contains(err.Error(), "cannot be encoded as JSON") {
		t.Errorf("%s: err = %v, want an error naming tool call c1", name, err)
	}
}

// TestR111tailConvertersRejectUnencodableToolParts: the converters of this
// package give an error naming the tool call for a tool-call argument or a
// tool-result value that cannot be encoded as JSON (before: an empty string was
// sent in its place).
func TestR111tailConvertersRejectUnencodableToolParts(t *testing.T) {
	for _, inResult := range []bool{false, true} {
		msgs := r111tailBadMessages(inResult)
		{
			_, err := ToOpenAIMessagesWithError(msgs)
			r111tailWantEncodeError(t, "openai", err)
		}
		{
			_, err := ConvertToAnthropicPrompt(msgs, AnthropicPromptOptions{})
			r111tailWantEncodeError(t, "anthropic", err)
		}
		{
			_, err := ConvertToGoogleMessages(msgs, GoogleMessagesOptions{})
			r111tailWantEncodeError(t, "google", err)
		}

	}
}

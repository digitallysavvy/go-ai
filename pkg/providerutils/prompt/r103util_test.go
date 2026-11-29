package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r103utilReasoningMeta struct {
	Signature    *string `json:"signature"`
	RedactedData *string `json:"redactedData"`
}

// A typed nil provider options value (or a nil member) on a reasoning part is
// absent, like TS undefined; before, it failed the whole conversion.
func TestR103utilAnthropicReasoningTypedNilOptionsAreAbsent(t *testing.T) {
	sig := "s"
	var nilStr *string
	for name, opts := range map[string]map[string]interface{}{
		"typed nil struct": {"anthropic": (*r103utilReasoningMeta)(nil)},
		"nil member":       {"anthropic": map[string]interface{}{"signature": nilStr}},
		"nil field":        {"anthropic": &r103utilReasoningMeta{Signature: &sig}},
	} {
		msgs := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ReasoningContent{Text: "t", ProviderOptions: opts},
			types.TextContent{Text: "a"},
		}}}
		if _, err := ConvertToAnthropicPrompt(msgs, AnthropicPromptOptions{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A present non-string signature (explicit null included) still fails.
	msgs := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ReasoningContent{Text: "t", ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"signature": nil}}},
	}}}
	if _, err := ConvertToAnthropicPrompt(msgs, AnthropicPromptOptions{}); err == nil {
		t.Error("null signature accepted")
	}
}

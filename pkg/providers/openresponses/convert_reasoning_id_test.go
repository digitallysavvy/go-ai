package openresponses

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/stretchr/testify/require"
)

// The pinned TypeScript converter tests item.id != null and compares against
// the preceding input item, so an explicitly empty ID participates in replay.
func TestConvertOpenResponsesReasoningEmptyIDAcrossMessages(t *testing.T) {
	emptyID := json.RawMessage(`{"open-responses":{"itemId":""}}`)
	for _, tc := range []struct {
		name   string
		first  json.RawMessage
		second json.RawMessage
		want   string
	}{
		{
			name: "merge two explicit empty IDs", first: emptyID, second: emptyID,
			want: `[{"type":"reasoning","id":"","summary":[],"content":[{"type":"reasoning_text","text":"First"},{"type":"reasoning_text","text":"Second"}]}]`,
		},
		{
			name: "an absent prior ID differs from an empty ID", second: emptyID,
			want: `[{"type":"reasoning","summary":[],"content":[{"type":"reasoning_text","text":"First"}]},
				{"type":"reasoning","id":"","summary":[],"content":[{"type":"reasoning_text","text":"Second"}]}]`,
		},
		{
			name: "an absent current ID differs from an empty ID", first: emptyID,
			want: `[{"type":"reasoning","id":"","summary":[],"content":[{"type":"reasoning_text","text":"First"}]},
				{"type":"reasoning","summary":[],"content":[{"type":"reasoning_text","text":"Second"}]}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, instructions, warnings, err := ConvertToOpenResponsesInputForProvider([]types.Message{
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ReasoningContent{Text: "First", ProviderMetadata: tc.first},
				}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ReasoningContent{Text: "Second", ProviderMetadata: tc.second},
				}},
			}, "", "open-responses")
			require.NoError(t, err)
			require.Empty(t, instructions)
			require.Empty(t, warnings)
			wire, err := json.Marshal(input)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(wire))
		})
	}
}

// The pinned converter produces an array when the current item has content,
// even if that array and the preceding item's content contain no parts.
func TestConvertOpenResponsesReasoningMergedContentPresence(t *testing.T) {
	for _, id := range []struct {
		name  string
		value string
	}{
		{name: "empty ID", value: ""},
		{name: "nonempty ID", value: "rs_1"},
	} {
		t.Run(id.name, func(t *testing.T) {
			for _, content := range []struct {
				name  string
				field string
			}{
				{name: "absent then empty", field: `,"reasoningContent":[]`},
				{name: "both absent"},
			} {
				t.Run(content.name, func(t *testing.T) {
					first := types.ReasoningContent{
						ProviderMetadata: json.RawMessage(`{"open-responses":{"itemId":"` + id.value + `"}}`),
					}
					second := types.ReasoningContent{
						ProviderMetadata: json.RawMessage(`{"open-responses":{"itemId":"` + id.value + `"` + content.field + `}}`),
					}
					want := `[{"type":"reasoning","id":"` + id.value + `","summary":[]`
					if content.field != "" {
						want += `,"content":[]`
					}
					want += `}]`

					for _, layout := range []struct {
						name     string
						messages []types.Message
					}{
						{
							name: "within a message",
							messages: []types.Message{
								{Role: types.RoleAssistant, Content: []types.ContentPart{first, second}},
							},
						},
						{
							name: "across messages",
							messages: []types.Message{
								{Role: types.RoleAssistant, Content: []types.ContentPart{first}},
								{Role: types.RoleAssistant, Content: []types.ContentPart{second}},
							},
						},
					} {
						t.Run(layout.name, func(t *testing.T) {
							input, _, _, err := ConvertToOpenResponsesInputForProvider(layout.messages, "", "open-responses")
							require.NoError(t, err)
							wire, err := json.Marshal(input)
							require.NoError(t, err)
							require.JSONEq(t, want, string(wire))
						})
					}
				})
			}
		})
	}
}

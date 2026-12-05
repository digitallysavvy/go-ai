package bedrock

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r103paNilNamespaces are provider-option namespaces that are absent: a typed
// nil map, pointer or slice reads as an unset option, not as an object to
// validate (round 102 typed-nil ruling).
func r103paNilNamespaces() map[string]interface{} {
	return map[string]interface{}{
		"nil map":     map[string]interface{}(nil),
		"nil str map": map[string]string(nil),
		"nil ptr":     (*ImageModelOptions)(nil),
		"nil slice":   []string(nil),
	}
}

// A part whose amazonBedrock namespace is a typed nil is converted like a part
// with no options (it was rejected as "expected object").
func TestR103paTypedNilPartNamespaceIsAbsent(t *testing.T) {
	plain := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "q"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ReasoningContent{Text: "r", Signature: "sig"},
			types.TextContent{Text: "a"},
		}},
	}
	_, want, err := convertToBedrockChatMessages(plain, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range r103paNilNamespaces() {
		for _, key := range []string{"amazonBedrock", "bedrock"} {
			po := map[string]interface{}{key: v}
			msgs := []types.Message{
				{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "q", ProviderOptions: po}}},
				{Role: types.RoleAssistant, Content: []types.ContentPart{
					types.ReasoningContent{Text: "r", Signature: "sig", ProviderOptions: po},
					types.TextContent{Text: "a", ProviderOptions: po},
				}},
			}
			_, got, err := convertToBedrockChatMessages(msgs, false)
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

// An empty text part whose only provider options are a typed nil bedrock
// namespace carries no bedrock entry: it is removed like one with foreign
// options (TS `amazonBedrock == null && bedrock == null`).
func TestR103paEmptyTextWithTypedNilNamespaceIsForeign(t *testing.T) {
	parts := func(po map[string]interface{}) []types.ContentPart {
		return []types.ContentPart{types.TextContent{Text: "", ProviderOptions: po}, types.TextContent{Text: "a"}}
	}
	want := withoutForeignEmptyText(parts(map[string]interface{}{"google": map[string]interface{}{"x": 1}}))
	if len(want) != 1 {
		t.Fatalf("foreign empty text kept: %v", want)
	}
	for name, v := range r103paNilNamespaces() {
		got := withoutForeignEmptyText(parts(map[string]interface{}{"amazonBedrock": v}))
		if len(got) != 1 {
			t.Errorf("%s: empty text with a typed nil namespace kept: %v", name, got)
		}
	}
	// A real (even empty) namespace keeps the part.
	if got := withoutForeignEmptyText(parts(map[string]interface{}{"amazonBedrock": map[string]interface{}{}})); len(got) != 2 {
		t.Errorf("empty text with a bedrock namespace removed: %v", got)
	}
}

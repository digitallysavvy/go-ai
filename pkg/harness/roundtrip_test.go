package harness

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness", []jsonrt.Case{
		{Key: "pkg/harness.BuiltinToolFiltering", Type: reflect.TypeFor[BuiltinToolFiltering](), Normalised: map[string]string{"ToolNames": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/harness.CallWarning", Type: reflect.TypeFor[CallWarning](), Normalised: map[string]string{"Details": "written only for the shape the discriminator selects; the other shapes do not carry it", "Message": "written only for the shape the discriminator selects; the other shapes do not carry it", "Setting": "written only for the shape the discriminator selects; the other shapes do not carry it", "Tool": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Type": {"unsupported-setting", "unsupported-tool", "other"}}},
		{Key: "pkg/harness.ContinueTurnOptions", Type: reflect.TypeFor[ContinueTurnOptions](), NotSerialized: map[string]string{"ResponseFormat": "field is in-process only: the promoted TurnSettings.MarshalJSON writes just the embedded settings"}, Discriminators: map[string][]string{"Type": {"json"}}, Normalised: map[string]string{"Skills": "nil slice (zero value) decodes as an empty slice", "Tools": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/harness.ContinueTurnState", Type: reflect.TypeFor[ContinueTurnState](), Normalised: map[string]string{"Data": "zero json.RawMessage marshals as null and decodes as the literal null", "Type": "decoder fills the constant discriminator when the zero value wrote it empty"}},
		{Key: "pkg/harness.InputTokenUsage", Type: reflect.TypeFor[InputTokenUsage]()},
		{Key: "pkg/harness.Metadata", Type: reflect.TypeFor[Metadata]()},
		{Key: "pkg/harness.NetworkPolicy", Type: reflect.TypeFor[NetworkPolicy](), Normalised: map[string]string{"AllowedCIDRs": "written only for the shape the discriminator selects; the other shapes do not carry it", "AllowedHosts": "written only for the shape the discriminator selects; the other shapes do not carry it", "DeniedCIDRs": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Mode": {"custom"}}},
		{Key: "pkg/harness.OutputTokenUsage", Type: reflect.TypeFor[OutputTokenUsage]()},
		{Key: "pkg/harness.PromptTurnOptions", Type: reflect.TypeFor[PromptTurnOptions](), NotSerialized: map[string]string{"Prompt": "field is in-process only: the promoted TurnSettings.MarshalJSON writes just the embedded settings", "ResponseFormat": "field is in-process only: the promoted TurnSettings.MarshalJSON writes just the embedded settings", "Emit": "field is in-process only: the promoted TurnSettings.MarshalJSON writes just the embedded settings"}, Discriminators: map[string][]string{"Type": {"json"}}, Normalised: map[string]string{"Skills": "nil slice (zero value) decodes as an empty slice", "Tools": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/harness.ProviderMetadata", Type: reflect.TypeFor[ProviderMetadata]()},
		{Key: "pkg/harness.QuestionAnswer", Type: reflect.TypeFor[QuestionAnswer](), Normalised: map[string]string{"OptionIDs": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/harness.QuestionsToolOutput", Type: reflect.TypeFor[QuestionsToolOutput](), Normalised: map[string]string{"Answers": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Action": {"answered"}}},
		{Key: "pkg/harness.ResumeSessionState", Type: reflect.TypeFor[ResumeSessionState](), Normalised: map[string]string{"Data": "zero json.RawMessage marshals as null and decodes as the literal null", "Type": "decoder fills the constant discriminator when the zero value wrote it empty"}},
		{Key: "pkg/harness.TurnSettings", Type: reflect.TypeFor[TurnSettings](), Normalised: map[string]string{"Skills": "nil slice (zero value) decodes as an empty slice", "Tools": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/harness.orderedRecord", Type: reflect.TypeFor[orderedRecord]()},
		{Key: "pkg/harness.AllowFreeForm", Type: reflect.TypeFor[AllowFreeForm](), Fix: fixFreeForm},
		{Key: "pkg/harness.Authentication", Type: reflect.TypeFor[Authentication](), NotSerialized: map[string]string{"Mode": "the marker run fills both union members and the record form wins; the string form is checked by the \"field Environment absent\" round-trip variant"}, Fix: func(v any) {
			// the record form wins over the mode string; the string form is the "Environment absent" variant
			if a := v.(*Authentication); a.Environment != nil {
				a.Mode = ""
			}
		}},
		{Key: "pkg/harness.ErrorPart", Type: reflect.TypeFor[ErrorPart](), Normalised: map[string]string{"(unexported state)": "errorText / errorTextFor cache the wire key order and are set only by the decoder"}},
		{Key: "pkg/harness.HistoryMessage", Type: reflect.TypeFor[HistoryMessage](), Make: func() any {
			return &HistoryMessage{Message: types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}, At: "2026-01-02T03:04:05Z", HarnessMetadata: Metadata{"claude-code": map[string]any{"raw": "r"}}}
		}},
		{Key: "pkg/harness.Prompt", Type: reflect.TypeFor[Prompt](), Fix: func(v any) {
			// Text and Message are alternatives: Marshal writes the message when set
			p := v.(*Prompt)
			if p.Message != nil {
				p.Text = ""
				p.Message.Content = []types.ContentPart{types.TextContent{Text: "t"}}
			}
		}, NotSerialized: map[string]string{"Text": "Text and Message are alternatives: the message wins when set"}, Alternatives: map[string]string{"Message": "Text and Message are alternatives; the message form writes the Message tool_calls wire shape (id / arguments)"}, Normalised: map[string]string{"Message": "Message.ToolCalls: RawArguments / ProviderExecutedSet are alternate views of the arguments / providerExecuted members and are not read back"}},
		{Key: "pkg/harness.Question", Type: reflect.TypeFor[Question](), Fix: func(v any) { fixFreeForm(v.(*Question).AllowFreeForm) }},
	})
}

// fixFreeForm: the decoder reads the { secret } form as Enabled=true.
func fixFreeForm(v any) {
	switch a := v.(type) {
	case *AllowFreeForm:
		if a != nil && a.Secret != nil {
			a.Enabled = true
		}
	}
}

// TestR111rtfixPromptMessageFormRoundTrip: a Prompt holding a user message
// decodes from its own marshaled form (CR-3: types.Message had no decoder).
func TestR111rtfixPromptMessageFormRoundTrip(t *testing.T) {
	p := Prompt{Message: &types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var q Prompt
	if err := json.Unmarshal(b, &q); err != nil {
		t.Fatalf("Unmarshal(Marshal(Prompt{Message})) fails: %v", err)
	}
	if q.Message == nil || q.Message.Role != types.RoleUser || len(q.Message.Content) != 1 || q.Message.Content[0].(types.TextContent).Text != "hi" {
		t.Fatalf("decoded %+v", q)
	}
}

// r111rtfix: promoting types.Message's decoder through the embedding must not
// make HistoryMessage drop its own members.
func TestR111rtfixHistoryMessageRoundTrip(t *testing.T) {
	in := HistoryMessage{
		Message:         types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "hi"}, types.ToolCallContent{ToolCallID: "c", ToolName: "t", Arguments: map[string]interface{}{"a": "b"}}}},
		At:              "2026-01-02T03:04:05Z",
		HarnessMetadata: Metadata{"claude-code": map[string]interface{}{"raw": "r"}},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out HistoryMessage
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode own output: %v\n%s", err, b)
	}
	if out.At != in.At || !reflect.DeepEqual(out.HarnessMetadata, in.HarnessMetadata) || len(out.Content) != 2 || out.Role != types.RoleAssistant {
		t.Fatalf("decoded %+v", out)
	}
}

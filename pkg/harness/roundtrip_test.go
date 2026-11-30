package harness

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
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
	})
}

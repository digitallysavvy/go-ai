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
		{Key: "pkg/harness.BuiltinToolFiltering", Type: reflect.TypeFor[BuiltinToolFiltering]()},
		{Key: "pkg/harness.CallWarning", Type: reflect.TypeFor[CallWarning]()},
		{Key: "pkg/harness.ContinueTurnOptions", Type: reflect.TypeFor[ContinueTurnOptions]()},
		{Key: "pkg/harness.ContinueTurnState", Type: reflect.TypeFor[ContinueTurnState]()},
		{Key: "pkg/harness.InputTokenUsage", Type: reflect.TypeFor[InputTokenUsage]()},
		{Key: "pkg/harness.Metadata", Type: reflect.TypeFor[Metadata]()},
		{Key: "pkg/harness.NetworkPolicy", Type: reflect.TypeFor[NetworkPolicy]()},
		{Key: "pkg/harness.OutputTokenUsage", Type: reflect.TypeFor[OutputTokenUsage]()},
		{Key: "pkg/harness.PromptTurnOptions", Type: reflect.TypeFor[PromptTurnOptions]()},
		{Key: "pkg/harness.ProviderMetadata", Type: reflect.TypeFor[ProviderMetadata]()},
		{Key: "pkg/harness.QuestionAnswer", Type: reflect.TypeFor[QuestionAnswer]()},
		{Key: "pkg/harness.QuestionsToolOutput", Type: reflect.TypeFor[QuestionsToolOutput]()},
		{Key: "pkg/harness.ResumeSessionState", Type: reflect.TypeFor[ResumeSessionState]()},
		{Key: "pkg/harness.TurnSettings", Type: reflect.TypeFor[TurnSettings]()},
		{Key: "pkg/harness.orderedRecord", Type: reflect.TypeFor[orderedRecord]()},
	})
}

package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/ai", []jsonrt.Case{
		{Key: "pkg/ai.CustomContentUIPart", Type: reflect.TypeFor[CustomContentUIPart]()},
		{Key: "pkg/ai.DataUIPart", Type: reflect.TypeFor[DataUIPart]()},
		{Key: "pkg/ai.FileUIPart", Type: reflect.TypeFor[FileUIPart]()},
		{Key: "pkg/ai.ReasoningFileUIPart", Type: reflect.TypeFor[ReasoningFileUIPart]()},
		{Key: "pkg/ai.ReasoningUIPart", Type: reflect.TypeFor[ReasoningUIPart]()},
		{Key: "pkg/ai.SourceDocumentUIPart", Type: reflect.TypeFor[SourceDocumentUIPart]()},
		{Key: "pkg/ai.SourceURLUIPart", Type: reflect.TypeFor[SourceURLUIPart]()},
		{Key: "pkg/ai.SteeringMessageUIPart", Type: reflect.TypeFor[SteeringMessageUIPart](), Normalised: map[string]string{"Parts": "nil slice (zero value) decodes as an empty slice"}, Make: func() any {
			return &SteeringMessageUIPart{ID: "s1", Parts: []UIMessagePart{&TextUIPart{Text: "hello"}}}
		}},
		{Key: "pkg/ai.StepStartUIPart", Type: reflect.TypeFor[StepStartUIPart]()},
		{Key: "pkg/ai.TextUIPart", Type: reflect.TypeFor[TextUIPart](), Discriminators: map[string][]string{"SourceType": {"url", "document"}}},
		{Key: "pkg/ai.ToolUIPart", Type: reflect.TypeFor[ToolUIPart](), Discriminators: map[string][]string{"Type": {"dynamic-tool", "tool-x"}}, OneWay: "OPEN(L2): union keyed by Type (tool-<name> / dynamic-tool) and State (input-streaming ... output-error), each with its own members (ToolName and Dynamic only for dynamic-tool); needs a Make per variant (cr-th-L2.md, open list)"},
		{Key: "pkg/ai.ToolUIPartApproval", Type: reflect.TypeFor[ToolUIPartApproval](), Normalised: map[string]string{"(unexported state)": "presence flags set by the decoder"}},
		{Key: "pkg/ai.UIMessage", Type: reflect.TypeFor[UIMessage](), OneWay: "OPEN(L2): Parts is a slice of the UIPart interface, which the filler leaves nil; needs a Make with one part per variant (cr-th-L2.md, open list)"},
		{Key: "pkg/ai.sfSchema", Type: reflect.TypeFor[sfSchema]()},
		{Key: "pkg/ai.sfValidator", Type: reflect.TypeFor[sfValidator]()},
	})
}

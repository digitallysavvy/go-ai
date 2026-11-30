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
	})
}

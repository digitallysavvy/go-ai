package openai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/openai", []jsonrt.Case{
		{Key: "pkg/providers/openai.WebSearchAction", Type: reflect.TypeFor[WebSearchAction]()},
		{Key: "pkg/providers/openai.openAICompletionChunkChoice", Type: reflect.TypeFor[openAICompletionChunkChoice]()},
		{Key: "pkg/providers/openai.openAICompletionUsage", Type: reflect.TypeFor[openAICompletionUsage]()},
		{Key: "pkg/providers/openai.openAIMessage", Type: reflect.TypeFor[openAIMessage]()},
		{Key: "pkg/providers/openai.openAIUsage", Type: reflect.TypeFor[openAIUsage]()},
	})
}

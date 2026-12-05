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
		{Key: "pkg/providers/openai.WebSearchAction", Type: reflect.TypeFor[WebSearchAction](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/openai.openAICompletionChunkChoice", Type: reflect.TypeFor[openAICompletionChunkChoice](), Normalised: map[string]string{"Logprobs": "zero json.RawMessage marshals as null and decodes as the literal null", "TextPresent": "presence flag set by the decoder when the member was present"}},
		{Key: "pkg/providers/openai.openAICompletionUsage", Type: reflect.TypeFor[openAICompletionUsage](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/openai.openAIMessage", Type: reflect.TypeFor[openAIMessage](), NotSerialized: map[string]string{"ContentThinking": "json:\"-\": thinking text extracted from content on decode"}},
		{Key: "pkg/providers/openai.openAIUsage", Type: reflect.TypeFor[openAIUsage](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
	})
}

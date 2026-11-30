package gemini

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/gemini", []jsonrt.Case{
		{Key: "pkg/providers/gemini.Candidate", Type: reflect.TypeFor[Candidate](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP","finishMessage":"m"}`}},
		{Key: "pkg/providers/gemini.FunctionCall", Type: reflect.TypeFor[FunctionCall](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`{"id":"1","name":"f","args":{"a":1}}`, `{"name":"f","partialArgs":[{"jsonPath":"15a","stringValue":"x"}],"willContinue":true}`}},
		{Key: "pkg/providers/gemini.Part", Type: reflect.TypeFor[Part](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`{"text":"hi","thought":true,"thoughtSignature":"sig"}`, `{"functionCall":{"name":"f","args":{"a":1}}}`}},
		{Key: "pkg/providers/gemini.UsageMetadata", Type: reflect.TypeFor[UsageMetadata](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/gemini.PartialArg", Type: reflect.TypeFor[PartialArg](), OneWay: "decode-only wire type (sig U): the default encoder writes Go field names (or an invalid interface element), so the wire documents in WireIn pin the decoder", WireIn: []string{`{"jsonPath":"$.a","stringValue":"x"}`}},
	})
}

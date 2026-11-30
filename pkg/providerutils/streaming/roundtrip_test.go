package streaming

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providerutils/streaming", []jsonrt.Case{
		{Key: "pkg/providerutils/streaming.OpenAICompatChatDecoder", Type: reflect.TypeFor[OpenAICompatChatDecoder](), New: func() any { return &OpenAICompatChatDecoder{Target: &map[string]any{}} }, WireIn: []string{`{"id":"x","choices":[{"message":{"content":"hi"}}]}`, `{"choices":[{"message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}]}`}, OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder"},
		{Key: "pkg/providerutils/streaming.OpenAICompatContent", Type: reflect.TypeFor[OpenAICompatContent]()},
		{Key: "pkg/providerutils/streaming.WireName", Type: reflect.TypeFor[WireName](), Normalised: map[string]string{"Value": "Value is written only when Present is true"}},
		{Key: "pkg/providerutils/streaming.openAICompatStreamUsage", Type: reflect.TypeFor[openAICompatStreamUsage](), Normalised: map[string]string{"(unexported state)": "state derived by the decoder"}},
	})
}

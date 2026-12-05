package gateway

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/gateway", []jsonrt.Case{
		{Key: "pkg/providers/gateway.gatewayStreamErrorPayload", Type: reflect.TypeFor[gatewayStreamErrorPayload](), Normalised: map[string]string{"Code": "zero json.RawMessage marshals as null and decodes as the literal null"}},
		{Key: "pkg/providers/gateway.rawContentList", Type: reflect.TypeFor[rawContentList]()},
		{Key: "pkg/providers/gateway.v4FinishReason", Type: reflect.TypeFor[v4FinishReason](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`"stop"`, `{"unified":"stop","raw":"end_turn"}`}},
		{Key: "pkg/providers/gateway.v4Usage", Type: reflect.TypeFor[v4Usage](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/gateway.GatewayModelFallback", Type: reflect.TypeFor[GatewayModelFallback](), Required: []string{"Model"}, Alternatives: map[string]string{"When": "a condition is a ConfidenceBelow or a ProbabilityBetween union: one shape is written"}, Normalised: map[string]string{"When": "the decoded condition keeps only the shape that was written"}},
	})
}

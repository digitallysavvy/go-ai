package openresponses

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/openresponses", []jsonrt.Case{
		{Key: "pkg/providers/openresponses.Annotation", Type: reflect.TypeFor[Annotation]()},
		{Key: "pkg/providers/openresponses.CustomToolCallItem", Type: reflect.TypeFor[CustomToolCallItem]()},
		{Key: "pkg/providers/openresponses.FunctionCallItem", Type: reflect.TypeFor[FunctionCallItem]()},
		{Key: "pkg/providers/openresponses.FunctionTool", Type: reflect.TypeFor[FunctionTool]()},
		{Key: "pkg/providers/openresponses.MessageItem", Type: reflect.TypeFor[MessageItem]()},
		{Key: "pkg/providers/openresponses.OpenResponsesProviderOptions", Type: reflect.TypeFor[OpenResponsesProviderOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/providers/openresponses.OutputTextContent", Type: reflect.TypeFor[OutputTextContent]()},
		{Key: "pkg/providers/openresponses.ReasoningInputItem", Type: reflect.TypeFor[ReasoningInputItem](), Normalised: map[string]string{"Summary": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/providers/openresponses.ResponseError", Type: reflect.TypeFor[ResponseError]()},
		{Key: "pkg/providers/openresponses.OutputItem", Type: reflect.TypeFor[OutputItem](), Normalised: map[string]string{"Raw": "the decoder keeps the raw bytes of the item"}},
		{Key: "pkg/providers/openresponses.StreamEvent", Type: reflect.TypeFor[StreamEvent](), Normalised: map[string]string{"Item": "the decoded item carries its raw bytes", "Raw": "the decoder keeps the raw event bytes", "Response": "the decoded response carries raw members"}},
		{Key: "pkg/providers/openresponses.Usage", Type: reflect.TypeFor[Usage](), Normalised: map[string]string{"(unexported state)": "state derived by the decoder"}},
		{Key: "pkg/providers/openresponses.openResponsesResponseWire", Type: reflect.TypeFor[openResponsesResponseWire](), NotSerialized: map[string]string{"CreatedAt": "raw JSON member that the filler leaves as invalid bytes: only the decoder reads it", "CompletedAt": "same"}, OneWay: "decode-only wire type (sig U; created_at / completed_at are raw JSON here and numbers in the Go response): the default encoder writes Go field names (or an invalid interface element), so the wire documents in WireIn pin the decoder", WireIn: []string{`{"id":"r","object":"response","created_at":1,"status":"completed","model":"m","output":[]}`}},
	})
}

package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/anthropic", []jsonrt.Case{
		{Key: "pkg/providers/anthropic.anthropicStopDetails", Type: reflect.TypeFor[anthropicStopDetails](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/anthropic.ClearThinkingEdit", Type: reflect.TypeFor[ClearThinkingEdit]()},
		{Key: "pkg/providers/anthropic.ContextManagement", Type: reflect.TypeFor[ContextManagement](), Normalised: map[string]string{"Edits": "a nil Edits is written as [] (the zero variant) and reads back empty"}, Make: func() any {
			return &ContextManagement{Edits: []ContextManagementEdit{&ClearToolUsesEdit{Type: "clear_tool_uses_20250919"}, &ClearThinkingEdit{Type: "clear_thinking_20251015"}}}
		}, Discriminators: map[string][]string{"Type": {"clear_tool_uses_20250919", "clear_thinking_20251015"}}},
		{Key: "pkg/providers/anthropic.ContextManagementResponse", Type: reflect.TypeFor[ContextManagementResponse](), OneWay: "decode-only wire type (sig U): the default encoder writes Go field names (or an invalid interface element), so the wire documents in WireIn pin the decoder", WireIn: []string{`{"applied_edits":[{"type":"clear_thinking_20251015","cleared_thinking_turns":1,"cleared_input_tokens":2}]}`}},
		{Key: "pkg/providers/anthropic.anthropicContent", Type: reflect.TypeFor[anthropicContent](), OneWay: "decode-only wire type (sig U): the default encoder writes Go field names (or an invalid interface element), so the wire documents in WireIn pin the decoder", WireIn: []string{`{"type":"text","text":"hi"}`}},
		{Key: "pkg/providers/anthropic.anthropicUsage", Type: reflect.TypeFor[anthropicUsage](), NotSerialized: map[string]string{"Raw": "the decoder keeps the raw usage bytes (json:\"-\")"}, OneWay: "decode-only wire type (sig U): the default encoder writes Go field names (or an invalid interface element), so the wire documents in WireIn pin the decoder", WireIn: []string{`{"input_tokens":1,"output_tokens":2}`}},
	})
}

package bridge

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/bridge", []jsonrt.Case{
		{Key: "pkg/harness/bridge.Stop", Type: reflect.TypeFor[Stop](), Normalised: map[string]string{"Data": "zero json.RawMessage marshals as null and decodes as the literal null"}},
		{Key: "pkg/harness/bridge.ToolApprovalResponseCommand", Type: reflect.TypeFor[ToolApprovalResponseCommand](), OneWay: "outbound command (host to bridge process): the decoder is DecodeInbound, which sets ReasonSet for an empty reason; plain json.Unmarshal drops that flag"},
	})
}

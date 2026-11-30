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
		{Key: "pkg/harness/bridge.ToolApprovalResponseCommand", Type: reflect.TypeFor[ToolApprovalResponseCommand](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}

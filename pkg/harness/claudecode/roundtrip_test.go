package claudecode

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/claudecode", []jsonrt.Case{
		{Key: "pkg/harness/claudecode.StartFrame", Type: reflect.TypeFor[StartFrame](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/harness/claudecode.ThinkingConfig", Type: reflect.TypeFor[ThinkingConfig]()},
	})
}

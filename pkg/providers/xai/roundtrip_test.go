package xai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/xai", []jsonrt.Case{
		{Key: "pkg/providers/xai.xaiBatchTextUsageWire", Type: reflect.TypeFor[xaiBatchTextUsageWire](), NotSerialized: map[string]string{"Raw": "json:\"-\": raw wire map kept for pass-through"}},
		{Key: "pkg/providers/xai.xaiWarnings", Type: reflect.TypeFor[xaiWarnings]()},
	})
}

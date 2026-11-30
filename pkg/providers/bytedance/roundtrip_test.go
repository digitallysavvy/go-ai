package bytedance

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/bytedance", []jsonrt.Case{
		{Key: "pkg/providers/bytedance.ImageModelOptions", Type: reflect.TypeFor[ImageModelOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/providers/bytedance.ProviderOptions", Type: reflect.TypeFor[ProviderOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}

package bedrock

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/bedrock", []jsonrt.Case{
		{Key: "pkg/providers/bedrock.ImageModelOptions", Type: reflect.TypeFor[ImageModelOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/providers/bedrock.RerankingOptions", Type: reflect.TypeFor[RerankingOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}

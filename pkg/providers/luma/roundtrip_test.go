package luma

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/luma", []jsonrt.Case{
		{Key: "pkg/providers/luma.ImageModelOptions", Type: reflect.TypeFor[ImageModelOptions](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}

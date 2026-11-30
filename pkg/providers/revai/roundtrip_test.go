package revai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/revai", []jsonrt.Case{
		{Key: "pkg/providers/revai.revaiNullableString", Type: reflect.TypeFor[revaiNullableString](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`"abc"`, `null`}},
	})
}

package klingai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/klingai", []jsonrt.Case{
		{Key: "pkg/providers/klingai.ProviderOptions", Type: reflect.TypeFor[ProviderOptions](), OneWay: "marshal-only (sig M): the Additional members are spread into the object and the default decoder reads them as unknown members"},
	})
}

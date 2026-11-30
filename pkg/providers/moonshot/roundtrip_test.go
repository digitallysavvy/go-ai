package moonshot

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/moonshot", []jsonrt.Case{
		{Key: "pkg/providers/moonshot.moonshotErrorPayload", Type: reflect.TypeFor[moonshotErrorPayload]()},
	})
}

package google

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/google", []jsonrt.Case{
		{Key: "pkg/providers/google.googleFileResource", Type: reflect.TypeFor[googleFileResource]()},
		{Key: "pkg/providers/google.interactionsAnnotation", Type: reflect.TypeFor[interactionsAnnotation]()},
		{Key: "pkg/providers/google.interactionsContentBlock", Type: reflect.TypeFor[interactionsContentBlock]()},
		{Key: "pkg/providers/google.interactionsUsage", Type: reflect.TypeFor[interactionsUsage]()},
	})
}

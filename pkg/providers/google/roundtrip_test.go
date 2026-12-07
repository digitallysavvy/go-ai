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
		{Key: "pkg/providers/google.googleFileResource", Type: reflect.TypeFor[googleFileResource](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/google.interactionsAnnotation", Type: reflect.TypeFor[interactionsAnnotation](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
		{Key: "pkg/providers/google.interactionsContentBlock", Type: reflect.TypeFor[interactionsContentBlock](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form", "Annotations": "decoder rebuilds annotation structs with their unexported presence state", "Summary": "decoder rebuilds nested blocks with their unexported presence state"}, Alternatives: map[string]string{"Summary": "nested blocks are written without their json:\"-\" Raw maps; the other markers appear"}, NotSerialized: map[string]string{"Raw": "json:\"-\": raw wire map kept for pass-through"}},
		{Key: "pkg/providers/google.interactionsUsage", Type: reflect.TypeFor[interactionsUsage](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
	})
}

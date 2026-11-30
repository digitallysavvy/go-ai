package huggingface

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providers/huggingface", []jsonrt.Case{
		{Key: "pkg/providers/huggingface.hfContentPart", Type: reflect.TypeFor[hfContentPart](), Normalised: map[string]string{"ImageURL": "written only for the shape the discriminator selects; the other shapes do not carry it", "Text": "written only for the shape the discriminator selects; the other shapes do not carry it"}, Discriminators: map[string][]string{"Type": {"input_image", "text"}}},
		{Key: "pkg/providers/huggingface.hfUsage", Type: reflect.TypeFor[hfUsage](), Normalised: map[string]string{"(unexported state)": "unexported presence / raw-capture state is rebuilt by the decoder and is not part of the wire form"}},
	})
}

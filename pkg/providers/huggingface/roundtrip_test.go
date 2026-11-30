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
		{Key: "pkg/providers/huggingface.hfContentPart", Type: reflect.TypeFor[hfContentPart]()},
		{Key: "pkg/providers/huggingface.hfUsage", Type: reflect.TypeFor[hfUsage]()},
	})
}

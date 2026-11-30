package providerutils

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/providerutils", []jsonrt.Case{
		{Key: "pkg/providerutils.OrderedMap", Type: reflect.TypeFor[OrderedMap](), NotSerialized: map[string]string{"Keys": "the key list orders the members; its strings are the member names"}, OneWay: "marshal-only (sig M): the keys are written in insertion order from unexported state, which the default decoder does not rebuild"},
	})
}

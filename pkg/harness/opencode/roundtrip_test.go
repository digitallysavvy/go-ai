package opencode

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/opencode", []jsonrt.Case{
		{Key: "pkg/harness/opencode.StartMessage", Type: reflect.TypeFor[StartMessage](), NotSerialized: map[string]string{"Prompt": "legacy string view: the wire prompt is written from PromptContent when it is set"}, Alternatives: map[string]string{"PromptContent": "PromptContent writes Parts when set, else Text (one representation wins); json:\"-\" tag on the field, emitted through the start frame prompt member"}, OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
	})
}

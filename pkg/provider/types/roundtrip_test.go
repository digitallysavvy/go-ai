package types

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/provider/types", []jsonrt.Case{
		{Key: "pkg/provider/types.GeneratedFileContent", Type: reflect.TypeFor[GeneratedFileContent]()},
		{Key: "pkg/provider/types.ReasoningFileContent", Type: reflect.TypeFor[ReasoningFileContent]()},
		{Key: "pkg/provider/types.SourceContent", Type: reflect.TypeFor[SourceContent]()},
		{Key: "pkg/provider/types.SpeechResult", Type: reflect.TypeFor[SpeechResult]()},
		{Key: "pkg/provider/types.ToolCallContent", Type: reflect.TypeFor[ToolCallContent](), OneWay: "marshal-only: input is emitted as parsed JSON, no UnmarshalJSON (sig M)"},
		{Key: "pkg/provider/types.ToolResultContent", Type: reflect.TypeFor[ToolResultContent]()},
	})
}

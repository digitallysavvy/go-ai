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
		{Key: "pkg/provider/types.GeneratedFileContent", Type: reflect.TypeFor[GeneratedFileContent](), Discriminators: map[string][]string{"Type": {"data", "url", "reference", "text"}}, Normalised: map[string]string{"Data": "Data (bytes) and FileData are two Go views of one data member; decode fills FileData only", "FileData": "decoder sets FileData.Type from the member present"}, NotSerialized: map[string]string{"URL": "legacy view of FileData: not written when FileData is set"}, Alternatives: map[string]string{"FileData": "FileData writes only the member its Type selects"}},
		{Key: "pkg/provider/types.ReasoningFileContent", Type: reflect.TypeFor[ReasoningFileContent](), Discriminators: map[string][]string{"Type": {"data", "url", "reference", "text"}}, Normalised: map[string]string{"Data": "Data (bytes) and FileData are two Go views of one data member; decode fills FileData and re-encodes Data", "FileData": "decoder sets FileData.Type from the member present"}, Alternatives: map[string]string{"FileData": "FileData writes only the member its Type selects"}},
		{Key: "pkg/provider/types.SourceContent", Type: reflect.TypeFor[SourceContent]()},
		{Key: "pkg/provider/types.SpeechResult", Type: reflect.TypeFor[SpeechResult](), Fix: fixSpeechRequest, Normalised: map[string]string{"Warnings": "nil slice (zero value) decodes as an empty slice"}},
		{Key: "pkg/provider/types.ToolCallContent", Type: reflect.TypeFor[ToolCallContent](), NotSerialized: map[string]string{"Input": "Arguments is emitted as input when set; Input only when Arguments is nil"}, OneWay: "marshal-only: input is emitted as parsed JSON, no UnmarshalJSON (sig M)"},
		{Key: "pkg/provider/types.ToolResultContent", Type: reflect.TypeFor[ToolResultContent](), Discriminators: map[string][]string{"Type": {"text", "json"}}, Normalised: map[string]string{"Output": "Output.Value is interface{}: JSON decode returns float64 / generic maps where the filled value held ints"}},
	})
}

// fixSpeechRequest drops the request messages: Message.Content is a slice of
// the ContentPart interface and types.Message has no decoder, so a value with
// messages cannot be read back at all (CR-2 in cr-th-L2.md, low: a speech
// request carries no messages). The rest of the request is kept.
func fixSpeechRequest(v any) {
	if r := v.(*SpeechResult); r.Request != nil {
		r.Request.Messages = nil
	}
}

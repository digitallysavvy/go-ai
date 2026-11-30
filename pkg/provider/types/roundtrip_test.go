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
		{Key: "pkg/provider/types.CustomContent", Type: reflect.TypeFor[CustomContent]()},
		{Key: "pkg/provider/types.CustomContentBlock", Type: reflect.TypeFor[CustomContentBlock]()},
		{Key: "pkg/provider/types.EmbeddingUsage", Type: reflect.TypeFor[EmbeddingUsage](), Normalised: map[string]string{"Reported": "the flag marks a decoded usage as reported by the provider"}},
		{Key: "pkg/provider/types.FileContent", Type: reflect.TypeFor[FileContent](), OneWay: "OPEN(L2): the filler builds an invalid legacy / tagged mix (Data, URL, Reference, Text, FileData and MediaType / MimeType all set) and the decoder rejects it; needs a Make per representation (cr-th-L2.md, open list)", Alternatives: map[string]string{"FileData": "tagged and legacy spellings of one file: one wins"}},
		{Key: "pkg/provider/types.FileContentBlock", Type: reflect.TypeFor[FileContentBlock](), OneWay: "OPEN(L2): the filler builds an invalid legacy / tagged mix (Data, URL, Reference, Text, FileData and MediaType / MimeType all set) and the decoder rejects it; needs a Make per representation (cr-th-L2.md, open list)", Alternatives: map[string]string{"FileData": "tagged and legacy spellings of one file: one wins"}, NotSerialized: map[string]string{"URL": "legacy spelling: the part is written as the tagged data member", "Reference": "legacy spelling: tagged data member", "Text": "legacy spelling: tagged data member"}},
		{Key: "pkg/provider/types.FileData", Type: reflect.TypeFor[FileData](), OneWay: "marshal-only (sig M): DataString (json:\"-\") and Data both feed the data member, which reads back as Data bytes", NotSerialized: map[string]string{"MediaType": "the union writer emits only the members of the selected Type; the media type travels on the enclosing part"}, Discriminators: map[string][]string{"Type": {"data", "url", "reference", "text"}}},
		{Key: "pkg/provider/types.ImageContent", Type: reflect.TypeFor[ImageContent]()},
		{Key: "pkg/provider/types.ImageContentBlock", Type: reflect.TypeFor[ImageContentBlock](), OneWay: "OPEN(L2): written as a tagged file part (type file, data object) which the default decoder reads into the []byte Data field and rejects; needs a Make plus a decoder-shaped WireIn (cr-th-L2.md, open list)"},
		{Key: "pkg/provider/types.RawToolResultContentBlock", Type: reflect.TypeFor[RawToolResultContentBlock](), Normalised: map[string]string{"Fields": "the raw members are re-read as compact JSON bytes"}},
		{Key: "pkg/provider/types.ReasoningContent", Type: reflect.TypeFor[ReasoningContent]()},
		{Key: "pkg/provider/types.TextContent", Type: reflect.TypeFor[TextContent]()},
		{Key: "pkg/provider/types.TextContentBlock", Type: reflect.TypeFor[TextContentBlock]()},
		{Key: "pkg/provider/types.ToolApprovalRequestContent", Type: reflect.TypeFor[ToolApprovalRequestContent](), NotSerialized: map[string]string{"ToolCallID": "not written: the id travels inside toolCall (from ToolCall.ID)"}, Alternatives: map[string]string{"ToolCall": "ToolCall markers appear only through the toolCall object"}, Normalised: map[string]string{"InputSchemaInputSet": "presence flag set by the decoder", "ReasonSet": "presence flag set by the decoder", "ToolCall": "written as ToolCallContent (input, toolCallId) and re-read into ToolCall", "ToolCallID": "set from toolCall.toolCallId by the decoder"}},
		{Key: "pkg/provider/types.ToolApprovalResponseContent", Type: reflect.TypeFor[ToolApprovalResponseContent](), Normalised: map[string]string{"ReasonSet": "presence flag (json:\"-\"): redundant for a non-empty Reason, set by the decoder only for an empty one", "ProviderExecutedSet": "presence flag (json:\"-\"): redundant for ProviderExecuted=true, set by the decoder only for an explicit false"}, NotSerialized: map[string]string{"ToolCallID": "not written: the id travels inside toolCall (from ToolCall.ID)"}, Alternatives: map[string]string{"ToolCall": "written as ToolCallContent: some markers appear"}},
		{Key: "pkg/provider/types.ToolErrorContent", Type: reflect.TypeFor[ToolErrorContent]()},
		{Key: "pkg/provider/types.ToolResultOutput", Type: reflect.TypeFor[ToolResultOutput](), OneWay: "OPEN(L2): Content is a slice of the ToolResultContentBlock interface, which the filler leaves nil; needs a Make per output type (cr-th-L2.md, open list)"},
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

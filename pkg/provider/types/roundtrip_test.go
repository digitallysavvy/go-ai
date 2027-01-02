package types

import (
	"encoding/json"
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
		{Key: "pkg/provider/types.ToolCallContent", Type: reflect.TypeFor[ToolCallContent](), NotSerialized: map[string]string{"Input": "Arguments is emitted as input when set; Input only when Arguments is nil"}},
		{Key: "pkg/provider/types.ToolResultContent", Type: reflect.TypeFor[ToolResultContent](), Discriminators: map[string][]string{"Type": {"text", "json"}}, Normalised: map[string]string{"Output": "Output.Value is interface{}: JSON decode returns float64 / generic maps where the filled value held ints"}},
		{Key: "pkg/provider/types.CustomContent", Type: reflect.TypeFor[CustomContent]()},
		{Key: "pkg/provider/types.CustomContentBlock", Type: reflect.TypeFor[CustomContentBlock]()},
		{Key: "pkg/provider/types.EmbeddingUsage", Type: reflect.TypeFor[EmbeddingUsage](), Normalised: map[string]string{"Reported": "the flag marks a decoded usage as reported by the provider"}},
		{Key: "pkg/provider/types.FileContent", Type: reflect.TypeFor[FileContent](), Fix: fixFileDataIn, Discriminators: fileDataDisc, Alternatives: map[string]string{"FileData": "FileData writes only the member its Type selects"}, Normalised: map[string]string{"Data": "legacy view of FileData (ruling 54, TS FilePart shape): the data member is read into FileData", "MediaType": "mimeType is folded into mediaType on write (TS FilePart has only mediaType)"}, NotSerialized: map[string]string{"MimeType": "folded into mediaType (TS FilePart shape)", "URL": "legacy spelling: written as the data member only when FileData is unset", "Reference": "legacy spelling: written as the data member only when FileData is unset", "Text": "legacy spelling: written as the data member only when FileData is unset"}},
		{Key: "pkg/provider/types.FileContentBlock", Type: reflect.TypeFor[FileContentBlock](), Fix: fixFileDataIn, Discriminators: fileDataDisc, Alternatives: map[string]string{"FileData": "FileData writes only the member its Type selects"}, NotSerialized: map[string]string{"Data": "legacy view of FileData: the tagged data member is written", "URL": "legacy spelling: the part is written as the tagged data member", "Reference": "legacy spelling: tagged data member", "Text": "legacy spelling: tagged data member"}},
		{Key: "pkg/provider/types.Message", Type: reflect.TypeFor[Message](), Make: func() any { return r111rtfixMessage() }, Normalised: map[string]string{"Content": "tool-call input objects read back as Arguments; presence flags and file data views are rebuilt by the part decoders"}, Alternatives: map[string]string{"Content": "markers put on the discriminator-like members (FileData.Type, tool output Type) make a part write a different shape than the one built; every part kind is written and read in TestR111rtfixMessageRoundTripAllParts"}},
		{Key: "pkg/provider/types.FileData", Type: reflect.TypeFor[FileData](), Fix: func(v any) { keepFileDataMembers(v.(*FileData)) }, NotSerialized: map[string]string{"MediaType": "the union writer emits only the members of the selected Type; the media type travels on the enclosing part"}, Discriminators: fileDataDisc},
		{Key: "pkg/provider/types.ImageContent", Type: reflect.TypeFor[ImageContent]()},
		{Key: "pkg/provider/types.ImageContentBlock", Type: reflect.TypeFor[ImageContentBlock](), Normalised: map[string]string{"Data": "a nil Data is written as an empty data string and read back as an empty slice"}},
		{Key: "pkg/provider/types.RawToolResultContentBlock", Type: reflect.TypeFor[RawToolResultContentBlock](), Normalised: map[string]string{"Fields": "the raw members are re-read as compact JSON bytes"}},
		{Key: "pkg/provider/types.ReasoningContent", Type: reflect.TypeFor[ReasoningContent]()},
		{Key: "pkg/provider/types.TextContent", Type: reflect.TypeFor[TextContent]()},
		{Key: "pkg/provider/types.TextContentBlock", Type: reflect.TypeFor[TextContentBlock]()},
		{Key: "pkg/provider/types.ToolApprovalRequestContent", Type: reflect.TypeFor[ToolApprovalRequestContent](), NotSerialized: map[string]string{"ToolCallID": "not written: the id travels inside toolCall (from ToolCall.ID)"}, Alternatives: map[string]string{"ToolCall": "ToolCall markers appear only through the toolCall object"}, Normalised: map[string]string{"InputSchemaInputSet": "presence flag set by the decoder", "ReasonSet": "presence flag set by the decoder", "ToolCall": "written as ToolCallContent (input, toolCallId) and re-read into ToolCall", "ToolCallID": "set from toolCall.toolCallId by the decoder"}},
		{Key: "pkg/provider/types.ToolApprovalResponseContent", Type: reflect.TypeFor[ToolApprovalResponseContent](), Normalised: map[string]string{"ReasonSet": "presence flag (json:\"-\"): redundant for a non-empty Reason, set by the decoder only for an empty one", "ProviderExecutedSet": "presence flag (json:\"-\"): redundant for ProviderExecuted=true, set by the decoder only for an explicit false"}, NotSerialized: map[string]string{"ToolCallID": "not written: the id travels inside toolCall (from ToolCall.ID)"}, Alternatives: map[string]string{"ToolCall": "written as ToolCallContent: some markers appear"}},
		{Key: "pkg/provider/types.ToolErrorContent", Type: reflect.TypeFor[ToolErrorContent]()},
		{Key: "pkg/provider/types.ToolResultOutput", Type: reflect.TypeFor[ToolResultOutput](), Fix: fixToolResultOutput, Alternatives: map[string]string{"Content": "the blocks write only the members of their wire shape: the legacy duplicate spellings (Data, URL, Reference, Text) and FileData.MediaType / OriginalURL are not written"}, Discriminators: map[string][]string{"Type": {"content", "text", "json", "error-text", "error-json", "execution-denied"}}},
	})
}

// fixSpeechRequest drops the request messages: the filler leaves nil parts in
// the message content, which Marshal writes as null and no decoder accepts. A
// speech request carries no messages (the content kinds are covered by
// TestR111rtfixMessageRoundTripAllParts). The rest of the request is kept.
func fixSpeechRequest(v any) {
	if r := v.(*SpeechResult); r.Request != nil {
		r.Request.Messages = nil
	}
}

// fileDataDisc: every FileData.Type value; the marker runs use each.
var fileDataDisc = map[string][]string{"Type": {"data", "url", "reference", "text"}}

// keepFileDataMembers leaves in d only the members its Type writes: the filler
// sets them all, and an inconsistent union (DataString not base64, Data and
// DataString both set) is not a value the decoder reads back.
func keepFileDataMembers(d *FileData) {
	if d.Type == "" {
		d.Type = FileDataTypeData
	}
	t := d.Type
	if t != FileDataTypeData {
		d.Data, d.DataString = nil, ""
	} else {
		d.DataString = ""
		if d.Data == nil {
			d.Data = []byte("abc")
		}
	}
	if t != FileDataTypeURL {
		d.URL, d.OriginalURL = "", ""
	}
	if t != FileDataTypeReference {
		d.Reference = nil
	}
	if t != FileDataTypeText {
		d.Text = ""
	}
	d.MediaType = ""
}

func fixFileDataIn(v any) {
	switch x := v.(type) {
	case *FileContent:
		keepFileDataMembers(&x.FileData)
	case *FileContentBlock:
		keepFileDataMembers(&x.FileData)
		x.Data, x.URL, x.Reference, x.Text, x.MediaType = nil, "", "", "", "image/png"
		switch x.FileData.Type {
		case FileDataTypeData:
			x.Data = x.FileData.Data
		case FileDataTypeURL:
			x.URL = x.FileData.URL
		case FileDataTypeReference:
			x.FileData.Reference = ProviderReference{"openai": "file_1"}
			x.Reference = "file_1"
		case FileDataTypeText:
			x.Text = x.FileData.Text
		}
	}
}

// fixToolResultOutput builds the output a decoder returns: the first
// discriminator value is "content" (blocks of every kind, no Value), the other
// kinds carry a Value.
func fixToolResultOutput(v any) {
	o := v.(*ToolResultOutput)
	o.ReasonSet = false
	if o.Type == ToolResultOutputContent {
		o.Value, o.Content = nil, outputBlocks()
		return
	}
	o.Content = nil
}

// outputBlocks holds one block of every kind a decoded content output can hold.
func outputBlocks() []ToolResultContentBlock {
	var out []ToolResultContentBlock
	out = append(out, TextContentBlock{Text: "t", ProviderOptions: map[string]interface{}{"o": "x"}})
	for _, ty := range []FileDataType{FileDataTypeData, FileDataTypeURL, FileDataTypeReference, FileDataTypeText} {
		b := FileContentBlock{FileData: FileData{Type: ty}, Filename: "f.bin", ProviderOptions: map[string]interface{}{"o": "y"}}
		fixFileDataIn(&b)
		out = append(out, b)
	}
	out = append(out, CustomContentBlock{ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"k": "v"}}})
	out = append(out, RawToolResultContentBlock{Type: "x-unknown", Fields: map[string]json.RawMessage{"type": json.RawMessage(`"x-unknown"`), "n": json.RawMessage(`1`)}})
	return out
}

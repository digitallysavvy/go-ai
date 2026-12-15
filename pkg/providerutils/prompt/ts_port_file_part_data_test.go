package prompt

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convertToLanguageModelV4FilePart (file-part-data.ts) is Go
// NormalizeFileContent: a legacy FileContent field (Data bytes, URL string) is
// the TS "bare shape", and a FileContent.FileData value is the TS tagged shape.
// Go idiom for every case here: TS `mediaType: undefined` is the empty string,
// a TS Uint8Array / ArrayBuffer is a []byte, and the TS result `{ data,
// mediaType }` is FileContent.FileData plus FileContent.MediaType. A TS base64
// string that a data URL carries is decoded into bytes by Go (NormalizeFileData
// ParseDataURL), so those assertions compare decoded bytes ("hello") where TS
// compares the base64 text ("aGVsbG8=").

func tsPortNormalizeFile(t *testing.T, in types.FileContent) types.FileContent {
	t.Helper()
	got, err := NormalizeFileContent(in)
	if err != nil {
		t.Fatalf("NormalizeFileContent(%+v) error = %v", in, err)
	}
	return got
}

func tsPortWantFileData(t *testing.T, got types.FileContent, want types.FileData) {
	t.Helper()
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
	if got.MediaType != "" {
		t.Fatalf("MediaType = %q, want unset (TS mediaType: undefined)", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > wraps a Uint8Array as { type: "data", data }
func TestTSPortFilePartDataLegacyWrapsUint8Array(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{Data: []byte{1, 2, 3}})
	tsPortWantFileData(t, got, types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}})
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > wraps an ArrayBuffer (converted to Uint8Array) as { type: "data", data }
func TestTSPortFilePartDataLegacyWrapsArrayBuffer(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{Data: []byte{4, 5, 6}})
	if got.FileData.Type != types.FileDataTypeData {
		t.Fatalf("FileData.Type = %q, want data", got.FileData.Type)
	}
	if !bytes.Equal(got.FileData.Data, []byte{4, 5, 6}) {
		t.Fatalf("FileData.Data = %v, want [4 5 6]", got.FileData.Data)
	}
	if got.MediaType != "" {
		t.Fatalf("MediaType = %q, want unset", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > extracts base64 and media type from a data URL into { type: "data", data }
func TestTSPortFilePartDataLegacyExtractsDataURL(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{URL: "data:text/plain;base64,aGVsbG8="})
	if got.FileData.Type != types.FileDataTypeData || !bytes.Equal(got.FileData.Data, []byte("hello")) {
		t.Fatalf("FileData = %#v, want data \"hello\" (base64 aGVsbG8=)", got.FileData)
	}
	if got.MediaType != "text/plain" {
		t.Fatalf("MediaType = %q, want text/plain", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > wraps a provider reference as { type: "reference", reference }
func TestTSPortFilePartDataLegacyWrapsProviderReference(t *testing.T) {
	ref := types.ProviderReference{"openai": "file-123", "anthropic": "file-abc"}
	got := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}})
	tsPortWantFileData(t, got, types.FileData{Type: types.FileDataTypeReference, Reference: ref})
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "data", data: Uint8Array }
func TestTSPortFilePartDataTaggedUnwrapsUint8Array(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "data", data: ArrayBuffer }
func TestTSPortFilePartDataTaggedUnwrapsArrayBuffer(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{4, 5, 6}}})
	if got.FileData.Type != types.FileDataTypeData || !bytes.Equal(got.FileData.Data, []byte{4, 5, 6}) {
		t.Fatalf("FileData = %#v, want data [4 5 6]", got.FileData)
	}
	if got.MediaType != "" {
		t.Fatalf("MediaType = %q, want unset", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "data", data: base64 string } that is not a URL
func TestTSPortFilePartDataTaggedUnwrapsBase64String(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeData, DataString: "aGVsbG8="}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > rejects { type: "data", data: data URL string } — data URLs are not inline data
func TestTSPortFilePartDataTaggedRejectsDataURLString(t *testing.T) {
	_, err := NormalizeFileContent(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "data:text/plain;base64,aGVsbG8="}})
	if err == nil || !strings.Contains(err.Error(), "Data URLs are not valid inline data") {
		t.Fatalf("error = %v, want /Data URLs are not valid inline data/", err)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "url", url } with data URL into base64 + mediaType
func TestTSPortFilePartDataTaggedURLWithDataURLBecomesDataAndMediaType(t *testing.T) {
	const dataURL = "data:text/plain;base64,aGVsbG8="
	got := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: dataURL, OriginalURL: dataURL}})
	if got.FileData.Type != types.FileDataTypeData || !bytes.Equal(got.FileData.Data, []byte("hello")) {
		t.Fatalf("FileData = %#v, want data \"hello\" (base64 aGVsbG8=)", got.FileData)
	}
	if got.MediaType != "text/plain" {
		t.Fatalf("MediaType = %q, want text/plain", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > passes through { type: "reference", reference }
func TestTSPortFilePartDataTaggedPassesThroughReference(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"openai": "file-123", "anthropic": "file-abc"}}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > passes through { type: "text", text }
func TestTSPortFilePartDataTaggedPassesThroughText(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeText, Text: "hello"}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy and tagged produce the same output > { type: "data", data: bytes } equals bare bytes
func TestTSPortFilePartDataTaggedDataEqualsBareBytes(t *testing.T) {
	tagged := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{7, 8, 9}}})
	bare := tsPortNormalizeFile(t, types.FileContent{Data: []byte{7, 8, 9}})
	if !reflect.DeepEqual(tagged.FileData, bare.FileData) || tagged.MediaType != bare.MediaType {
		t.Fatalf("tagged = %#v (%q), bare = %#v (%q); want equal", tagged.FileData, tagged.MediaType, bare.FileData, bare.MediaType)
	}
	if !bytes.Equal(tagged.FileData.Data, []byte{7, 8, 9}) {
		t.Fatalf("FileData.Data = %v, want [7 8 9]", tagged.FileData.Data)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy and tagged produce the same output > { type: "url", url } equals bare URL
func TestTSPortFilePartDataTaggedURLEqualsBareURL(t *testing.T) {
	const raw = "https://example.com/file.pdf"
	tagged := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: raw}})
	bare := tsPortNormalizeFile(t, types.FileContent{URL: raw})
	if !reflect.DeepEqual(tagged.FileData, bare.FileData) || tagged.MediaType != bare.MediaType {
		t.Fatalf("tagged = %#v (%q), bare = %#v (%q); want equal", tagged.FileData, tagged.MediaType, bare.FileData, bare.MediaType)
	}
}

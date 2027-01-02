package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexSmallURLFilePartMediaType(t *testing.T) {
	const pdf = "https://example.com/file.pdf"
	const opaque = "gs://my-bucket/folder/My File.pdf"
	const parsedOpaque = "gs://my-bucket/folder/My%20File.pdf"
	parsed := types.FileData{Type: types.FileDataTypeURL, URL: pdf}
	parsedWithOriginal := types.FileData{Type: types.FileDataTypeURL, URL: parsedOpaque, OriginalURL: opaque}
	for _, tc := range []struct {
		name string
		in   types.FileContent
		want types.FileData
	}{
		// Second port of the TS case packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > converts a URL string into { type: "url", url }
		// (its directive is on TestPinURLMediaTypeLegacyURLString, ts_port_url_media_type_pin_test.go).
		{"LegacyURLString", types.FileContent{URL: pdf}, parsed},
		// Second port of the TS case packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > preserves the original string when URL parsing changes a non-HTTP URI
		// (its directive is on TestPinURLMediaTypeLegacyKeepsOriginalNonHTTPURI, ts_port_url_media_type_pin_test.go).
		{"LegacyOpaqueURI", types.FileContent{URL: opaque}, parsedWithOriginal},
		// Second port of the TS case packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > passes through a URL instance as { type: "url", url }
		// (its directive is on TestPinURLMediaTypeLegacyURLInstance, ts_port_url_media_type_pin_test.go).
		{"LegacyURLInstance", types.FileContent{FileData: parsed}, parsed},
		// Second port of the TS case packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "url", url } into { type: "url", url }
		// (its directive is on TestPinURLMediaTypeTaggedURL, ts_port_url_media_type_pin_test.go).
		{"TaggedURL", types.FileContent{FileData: parsed}, parsed},
		// Second port of the TS case packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > preserves the original opaque URI in a tagged URL
		// (its directive is on TestPinURLMediaTypeTaggedOpaqueURI, ts_port_url_media_type_pin_test.go).
		{"TaggedOpaqueURI", types.FileContent{FileData: parsedWithOriginal}, parsedWithOriginal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tsPortWantFileData(t, tsPortNormalizeFile(t, tc.in), tc.want)
		})
	}
}

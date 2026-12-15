//go:build tsportred

package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Red under tag tsportred: Go NormalizeFileData fills FileData.MediaType from the
// URL extension (fileutil.InferMediaTypeFromURL, "application/octet-stream"
// fallback) where TS convertToLanguageModelV4FilePart leaves mediaType
// undefined (TS later throws "Media type is missing for file part" unless the
// part declares one). Reported, not fixed.

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > converts a URL string into { type: "url", url }
func TestTSPortFilePartDataLegacyConvertsURLString(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{URL: "https://example.com/file.pdf"})
	if got.FileData.Type != types.FileDataTypeURL {
		t.Fatalf("FileData.Type = %q, want url", got.FileData.Type)
	}
	if got.FileData.URL != "https://example.com/file.pdf" {
		t.Fatalf("FileData.URL = %q, want https://example.com/file.pdf", got.FileData.URL)
	}
	if got.MediaType != "" {
		t.Fatalf("MediaType = %q, want unset (TS mediaType: undefined)", got.MediaType)
	}
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > preserves the original string when URL parsing changes a non-HTTP URI
func TestTSPortFilePartDataLegacyKeepsOriginalNonHTTPURI(t *testing.T) {
	got := tsPortNormalizeFile(t, types.FileContent{URL: "gs://my-bucket/folder/My File.pdf"})
	// new URL('gs://my-bucket/folder/My File.pdf') serializes the space as %20.
	tsPortWantFileData(t, got, types.FileData{
		Type:        types.FileDataTypeURL,
		URL:         "gs://my-bucket/folder/My%20File.pdf",
		OriginalURL: "gs://my-bucket/folder/My File.pdf",
	})
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > legacy bare shapes > passes through a URL instance as { type: "url", url }
func TestTSPortFilePartDataLegacyPassesThroughURLInstance(t *testing.T) {
	// A TS URL instance is a Go tagged url value (the legacy URL field is the string form).
	got := tsPortNormalizeFile(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"}})
	tsPortWantFileData(t, got, types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"})
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "url", url } into { type: "url", url }
func TestTSPortFilePartDataTaggedUnwrapsURL(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

// TS: packages/ai/src/prompt/file-part-data.test.ts :: convertToLanguageModelV4FilePart > tagged shapes > preserves the original opaque URI in a tagged URL
func TestTSPortFilePartDataTaggedPreservesOriginalOpaqueURI(t *testing.T) {
	in := types.FileData{
		Type:        types.FileDataTypeURL,
		URL:         "gs://my-bucket/folder/My%20File.pdf", // new URL(originalUrl).toString()
		OriginalURL: "gs://my-bucket/folder/My File.pdf",
	}
	tsPortWantFileData(t, tsPortNormalizeFile(t, types.FileContent{FileData: in}), in)
}

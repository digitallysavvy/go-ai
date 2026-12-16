package prompt

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Documented Go difference (coordinator ruling, FPD-1): for a url file part
// without a declared media type, NormalizeFileData infers the media type from
// the URL path extension (fileutil.InferMediaTypeFromURL), and falls back to
// application/octet-stream for every other URL. TS convertToLanguageModelV4FilePart
// leaves mediaType undefined for a URL and a later step throws "Media type is
// missing for file part". The tests in this file pin Go's exact result for the
// TS inputs of the five affected cases and for the complete inference table.

const pinOctet = "application/octet-stream"

func pinURLMediaType(t *testing.T, in types.FileContent) types.FileContent {
	t.Helper()
	return tsPortNormalizeFile(t, in)
}

// Pins the Go difference for file-part-data.test.ts convertToLanguageModelV4FilePart > legacy bare shapes > converts a URL string into { type: "url", url } (TS mediaType undefined, Go application/pdf).
func TestPinURLMediaTypeLegacyURLString(t *testing.T) {
	got := pinURLMediaType(t, types.FileContent{URL: "https://example.com/file.pdf"})
	want := types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf", MediaType: "application/pdf"}
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
}

// Pins the Go difference for file-part-data.test.ts convertToLanguageModelV4FilePart > legacy bare shapes > preserves the original string when URL parsing changes a non-HTTP URI.
func TestPinURLMediaTypeLegacyKeepsOriginalNonHTTPURI(t *testing.T) {
	got := pinURLMediaType(t, types.FileContent{URL: "gs://my-bucket/folder/My File.pdf"})
	want := types.FileData{
		Type:        types.FileDataTypeURL,
		URL:         "gs://my-bucket/folder/My%20File.pdf",
		OriginalURL: "gs://my-bucket/folder/My File.pdf",
		MediaType:   "application/pdf",
	}
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
}

// Pins the Go difference for file-part-data.test.ts convertToLanguageModelV4FilePart > legacy bare shapes > passes through a URL instance as { type: "url", url }.
func TestPinURLMediaTypeLegacyURLInstance(t *testing.T) {
	got := pinURLMediaType(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"}})
	want := types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf", MediaType: "application/pdf"}
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
}

// Pins the Go difference for file-part-data.test.ts convertToLanguageModelV4FilePart > tagged shapes > unwraps { type: "url", url } into { type: "url", url }.
func TestPinURLMediaTypeTaggedURL(t *testing.T) {
	in := types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"}
	got := pinURLMediaType(t, types.FileContent{FileData: in})
	want := in
	want.MediaType = "application/pdf"
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
}

// Pins the Go difference for file-part-data.test.ts convertToLanguageModelV4FilePart > tagged shapes > preserves the original opaque URI in a tagged URL.
func TestPinURLMediaTypeTaggedOpaqueURI(t *testing.T) {
	in := types.FileData{
		Type:        types.FileDataTypeURL,
		URL:         "gs://my-bucket/folder/My%20File.pdf",
		OriginalURL: "gs://my-bucket/folder/My File.pdf",
	}
	got := pinURLMediaType(t, types.FileContent{FileData: in})
	want := in
	want.MediaType = "application/pdf"
	if !reflect.DeepEqual(got.FileData, want) {
		t.Fatalf("FileData = %#v, want %#v", got.FileData, want)
	}
}

// A declared media type is never replaced by the inference (TS keeps the
// declared one too).
func TestPinURLMediaTypeDeclaredWins(t *testing.T) {
	got := pinURLMediaType(t, types.FileContent{
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.pdf"},
		MediaType: "image/png",
	})
	if got.FileData.MediaType != "image/png" {
		t.Fatalf("FileData.MediaType = %q, want image/png", got.FileData.MediaType)
	}
}

// The complete extension to media type table Go infers from the URL path. Every
// other extension, and a URL with no extension, yields application/octet-stream.
var pinInferenceTable = map[string]string{
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif",
	"webp": "image/webp", "svg": "image/svg+xml", "avif": "image/avif", "heic": "image/heic",
	"bmp": "image/bmp", "tiff": "image/tiff", "tif": "image/tiff", "pdf": "application/pdf",
	"mp4": "video/mp4", "webm": "video/webm", "mp3": "audio/mpeg", "wav": "audio/wav",
	"ogg": "audio/ogg",
}

func pinInferred(t *testing.T, rawURL string) string {
	t.Helper()
	return pinURLMediaType(t, types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: rawURL}}).FileData.MediaType
}

func TestPinURLMediaTypeInferenceTable(t *testing.T) {
	for ext, want := range pinInferenceTable {
		if got := pinInferred(t, "https://example.com/dir/file."+ext); got != want {
			t.Errorf("extension %q: got %q, want %q", ext, got, want)
		}
	}
	// Exhaustive: every lowercase alphanumeric extension of 1 to 4 characters
	// that is not in the table yields the octet-stream fallback.
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	var walk func(prefix string, left int)
	count := 0
	walk = func(prefix string, left int) {
		if prefix != "" {
			if _, inTable := pinInferenceTable[prefix]; !inTable {
				count++
				if got := pinInferred(t, "https://example.com/f."+prefix); got != pinOctet {
					t.Errorf("extension %q: got %q, want %q", prefix, got, pinOctet)
				}
			}
		}
		if left == 0 {
			return
		}
		for i := 0; i < len(alphabet); i++ {
			walk(prefix+string(alphabet[i]), left-1)
		}
	}
	walk("", 4)
	for _, ext := range []string{"html", "json", "txt", "csv", "docx", "xlsx", "pptx", "markdown", "mpeg", "flac", "opus", "m4a", "aac", "mov", "avi", "mkv", "jfif", "jpe", "svgz", "heif", "apng", "ico", "mpga", "wave"} {
		if _, inTable := pinInferenceTable[ext]; inTable {
			continue
		}
		if got := pinInferred(t, "https://example.com/f."+ext); got != pinOctet {
			t.Errorf("extension %q: got %q, want %q", ext, got, pinOctet)
		}
	}
	if count < 1000 {
		t.Fatalf("exhaustive walk only covered %d extensions", count)
	}
}

// Edge URLs: the extension is read from the URL path only, case-insensitively,
// from the last dot of the path.
func TestPinURLMediaTypeEdgeURLs(t *testing.T) {
	for _, tc := range []struct {
		name, url, want string
	}{
		{"query only disguise", "https://example.com/download?x=.pdf", pinOctet},
		{"query with real ext", "https://example.com/file.pdf?x=1", "application/pdf"},
		{"query other ext", "https://example.com/file.pdf?x=.png", "application/pdf"},
		{"fragment", "https://example.com/file.pdf#frag", "application/pdf"},
		{"fragment disguise", "https://example.com/file#.pdf", pinOctet},
		{"uppercase", "https://example.com/FILE.PDF", "application/pdf"},
		{"mixed case", "https://example.com/photo.JpEg", "image/jpeg"},
		{"double ext last wins pdf", "https://example.com/archive.tar.pdf", "application/pdf"},
		{"double ext last wins other", "https://example.com/file.pdf.exe", pinOctet},
		{"trailing slash", "https://example.com/dir.pdf/", pinOctet},
		{"dot in directory", "https://example.com/dir.pdf/file", pinOctet},
		{"trailing dot", "https://example.com/file.", pinOctet},
		{"no extension", "https://example.com/file", pinOctet},
		{"host only", "https://example.com", pinOctet},
		{"host looks like ext", "https://example.pdf", pinOctet},
		{"hidden file", "https://example.com/.pdf", "application/pdf"},
		{"encoded dot", "https://example.com/file%2Epdf", pinOctet},
		{"path parameter", "https://example.com/file.pdf;v=1", pinOctet},
		{"userinfo disguise", "https://user.pdf@example.com/file", pinOctet},
		{"non-http scheme", "gs://bucket/obj.png", "image/png"},
		{"ftp scheme", "ftp://example.com/clip.MP4", "video/mp4"},
		{"percent encoded space", "https://example.com/My%20File.wav", "audio/wav"},
		{"port", "https://example.com:8443/a.webm", "video/webm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pinInferred(t, tc.url); got != tc.want {
				t.Fatalf("%s: got %q, want %q", strconv.Quote(tc.url), got, tc.want)
			}
		})
	}
}

package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ImageFileToDataURI is TS convertImageModelFileToDataUri.
// provider.ImageFile.Data holds raw bytes, so TS "base64 string files" (which
// pass an already-encoded string through) have no Go shape; the byte cases
// below cover the data URI it builds.

// TS: packages/provider-utils/src/convert-image-model-file-to-data-uri.test.ts :: convertImageModelFileToDataUri() > URL files > should return the URL as-is for URL type files
func TestTSConvertImageModelFileToDataURIURLAsIs(t *testing.T) {
	got := ImageFileToDataURI(provider.ImageFile{Type: "url", URL: "https://example.com/image.png"})
	if got != "https://example.com/image.png" {
		t.Fatalf("got %q", got)
	}
}

// TS: packages/provider-utils/src/convert-image-model-file-to-data-uri.test.ts :: convertImageModelFileToDataUri() > URL files > should handle URLs with query parameters
func TestTSConvertImageModelFileToDataURIURLWithQuery(t *testing.T) {
	const u = "https://example.com/image.png?width=100&height=200"
	if got := ImageFileToDataURI(provider.ImageFile{Type: "url", URL: u}); got != u {
		t.Fatalf("got %q", got)
	}
}

// The three TS "Uint8Array files" cases, one row each (see the citations).
func TestTSConvertImageModelFileToDataURIBytes(t *testing.T) {
	hello := []byte{72, 101, 108, 108, 111}
	for _, tc := range []struct {
		name      string // TS title
		data      []byte
		mediaType string
		want      string
	}{
		// TS: packages/provider-utils/src/convert-image-model-file-to-data-uri.test.ts :: convertImageModelFileToDataUri() > Uint8Array files > should convert Uint8Array to base64 and return a data URI
		{"should convert Uint8Array to base64 and return a data URI", hello, "image/png", "data:image/png;base64,SGVsbG8="},
		// TS: packages/provider-utils/src/convert-image-model-file-to-data-uri.test.ts :: convertImageModelFileToDataUri() > Uint8Array files > should handle empty Uint8Array
		{"should handle empty Uint8Array", []byte{}, "image/png", "data:image/png;base64,"},
		// TS: packages/provider-utils/src/convert-image-model-file-to-data-uri.test.ts :: convertImageModelFileToDataUri() > Uint8Array files > should handle different media types with Uint8Array
		{"should handle different media types with Uint8Array", hello, "image/webp", "data:image/webp;base64,SGVsbG8="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ImageFileToDataURI(provider.ImageFile{Type: "file", MediaType: tc.mediaType, Data: tc.data}); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TS has no default media type and no other way to tell a URL: only Type "url"
// is a URL, every other file is a data URI built from the bytes and the media
// type exactly as given.
func TestImageFileToDataURIFollowsTSExactly(t *testing.T) {
	data := []byte{1}
	for _, tc := range []struct {
		name string
		file provider.ImageFile
		want string
	}{
		{"empty media type", provider.ImageFile{Type: "file", Data: data}, "data:;base64,AQ=="},
		{"empty type", provider.ImageFile{Data: data, MediaType: "image/png"}, "data:image/png;base64,AQ=="},
		{"file with a URL is its bytes", provider.ImageFile{Type: "file", URL: "https://x/y", Data: data, MediaType: "image/webp"}, "data:image/webp;base64,AQ=="},
		{"url with bytes is its URL", provider.ImageFile{Type: "url", URL: "https://x/y", Data: data, MediaType: "image/webp"}, "https://x/y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ImageFileToDataURI(tc.file); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

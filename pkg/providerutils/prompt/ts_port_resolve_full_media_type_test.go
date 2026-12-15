package prompt

import (
	"errors"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports packages/provider-utils/src/resolve-full-media-type.test.ts. The Go
// resolver takes the media type, the inline bytes and an inline flag instead
// of a file part (inline is TS data.type === 'data').

func TestTSPortResolveFullMediaType(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	pdfBytes := []byte{0x25, 0x50, 0x44, 0x46, 0x2d, 0x31, 0x2e, 0x34}
	cases := []struct {
		name      string
		mediaType string
		data      []byte
		inline    bool
		want      string
		wantErr   string
	}{
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > returns full media type as-is
		{"returns full media type as-is", "image/jpeg", pngBytes, true, "image/jpeg", ""},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > detects image subtype from inline bytes for top-level-only media type
		{"detects image subtype from inline bytes for top-level-only media type", "image", pngBytes, true, "image/png", ""},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > treats image/* wildcard as top-level and runs detection
		{"treats image/* wildcard as top-level and runs detection", "image/*", pngBytes, true, "image/png", ""},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > detects application subtype (PDF)
		{"detects application subtype (PDF)", "application", pdfBytes, true, "application/pdf", ""},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > throws the "not passed as inline bytes" message when URL source with top-level-only media type
		{"not passed as inline bytes for URL source with top-level-only media type", "image", nil, false, "", "not passed as inline bytes"},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > throws the "could not be auto-detected" message when bytes are present but unrecognised
		{"could not be auto-detected when bytes are present but unrecognised", "image", []byte{0x00, 0x01, 0x02}, true, "", "could not be auto-detected"},
		// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > throws the "could not be auto-detected" message when top-level segment is unsupported (e.g. text)
		{"could not be auto-detected when top-level segment is unsupported (text)", "text", []byte("hello"), true, "", "could not be auto-detected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveFullMediaType(tc.mediaType, tc.data, tc.inline)
			if tc.wantErr == "" {
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			var unsupported *providererrors.UnsupportedFunctionalityError
			if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v; want UnsupportedFunctionalityError containing %q", err, tc.wantErr)
			}
		})
	}
}

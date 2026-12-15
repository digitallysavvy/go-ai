//go:build tsportred

package googlevertex

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// FAILS (finding, LOW): TS rejects a URL editing input with no media type
// (the file is given the media type "image/*", which Vertex does not accept
// for a URL and which is "not passed as inline bytes"). Go infers the media
// type from the URL extension (deliberate earlier decision,
// TestR66IntegratorVertexImageURLMediaTypeFromPath) and sends fileData.
// TS: packages/google-vertex/src/google-vertex-image-model.test.ts :: GoogleVertexImageModel > doGenerate > should reject unsupported URL editing input and masks
func TestTSPortImageRejectsURLEditingInputRed(t *testing.T) {
	m, tr := tsiModel(t, "gemini-2.5-flash-image")
	_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Add a hat to this cat",
		Files:  []provider.ImageFile{{Type: "url", URL: "https://example.com/cat.png"}},
	})
	if err == nil || !strings.Contains(err.Error(), `media type "image/*"`) || !strings.Contains(err.Error(), "not passed as inline bytes") {
		t.Fatalf("err = %v, want a media type \"image/*\" ... not passed as inline bytes error", err)
	}
	if len(tr.reqs) != 0 {
		t.Fatalf("requests = %d, want none", len(tr.reqs))
	}
}

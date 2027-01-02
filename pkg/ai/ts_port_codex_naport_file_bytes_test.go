package ai

import (
	"bytes"
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"

	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func naportRequireHelloFile(t *testing.T, file types.GeneratedFile) {
	t.Helper()
	if got := file.Base64(); got != "SGVsbG8=" {
		t.Fatalf("Base64() = %q, want SGVsbG8=", got)
	}
	if got := file.Uint8Array(); !bytes.Equal(got, []byte{72, 101, 108, 108, 111}) {
		t.Fatalf("Uint8Array() = %v, want Hello bytes", got)
	}
}

// TS key: 60e158c876f7
// TS: packages/ai/src/generate-text/generated-file.test.ts :: DefaultGeneratedFile > handles base64 string data
func TestTSPortCodexNaportGeneratedFileBase64(t *testing.T) {
	model := &testutil.MockImageModel{
		DoGenerateFunc: func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) {
			return &types.ImageResult{
				Image:       []byte("SGVsbG8="),
				Base64Image: "SGVsbG8=",
				MimeType:    "text/plain",
			}, nil
		},
	}
	result, err := GenerateImage(t.Context(), GenerateImageOptions{Model: model, Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	naportRequireHelloFile(t, result.Image)
}

// TS key: e6656fe79325
// TS: packages/ai/src/generate-text/generated-file.test.ts :: DefaultGeneratedFile > handles standard Uint8Array data
func TestTSPortCodexNaportGeneratedFileBytes(t *testing.T) {
	file := types.GeneratedFile{Data: []byte{72, 101, 108, 108, 111}, MediaType: "text/plain"}
	naportRequireHelloFile(t, file)
}

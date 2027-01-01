//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should throw when ProviderV4 has no files() method
func TestTSPortCodexMedia2UploadFileREDUnsupportedProvider(t *testing.T) {
	_, err := UploadFile(t.Context(), UploadFileOptions{API: &testutil.MockProvider{}, Data: types.FileData{Type: "data", Data: []byte{1}}})
	if err == nil || err.Error() != "The provider does not support file uploads. Make sure it exposes a files() method." {
		t.Fatalf("error = %v, want original unsupported-provider message", err)
	}
}

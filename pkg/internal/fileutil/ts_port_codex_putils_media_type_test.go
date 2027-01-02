package fileutil

import (
	"testing"
)

// TS: packages/provider-utils/src/resolve-full-media-type.test.ts :: resolveFullMediaType > accepts base64 string data
func TestCodexPutilsResolveFullMediaTypeBase64(t *testing.T) {
	got, ok, err := DetectMediaTypeSignatureBase64("iVBORw0KGgo=", "image")
	if err != nil || !ok || got != "image/png" {
		t.Fatalf("got %q, %t, %v; want image/png", got, ok, err)
	}
}

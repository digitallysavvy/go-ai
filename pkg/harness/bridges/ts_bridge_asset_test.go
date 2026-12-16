package bridges

import (
	"bytes"
	"errors"
	"io/fs"
	"testing"
	"unicode/utf8"
)

// The TS createReadBridgeAsset reads UTF-8 assets named in a URL map from the
// package's dist directory. The Go SDK has no URL map: the same assets are
// embedded (go:embed) and read through Files / FS. These ports test that
// reading: every embedded asset is returned as the exact UTF-8 text, and a
// missing one fails with the filesystem error unchanged. Not made: the
// per-instance URL map and file:// URLs (no Go form).

// TS: packages/harness/src/utils/bridge-asset.test.ts :: createReadBridgeAsset > reads multiple UTF-8 assets using the configured URL map
func TestTSBridgeAssetReadsMultipleUTF8Assets(t *testing.T) {
	files, err := Files(ACP)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 {
		t.Fatalf("Files(acp) has %d assets, want several", len(files))
	}
	for name, data := range files {
		want, err := assets.ReadFile("acp/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, want) || !utf8.Valid(data) {
			t.Errorf("asset %s: bytes differ from the embedded file or are not UTF-8", name)
		}
	}
}

// TS: packages/harness/src/utils/bridge-asset.test.ts :: createReadBridgeAsset > propagates filesystem errors unchanged
func TestTSBridgeAssetPropagatesFilesystemErrorsUnchanged(t *testing.T) {
	_, err := Files(Adapter("missing"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Files(missing) = %v, want an error wrapping fs.ErrNotExist", err)
	}
	if _, err := assets.ReadFile("acp/missing.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadFile(missing) = %v, want fs.ErrNotExist", err)
	}
}

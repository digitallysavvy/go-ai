package providerutils

import (
	"bytes"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/provider-utils/src/convert-inline-file-data-to-uint8-array.test.ts :: convertInlineFileDataToUint8Array > converts ArrayBuffer data
func TestCodexPutilsInlineFileArrayBuffer(t *testing.T) {
	buffer := [3]byte{1, 2, 3}
	got, err := InlineFileBytes(types.FileData{Type: types.FileDataTypeData, Data: buffer[:]})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("got %v, %v; want [1 2 3]", got, err)
	}
}

// TS: packages/provider-utils/src/cross-realm-file-data.node.test.ts :: cross-realm file data > preserves the bounds of a foreign inline byte view
func TestCodexPutilsInlineFilePreservesViewBounds(t *testing.T) {
	buffer := []byte{0, 1, 2, 3, 4}
	got, err := InlineFileBytes(types.FileData{Type: types.FileDataTypeData, Data: buffer[1:4]})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("got %v, %v; want [1 2 3]", got, err)
	}
}

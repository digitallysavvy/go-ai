package providerutils

import (
	"bytes"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convertDataContentToUint8Array (data-content.ts) is Go InlineFileBytes for
// inline data (TS convertInlineFileDataToUint8Array shares the bytes / base64
// string decisions). A TS Uint8Array and ArrayBuffer are both a Go []byte.

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToUint8Array > returns Uint8Array as-is
func TestTSPortDataContentUint8ArrayReturnsBytesAsIs(t *testing.T) {
	in := []byte{1, 2, 3}
	got, err := InlineFileBytes(types.FileData{Type: types.FileDataTypeData, Data: in})
	if err != nil || len(got) != 3 || &got[0] != &in[0] {
		t.Fatalf("got %v, %v; want the same backing array", got, err)
	}
}

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToUint8Array > converts base64 string to Uint8Array
func TestTSPortDataContentUint8ArrayConvertsBase64String(t *testing.T) {
	got, err := InlineFileBytes(types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8="})
	if err != nil || !bytes.Equal(got, []byte{72, 101, 108, 108, 111}) {
		t.Fatalf("got %v, %v; want [72 101 108 108 111]", got, err)
	}
}

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToUint8Array > converts ArrayBuffer to Uint8Array
func TestTSPortDataContentUint8ArrayConvertsArrayBuffer(t *testing.T) {
	buffer := []byte{1, 2, 3} // TS ArrayBuffer: a []byte in Go
	got, err := InlineFileBytes(types.FileData{Type: types.FileDataTypeData, Data: buffer})
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("got %v, %v; want [1 2 3]", got, err)
	}
}

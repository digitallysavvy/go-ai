package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convertDataContentToBase64String (data-content.ts) has no exported Go
// function. Go makes the same decision where a provider needs inline data as a
// base64 string: anthropicFile.base64Data (TS convertToBase64(part.data.data):
// a string payload as is, bytes encoded). A TS Uint8Array and ArrayBuffer are
// both a Go []byte, so the two byte cases use the same input type.

func tsPortAnthropicBase64(t *testing.T, data types.FileData) string {
	t.Helper()
	f, err := resolveAnthropicFile(data, nil, "", "", "", "", "")
	if err != nil {
		t.Fatalf("resolveAnthropicFile error = %v", err)
	}
	return f.base64Data()
}

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToBase64String > passes through string as-is
func TestTSPortDataContentBase64PassesThroughString(t *testing.T) {
	if got := tsPortAnthropicBase64(t, types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8="}); got != "SGVsbG8=" {
		t.Fatalf("base64 = %q, want SGVsbG8=", got)
	}
}

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToBase64String > converts Uint8Array to base64
func TestTSPortDataContentBase64ConvertsUint8Array(t *testing.T) {
	if got := tsPortAnthropicBase64(t, types.FileData{Type: types.FileDataTypeData, Data: []byte{72, 101, 108, 108, 111}}); got != "SGVsbG8=" {
		t.Fatalf("base64 = %q, want SGVsbG8=", got)
	}
}

// TS: packages/ai/src/prompt/data-content.test.ts :: convertDataContentToBase64String > converts ArrayBuffer to base64
func TestTSPortDataContentBase64ConvertsArrayBuffer(t *testing.T) {
	buffer := []byte{72, 101, 108, 108, 111} // TS ArrayBuffer: a []byte in Go
	if got := tsPortAnthropicBase64(t, types.FileData{Type: types.FileDataTypeData, Data: buffer}); got != "SGVsbG8=" {
		t.Fatalf("base64 = %q, want SGVsbG8=", got)
	}
}

// TS uint8-utils convertToBase64 is the same counterpart: anthropicFile.base64Data.

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertToBase64 > returns base64 strings unchanged
func TestTSPortUint8UtilsConvertToBase64ReturnsStringsUnchanged(t *testing.T) {
	if got := tsPortAnthropicBase64(t, types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8="}); got != "SGVsbG8=" {
		t.Fatalf("base64 = %q, want SGVsbG8=", got)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertToBase64 > converts byte arrays to base64
func TestTSPortUint8UtilsConvertToBase64ConvertsByteArrays(t *testing.T) {
	if got := tsPortAnthropicBase64(t, types.FileData{Type: types.FileDataTypeData, Data: []byte{72, 101, 108, 108, 111}}); got != "SGVsbG8=" {
		t.Fatalf("base64 = %q, want SGVsbG8=", got)
	}
}

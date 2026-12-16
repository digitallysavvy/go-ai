package providerutils_test

import (
	"bytes"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/imageutil"
)

// TS uint8-utils.ts: convertUint8ArrayToBase64 is Go imageutil.EncodeToBase64
// (the shared bytes-to-base64 helper) and convertBase64ToUint8Array is
// fileutil.ConvertBase64ToBytes (base64url mapped, atob's forgiving decode). A
// TS Uint8Array is a Go []byte and a subarray is a sub-slice.

func tsPortCreateBytes(length int) []byte {
	b := make([]byte, length)
	for i := range b {
		b[i] = byte(i % 256)
	}
	return b
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertUint8ArrayToBase64 > converts a byte array to base64
func TestTSPortUint8UtilsEncodeConvertsByteArray(t *testing.T) {
	if got := imageutil.EncodeToBase64([]byte{72, 101, 108, 108, 111}); got != "SGVsbG8=" {
		t.Fatalf("got %q, want SGVsbG8=", got)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertUint8ArrayToBase64 > handles an empty array
func TestTSPortUint8UtilsEncodeHandlesEmptyArray(t *testing.T) {
	if got := imageutil.EncodeToBase64([]byte{}); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertUint8ArrayToBase64 > round-trips arrays larger than a single conversion chunk
func TestTSPortUint8UtilsEncodeRoundTripsArraysLargerThanChunk(t *testing.T) {
	in := tsPortCreateBytes(100_000)
	out, err := fileutil.ConvertBase64ToBytes(imageutil.EncodeToBase64(in))
	if err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if len(out) != len(in) || !bytes.Equal(out, in) {
		t.Fatalf("round trip differs: len %d, want %d", len(out), len(in))
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertUint8ArrayToBase64 > encodes a subarray with a nonzero byte offset
func TestTSPortUint8UtilsEncodeSubarrayWithNonzeroOffset(t *testing.T) {
	sub := []byte{0, 72, 101, 108, 108, 111, 0}[1:6]
	if got := imageutil.EncodeToBase64(sub); got != "SGVsbG8=" {
		t.Fatalf("got %q, want SGVsbG8=", got)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertBase64ToUint8Array > converts base64 to a byte array
func TestTSPortUint8UtilsDecodeConvertsBase64(t *testing.T) {
	got, err := fileutil.ConvertBase64ToBytes("SGVsbG8=")
	if err != nil || !bytes.Equal(got, []byte{72, 101, 108, 108, 111}) {
		t.Fatalf("got %v, %v; want [72 101 108 108 111]", got, err)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertBase64ToUint8Array > supports base64url characters
func TestTSPortUint8UtilsDecodeSupportsBase64URL(t *testing.T) {
	got, err := fileutil.ConvertBase64ToBytes("-_8=")
	if err != nil || !bytes.Equal(got, []byte{251, 255}) {
		t.Fatalf("got %v, %v; want [251 255]", got, err)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertBase64ToUint8Array > handles an empty string
func TestTSPortUint8UtilsDecodeHandlesEmptyString(t *testing.T) {
	got, err := fileutil.ConvertBase64ToBytes("")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want empty", got, err)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertBase64ToUint8Array > decodes every byte value at its position
func TestTSPortUint8UtilsDecodeEveryByteValueAtItsPosition(t *testing.T) {
	in := tsPortCreateBytes(100_000)
	got, err := fileutil.ConvertBase64ToBytes(imageutil.EncodeToBase64(in))
	if err != nil || !bytes.Equal(got, in) {
		t.Fatalf("decode differs (err %v, len %d, want %d)", err, len(got), len(in))
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertBase64ToUint8Array > rejects characters outside the base64 alphabet
func TestTSPortUint8UtilsDecodeRejectsCharactersOutsideAlphabet(t *testing.T) {
	if got, err := fileutil.ConvertBase64ToBytes("SGVs*G8="); err == nil {
		t.Fatalf("got %v, nil error; want an error", got)
	}
}

// TS: packages/provider-utils/src/uint8-utils.test.ts :: convertUint8ArrayToBase64 > round-trips all byte values
func TestTSPortUint8UtilsEncodeRoundTripsAllByteValues(t *testing.T) {
	in := tsPortCreateBytes(256)
	out, err := fileutil.ConvertBase64ToBytes(imageutil.EncodeToBase64(in))
	if err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if !bytes.Equal(out, in) {
		t.Fatalf("round trip differs: %v", out)
	}
}

package anthropic

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// inlineFileBytes is the Anthropic copy of TS convertInlineFileDataToUint8Array.
// The cross-realm and ArrayBuffer cases have no Go shape: file bytes are a
// []byte and there is no second JS realm.

// TS: packages/provider-utils/src/convert-inline-file-data-to-uint8-array.test.ts :: convertInlineFileDataToUint8Array > converts text data to UTF-8 bytes
func TestTSConvertInlineFileDataTextToUTF8(t *testing.T) {
	got, err := inlineFileBytes(types.FileData{Type: types.FileDataTypeText, Text: "abc"})
	if err != nil || !bytes.Equal(got, []byte("abc")) {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = inlineFileBytes(types.FileData{Type: types.FileDataTypeText, Text: "é😀"})
	if err != nil || !bytes.Equal(got, []byte{0xc3, 0xa9, 0xf0, 0x9f, 0x98, 0x80}) {
		t.Fatalf("got % x, %v", got, err)
	}
}

// TS: packages/provider-utils/src/convert-inline-file-data-to-uint8-array.test.ts :: convertInlineFileDataToUint8Array > returns Uint8Array data as-is
func TestTSConvertInlineFileDataReturnsBytesAsIs(t *testing.T) {
	in := []byte{1, 2, 3}
	got, err := inlineFileBytes(types.FileData{Type: types.FileDataTypeData, Data: in})
	if err != nil || len(got) != 3 || &got[0] != &in[0] {
		t.Fatalf("got %v, %v; want the same backing array", got, err)
	}
}

// TS: packages/provider-utils/src/convert-inline-file-data-to-uint8-array.test.ts :: convertInlineFileDataToUint8Array > decodes base64 string data
func TestTSConvertInlineFileDataDecodesBase64(t *testing.T) {
	got, err := inlineFileBytes(types.FileData{Type: types.FileDataTypeData, DataString: base64.StdEncoding.EncodeToString([]byte("abc"))})
	if err != nil || !bytes.Equal(got, []byte("abc")) {
		t.Fatalf("got %q, %v", got, err)
	}
}

type closeSpyStream struct {
	closed int
}

func (s *closeSpyStream) Read([]byte) (int, error) { return 0, io.EOF }
func (s *closeSpyStream) Close() error             { s.closed++; return nil }

// TS: packages/provider-utils/src/convert-inline-file-data-to-uint8-array.test.ts :: convertInlineFileDataToUint8Array > rejects stream data with UnsupportedFunctionalityError and cancels the stream
func TestTSConvertInlineFileDataRejectsStreamAndCancelsIt(t *testing.T) {
	spy := &closeSpyStream{}
	_, err := inlineFileBytes(types.FileData{Type: types.FileDataTypeStream, Stream: spy})
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) || unsupported.Functionality != "streaming file upload" {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError(streaming file upload)", err)
	}
	if spy.closed != 1 {
		t.Fatalf("stream closed %d times, want 1", spy.closed)
	}
}

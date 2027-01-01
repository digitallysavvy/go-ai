package prompt

import (
	"bytes"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ruling 30 (same principle as ruling 7): a data: URL given as a file URL
// keeps its base64 text as given (TS convertUrlToFilePartData: splitDataUrl's
// base64Content is the data, a string; decide.test.ts "preserves ordered
// state parts and normalizes file shorthands" expects data 'iVBORw=='). The
// decoded bytes stay available in Data for the Go readers of bytes.
func TestDataURLFilePartKeepsBase64String(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"data:image/png;base64,iVBORw==", "iVBORw=="},
		{"data:image/png;base64,iVBORw", "iVBORw"}, // no padding: not re-encoded
	} {
		got, err := NormalizeFileData(types.FileData{Type: types.FileDataTypeURL, URL: tc.url})
		if err != nil {
			t.Fatalf("%s: %v", tc.url, err)
		}
		if got.Type != types.FileDataTypeData || got.MediaType != "image/png" || got.DataString != tc.want {
			t.Fatalf("%s: got %#v, want data %q image/png", tc.url, got, tc.want)
		}
		if !bytes.Equal(got.Data, []byte{0x89, 0x50, 0x4e, 0x47}) {
			t.Fatalf("%s: Data = %x, want the decoded bytes", tc.url, got.Data)
		}
	}
}

package providerutils

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A generated file whose data is a string keeps that string: it is not
// decoded and re-encoded (so an unpadded, URL-safe or non-base64 string
// stays as the provider gave it), as for a non-base64 image (ruling 7).
func TestResponseMessageKeepsGeneratedFileDataString(t *testing.T) {
	for _, s := range []string{"aGk", "aGk=", "a-_b", "not base64 !", "aG k\n"} {
		msg := ConvertToResponseMessage(nil, []types.ContentPart{
			types.GeneratedFileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, DataString: s}},
		})
		if len(msg.Content) != 1 {
			t.Fatalf("content = %#v", msg.Content)
		}
		file, ok := msg.Content[0].(types.FileContent)
		if !ok {
			t.Fatalf("part = %T", msg.Content[0])
		}
		if file.FileData.DataString != s || len(file.Data) != 0 || file.FileData.Type != types.FileDataTypeData {
			t.Fatalf("%q: file = %#v", s, file)
		}
	}
}

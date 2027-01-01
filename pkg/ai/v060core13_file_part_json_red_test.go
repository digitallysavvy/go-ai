//go:build tsportred

package ai

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ruling 45: red until the pkg/provider/types owner applies the change
// request in reports/v060-core-13.md item 5. Response messages are the TS
// ModelMessage shape (types.Message.UnmarshalJSON reads "the TS ModelMessage
// content parts"; ReasoningFileContent already writes TS's shape). TS
// toResponseMessages writes a generated file as
// {type: 'file', data: file.base64, mediaType} (to-response-messages.ts,
// case 'file'); Go writes {"type":"file","fileData":{"type":"data","data":X},...}.
func TestV060core13RedResponseFilePartJSONIsTSShape(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r87cstreamModelWithFiles(), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	got, err := json.Marshal(r.ResponseMessages())
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]interface{}
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatal(err)
	}
	first := decoded[0]["content"].([]interface{})[0].(map[string]interface{})
	want := map[string]interface{}{"type": "file", "data": "Hello World", "mediaType": "text/plain"}
	if len(first) != len(want) || first["type"] != want["type"] || first["data"] != want["data"] || first["mediaType"] != want["mediaType"] {
		t.Fatalf("file part JSON = %v, want the TS shape %v", first, want)
	}
}

// A file part persisted by TS (data as a tagged URL) decodes into Go.
func TestV060core13RedTSFilePartWithTaggedURLDecodes(t *testing.T) {
	var m types.Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":[{"type":"file","data":{"type":"url","url":"https://example.com/a.png"},"mediaType":"image/png"}]}`), &m); err != nil {
		t.Fatalf("TS file part does not decode: %v", err)
	}
	f, ok := m.Content[0].(types.FileContent)
	if !ok || f.FileData.Type != types.FileDataTypeURL || f.FileData.URL != "https://example.com/a.png" || f.MediaType != "image/png" {
		t.Fatalf("decoded = %#v", m.Content[0])
	}
}

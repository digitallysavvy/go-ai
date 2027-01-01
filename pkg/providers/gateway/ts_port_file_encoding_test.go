package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Go idiom: provider.ImageFile.Data is raw bytes that the model always
// base64-encodes; there is no already-encoded string input. The TS
// 'already-encoded' string file is therefore sent as the bytes of that text
// and its expected wire value is their base64 ("YWxyZWFkeS1lbmNvZGVk"); the
// "string data passes through unchanged" assertion itself cannot be made.
// TS: packages/gateway/src/gateway-image-model.test.ts :: GatewayImageModel > doGenerate > file encoding > should handle mixed file types with encoding
func TestTSPortGatewayImageMixedFileTypesWithEncoding(t *testing.T) {
	var seenBody map[string]interface{}
	serverURL, closeServer := newGatewayIPv4TestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&seenBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"images":["aW1n"]}`))
	}))
	defer closeServer()
	p, err := New(Config{APIKey: "k", BaseURL: serverURL + "/v4/ai"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewImageModel(p, "openai/gpt-image-1").DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Edit these images",
		Files: []provider.ImageFile{
			{Type: "file", MediaType: "image/png", Data: []byte{1, 2, 3}},
			{Type: "file", MediaType: "image/jpeg", Data: []byte("already-encoded")},
			{Type: "url", URL: "https://example.com/image.png"},
		},
		Mask: &provider.ImageFile{Type: "file", MediaType: "image/png", Data: []byte{4, 5, 6}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := seenBody["files"].([]interface{})
	want := []interface{}{
		map[string]interface{}{"type": "file", "mediaType": "image/png", "data": "AQID"},
		map[string]interface{}{"type": "file", "mediaType": "image/jpeg", "data": "YWxyZWFkeS1lbmNvZGVk"},
		map[string]interface{}{"type": "url", "url": "https://example.com/image.png"},
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %#v, want %#v", files, want)
	}
	if mask := seenBody["mask"]; !reflect.DeepEqual(mask, map[string]interface{}{"type": "file", "mediaType": "image/png", "data": "BAUG"}) {
		t.Fatalf("mask = %#v", mask)
	}
}

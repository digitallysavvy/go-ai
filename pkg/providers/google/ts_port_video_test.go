package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/google/src/google-video-model.test.ts :: GoogleVideoModel > constructor > should support different model IDs
func TestTSPortVideoDifferentModelIDs(t *testing.T) {
	model := NewVideoModel(New(Config{APIKey: "test-api-key"}), "veo-3.1-generate")
	if model.ModelID() != "veo-3.1-generate" {
		t.Fatalf("ModelID() = %q", model.ModelID())
	}
}

// TS: packages/google/src/google-video-model.test.ts :: GoogleVideoModel > doStart > should send image as inlineData
func TestTSPortVideoImageInlineDataStrict(t *testing.T) {
	// TS passes the string 'base64-image-data' (already base64) through
	// unchanged; Go takes raw bytes and encodes them, so the input is the
	// bytes "image-bytes" and the expected bytesBase64Encoded is their
	// base64. The pass-through-of-a-string assertion is therefore not made.
	var captured map[string]interface{}
	model, _ := newTestVideoServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"name": "operations/x", "done": false})
	})
	_, err := model.DoStart(context.Background(), &provider.VideoModelV3StartOptions{
		VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
			Prompt: "A futuristic city with flying cars", N: 1,
			Image: &provider.VideoModelV3File{Type: "file", Data: []byte("image-bytes"), MediaType: "image/png"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	image := captured["instances"].([]interface{})[0].(map[string]interface{})["image"]
	want := map[string]interface{}{"bytesBase64Encoded": base64.StdEncoding.EncodeToString([]byte("image-bytes")), "mimeType": "image/png"}
	if !reflect.DeepEqual(image, want) {
		t.Fatalf("image = %v, want exactly %v", image, want)
	}
}

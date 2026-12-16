package googlevertex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func tsvVideoModel(t *testing.T, modelID string) (*VideoModel, *tsvbTransport) {
	t.Helper()
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1", BaseURL: "https://api.example.com"})
	m, err := p.VideoModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m.(*VideoModel), tr
}

// TS: packages/google-vertex/src/google-vertex-video-model.test.ts :: GoogleVertexVideoModel > constructor > should expose correct provider and model information
//
// The TS model takes its provider name from the config ('google-vertex'); the
// Go model has the fixed name google.vertex.video, which is asserted instead.
func TestTSPortVideoConstructorInfo(t *testing.T) {
	m, _ := tsvVideoModel(t, "veo-2.0-generate-001")
	max := m.MaxVideosPerCall()
	if m.Provider() != "google.vertex.video" || m.ModelID() != "veo-2.0-generate-001" || m.SpecificationVersion() != "v4" || max == nil || *max != 4 {
		t.Fatalf("Provider/ModelID/Spec/Max = %q/%q/%q/%v", m.Provider(), m.ModelID(), m.SpecificationVersion(), max)
	}
}

// TS: packages/google-vertex/src/google-vertex-video-model.test.ts :: GoogleVertexVideoModel > constructor > should support different model IDs
func TestTSPortVideoSupportsDifferentModelIDs(t *testing.T) {
	m, _ := tsvVideoModel(t, "veo-3.0-generate-001")
	if m.ModelID() != "veo-3.0-generate-001" {
		t.Fatalf("ModelID() = %q", m.ModelID())
	}
}

// TS: packages/google-vertex/src/google-vertex-video-model.test.ts :: GoogleVertexVideoModel > doStart > Image-to-Video > should send image as bytesBase64Encoded
//
// TS passes the already-base64 string 'base64-image-data'; Go VideoModelV3File.Data
// is raw bytes, so the bytes "image-data" are given and the expected
// bytesBase64Encoded is their base64.
func TestTSPortVideoSendsImageAsBytesBase64Encoded(t *testing.T) {
	m, tr := tsvVideoModel(t, "veo-2.0-generate-001")
	prompt := "A futuristic city with flying cars"
	if _, err := m.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
		Prompt: prompt, N: 1,
		Image: &provider.VideoModelV3File{Type: "file", Data: []byte("image-data"), MediaType: "image/png"},
	}}); err != nil {
		t.Fatal(err)
	}
	tr.url(t)
	var got map[string]interface{}
	if err := json.Unmarshal(tr.bodies[0], &got); err != nil {
		t.Fatal(err)
	}
	instances, _ := got["instances"].([]interface{})
	params, _ := got["parameters"].(map[string]interface{})
	want := map[string]interface{}{
		"prompt": prompt,
		"image":  map[string]interface{}{"bytesBase64Encoded": base64.StdEncoding.EncodeToString([]byte("image-data")), "mimeType": "image/png"},
	}
	if len(instances) != 1 || !reflect.DeepEqual(instances[0], want) || params["sampleCount"] != float64(1) {
		t.Fatalf("body = %s", tr.bodies[0])
	}
}

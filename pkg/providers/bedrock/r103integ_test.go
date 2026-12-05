package bedrock

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestR103integTypedImageOptionsSetButZero: a typed ImageModelOptions value
// whose maskPrompt / similarityStrength is marked set but empty / zero is
// sent like the map form (TS `!= null`): an empty maskPrompt still makes the
// task INPAINTING and is forwarded, a zero similarityStrength is forwarded.
func TestR103integTypedImageOptionsSetButZero(t *testing.T) {
	m := NewImageModel(New(Config{Region: "us-east-1"}), "amazon.nova-canvas-v1:0")
	files := []provider.ImageFile{{Type: "file", Data: []byte("img")}}
	for _, opts := range []interface{}{ImageModelOptions{MaskPromptSet: true}, &ImageModelOptions{MaskPromptSet: true}} {
		body, _, err := m.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "x", Files: files,
			ProviderOptions: map[string]interface{}{"amazonBedrock": opts}})
		if err != nil {
			t.Fatal(err)
		}
		if body["taskType"] != "INPAINTING" {
			t.Fatalf("%T: taskType = %v", opts, body["taskType"])
		}
		if v, ok := body["inPaintingParams"].(map[string]interface{})["maskPrompt"]; !ok || v != "" {
			t.Fatalf("%T: inPaintingParams = %v", opts, body["inPaintingParams"])
		}
	}
	body, _, err := m.buildRequestBody(&provider.ImageGenerateOptions{Prompt: "x", Files: files,
		ProviderOptions: map[string]interface{}{"amazonBedrock": ImageModelOptions{TaskType: "IMAGE_VARIATION", SimilarityStrengthSet: true}}})
	if err != nil {
		t.Fatal(err)
	}
	params, _ := body["imageVariationParams"].(map[string]interface{})
	if v, ok := params["similarityStrength"]; !ok || v != float64(0) {
		t.Fatalf("imageVariationParams = %v, want similarityStrength 0", params)
	}
}

package google

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/google/src/google-embedding-model.test.ts cases that do not
// need a response: validation and option slicing. No request is sent.

func tsEmbeddingModel(id string) *EmbeddingModel {
	m, _ := New(Config{APIKey: "test-api-key"}).EmbeddingModel(id)
	return m.(*EmbeddingModel)
}

// TS: packages/google/src/google-embedding-model.test.ts :: GoogleEmbeddingModel > should throw an error if too many values are provided
func TestTSPortGoogleEmbeddingTooManyValues(t *testing.T) {
	values := make([]string, 101)
	for i := range values {
		values[i] = "test"
	}
	_, err := tsEmbeddingModel("gemini-embedding-001").DoEmbedMany(context.Background(), values, nil)
	want := `Too many values for a single embedding call. The google.generative-ai model "gemini-embedding-001" can only embed up to 100 values per call, but 101 values were provided.`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/google/src/google-embedding-model.test.ts :: GoogleEmbeddingModel > should expose the Google batch embedding API limit
func TestTSPortGoogleEmbeddingMaxEmbeddingsPerCall(t *testing.T) {
	if got := tsEmbeddingModel("gemini-embedding-001").MaxEmbeddingsPerCall(); got != 100 {
		t.Fatalf("MaxEmbeddingsPerCall = %d", got)
	}
}

// TS: packages/google/src/google-embedding-model.test.ts :: GoogleEmbeddingModel > should slice per-value multimodal content for automatic batches
func TestTSPortGoogleEmbeddingSlicesMultimodalContent(t *testing.T) {
	got, err := tsEmbeddingModel("gemini-embedding-001").TransformEmbeddingProviderOptions(context.Background(), provider.EmbeddingProviderOptionsTransformInput{
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
			"outputDimensionality": 128,
			"content": []interface{}{
				[]interface{}{map[string]interface{}{"text": "context 0"}},
				nil,
				[]interface{}{map[string]interface{}{"text": "context 2"}},
			},
		}},
		Values: []string{"value 0", "value 1", "value 2"}, StartIndex: 1, EndIndex: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	g, _ := got["google"].(map[string]interface{})
	want := []interface{}{nil, []interface{}{map[string]interface{}{"text": "context 2"}}}
	if !reflect.DeepEqual(g["content"], want) {
		t.Fatalf("content = %#v, want %#v", g["content"], want)
	}
	if !jsonEq(g["outputDimensionality"], 128) || len(g) != 2 {
		t.Fatalf("google options = %#v", g)
	}
}

// TS: packages/google/src/google-embedding-model.test.ts :: GoogleEmbeddingModel > should throw error when content length does not match values length
func TestTSPortGoogleEmbeddingContentLengthMismatch(t *testing.T) {
	_, err := tsEmbeddingModel("gemini-embedding-001").DoEmbedMany(context.Background(), []string{"sunny day at the beach", "rainy day in the city"}, &provider.EmbedModelOptions{
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
			"content": []interface{}{[]interface{}{map[string]interface{}{"inlineData": map[string]interface{}{"mimeType": "image/png", "data": "img1"}}}},
		}},
	})
	want := "The number of multimodal content entries (1) must match the number of values (2)."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

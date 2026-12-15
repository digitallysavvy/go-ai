package bedrock

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of cases of amazon-bedrock-embedding-model.test.ts and
// amazon-bedrock-image-model.test.ts. The model is built through the provider
// (the TS tests build the model class directly) over an in-memory transport.

func tsProviderWith(t *testing.T, f *tsStreamFake) *Provider {
	t.Helper()
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	cfg := tsfSigV4Config()
	cfg.Region = "us-east-1"
	cfg.HTTPClient = &http.Client{Transport: f}
	return New(cfg)
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-embedding-model.test.ts :: doEmbed > should expose model-specific max embeddings per call
func TestTSPortEmbeddingMaxPerCall(t *testing.T) {
	p := tsProviderWith(t, &tsStreamFake{})
	for id, want := range map[string]int{
		"amazon.titan-embed-text-v2:0":             1,
		"cohere.embed-english-v3":                  96,
		"us.cohere.embed-v4:0":                     96,
		"amazon.nova-2-multimodal-embeddings-v1:0": 1,
	} {
		m, err := p.EmbeddingModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.MaxEmbeddingsPerCall(); got != want {
			t.Errorf("%s: MaxEmbeddingsPerCall = %d, want %d", id, got, want)
		}
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-embedding-model.test.ts :: doEmbed > should support Cohere models behind application inference profile ARNs
func TestTSPortEmbeddingCohereApplicationProfileARN(t *testing.T) {
	arn := "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/qibm5eutlkcy"
	f := &tsStreamFake{
		header: http.Header{"Content-Type": {"application/json"}, "X-Amzn-Bedrock-Input-Token-Count": {"12"}},
		body:   []byte(`{"embeddings":{"float":[[-0.09,0.05,-0.02,0.01,0.04],[-0.08,0.06,-0.03,0.02,0.03]]}}`),
	}
	p := tsProviderWith(t, f)
	m, err := p.EmbeddingModelWithOptions(arn, &EmbeddingOptions{ModelFamily: "cohere"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.DoEmbedMany(context.Background(), []string{"sunny day at the beach"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// TS toStrictEqual(mockEmbeddings): the response's two vectors are returned as they are.
	want := [][]float64{{-0.09, 0.05, -0.02, 0.01, 0.04}, {-0.08, 0.06, -0.03, 0.02, 0.03}}
	if !reflect.DeepEqual(res.Embeddings, want) || res.Usage.Tokens != 12 {
		t.Fatalf("embeddings = %v usage = %+v", res.Embeddings, res.Usage)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(f.reqBody, &body); err != nil {
		t.Fatal(err)
	}
	// TS toEqual ignores the undefined keys truncate and output_dimension.
	wantBody := map[string]interface{}{"input_type": "search_query", "texts": []interface{}{"sunny day at the beach"}}
	if !reflect.DeepEqual(body, wantBody) {
		t.Fatalf("body = %v", body)
	}
	if got := m.MaxEmbeddingsPerCall(); got != 96 {
		t.Fatalf("MaxEmbeddingsPerCall = %d", got)
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-image-model.test.ts :: doGenerate > should respect maxImagesPerCall setting
func TestTSPortImageMaxImagesPerCall(t *testing.T) {
	p := tsProviderWith(t, &tsStreamFake{})
	def, err := p.ImageModel("amazon.nova-canvas-v1:0")
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := p.ImageModel("unknown-model")
	if err != nil {
		t.Fatal(err)
	}
	d, u := def.(*ImageModel).MaxImagesPerCall(), unknown.(*ImageModel).MaxImagesPerCall()
	if d != 5 || u != 1 {
		t.Fatalf("max images = %d, %d", d, u)
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-image-model.test.ts :: doGenerate > should reject invalid provider options
func TestTSPortImageRejectsInvalidProviderOptions(t *testing.T) {
	f := &tsStreamFake{header: http.Header{"Content-Type": {"application/json"}}, body: []byte(`{"images":["x"]}`)}
	m, err := tsProviderWith(t, f).ImageModel("amazon.nova-canvas-v1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := 1
	_, err = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "A cute baby sea otter", N: &n,
		ProviderOptions: map[string]interface{}{"amazonBedrock": map[string]interface{}{"quality": "ultra"}},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid amazonBedrock provider options") {
		t.Fatalf("err = %v", err)
	}
	if f.req != nil {
		t.Fatal("a request was sent despite invalid options")
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-image-model.test.ts :: Image Editing > should throw error for URL-based images
func TestTSPortImageRejectsURLImages(t *testing.T) {
	f := &tsStreamFake{header: http.Header{"Content-Type": {"application/json"}}, body: []byte(`{"images":["x"]}`)}
	m, err := tsProviderWith(t, f).ImageModel("amazon.nova-canvas-v1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := 1
	_, err = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Edit this image", N: &n,
		Files: []provider.ImageFile{{Type: "url", URL: "https://example.com/image.png"}},
	})
	if err == nil || !strings.Contains(err.Error(), "URL-based images are not supported for Amazon Bedrock image editing.") {
		t.Fatalf("err = %v", err)
	}
}

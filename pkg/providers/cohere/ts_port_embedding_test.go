package cohere

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/cohere/src/cohere-embedding-model.test.ts.

// tsCohereEmbeddingModel is a model of the id on a transport that counts the
// requests (the TS server.calls) and answers a valid float response.
func tsCohereEmbeddingModel(t *testing.T, modelID string, calls *int) *EmbeddingModel {
	t.Helper()
	p := newCohereProviderWithTransportForEmbed(t, func(r *http.Request) (*http.Response, error) {
		*calls++
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"embeddings":{"float":[[0.1,0.2]]},"meta":{"billed_units":{"input_tokens":1}}}`))}, nil
	})
	return NewEmbeddingModel(p, modelID)
}

// TS: packages/cohere/src/cohere-embedding-model.test.ts :: doEmbed > embeddingType > should reject an unsupported embeddingType %j before sending a request
func TestTSPortCohereRejectsUnsupportedEmbeddingTypeBeforeSending(t *testing.T) {
	// TS values: 'base64', 'invalid', ['float', 'int8'], null.
	for name, embeddingType := range map[string]interface{}{
		"base64": "base64", "invalid": "invalid", "array": []interface{}{"float", "int8"}, "null": nil,
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			m := tsCohereEmbeddingModel(t, "embed-english-v3.0", &calls)
			_, err := m.DoEmbedMany(context.Background(), []string{"sunny day at the beach", "rainy day in the city"}, &provider.EmbedModelOptions{
				ProviderOptions: map[string]interface{}{"cohere": map[string]interface{}{"embeddingType": embeddingType}},
			})
			if err == nil || !strings.Contains(err.Error(), "invalid cohere provider options") {
				t.Fatalf("error = %v, want one containing %q", err, "invalid cohere provider options")
			}
			if calls != 0 {
				t.Errorf("requests sent = %d, want 0", calls)
			}
		})
	}
}

// TS: packages/cohere/src/cohere-embedding-model.test.ts :: doEmbed > %s output dimensions > should reject an unsupported output dimension before sending a request
func TestTSPortCohereRejectsUnsupportedOutputDimensionBeforeSending(t *testing.T) {
	for _, modelID := range []string{"embed-v5.0-pro", "embed-v5.0-fast"} {
		t.Run(modelID, func(t *testing.T) {
			calls := 0
			m := tsCohereEmbeddingModel(t, modelID, &calls)
			_, err := m.DoEmbedMany(context.Background(), []string{"sunny day at the beach", "rainy day in the city"}, &provider.EmbedModelOptions{
				ProviderOptions: map[string]interface{}{"cohere": map[string]interface{}{"outputDimension": 1000}},
			})
			if err == nil || !strings.Contains(err.Error(), "invalid cohere provider options") {
				t.Fatalf("error = %v, want one containing %q", err, "invalid cohere provider options")
			}
			if calls != 0 {
				t.Errorf("requests sent = %d, want 0", calls)
			}
		})
	}
}

package googlevertex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func tsPortEmbeddingModel(t *testing.T, baseURL, modelID string, headers map[string]string) *EmbeddingModel {
	t.Helper()
	p, err := New(Config{Project: "test-project", Location: "us-central1", AccessToken: "test-token", BaseURL: baseURL, Headers: headers})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return NewEmbeddingModel(p, modelID)
}

// TS: packages/google-vertex/src/google-vertex-embedding-model.test.ts :: GoogleVertexEmbeddingModel > embedding > maxEmbeddingsPerCall > should limit predict endpoint models to 250 values per call
func TestTSPortEmbeddingLimitsPredictModelsTo250(t *testing.T) {
	m := tsPortEmbeddingModel(t, "https://example.test", "gemini-embedding-001", nil)
	if got := m.MaxEmbeddingsPerCall(); got != 250 {
		t.Fatalf("MaxEmbeddingsPerCall() = %d, want 250", got)
	}
}

// TS: packages/google-vertex/src/google-vertex-embedding-model.test.ts :: GoogleVertexEmbeddingModel > embedding > maxEmbeddingsPerCall > should limit %s to one value per call
func TestTSPortEmbeddingLimitsGeminiEmbedding2ToOneValue(t *testing.T) {
	for _, modelID := range []string{"gemini-embedding-2", "gemini-embedding-2-preview"} {
		t.Run(modelID, func(t *testing.T) {
			m := tsPortEmbeddingModel(t, "https://example.test", modelID, nil)
			if got := m.MaxEmbeddingsPerCall(); got != 1 {
				t.Fatalf("MaxEmbeddingsPerCall() = %d, want 1", got)
			}
		})
	}
}

// TS: packages/google-vertex/src/google-vertex-embedding-model.test.ts :: GoogleVertexEmbeddingModel > should pass headers correctly
//
// TS compares the whole recorded header set; the Go request also carries
// Authorization and Accept-Encoding, so the three TS headers and the user
// agent tag are asserted instead of the exact set. The TS provider options
// are under `google`; the Go model reads `vertex` / `googleVertex` (the
// options are not read for this assertion).
func TestTSPortEmbeddingPassesHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"predictions":[{"embeddings":{"values":[1,2],"statistics":{"token_count":2}}},{"embeddings":{"values":[3,4],"statistics":{"token_count":3}}}]}`))
	}))
	defer srv.Close()
	m := tsPortEmbeddingModel(t, srv.URL, "textembedding-gecko@001", map[string]string{"X-Custom-Header": "custom-value"})
	if _, err := m.DoEmbedMany(context.Background(), []string{"test text one", "test text two"}, &provider.EmbedModelOptions{
		Headers: map[string]string{"X-Request-Header": "request-value"},
	}); err != nil {
		t.Fatalf("DoEmbedMany: %v", err)
	}
	for k, want := range map[string]string{"Content-Type": "application/json", "X-Custom-Header": "custom-value", "X-Request-Header": "request-value"} {
		if v := got.Get(k); v != want {
			t.Fatalf("header %s = %q, want %q (all: %v)", k, v, want, got)
		}
	}
	if ua := got.Get("User-Agent"); !strings.Contains(ua, "ai-sdk-google-vertex/") {
		t.Fatalf("User-Agent = %q, want it to contain ai-sdk-google-vertex/", ua)
	}
}

// TS: packages/google-vertex/src/google-vertex-embedding-model.test.ts :: GoogleVertexEmbeddingModel > should throw TooManyEmbeddingValuesForCallError when too many values provided
func TestTSPortEmbeddingThrowsWhenTooManyValues(t *testing.T) {
	m := tsPortEmbeddingModel(t, "https://example.test", "textembedding-gecko@001", nil)
	values := make([]string, 251)
	for i := range values {
		values[i] = "test"
	}
	_, err := m.DoEmbedMany(context.Background(), values, &provider.EmbedModelOptions{
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"outputDimensionality": 768, "taskType": "SEMANTIC_SIMILARITY", "title": "test title", "autoTruncate": false}},
	})
	var tm *providererrors.TooManyEmbeddingValuesForCallError
	if !errors.As(err, &tm) {
		t.Fatalf("err = %#v, want TooManyEmbeddingValuesForCallError", err)
	}
}

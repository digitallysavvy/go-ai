package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, sweep-dropped2: providerOptions.openai.dimensions is z.number() in
// TS and is forwarded as given (7.5 included; the API then rejects it). Read as an
// int it was dropped and the top-level dimensions setting (or nothing) was sent
// instead, so the call used other dimensions than the caller wrote.
func TestR116sweepdropped2EmbeddingFractionalDimensionsAreForwarded(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[0.1],"index":0}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
	}))
	defer srv.Close()
	em, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).EmbeddingModel("text-embedding-3-small")
	if err != nil {
		t.Fatal(err)
	}
	top := 256
	_, err = em.DoEmbed(context.Background(), "hi", &provider.EmbedModelOptions{Dimensions: &top, ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"dimensions": 7.5}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"dimensions":7.5`) {
		t.Errorf("request body %s: want dimensions 7.5 as the caller wrote it", got)
	}
}

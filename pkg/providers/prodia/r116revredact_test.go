package prodia_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/prodia"
)

// Provider options JSON cannot hold (NaN) are an error with zero requests,
// never silently dropped.
func TestR116revredactUnencodableOptionsFailWithoutRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p := prodia.New(prodia.Config{APIKey: "k", BaseURL: srv.URL})
	ctx := context.Background()
	po := map[string]interface{}{"prodia": map[string]interface{}{"x": math.NaN()}}
	_ = types.Prompt{}
	if m, err := p.ImageModel("m"); err == nil {
		if _, err := m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "hi", ProviderOptions: po}); err == nil {
			t.Error("image: no error")
		}
	}
	if m, err := p.LanguageModel("m"); err == nil {
		if _, err := m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}); err == nil {
			t.Error("language: no error")
		}
	}

	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

package openresponses_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
)

// Provider options JSON cannot hold (NaN, complex) are an error with zero
// requests, never silently dropped.
func TestR116revredactUnencodableOptionsFailWithoutRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p := openresponses.New(openresponses.Config{APIKey: "k", BaseURL: srv.URL})
	m, err := p.LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"openResponses", "openai"} {
		for name, bad := range map[string]interface{}{"nan": math.NaN(), "complex": complex(1, 2)} {
			po := map[string]interface{}{key: map[string]interface{}{"x": bad}}
			o := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
			if _, err := m.DoGenerate(context.Background(), o); err == nil {
				t.Errorf("%s/%s generate: no error", key, name)
			}
			if _, err := m.DoStream(context.Background(), o); err == nil {
				t.Errorf("%s/%s stream: no error", key, name)
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

package azure_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
)

// r110provfix3: a cyclic option member under a key the model reads ends the call
// with the cycle error before any request.
func TestR110provfix3CyclicOption(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	u := srv.URL
	var p provider.Provider
	pp, err := azure.New(azure.Config{APIKey: "k", ResourceName: "r", BaseURL: u})
	if err != nil {
		t.Fatal(err)
	}
	p = pp
	cyc := func() map[string]interface{} {
		m := map[string]interface{}{"x": 1}
		m["self"] = m
		return m
	}
	type cell struct {
		name, key string
		call      func(po map[string]interface{}) error
	}
	ctx := context.Background()
	var cells []cell
	cells = append(cells, cell{"embed/azure", "azure", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbed(ctx, "hi", &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embed/openai", "openai", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbed(ctx, "hi", &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"image/azure", "azure", func(po map[string]interface{}) error {
		m, err := p.ImageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"image/openai", "openai", func(po map[string]interface{}) error {
		m, err := p.ImageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po})
		return err
	}})
	for _, c := range cells {
		c := c
		t.Run(c.name, func(t *testing.T) {
			for _, po := range []map[string]interface{}{
				{c.key: cyc()},
				{c.key: map[string]interface{}{"metadata": cyc()}},
			} {
				before := hits.Load()
				err := c.call(po)
				if err == nil || !strings.Contains(err.Error(), "providerOptions."+c.key) || !strings.Contains(err.Error(), "must not contain a reference cycle.") {
					t.Fatalf("want the reference cycle error for providerOptions.%s, got %v", c.key, err)
				}
				if n := hits.Load() - before; n != 0 {
					t.Fatalf("a cyclic option sent %d request(s)", n)
				}
			}
		})
	}
}

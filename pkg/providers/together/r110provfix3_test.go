package together_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/together"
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
	p = together.New(together.Config{APIKey: "k", BaseURL: u})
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
	cells = append(cells, cell{"langGen/togetherai", "togetherai", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"langGen/together", "together", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"langStream/togetherai", "togetherai", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"langStream/together", "together", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embed/togetherai", "togetherai", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbed(ctx, "hi", &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embed/together", "together", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbed(ctx, "hi", &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embedMany/togetherai", "togetherai", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbedMany(ctx, []string{"hi", "yo"}, &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embedMany/together", "together", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbedMany(ctx, []string{"hi", "yo"}, &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"image/togetherai", "togetherai", func(po map[string]interface{}) error {
		m, err := p.ImageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"image/together", "together", func(po map[string]interface{}) error {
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

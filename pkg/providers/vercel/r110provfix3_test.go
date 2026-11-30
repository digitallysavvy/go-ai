package vercel_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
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
	p = vercel.New(vercel.Config{APIKey: "k", BaseURL: u})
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
	cells = append(cells, cell{"langGen/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"langStream/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.LanguageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embed/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbed(ctx, "hi", &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"embedMany/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.EmbeddingModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoEmbedMany(ctx, []string{"hi", "yo"}, &provider.EmbedModelOptions{ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"image/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.ImageModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"speech/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.SpeechModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hi", Voice: "v", ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"transcribe/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.TranscriptionModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("RIFF....WAVEfmt "), MimeType: "audio/wav", ProviderOptions: po})
		return err
	}})
	cells = append(cells, cell{"decision/vercel", "vercel", func(po map[string]interface{}) error {
		m, err := p.(provider.DecisionModelProvider).DecisionModel("m")
		if err != nil {
			return err
		}
		_, err = m.DoDecide(ctx, provider.DecisionCallOptions{State: map[string]interface{}{"a": 1}, Questions: map[string]provider.DecisionQuestion{"q": {Type: "boolean", Instructions: "is it?", Criteria: map[string]interface{}{"true": "yes", "false": "no"}}}, QuestionOrder: []string{"q"}, ProviderOptions: po})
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

package perplexity

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r102clscOpts struct {
	Mode string `json:"mode,omitempty"`
}

// r102clscRun calls every provider-option entry point against a server that
// answers 500 and returns, per entry point, the error and the request body.
func r102clscRun(t *testing.T, value interface{}, set bool) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = string(b)
		mu.Unlock()
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{"perplexity": value}
	}
	out := map[string]string{}
	record := func(name string, err error) {
		mu.Lock()
		defer mu.Unlock()
		out[name] = fmt.Sprintf("%T %v | %s", err, err, last)
		last = ""
	}
	ctx := context.Background()
	lm, _ := p.LanguageModel("openai/gpt-5.4")
	_, err := lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po})
	record("generate", err)
	if s, err := lm.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}); err == nil {
		_ = s.Close()
	} else {
		record("stream", err)
	}
	em, _ := p.EmbeddingModel("pplx-embed-v1-0.6b")
	_, err = em.DoEmbed(ctx, "x", &provider.EmbedModelOptions{ProviderOptions: po})
	record("embed", err)
	_, err = em.DoEmbedMany(ctx, []string{"x", "y"}, &provider.EmbedModelOptions{ProviderOptions: po})
	record("embed many", err)
	dm, _ := p.DecisionModel("pplx-decider-latest")
	dopts := decisionOptions()
	dopts.ProviderOptions = po
	_, err = dm.DoDecide(ctx, dopts)
	record("decide", err)
	return out
}

// Class A: typed nil pointers, nil maps and nil slices are absent at every
// entry point (no panic, same error and request as no option).
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want := r102clscRun(t, nil, false)
	var nilMap map[string]interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr":       (*r102clscOpts)(nil),
		"typed nil embedding": (*PerplexityEmbeddingModelOptions)(nil),
		"typed nil decision":  (*DecisionModelOptions)(nil),
		"nil map":             nilMap,
		"nil slice":           []interface{}(nil),
		"untyped nil":         nil,
		"zero embedding":      &PerplexityEmbeddingModelOptions{},
		"zero decision":       &DecisionModelOptions{},
	} {
		got := r102clscRun(t, v, true)
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s / %s:\n got  %s\n want %s", name, k, got[k], w)
			}
		}
	}
}

// Class B and C: exact keys, and the typed options equal their maps.
func TestR102clscKeysAndTypedOptions(t *testing.T) {
	absent := r102clscRun(t, nil, false)
	folded := r102clscRun(t, map[string]interface{}{"Dimensions": 256, "MODE": "web_grounding", "Instructions": "x"}, true)
	// The chat options are a loose object: an unknown key is forwarded as
	// spelled, and never read as the instructions option.
	if strings.Contains(folded["generate"], `"instructions"`) || !strings.Contains(folded["generate"], `"Instructions":"x"`) {
		t.Errorf("generate: %s", folded["generate"])
	}
	for _, k := range []string{"embed", "decide"} {
		if folded[k] != absent[k] {
			t.Errorf("%s: case-folded key applied: %s", k, folded[k])
		}
	}
	dim, max := 256, 5
	typedE := r102clscRun(t, &PerplexityEmbeddingModelOptions{Dimensions: &dim, EncodingFormat: "base64_binary"}, true)
	mapE := r102clscRun(t, map[string]interface{}{"dimensions": 256, "encodingFormat": "base64_binary"}, true)
	if typedE["embed"] != mapE["embed"] || typedE["embed"] == absent["embed"] {
		t.Errorf("embedding typed %s\nmap %s", typedE["embed"], mapE["embed"])
	}
	typedD := r102clscRun(t, &DecisionModelOptions{Mode: "web_grounding", MaxStaleness: &max}, true)
	mapD := r102clscRun(t, map[string]interface{}{"mode": "web_grounding", "maxStaleness": 5}, true)
	if typedD["decide"] != mapD["decide"] || typedD["decide"] == absent["decide"] {
		t.Errorf("decision typed %s\nmap %s", typedD["decide"], mapD["decide"])
	}
	// Same validation errors.
	badDim := 5
	typedBad := r102clscRun(t, &PerplexityEmbeddingModelOptions{Dimensions: &badDim}, true)
	mapBad := r102clscRun(t, map[string]interface{}{"dimensions": 5}, true)
	if typedBad["embed"] != mapBad["embed"] {
		t.Errorf("embedding invalid typed %s\nmap %s", typedBad["embed"], mapBad["embed"])
	}
	badMode := "bogus"
	typedBad = r102clscRun(t, &DecisionModelOptions{Mode: badMode}, true)
	mapBad = r102clscRun(t, map[string]interface{}{"mode": badMode}, true)
	if typedBad["decide"] != mapBad["decide"] {
		t.Errorf("decision invalid typed %s\nmap %s", typedBad["decide"], mapBad["decide"])
	}
}

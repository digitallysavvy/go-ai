package cohere

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const r102clsaChatResp = `{"id":"x","finish_reason":"COMPLETE","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]},"usage":{"billed_units":{"input_tokens":1,"output_tokens":1},"tokens":{"input_tokens":1,"output_tokens":1}}}`
const r102clsaEmbedResp = `{"id":"x","embeddings":{"float":[[0.1]],"int8":[[1]]},"texts":["a"],"meta":{"billed_units":{"input_tokens":1}}}`
const r102clsaRerankResp = `{"id":"x","results":[{"index":0,"relevance_score":0.5}],"meta":{}}`

func r102clsaBody(t *testing.T, resp string, call func(p *Provider) error) map[string]interface{} {
	t.Helper()
	srv, got := r91provgCapture(t, resp)
	if err := call(New(Config{APIKey: "k", BaseURL: srv.URL})); err != nil {
		t.Fatalf("call: %v", err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(*got, &body); err != nil {
		t.Fatalf("body %q: %v", *got, err)
	}
	return body
}

func r102clsaChat(t *testing.T, v interface{}) map[string]interface{} {
	return r102clsaBody(t, r102clsaChatResp, func(p *Provider) error {
		m, _ := p.LanguageModel("command-a-reasoning-08-2025")
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
		if v != nil {
			opts.ProviderOptions = map[string]interface{}{"cohere": v}
		}
		_, err := m.DoGenerate(context.Background(), opts)
		return err
	})
}

func r102clsaEmbed(t *testing.T, v interface{}) map[string]interface{} {
	return r102clsaBody(t, r102clsaEmbedResp, func(p *Provider) error {
		m, _ := p.EmbeddingModel("embed-v4.0")
		opts := &provider.EmbedModelOptions{}
		if v != nil {
			opts.ProviderOptions = map[string]interface{}{"cohere": v}
		}
		_, err := m.DoEmbedMany(context.Background(), []string{"a"}, opts)
		return err
	})
}

func r102clsaRerank(t *testing.T, v interface{}) map[string]interface{} {
	return r102clsaBody(t, r102clsaRerankResp, func(p *Provider) error {
		m, _ := p.RerankingModel("rerank-v3.5")
		opts := &provider.RerankOptions{Query: "q", Documents: []string{"a"}}
		if v != nil {
			opts.ProviderOptions = map[string]interface{}{"cohere": v}
		}
		_, err := m.DoRerank(context.Background(), opts)
		return err
	})
}

// Class A: a typed nil pointer or nil map is absent.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	wantC, wantE, wantR := r102clsaChat(t, nil), r102clsaEmbed(t, nil), r102clsaRerank(t, nil)
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*EmbeddingOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"zero ptr":      &EmbeddingOptions{},
	} {
		if got := r102clsaChat(t, v); !reflect.DeepEqual(got, wantC) {
			t.Errorf("chat %s: %v, want %v", name, got, wantC)
		}
		if got := r102clsaEmbed(t, v); !reflect.DeepEqual(got, wantE) {
			t.Errorf("embed %s: %v, want %v", name, got, wantE)
		}
		if got := r102clsaRerank(t, v); !reflect.DeepEqual(got, wantR) {
			t.Errorf("rerank %s: %v, want %v", name, got, wantR)
		}
	}
}

// Class B: a key that is not exactly a schema key is ignored.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	if got, want := r102clsaEmbed(t, map[string]interface{}{"InputType": "clustering", "Truncate": "NONE", "OutputDimension": 256}), r102clsaEmbed(t, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("embed body = %v, want %v", got, want)
	}
	if got, want := r102clsaRerank(t, map[string]interface{}{"MaxTokensPerDoc": 5, "Priority": 1}), r102clsaRerank(t, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("rerank body = %v, want %v", got, want)
	}
	if got, want := r102clsaChat(t, map[string]interface{}{"Thinking": map[string]interface{}{"type": "enabled", "tokenBudget": 100}}), r102clsaChat(t, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("chat body = %v, want %v", got, want)
	}
}

// Class C: the typed EmbeddingOptions put into providerOptions.cohere gives
// the request its map twin does, and is validated like it.
func TestR102clsaTypedEmbeddingOptionsEqualMap(t *testing.T) {
	dim := Dimension512
	typed := r102clsaEmbed(t, &EmbeddingOptions{OutputDimension: &dim, EmbeddingType: EmbeddingTypeInt8, InputType: InputTypeClustering, Truncate: TruncateStart})
	mapped := r102clsaEmbed(t, map[string]interface{}{"outputDimension": 512, "embeddingType": "int8", "inputType": "clustering", "truncate": "START"})
	if !reflect.DeepEqual(typed, mapped) {
		t.Fatalf("typed %v\nmap   %v", typed, mapped)
	}
	if typed["input_type"] != "clustering" || typed["truncate"] != "START" || typed["output_dimension"] != float64(512) {
		t.Fatalf("typed options ignored: %v", typed)
	}
	embed := func(v interface{}) error {
		m, _ := New(Config{APIKey: "k", BaseURL: "http://127.0.0.1:1"}).EmbeddingModel("embed-v4.0")
		_, err := m.DoEmbedMany(context.Background(), []string{"a"}, &provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"cohere": v}})
		return err
	}
	typedErr := embed(&EmbeddingOptions{Truncate: "bogus"})
	mapErr := embed(map[string]interface{}{"truncate": "bogus"})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}
}

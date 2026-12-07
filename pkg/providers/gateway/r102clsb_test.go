package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsbCapture(t *testing.T, call func(p *Provider) error) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = nil
		_ = json.Unmarshal(b, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	p, err := New(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_ = call(p)
	return body
}

// A typed nil pointer, a nil map or a nil slice as the gateway option value
// is TS undefined: the member is left out of the request.
func TestR102clsbTypedNilGatewayOptionsAreOmitted(t *testing.T) {
	for i, v := range []interface{}{(*GatewayProviderOptions)(nil), map[string]interface{}(nil), map[string]string(nil), []string(nil)} {
		po := map[string]interface{}{"gateway": v}
		calls := map[string]func(p *Provider) error{
			"language": func(p *Provider) error {
				m, _ := p.LanguageModel("openai/gpt-4o")
				_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{ProviderOptions: po, Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, ProviderOptions: po, Content: []types.ContentPart{types.TextContent{Text: "hi", ProviderOptions: po}}}}}})
				return err
			},
			"embedding": func(p *Provider) error {
				m, _ := p.EmbeddingModel("openai/e")
				_, err := m.DoEmbed(context.Background(), "hi", &provider.EmbedModelOptions{ProviderOptions: po})
				return err
			},
			"image": func(p *Provider) error {
				m, _ := p.ImageModel("google/i")
				_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "x", ProviderOptions: po})
				return err
			},
		}
		for name, call := range calls {
			body := r102clsbCapture(t, call)
			if body == nil {
				t.Fatalf("%s %d: no request", name, i)
			}
			if opts, ok := body["providerOptions"].(map[string]interface{}); ok {
				if _, has := opts["gateway"]; has {
					t.Errorf("%s variant %d (%T): gateway member sent: %v", name, i, v, opts)
				}
			}
			if prompt, ok := body["prompt"].([]interface{}); ok && len(prompt) > 0 {
				if msg, ok := prompt[0].(map[string]interface{}); ok {
					if _, has := msg["providerOptions"]; has {
						t.Errorf("%s variant %d: message providerOptions sent: %v", name, i, body)
					}
				}
			}
		}
	}
}

// The typed GatewayProviderOptions and the equivalent map send the same body.
func TestR102clsbTypedGatewayOptionsMatchMap(t *testing.T) {
	zdr := true
	typed := &GatewayProviderOptions{Only: []string{"openai"}, Order: []string{"openai", "azure"}, ZeroDataRetention: &zdr, User: "u1"}
	asMap := map[string]interface{}{"only": []interface{}{"openai"}, "order": []interface{}{"openai", "azure"}, "zeroDataRetention": true, "user": "u1"}
	run := func(v interface{}) map[string]interface{} {
		return r102clsbCapture(t, func(p *Provider) error {
			m, _ := p.EmbeddingModel("openai/e")
			_, err := m.DoEmbed(context.Background(), "hi", &provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"gateway": v}})
			return err
		})
	}
	a, b := run(typed), run(asMap)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("typed body %v != map body %v", a, b)
	}
	if a["providerOptions"] == nil {
		t.Fatal("options not sent")
	}
}

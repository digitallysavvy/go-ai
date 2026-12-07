package anthropicaws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
)

// anthropic-aws has no option schema of its own: providerOptions.anthropic-aws
// is not read (TS uses the anthropic option parser with the "anthropic" key
// and the wrapper's own name), and the settings are read as given. Class A:
// nil settings fields and typed nil provider options behave as absent.
func TestR102clsaNilSettingsAndOptionsAreAbsent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	p, err := New(Config{WorkspaceID: "w", APIKey: "k", BaseURL: srv.URL, Headers: nil, HTTPClient: nil, CredentialProvider: nil, APIKeyFunc: nil, GenerateID: nil})
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*anthropic.ModelOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
	} {
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"anthropic": v, "anthropic-aws": v},
		})
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

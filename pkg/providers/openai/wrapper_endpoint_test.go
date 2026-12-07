package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A wrapper (NoAPIKey) never inherits the OpenAI endpoint: with an empty
// BaseURL every request fails before anything is sent, whatever OPENAI_BASE_URL
// holds, and APIKeyEnvVar must not name OPENAI_API_KEY.
func TestConfigNoAPIKeyNeverInheritsTheOpenAIEndpointOrKeyVariable(t *testing.T) {
	// Generated test fixture, not a credential.
	t.Setenv("OPENAI_API_KEY", "sk-"+"FAKE"+"wrapperendpointfixture")
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	gen := func(cfg Config) error {
		m, err := New(cfg).ChatModel("gpt-5")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		return err
	}
	_ = gen(Config{})
	if hits != 1 {
		t.Fatalf("control: the plain provider sent %d requests to OPENAI_BASE_URL, want 1", hits)
	}
	hits = 0
	for _, cfg := range []Config{{NoAPIKey: true}, {NoAPIKey: true, Name: "w"}, {NoAPIKey: true, APIKeyEnvVar: "OWN_KEY_VAR"}} {
		if err := gen(cfg); err == nil || !strings.Contains(err.Error(), "baseURL") {
			t.Errorf("empty BaseURL on a wrapper: err = %v, want the baseURL configuration error", err)
		}
	}
	if err := gen(Config{NoAPIKey: true, BaseURL: srv.URL, APIKeyEnvVar: "OPENAI_API_KEY"}); err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Errorf("APIKeyEnvVar naming the base variable: err = %v, want a configuration error", err)
	}
	if err := gen(Config{NoAPIKey: true, BaseURL: srv.URL, APIKeyEnvVar: "openai_api_key"}); err == nil || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Errorf("APIKeyEnvVar naming the base variable in another case: err = %v, want a configuration error", err)
	}
	if hits != 0 {
		t.Errorf("%d requests were sent by misconfigured wrappers", hits)
	}
}

package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// noAPIKeyFixture stands in for ANTHROPIC_API_KEY. Generated test fixture, not
// a credential. Built from parts so that no source literal matches a token
// pattern.
func noAPIKeyFixture() string { return "sk-" + "FAKE" + "noapikeyfixture-0123456789" }

// NoAPIKey marks a wrapper: ANTHROPIC_API_KEY is never sent, whatever
// UserAgentName holds (a restored config may lack it), and the field is not
// part of the serialised form, so stored data cannot unset it.
func TestConfigNoAPIKeyNeverForwardsTheAnthropicEnvKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", noAPIKeyFixture())
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		got = append(got, r.Header.Clone())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	send := func(cfg Config) {
		got = nil
		cfg.BaseURL = srv.URL
		m, err := New(cfg).LanguageModel("claude-sonnet-4-5")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	}
	leaked := func() bool {
		for _, h := range got {
			for _, vs := range h {
				for _, v := range vs {
					if strings.Contains(v, noAPIKeyFixture()) {
						return true
					}
				}
			}
		}
		return false
	}

	send(Config{})
	if len(got) == 0 || !leaked() {
		t.Fatalf("control: the plain provider must read ANTHROPIC_API_KEY (requests=%d)", len(got))
	}
	send(Config{NoAPIKey: true})
	if leaked() {
		t.Errorf("NoAPIKey: true still sent the Anthropic key")
	}
	data, err := json.Marshal(Config{NoAPIKey: true, UserAgentName: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(data)), "noapikey") {
		t.Errorf("NoAPIKey is serialised: %s", data)
	}
	var decoded Config
	if err := json.Unmarshal([]byte(`{"noAPIKey":false,"NoAPIKey":false}`), &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.NoAPIKey = true // what a wrapper deserialiser does after decoding
	send(decoded)
	if leaked() {
		t.Errorf("a decoded config with NoAPIKey set after decoding sent the Anthropic key")
	}
}

// A wrapper (NoAPIKey) never inherits the Anthropic endpoint: with an empty
// BaseURL every request fails before anything is sent, whatever
// ANTHROPIC_BASE_URL holds; and APIKeyEnvVar must not name the base variable.
func TestConfigNoAPIKeyNeverInheritsTheAnthropicEndpointOrKeyVariable(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", noAPIKeyFixture())
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	gen := func(cfg Config) error {
		m, err := New(cfg).LanguageModel("claude-sonnet-4-5")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		return err
	}
	// control: the plain provider uses ANTHROPIC_BASE_URL
	_ = gen(Config{})
	if hits != 1 {
		t.Fatalf("control: the plain provider sent %d requests to ANTHROPIC_BASE_URL, want 1", hits)
	}
	hits = 0
	for _, cfg := range []Config{
		{NoAPIKey: true},
		{NoAPIKey: true, APIKey: "own", UserAgentName: "w"},
		{NoAPIKey: true, APIKeyEnvVar: "OWN_KEY_VAR"},
	} {
		err := gen(cfg)
		if err == nil || !strings.Contains(err.Error(), "baseURL") {
			t.Errorf("empty BaseURL on a wrapper: err = %v, want the baseURL configuration error", err)
		}
	}
	err := gen(Config{NoAPIKey: true, BaseURL: srv.URL, APIKeyEnvVar: "ANTHROPIC_API_KEY"})
	if err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Errorf("APIKeyEnvVar naming the base variable: err = %v, want a configuration error", err)
	}
	if err := gen(Config{NoAPIKey: true, BaseURL: srv.URL, APIKeyEnvVar: "anthropic_api_key"}); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Errorf("APIKeyEnvVar naming the base variable in another case: err = %v, want a configuration error", err)
	}
	if hits != 0 {
		t.Errorf("%d requests were sent by misconfigured wrappers", hits)
	}
}

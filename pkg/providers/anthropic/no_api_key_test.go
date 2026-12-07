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

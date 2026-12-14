package providers_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/replicate"
)

// TS createOpenAI / createReplicate run validateBaseURL: a whitespace-only
// baseURL is an InvalidArgumentError "baseURL must be a non-empty string.".
// Go keeps New panic-free (v0.5.2 accepted these values) and reports the
// error on every request instead, like the request-time LoadAPIKeyError.
func TestWhitespaceOnlyBaseURLFailsAtRequestTime(t *testing.T) {
	check := func(name string, mk func() (provider.LanguageModel, error)) {
		t.Helper()
		var m provider.LanguageModel
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%s: New panicked: %v", name, r)
				}
			}()
			var err error
			if m, err = mk(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}()
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		var iae *providererrors.InvalidArgumentError
		if !errors.As(err, &iae) || iae.Field != "baseURL" || iae.Message != "baseURL must be a non-empty string." {
			t.Fatalf("%s: err = %v, want InvalidArgumentError baseURL must be a non-empty string.", name, err)
		}
	}
	check("openai", func() (provider.LanguageModel, error) {
		return openai.New(openai.Config{APIKey: "k", BaseURL: "   "}).LanguageModel("gpt-4o")
	})
	check("replicate", func() (provider.LanguageModel, error) {
		return replicate.New(replicate.Config{APIKey: "k", BaseURL: "  \t"}).LanguageModel("owner/model")
	})
	t.Setenv("OPENAI_BASE_URL", "   ")
	check("openai env", func() (provider.LanguageModel, error) {
		return openai.New(openai.Config{APIKey: "k"}).LanguageModel("gpt-4o")
	})
}

// A base URL with a scheme other than http or https is passed through as it was
// before the host check (a custom transport can serve "unix:///path"): the
// request reaches the transport with the URL as given. With the wrapper marker an
// explicit non-empty base URL of any scheme is the caller's stated endpoint.
func TestNonHTTPSchemeBaseURLPassesThroughToTheTransport(t *testing.T) {
	for _, base := range []string{"unix:///run/api.sock", "unix:/run/api.sock"} {
		for _, marker := range []bool{false, true} {
			var seen []string
			client := &http.Client{Transport: unixRecorder{func(r *http.Request) { seen = append(seen, r.URL.Scheme+" "+r.URL.String()) }}}
			ctx := context.Background()
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
			oai, _ := openai.New(openai.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker, HTTPClient: client}).ChatModel("gpt-5")
			ds, _ := deepseek.New(deepseek.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker, HTTPClient: client}).LanguageModel("deepseek-chat")
			an, _ := anthropic.New(anthropic.Config{APIKey: "k", BaseURL: base, NoAPIKey: marker, HTTPClient: client}).LanguageModel("claude-sonnet-4-5")
			for name, m := range map[string]provider.LanguageModel{"openai": oai, "deepseek": ds, "anthropic": an} {
				seen = nil
				_, _ = m.DoGenerate(ctx, opts)
				if len(seen) != 1 || !strings.HasPrefix(seen[0], "unix ") {
					t.Errorf("%s %q marker=%v: transport saw %v, want one unix request", name, base, marker, seen)
				}
			}
		}
	}
}

type unixRecorder struct{ f func(*http.Request) }

func (u unixRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	u.f(r)
	return nil, errors.New("recorded")
}

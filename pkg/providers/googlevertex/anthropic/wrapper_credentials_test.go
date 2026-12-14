package anthropic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestVertexAnthropicRejectsInvalidBaseURLBeforeModelCreation(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://direct-anthropic.example.test")
	for _, endpoint := range []string{"/", "https:///models", "   "} {
		t.Run(endpoint, func(t *testing.T) {
			p := New(Options{BaseURL: endpoint})
			model, err := p.LanguageModel("claude-sonnet-4-6")
			var argument *providererrors.InvalidArgumentError
			if model != nil || !errors.As(err, &argument) || argument.Field != "baseURL" {
				t.Fatalf("LanguageModel(%q) returned model %v and error %v, want a baseURL argument error", endpoint, model, err)
			}
		})
	}
}

func TestVertexAnthropicUsesOnlyWrapperCredentials(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", wrapperTestSecret("sk-ant-", "FAKEdirectProvider"))
	t.Setenv("ANTHROPIC_BASE_URL", "https://direct-anthropic.example.test")

	const baseURL = "https://wrapper.example.test"
	bearer := wrapperTestSecret("ya29.", "FAKEwrapperProvider")
	calls := 0
	client := &http.Client{Transport: wrapperTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close() //nolint:errcheck
		if want := baseURL + "/claude-sonnet-4-6:rawPredict"; req.URL.String() != want {
			t.Errorf("endpoint = %s, want %s", req.URL, want)
		}
		if req.Header.Get("X-Api-Key") != "" {
			t.Error("request carried a direct Anthropic API key")
		}
		if req.Header.Get("Authorization") != "Bearer "+bearer {
			t.Error("request lacks the wrapper bearer credential")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)),
			Request:    req,
		}, nil
	})}
	p := New(Options{
		BaseURL:    baseURL,
		AuthToken:  func(context.Context) (string, error) { return bearer, nil },
		HTTPClient: client,
	})
	model, err := p.LanguageModel("claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	result, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || result.Text != "ok" {
		t.Fatalf("transport calls = %d, text = %q", calls, result.Text)
	}
}

type wrapperTestTransport func(*http.Request) (*http.Response, error)

func (f wrapperTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func wrapperTestSecret(prefix, body string) string { return prefix + body }

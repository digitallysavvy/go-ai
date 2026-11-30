package mantle

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR109provMantleBearerAuthorizationOnTheWire: with NoAPIKey on the wrapped
// OpenAI client, a bearer token (APIKey, APIKeyFunc, the environment) is still
// the Authorization header of chat and responses calls, whatever
// OPENAI_API_KEY holds; SigV4 mode sends no Bearer header.
func TestR109provMantleBearerAuthorizationOnTheWire(t *testing.T) {
	cases := []struct {
		name string
		env  string
		set  func() ProviderSettings
		want string // Authorization prefix
	}{
		{"apikey", "", func() ProviderSettings { return ProviderSettings{APIKey: "tok-1"} }, "Bearer tok-1"},
		{"apikeyfunc", "", func() ProviderSettings {
			return ProviderSettings{APIKeyFunc: func(context.Context) (string, error) { return "tok-2", nil }}
		}, "Bearer tok-2"},
		{"env", "tok-3", func() ProviderSettings { return ProviderSettings{} }, "Bearer tok-3"},
		{"sigv4", "", func() ProviderSettings { return ProviderSettings{AccessKeyID: "AKID", SecretAccessKey: "secret"} }, "AWS4-HMAC-SHA256"},
	}
	for _, c := range cases {
		for _, kind := range []string{"chat", "responses"} {
			t.Run(c.name+"/"+kind, func(t *testing.T) {
				t.Setenv("OPENAI_API_KEY", "sk-not-used")
				t.Setenv("AWS_BEARER_TOKEN_BEDROCK", c.env)
				for _, e := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
					t.Setenv(e, "")
				}
				var auth string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					auth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{}`))
				}))
				defer srv.Close()
				s := c.set()
				s.BaseURL, s.Region = srv.URL+"/v1", "us-east-1"
				p := New(s)
				var lm provider.LanguageModel
				var err error
				if kind == "chat" {
					lm, err = p.Chat("openai.gpt-oss-120b-1:0")
				} else {
					lm, err = p.Responses("openai.gpt-oss-120b-1:0")
				}
				if err != nil {
					t.Fatal(err)
				}
				_, _ = lm.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
				if !strings.HasPrefix(auth, c.want) || strings.Contains(auth, "sk-not-used") {
					t.Errorf("Authorization = %q, want prefix %q", auth, c.want)
				}
			})
		}
	}
}

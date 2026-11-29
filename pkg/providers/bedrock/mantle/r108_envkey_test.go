package mantle

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
)

// r108envkeyFakeSecret builds a fake OpenAI-shaped key from parts so no single
// literal looks like a token.
func r108envkeyFakeSecret() string {
	return "sk" + "-" + "proj" + "-" + "FAKE" + "r108envkeyLEAKvalue123456"
}

type r108envkeyCapture struct {
	mu   sync.Mutex
	pre  []string // dumps of what the SigV4 transport receives
	wire []string // dumps of what reaches the server
}

func (c *r108envkeyCapture) dumpReq(r *http.Request, body string) string {
	var b strings.Builder
	b.WriteString(r.URL.String() + "\n")
	for k, vs := range r.Header {
		for _, v := range vs {
			b.WriteString(k + ": " + v + "\n")
		}
	}
	b.WriteString(body)
	return b.String()
}

// preSigning wraps the transport the OpenAI client calls, so it sees every
// header before SigV4 (or the bearer token) replaces Authorization.
type r108envkeyPre struct {
	c    *r108envkeyCapture
	next http.RoundTripper
}

func (p r108envkeyPre) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		r.Body = io.NopCloser(strings.NewReader(body))
	}
	p.c.mu.Lock()
	p.c.pre = append(p.c.pre, p.c.dumpReq(r, body))
	p.c.mu.Unlock()
	return p.next.RoundTrip(r)
}

func TestR108envkeyMantleIgnoresOpenAIEnvironment(t *testing.T) {
	fake := r108envkeyFakeSecret()
	chatJSON := `{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	respJSON := `{"id":"r","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

	type mode struct {
		name     string
		settings func() ProviderSettings
		wantErr  string // substring of Mantle's own error; "" means the call must succeed
	}
	modes := []mode{
		{"bearer", func() ProviderSettings { return ProviderSettings{APIKey: "tok"} }, ""},
		{"bearer-func", func() ProviderSettings {
			return ProviderSettings{APIKeyFunc: func(context.Context) (string, error) { return "tok", nil }}
		}, ""},
		{"sigv4-static", func() ProviderSettings { return ProviderSettings{AccessKeyID: "AKID", SecretAccessKey: "secret"} }, ""},
		{"sigv4-provider", func() ProviderSettings {
			return ProviderSettings{CredentialProvider: func(context.Context) (bedrock.Credentials, error) {
				return bedrock.Credentials{AccessKeyID: "AKID", SecretAccessKey: "secret"}, nil
			}}
		}, ""},
		// No bearer token and no AWS credentials: TS falls back to SigV4 and
		// fails with the AWS credentials error, never an OpenAI one.
		{"no-credentials", func() ProviderSettings { return ProviderSettings{} }, "AWS SigV4 authentication requires AWS credentials"},
	}
	for _, openaiEnv := range []string{"", fake} {
		for _, m := range modes {
			for _, kind := range []string{"chat", "responses"} {
				for _, stream := range []bool{false, true} {
					name := m.name + "/" + kind + "/openaiEnv=" + map[bool]string{false: "empty", true: "set"}[openaiEnv != ""]
					if stream {
						name += "/stream"
					}
					t.Run(name, func(t *testing.T) {
						t.Setenv("OPENAI_API_KEY", openaiEnv)
						t.Setenv("OPENAI_BASE_URL", "")
						t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
						for _, e := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
							t.Setenv(e, "")
						}
						c := &r108envkeyCapture{}
						srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							b, _ := io.ReadAll(r.Body)
							c.mu.Lock()
							c.wire = append(c.wire, c.dumpReq(r, string(b)))
							c.mu.Unlock()
							if stream {
								w.Header().Set("Content-Type", "text/event-stream")
								_, _ = w.Write([]byte("data: [DONE]\n\n"))
								return
							}
							w.Header().Set("Content-Type", "application/json")
							if kind == "responses" {
								_, _ = w.Write([]byte(respJSON))
							} else {
								_, _ = w.Write([]byte(chatJSON))
							}
						}))
						defer srv.Close()

						s := m.settings()
						s.BaseURL, s.Region = srv.URL+"/v1", "us-east-1"
						p := New(s)
						p.httpClient.Transport = r108envkeyPre{c: c, next: p.httpClient.Transport}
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
						opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
						var callErr error
						if stream {
							var st provider.TextStream
							st, callErr = lm.DoStream(context.Background(), opts)
							if callErr == nil {
								for {
									if _, nerr := st.Next(); nerr != nil {
										break
									}
								}
								_ = st.Close()
							}
						} else {
							_, callErr = lm.DoGenerate(context.Background(), opts)
						}

						if m.wantErr != "" {
							if callErr == nil || !strings.Contains(callErr.Error(), m.wantErr) {
								t.Errorf("want Mantle error %q, got %v", m.wantErr, callErr)
							}
							if len(c.wire) != 0 {
								t.Errorf("a request reached the server without credentials")
							}
						} else if len(c.wire) == 0 {
							t.Errorf("no request reached the server: %v", callErr)
						}
						if callErr != nil && strings.Contains(callErr.Error(), "OpenAI") {
							t.Errorf("error names OpenAI: %v", callErr)
						}
						c.mu.Lock()
						defer c.mu.Unlock()
						for _, d := range append(append([]string{}, c.pre...), c.wire...) {
							if fake != "" && strings.Contains(d, fake) {
								t.Errorf("OpenAI key leaked:\n%s", strings.ReplaceAll(d, fake, "<FAKE>"))
							}
						}
					})
				}
			}
		}
	}
}

func TestR108envkeyMantleEmbeddingUnsupported(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", r108envkeyFakeSecret())
	if _, err := New(ProviderSettings{Region: "us-east-1"}).EmbeddingModel("x"); err == nil {
		t.Fatal("Mantle exposes no embedding model")
	}
}

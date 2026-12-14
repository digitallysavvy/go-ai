package providers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/azure"
	"github.com/digitallysavvy/go-ai/pkg/providers/baseten"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	"github.com/digitallysavvy/go-ai/pkg/providers/cerebras"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepinfra"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/subquadratic"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
)

// Wrapper providers built on openai.New must never send OPENAI_API_KEY to
// their own service when they have no key of their own.
func TestWrapperProvidersDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	for _, env := range []string{"CEREBRAS_API_KEY", "DEEPINFRA_API_KEY", "BASETEN_API_KEY", "VERCEL_API_KEY", "GOOGLE_VERTEX_ACCESS_TOKEN"} {
		t.Setenv(env, "")
	}

	var mu sync.Mutex
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	type lm interface {
		LanguageModel(string) (provider.LanguageModel, error)
	}
	cases := map[string]lm{
		"cerebras":     cerebras.New(cerebras.Config{BaseURL: srv.URL}),
		"deepinfra":    deepinfra.New(deepinfra.Config{BaseURL: srv.URL}),
		"baseten":      baseten.New(baseten.Config{BaseURL: srv.URL}),
		"subquadratic": subquadratic.New(subquadratic.Config{BaseURL: srv.URL}),
		"vercel":       vercel.New(vercel.Config{BaseURL: srv.URL}),
		"vertex maas": googlevertex.NewMaaS(googlevertex.MaaSConfig{
			Project: "p", Location: "us-central1", BaseURL: srv.URL,
			AuthToken: func(context.Context) (string, error) { return "", nil },
		}),
	}
	for name, p := range cases {
		mu.Lock()
		auth = nil
		mu.Unlock()
		model, err := p.LanguageModel("m")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, genErr := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		mu.Lock()
		got := append([]string(nil), auth...)
		mu.Unlock()
		// v0.6.0 fails a keyless call with a LoadAPIKeyError before sending
		// anything (TS loadApiKey); v0.5.3 sent it without a key.
		if len(got) == 0 && !providererrors.IsLoadAPIKeyError(genErr) {
			t.Errorf("%s: no request and no LoadAPIKeyError: %v", name, genErr)
		}
		for _, a := range got {
			if strings.Contains(a, "sk-openai-leak") {
				t.Errorf("%s sent the OpenAI key: %q", name, a)
			}
		}
	}
}

// A wrapper still reads its own environment variable.
func TestWrapperProvidersReadOwnKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-openai-leak")
	t.Setenv("CEREBRAS_API_KEY", "csk")
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	model, _ := cerebras.New(cerebras.Config{BaseURL: srv.URL}).LanguageModel("m")
	_, _ = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if got != "Bearer csk" {
		t.Fatalf("Authorization = %q", got)
	}
}

// leakFixtureKey is a fixture standing in for OPENAI_API_KEY. Generated test
// fixture, not a credential. Built from parts so that no source literal matches
// a token pattern.
func leakFixtureKey() string { return "sk-" + "FAKEopenaiLeakFixture0123456789" }

type headerCapture struct {
	mu   sync.Mutex
	seen []http.Header
}

func (c *headerCapture) add(h http.Header) {
	c.mu.Lock()
	c.seen = append(c.seen, h.Clone())
	c.mu.Unlock()
}

type roundTripFn func(*http.Request) (*http.Response, error)

func (f roundTripFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const leakChatBody = `{"id":"1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
const leakResponsesBody = `{"id":"r","object":"response","created_at":1,"status":"completed","model":"m","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
const leakCompletionBody = `{"id":"1","object":"text_completion","model":"m","choices":[{"index":0,"text":"hi","finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func leakCall(t *testing.T, model provider.LanguageModel) {
	t.Helper()
	if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err != nil {
		t.Logf("DoGenerate: %v", err) // the canned body may not satisfy every model; the request is what counts
	}
}

func assertNoLeak(t *testing.T, name string, headers []http.Header) {
	t.Helper()
	if len(headers) == 0 {
		t.Fatalf("%s: no request reached the server", name)
	}
	for _, h := range headers {
		for k, vs := range h {
			for _, v := range vs {
				if strings.Contains(v, leakFixtureKey()) {
					t.Errorf("%s sent the OpenAI key in %s: %q", name, k, v)
				}
			}
		}
	}
}

// Bedrock Mantle in SigV4 mode, Chat and Responses: no Authorization: Bearer
// from the wrapped OpenAI client reaches the signer (the request is signed, its
// SignedHeaders do not list authorization) and OPENAI_API_KEY is never sent.
func TestMantleSigV4DoesNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	for _, kind := range []string{"chat", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			base := roundTripFn(func(r *http.Request) (*http.Response, error) {
				c.add(r.Header)
				body := leakChatBody
				if kind == "responses" {
					body = leakResponsesBody
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			p := mantle.New(mantle.ProviderSettings{Region: "us-east-1", AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secretexample", HTTPClient: &http.Client{Transport: base}})
			var model provider.LanguageModel
			var err error
			if kind == "chat" {
				model, err = p.Chat("openai.gpt-oss-20b-1:0")
			} else {
				model, err = p.Responses("openai.gpt-oss-20b-1:0")
			}
			if err != nil {
				t.Fatal(err)
			}
			leakCall(t, model)
			assertNoLeak(t, "mantle "+kind, c.seen)
			for _, h := range c.seen {
				auth := h.Get("Authorization")
				if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256") {
					t.Errorf("Authorization = %q, want a SigV4 signature", auth)
				}
				signed := strings.SplitN(strings.SplitN(auth, "SignedHeaders=", 2)[1], ",", 2)[0]
				if strings.Contains(";"+signed+";", ";authorization;") {
					t.Errorf("SignedHeaders %q contains authorization", signed)
				}
			}
		})
	}
}

func leakAzureServer(t *testing.T, c *headerCapture, body string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.add(r.Header)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Azure Completion and Responses models (built from the provider, and restored
// from a serialized model) never send OPENAI_API_KEY: they carry Azure's own key
// header, or none.
func TestAzureModelsDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AZURE_API_KEY", "")
	for _, kind := range []string{"completion", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			body := leakCompletionBody
			if kind == "responses" {
				body = leakResponsesBody
			}
			srv := leakAzureServer(t, &c, body)
			p, err := azure.New(azure.Config{APIKey: "azure-fixture-key", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var model provider.LanguageModel
			if kind == "completion" {
				model, err = p.CompletionModel("dep")
			} else {
				model, err = p.ResponsesModel("dep")
			}
			if err != nil {
				t.Fatal(err)
			}
			leakCall(t, model)
			assertNoLeak(t, "azure "+kind, c.seen)
		})
	}
}

// The deserialisation paths of Azure (completion and responses) build their
// openai.Config from the serialized config: OPENAI_API_KEY is not sent either,
// with or without a key in the serialized config. (A config restored without
// Azure's name fell back to OPENAI_API_KEY before the deserialisers set
// NoAPIKey.)
func TestAzureDeserializedModelsDoNotSendOpenAIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", leakFixtureKey())
	t.Setenv("AZURE_API_KEY", "")
	for _, kind := range []string{"completion", "responses"} {
		t.Run(kind, func(t *testing.T) {
			var c headerCapture
			body := leakCompletionBody
			if kind == "responses" {
				body = leakResponsesBody
			}
			srv := leakAzureServer(t, &c, body)
			p, err := azure.New(azure.Config{APIKey: "azure-fixture-key", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var model provider.LanguageModel
			if kind == "completion" {
				model, err = p.CompletionModel("dep")
			} else {
				model, err = p.ResponsesModel("dep")
			}
			if err != nil {
				t.Fatal(err)
			}
			sm, ok := model.(provider.SerializableModel)
			if !ok {
				t.Skipf("%T is not serializable", model)
			}
			serialized := sm.Serialize()
			// the serialized config as a workflow boundary would carry it, and a
			// stripped variant without any credential-looking field
			var asSerialized map[string]interface{}
			raw, _ := json.Marshal(serialized.Config)
			_ = json.Unmarshal(raw, &asSerialized)
			for name, cfg := range map[string]map[string]interface{}{"as serialized": asSerialized, "no key": {"baseURL": srv.URL}} {
				c.seen = nil
				restored, err := provider.DeserializeModel(provider.SerializedModel{Provider: serialized.Provider, ModelID: serialized.ModelID, Config: cfg})
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				leakCall(t, restored)
				if len(c.seen) == 0 {
					t.Logf("%s: no request (keyless restore fails before sending)", name)
					continue
				}
				assertNoLeak(t, "azure restored "+kind+" "+name, c.seen)
			}
		})
	}
}

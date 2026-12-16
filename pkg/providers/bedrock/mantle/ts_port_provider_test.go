package mantle

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts.
//
// TS mocks the OpenAI model constructors and the two fetch factories and
// asserts the constructor calls (a vi.mock call assertion). Go has no
// injectable constructor, so each case asserts the observable decision: the
// model's Provider() name, the request URL, headers and credentials that the
// model sends through a capturing http.RoundTripper. Fetch-factory call
// assertions become assertions on the request (bearer header and no signature,
// or the SigV4 credential scope).

type tsmCapture struct {
	req *http.Request
}

func (c *tsmCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	c.req = req
	return nil, errors.New("captured")
}

// tsmFakeSecret: generated test fixture, not a credential.
func tsmFakeSecret() string { return "test-secret-" + "FAKE" }

func tsmSettings(c *tsmCapture) ProviderSettings {
	return ProviderSettings{Region: "us-east-1", AccessKeyID: "test-key", SecretAccessKey: tsmFakeSecret(), HTTPClient: &http.Client{Transport: c}}
}

func tsmChatURL(t *testing.T, s ProviderSettings, c *tsmCapture, modelID string) string {
	t.Helper()
	m, err := New(s).Chat(modelID)
	if err != nil {
		t.Fatal(err)
	}
	c.req = nil
	_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	if c.req == nil {
		t.Fatal("no request")
	}
	return c.req.URL.String()
}

func TestTSPortMantleProvider(t *testing.T) {
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should create a chat model with default settings
	t.Run("chat model default settings", func(t *testing.T) {
		m, err := New(tsmSettings(&tsmCapture{})).LanguageModel("openai.gpt-oss-20b")
		if err != nil {
			t.Fatal(err)
		}
		// TS asserts the constructor config: provider 'bedrock-mantle.chat' (url, headers, fetch are function
		// values with no Go observable other than the request, covered by the URL and header cases below).
		if m.Provider() != "bedrock-mantle.chat" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should create a chat model via .chat()
	t.Run("chat model via Chat", func(t *testing.T) {
		m, err := New(tsmSettings(&tsmCapture{})).Chat("openai.gpt-oss-20b")
		if err != nil {
			t.Fatal(err)
		}
		if m.Provider() != "bedrock-mantle.chat" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should alias .languageModel() to chat model
	t.Run("LanguageModel aliases chat", func(t *testing.T) {
		m, err := New(tsmSettings(&tsmCapture{})).LanguageModel("test-model")
		if err != nil {
			t.Fatal(err)
		}
		if m.Provider() != "bedrock-mantle.chat" || m.ModelID() != "test-model" {
			t.Fatalf("provider = %q model = %q", m.Provider(), m.ModelID())
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should create a responses model via .responses()
	t.Run("responses model", func(t *testing.T) {
		m, err := New(tsmSettings(&tsmCapture{})).Responses("test-model")
		if err != nil {
			t.Fatal(err)
		}
		// supportsWebSearchSourcesInclude: false is a constructor option with no observable in this test; the
		// assertion made is the provider name.
		if m.Provider() != "bedrock-mantle.responses" {
			t.Fatalf("provider = %q", m.Provider())
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should use default base URL with region
	t.Run("default base URL with region", func(t *testing.T) {
		c := &tsmCapture{}
		s := tsmSettings(c)
		s.Region = "us-west-2"
		m, err := New(s).Responses("test-model")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if c.req == nil || c.req.URL.String() != "https://bedrock-mantle.us-west-2.api.aws/v1/responses" {
			t.Fatalf("request = %v", c.req)
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should use the OpenAI route for models served under /openai/v1
	t.Run("OpenAI route", func(t *testing.T) {
		c := &tsmCapture{}
		s := tsmSettings(c)
		s.Region = "us-west-2"
		const base = "https://bedrock-mantle.us-west-2.api.aws/openai/v1"
		if got := tsmChatURL(t, s, c, "openai.gpt-6-sol"); got != base+"/chat/completions" {
			t.Fatalf("chat url = %q", got)
		}
		m, err := New(s).Responses("openai.gpt-6-luna")
		if err != nil {
			t.Fatal(err)
		}
		c.req = nil
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if c.req == nil || c.req.URL.String() != base+"/responses" {
			t.Fatalf("responses request = %v", c.req)
		}
		for _, id := range []string{"openai.gpt-5.6-sol", "google.gemma-4-31b", "xai.grok-4.3"} {
			if got := tsmChatURL(t, s, c, id); got != base+"/chat/completions" {
				t.Fatalf("%s url = %q", id, got)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should use the default route for gpt-oss and other models
	t.Run("default route", func(t *testing.T) {
		c := &tsmCapture{}
		s := tsmSettings(c)
		s.Region = "us-west-2"
		for _, id := range []string{"openai.gpt-oss-120b", "openai.gpt-oss-safeguard-20b", "google.gemma-3-27b-it", "qwen.qwen3-32b"} {
			if got := tsmChatURL(t, s, c, id); got != "https://bedrock-mantle.us-west-2.api.aws/v1/chat/completions" {
				t.Fatalf("%s url = %q", id, got)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should pass custom baseURL to the model when created
	t.Run("custom baseURL", func(t *testing.T) {
		c := &tsmCapture{}
		s := tsmSettings(c)
		s.BaseURL = "https://custom-mantle.example.com/v1"
		const want = "https://custom-mantle.example.com/v1/chat/completions"
		for _, id := range []string{"test-model", "openai.gpt-6-sol"} {
			if got := tsmChatURL(t, s, c, id); got != want {
				t.Fatalf("%s url = %q", id, got)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should include custom headers with user-agent suffix
	t.Run("custom headers and user agent", func(t *testing.T) {
		c := &tsmCapture{}
		s := tsmSettings(c)
		s.Headers = map[string]string{"Custom-Header": "custom-value"}
		tsmChatURL(t, s, c, "test-model")
		if c.req.Header.Get("Custom-Header") != "custom-value" || !strings.Contains(c.req.Header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", c.req.Header)
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should use createApiKeyFetchFunction when apiKey is provided
	t.Run("API key uses bearer authentication", func(t *testing.T) {
		c := &tsmCapture{}
		tsmChatURL(t, ProviderSettings{Region: "us-east-1", APIKey: "test-api-key", HTTPClient: &http.Client{Transport: c}}, c, "test-model")
		h := c.req.Header
		if h.Get("Authorization") != "Bearer test-api-key" || h.Get("X-Amz-Date") != "" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should use createSigV4FetchFunction with bedrock-mantle service when no apiKey
	t.Run("SigV4 with bedrock-mantle service", func(t *testing.T) {
		c := &tsmCapture{}
		tsmChatURL(t, tsmSettings(c), c, "test-model")
		auth := c.req.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=test-key/") || !strings.Contains(auth, "/us-east-1/bedrock-mantle/aws4_request") || strings.HasPrefix(auth, "Bearer") {
			t.Fatalf("authorization = %q", auth)
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should throw NoSuchModelError for embeddingModel
	t.Run("embedding model unsupported", func(t *testing.T) {
		_, err := New(tsmSettings(&tsmCapture{})).EmbeddingModel("invalid-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) {
			t.Fatalf("err = %v", err)
		}
	})
	// TS: packages/amazon-bedrock/src/mantle/bedrock-mantle-provider.test.ts :: bedrock-mantle-provider > should throw NoSuchModelError for imageModel
	t.Run("image model unsupported", func(t *testing.T) {
		_, err := New(tsmSettings(&tsmCapture{})).ImageModel("invalid-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) {
			t.Fatalf("err = %v", err)
		}
	})
}

package anthropic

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

// Ports of the construction, endpoint, header and URL cases of
// packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts.
//
// TS mocks AnthropicLanguageModel and asserts constructor config (baseURL,
// headers(), buildRequestUrl(base, isStreaming)) with vi.mock call assertions.
// Go has no injectable constructor, so each case asserts the request that the
// model sends through a capturing http.RoundTripper: the URL (scheme, host and
// request URI), and its headers. The TS mocked loadSetting returning
// 'us-east-1' is the Region option here.

type tspaCapture struct {
	url    string
	header http.Header
}

func (c *tspaCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	c.url = req.URL.Scheme + "://" + req.URL.Host + req.URL.EscapedPath()
	c.header = req.Header.Clone()
	return nil, errors.New("captured")
}

func tspaRequest(t *testing.T, cfg Config, modelID string, stream bool) *tspaCapture {
	t.Helper()
	for _, k := range []string{"AWS_BEARER_TOKEN_BEDROCK", "AWS_REGION", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME"} {
		t.Setenv(k, "")
	}
	c := &tspaCapture{}
	cfg.HTTPClient = &http.Client{Transport: c}
	m, err := New(cfg).LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
	if stream {
		_, _ = m.DoStream(context.Background(), opts)
	} else {
		_, _ = m.DoGenerate(context.Background(), opts)
	}
	if c.url == "" {
		t.Fatal("no request")
	}
	return c
}

func TestTSPortBedrockAnthropicProvider(t *testing.T) {
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should build correct URL for non-streaming requests
	t.Run("non-streaming URL", func(t *testing.T) {
		c := tspaRequest(t, Config{Region: "us-east-1", BearerToken: "t"}, "anthropic.claude-3-sonnet-20240229-v1:0", false)
		if want := "https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-3-sonnet-20240229-v1%3A0/invoke"; c.url != want {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should build correct URL for streaming requests
	t.Run("streaming URL", func(t *testing.T) {
		c := tspaRequest(t, Config{Region: "us-east-1", BearerToken: "t"}, "anthropic.claude-3-sonnet-20240229-v1:0", true)
		if want := "https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-3-sonnet-20240229-v1%3A0/invoke-with-response-stream"; c.url != want {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should handle models with us. prefix for inference profiles
	t.Run("us. prefix inference profile URL", func(t *testing.T) {
		c := tspaRequest(t, Config{Region: "us-east-1", BearerToken: "t"}, "us.anthropic.claude-3-5-sonnet-20240620-v1:0", false)
		if want := "https://bedrock-runtime.us-east-1.amazonaws.com/model/us.anthropic.claude-3-5-sonnet-20240620-v1%3A0/invoke"; c.url != want {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should pass custom baseURL without loading a region
	t.Run("custom baseURL without region", func(t *testing.T) {
		c := tspaRequest(t, Config{BearerToken: "test-api-key", BaseURL: "https://custom-bedrock.amazonaws.com"}, "test-model-id", false)
		if !strings.HasPrefix(c.url, "https://custom-bedrock.amazonaws.com/model/") {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > prefers the service-specific endpoint over the global endpoint without loading a region
	t.Run("service endpoint over global", func(t *testing.T) {
		t.Setenv("AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "https://runtime.example.com/")
		t.Setenv("AWS_ENDPOINT_URL", "https://global.example.com")
		cfg := Config{BearerToken: "test-api-key"}
		c := &tspaCapture{}
		cfg.HTTPClient = &http.Client{Transport: c}
		m, err := New(cfg).LanguageModel("test-model-id")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
		if !strings.HasPrefix(c.url, "https://runtime.example.com/model/") {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > resolves the Bedrock Runtime endpoint for an AWS ISO region
	t.Run("ISO region endpoint", func(t *testing.T) {
		c := tspaRequest(t, Config{Region: "us-iso-east-1", BearerToken: "t"}, "test-model-id", false)
		if !strings.HasPrefix(c.url, "https://bedrock-runtime.us-iso-east-1.c2s.ic.gov/model/") {
			t.Fatalf("url = %q", c.url)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should pass custom headers wrapped in a function with user-agent suffix
	t.Run("custom headers and user agent", func(t *testing.T) {
		c := tspaRequest(t, Config{Region: "us-east-1", BearerToken: "t", Headers: map[string]string{"Custom-Header": "custom-value"}}, "test-model-id", false)
		if c.header.Get("Custom-Header") != "custom-value" || !strings.Contains(c.header.Get("User-Agent"), "ai-sdk-amazon-bedrock/") {
			t.Fatalf("headers = %v", c.header)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should throw NoSuchModelError for embeddingModel
	t.Run("embedding model unsupported", func(t *testing.T) {
		_, err := New(Config{Region: "us-east-1", BearerToken: "t"}).EmbeddingModel("invalid-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) {
			t.Fatalf("err = %v", err)
		}
	})
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-provider.test.ts :: amazon-bedrock-anthropic-provider > should throw NoSuchModelError for imageModel
	t.Run("image model unsupported", func(t *testing.T) {
		_, err := New(Config{Region: "us-east-1", BearerToken: "t"}).ImageModel("invalid-model-id")
		var nsm *providererrors.NoSuchModelError
		if !errors.As(err, &nsm) {
			t.Fatalf("err = %v", err)
		}
	})
}

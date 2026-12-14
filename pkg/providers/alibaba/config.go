package alibaba

import (
	"fmt"
	stdhttp "net/http"
	"os"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Config contains configuration for the Alibaba Cloud (DashScope) provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Alibaba Cloud API key
	// Can be obtained from https://dashscope.console.aliyun.com/
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the chat API (optional)
	// Default: https://dashscope-intl.aliyuncs.com/compatible-mode/v1
	// This is the OpenAI-compatible endpoint for Qwen models
	BaseURL string

	// VideoBaseURL is the base URL for the video API (optional)
	// Default: https://dashscope-intl.aliyuncs.com
	// This is the DashScope native endpoint for Wan video models
	VideoBaseURL string

	// EmbeddingBaseURL is the base URL for the embedding API (optional)
	// Default: https://dashscope-intl.aliyuncs.com/api/v1
	// This is the DashScope native endpoint for embedding models
	EmbeddingBaseURL string

	// IncludeUsage sends stream_options.include_usage on streaming chat
	// requests so token usage arrives in the final chunk (TS includeUsage).
	// nil means the TS default, true.
	IncludeUsage *bool `json:"includeUsage,omitempty"`

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`
}

// NewConfig creates a new Alibaba Cloud provider configuration
// If apiKey is empty, it attempts to load from the ALIBABA_API_KEY environment variable
func NewConfig(apiKey string) (Config, error) {
	if apiKey == "" {
		apiKey = os.Getenv("ALIBABA_API_KEY")
	}

	if apiKey == "" {
		return Config{}, fmt.Errorf("Alibaba API key is required. Set ALIBABA_API_KEY environment variable or provide it in Config") //nolint:staticcheck // leading proper noun (provider/brand name), not a capitalization issue
	}

	return Config{
		APIKey: apiKey,
	}, nil
}

// Validate checks if the configuration is valid
func (c Config) Validate() error {
	if c.APIKey == "" {
		return fmt.Errorf("API key is required")
	}
	return nil
}

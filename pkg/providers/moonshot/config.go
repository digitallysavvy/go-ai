package moonshot

import (
	"fmt"
	stdhttp "net/http"
	"os"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Config contains configuration for the Moonshot AI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Moonshot API key
	// Can be obtained from https://platform.moonshot.cn/
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the API (optional)
	// Default: https://api.moonshot.ai/v1
	BaseURL string

	// ProviderName is the model's provider id (TS model `config.provider`).
	// Default "moonshotai.chat". The text before the first "." (trimmed) is
	// the provider-options namespace the model reads (alongside
	// "moonshot" and "moonshotai") and the providerMetadata key it writes.
	ProviderName string

	// Headers are custom HTTP headers sent with every request (TS provider
	// settings `headers`).
	Headers map[string]string `json:"headers,omitempty"`
}

// NewConfig creates a new Moonshot provider configuration
// If apiKey is empty, it attempts to load from the MOONSHOT_API_KEY environment variable
func NewConfig(apiKey string) (Config, error) {
	if apiKey == "" {
		apiKey = os.Getenv("MOONSHOT_API_KEY")
	}

	if apiKey == "" {
		return Config{}, fmt.Errorf("moonshot API key is required. Set MOONSHOT_API_KEY environment variable or provide it in Config")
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

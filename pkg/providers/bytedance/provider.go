package bytedance

import (
	"fmt"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	stdhttp "net/http"
	"os"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

const defaultBaseURL = "https://ark.ap-southeast.bytepluses.com/api/v3"

// Provider implements the provider.Provider interface for ByteDance (Volcengine)
type Provider struct {
	config Config
	client *internalhttp.Client

	// reqHeaders are the default headers (Authorization, Content-Type, plus
	// any Config.Headers) applied to every request. VideoModel.DoStatus
	// polls status through fileutil (not the internalhttp.Client), so it
	// needs these to forward credentials the same way DoStart's client-based
	// POST does.
	reqHeaders map[string]string
}

// Config contains configuration for the ByteDance provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the ByteDance Ark API key.
	// If empty, will use BYTEDANCE_API_KEY or ARK_API_KEY environment variable.
	APIKey string

	// BaseURL is the base URL for the ByteDance API (optional).
	// Defaults to https://ark.ap-southeast.bytepluses.com/api/v3
	BaseURL string

	// Headers are additional headers to include in requests
	Headers map[string]string
}

// New creates a new ByteDance provider with the given configuration
func New(cfg Config) (*Provider, error) {
	// TS withoutTrailingSlash(baseURL): a trailing "/" must not double up with request paths.
	cfg.BaseURL = providerutils.WithoutTrailingSlash(cfg.BaseURL)
	apiKey := cfg.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("BYTEDANCE_API_KEY")
	}
	if apiKey == "" {
		apiKey = os.Getenv("ARK_API_KEY")
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	cfg.APIKey = apiKey
	cfg.BaseURL = baseURL

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	if apiKey != "" {
		headers["Authorization"] = "Bearer " + apiKey
	}
	// A config header of any spelling wins (TS {...defaults,
	// ...options.headers} lower-cased in entry order).
	headers = internalhttp.MergeHeaders(headers, cfg.Headers)

	p := &Provider{
		config:     cfg,
		reqHeaders: headers,
	}
	p.client = internalhttp.NewClient(internalhttp.Config{
		HTTPClient: cfg.HTTPClient,
		BaseURL:    baseURL,
		Headers:    headers,
		// TS loadApiKey runs per request (ARK_API_KEY): a missing key is a
		// LoadAPIKeyError, not a constructor error.
		HeadersFunc: p.authHeader,
	})
	return p, nil
}

// authHeader resolves the Authorization header for one request (TS
// getHeaders' loadApiKey, run per request): the configured key, else
// BYTEDANCE_API_KEY, else ARK_API_KEY, read now. nil when Config.Headers
// already carries Authorization.
func (p *Provider) authHeader() (map[string]string, error) {
	key := p.config.APIKey
	if key == "" {
		key = providerutils.APIKeyOrEnv("", "BYTEDANCE_API_KEY")
	}
	return providerutils.RequestAuthHeader(p.config.Headers, key, "ARK_API_KEY", "ByteDance ModelArk", "Authorization", "Bearer ")
}

// requestHeaders is TS getHeaders() for requests sent outside the client
// (the status poll): {Authorization, Content-Type, ...Config.Headers}, with
// the key loaded per request.
func (p *Provider) requestHeaders() (map[string]string, error) {
	auth, err := p.authHeader()
	if err != nil {
		return nil, err
	}
	return internalhttp.MergeHeaders(auth, map[string]string{"Content-Type": "application/json"}, p.config.Headers), nil
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "bytedance"
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "languageModel")
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns a Seedream image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required")
	}
	return newImageModel(p, modelID), nil
}

// VideoModel returns a video generation model by ID
func (p *Provider) VideoModel(modelID string) (provider.VideoModelV3, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID is required")
	}
	return newVideoModel(p, modelID), nil
}

// SpeechModel returns a speech synthesis model by ID
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

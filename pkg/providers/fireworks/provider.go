package fireworks

import (
	"context"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	stdhttp "net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for Fireworks AI
type Provider struct {
	config Config
	client *http.Client
}

// Config contains configuration for the Fireworks AI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Fireworks AI API key
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the Fireworks AI API (optional)
	BaseURL string

	// ImagePollIntervalMs is the interval between poll attempts for async image
	// generation models (e.g. flux-kontext-*). Defaults to 500ms.
	ImagePollIntervalMs int

	// ImagePollTimeoutMs is the maximum duration to wait for async image generation
	// to complete. Defaults to 120000ms (2 minutes).
	ImagePollTimeoutMs int

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`
}

// New creates a new Fireworks AI provider with the given configuration
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the FIREWORKS_API_KEY environment variable.
	if cfg.APIKeyFunc == nil {
		cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "FIREWORKS_API_KEY")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.fireworks.ai/inference"
	}
	baseURL = trimBaseURL(baseURL)

	client := http.NewClient(http.Config{
		HTTPClient: cfg.HTTPClient,
		BaseURL:    baseURL,
		Headers: version.WithUserAgentSuffix(http.MergeHeaders(map[string]string{
			"Authorization": "Bearer " + cfg.APIKey,
			"Content-Type":  "application/json",
		}, cfg.Headers), version.ProviderUserAgent("fireworks")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFuncCtx: func(ctx context.Context) (map[string]string, error) {
			if cfg.APIKeyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
					APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "FIREWORKS_API_KEY", Description: "Fireworks API key",
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "FIREWORKS_API_KEY", "Fireworks API key", "Authorization", "Bearer ")
		},
	})

	return &Provider{
		config: cfg,
		client: client,
	}
}

// CreateFireworks creates a new Fireworks AI provider.
//
// It mirrors the TypeScript SDK createFireworks export while New remains the
// idiomatic Go constructor.
func CreateFireworks(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "fireworks"
}

// CompletionModel returns a text completion model (TS provider.completionModel,
// an OpenAICompatibleCompletionLanguageModel with includeUsage: true).
func (p *Provider) CompletionModel(modelID string) (provider.LanguageModel, error) {
	baseURL := p.config.BaseURL
	if baseURL == "" {
		baseURL = "https://api.fireworks.ai/inference"
	}
	return openai.New(openai.Config{
		APIKey:            p.config.APIKey,
		APIKeyFunc:        p.config.APIKeyFunc,
		APIKeyEnvVar:      "FIREWORKS_API_KEY",
		APIKeyDescription: "Fireworks API key",
		BaseURL:           trimBaseURL(baseURL) + "/v1",
		Headers:           p.config.Headers,
		Name:              "fireworks",
		OpenAICompatible:  true,
		HTTPClient:        p.config.HTTPClient,
		// TS fireworksErrorStructure.
		CompatErrorStructure: fireworksCompatAPIError,
		IncludeUsage:         true,
		UserAgentName:        "fireworks",
	}).CompletionModel(modelID)
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = "accounts/fireworks/models/mixtral-8x7b-instruct"
	}

	return NewLanguageModel(p, modelID), nil
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	if modelID == "" {
		modelID = "nomic-ai/nomic-embed-text-v1.5"
	}

	return NewEmbeddingModel(p, modelID), nil
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	if modelID == "" {
		modelID = "accounts/fireworks/models/stable-diffusion-xl-1024-v1-0"
	}

	return NewImageModel(p, modelID), nil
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

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

// trimBaseURL mirrors TS withoutTrailingSlash and also accepts TS-style base
// URLs that already carry the "/v1" segment: every request path in this
// package starts with "/v1/", so ".../v1" must not double it.
func trimBaseURL(baseURL string) string {
	return strings.TrimSuffix(providerutils.WithoutTrailingSlash(baseURL), "/v1")
}

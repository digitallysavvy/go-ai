package mistral

import (
	"context"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	stdhttp "net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for Mistral AI
type Provider struct {
	config Config
	client *http.Client
	// baseURL is the resolved API origin without the /v1 segment.
	baseURL string
}

// Config contains configuration for the Mistral AI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Mistral AI API key
	APIKey string

	// APIKeyFunc resolves the API key before each request (TS apiKey given as
	// a function, 7716e189ee), for keys that are looked up, refreshed or
	// rotated. It cannot be combined with APIKey; the environment variable is
	// not read, and its result is sent as is (an empty or blank result fails the
	// request with a LoadAPIKeyError).
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// BaseURL is the base URL for the Mistral AI API (optional)
	BaseURL string

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`

	// GenerateID generates the ids TS takes from the generateId setting:
	// streamed reasoning block ids and missing tool call ids of chat models,
	// and the ids of conversation models. Nil uses the default generator.
	GenerateID func() string `json:"-"`
}

// generateID returns Config.GenerateID's id, or a default one.
func (p *Provider) generateID() string {
	if p.config.GenerateID != nil {
		return p.config.GenerateID()
	}
	return streaming.GenerateID()
}

// New creates a new Mistral AI provider with the given configuration
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the MISTRAL_API_KEY environment variable.
	if cfg.APIKeyFunc == nil {
		cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "MISTRAL_API_KEY")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.mistral.ai"
	}
	// TS withoutTrailingSlash(baseURL).
	baseURL = providerutils.WithoutTrailingSlash(baseURL)
	// TS baseURL values include the version segment (".../v1"); every request
	// path here already starts with "/v1/", so accept both spellings.
	baseURL = strings.TrimSuffix(baseURL, "/v1")

	client := http.NewClient(http.Config{
		HTTPClient: cfg.HTTPClient,
		BaseURL:    baseURL,
		Headers: version.WithUserAgentSuffix(http.MergeHeaders(map[string]string{
			"Authorization": "Bearer " + cfg.APIKey,
			"Content-Type":  "application/json",
		}, cfg.Headers), version.ProviderUserAgent("mistral")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFuncCtx: func(ctx context.Context) (map[string]string, error) {
			if cfg.APIKeyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, cfg.Headers, providerutils.ResolveAPIKeyOptions{
					APIKey: cfg.APIKey, APIKeyFunc: cfg.APIKeyFunc, EnvVar: "MISTRAL_API_KEY", Description: "Mistral",
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "MISTRAL_API_KEY", "Mistral", "Authorization", "Bearer ")
		},
	})

	return &Provider{
		config:  cfg,
		client:  client,
		baseURL: baseURL,
	}
}

// CreateMistral creates a new Mistral AI provider.
//
// It mirrors the TypeScript SDK createMistral export while New remains the
// idiomatic Go constructor.
func CreateMistral(cfg Config) *Provider {
	return New(cfg)
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "mistral"
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		modelID = "mistral-medium"
	}

	return NewLanguageModel(p, modelID), nil
}

// ConversationModel returns a language model that uses Mistral's Conversations
// API (POST /v1/conversations), with support for the built-in WebSearch and
// WebSearchPremium tools. Mirrors TS provider.conversation(modelId).
func (p *Provider) ConversationModel(modelID string) *ConversationLanguageModel {
	if modelID == "" {
		modelID = "mistral-medium"
	}
	return NewConversationLanguageModel(p, modelID)
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	if modelID == "" {
		modelID = "mistral-embed"
	}

	return NewEmbeddingModel(p, modelID), nil
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel returns a speech synthesis model by ID
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	if modelID == "" {
		modelID = "voxtral-mini-tts-latest"
	}
	return NewSpeechModel(p, modelID), nil
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	if modelID == "" {
		modelID = "voxtral-mini-latest"
	}
	return NewTranscriptionModel(p, modelID), nil
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

// Package fishaudio provides a Fish Audio speech and transcription provider
// for the Go AI SDK. Fish Audio offers text-to-speech (POST /v1/tts) and
// speech-to-text (POST /v1/asr) endpoints.
package fishaudio

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	stdhttp "net/http"
	"os"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Config holds configuration for the Fish Audio provider.
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Fish Audio API key. Falls back to FISH_AUDIO_API_KEY.
	APIKey string

	// BaseURL is the base URL for the Fish Audio API (optional).
	BaseURL string

	// Headers are custom HTTP headers sent with every request (TS provider
	// settings `headers`).
	Headers map[string]string `json:"headers,omitempty"`
}

// Provider represents the Fish Audio provider.
type Provider struct {
	config Config
	client *internalhttp.Client
}

// New creates a new Fish Audio provider instance.
func New(config Config) *Provider {
	// TS options.baseURL?.replace(/\/$/, ''): a trailing "/" must not double up with request paths.
	config.BaseURL = providerutils.WithoutTrailingSlash(config.BaseURL)
	if config.BaseURL == "" {
		config.BaseURL = "https://api.fish.audio"
	}
	if config.APIKey == "" {
		config.APIKey = os.Getenv("FISH_AUDIO_API_KEY")
	}

	client := internalhttp.NewClient(internalhttp.Config{
		HTTPClient: config.HTTPClient,
		BaseURL:    config.BaseURL,
		Headers: version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
			"Authorization": "Bearer " + config.APIKey,
		}, config.Headers), version.ProviderUserAgent("fish-audio")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFunc: func() (map[string]string, error) {
			return providerutils.RequestAuthHeader(config.Headers, config.APIKey, "FISH_AUDIO_API_KEY", "Fish Audio", "Authorization", "Bearer ")
		},
	})

	return &Provider{
		config: config,
		client: client,
	}
}

// Client returns the HTTP client for making API requests.
func (p *Provider) Client() *internalhttp.Client {
	return p.client
}

// Name returns the provider name.
func (p *Provider) Name() string {
	return "fish-audio"
}

// LanguageModel returns a language model (not supported by Fish Audio).
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "languageModel", Message: "Fish Audio does not provide language models"}
}

// EmbeddingModel returns an embedding model (not supported by Fish Audio).
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "embeddingModel", Message: "Fish Audio does not provide embedding models"}
}

// ImageModel returns an image model (not supported by Fish Audio).
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "imageModel", Message: "Fish Audio does not provide image models"}
}

// SpeechModel returns a text-to-speech model.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return &SpeechModel{provider: p, modelID: modelID}, nil
}

// TranscriptionModel returns a speech-to-text model. `/v1/asr` has no model
// selector, so the model ID is a routing label and defaults to
// "transcribe-1", matching the TypeScript provider.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	if modelID == "" {
		modelID = ModelTranscribe1
	}
	return &TranscriptionModel{provider: p, modelID: modelID}, nil
}

// RerankingModel returns a reranking model (not supported by Fish Audio).
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

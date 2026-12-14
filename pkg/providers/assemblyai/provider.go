package assemblyai

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	stdhttp "net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// Provider implements the provider.Provider interface for AssemblyAI
type Provider struct {
	config Config
	client *http.Client
	// speechClient talks to the text-to-speech API, a separate host from the
	// transcription API (TS createSpeechModel url).
	speechClient *http.Client
}

// DefaultSpeechBaseURL is the AssemblyAI text-to-speech API host (TS
// https://tts.us.assemblyai.com).
const DefaultSpeechBaseURL = "https://tts.us.assemblyai.com"

// DefaultStreamingBaseURL is the AssemblyAI streaming transcription host (TS
// provider `url` maps the path /v3/ws to wss://streaming.assemblyai.com/v3/ws).
const DefaultStreamingBaseURL = "wss://streaming.assemblyai.com"

// Config contains configuration for the AssemblyAI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the AssemblyAI API key
	APIKey string

	// BaseURL is the base URL for the AssemblyAI transcription API (optional)
	BaseURL string

	// SpeechBaseURL is the base URL for the AssemblyAI text-to-speech API
	// (optional, default https://tts.us.assemblyai.com). TS has no such
	// setting; it exists so the speech host can be redirected, for example
	// in tests.
	SpeechBaseURL string

	// StreamingBaseURL is the base URL of the AssemblyAI streaming
	// transcription API (optional, default wss://streaming.assemblyai.com;
	// the WebSocket path /v3/ws is appended). TS has no such setting; it
	// exists so the streaming host can be redirected, for example in tests.
	// The API key travels in the Authorization header of the handshake, so
	// the scheme must be wss (https is read as wss); ws (and http) is
	// accepted only for localhost and loopback addresses, and a URL with user
	// info is rejected. DoStream reports an unacceptable value as an
	// InvalidArgumentError that does not repeat the URL.
	StreamingBaseURL string

	// Headers are custom HTTP headers sent with every request (TS provider
	// settings `headers`).
	Headers map[string]string `json:"headers,omitempty"`
}

// New creates a new AssemblyAI provider with the given configuration
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the ASSEMBLYAI_API_KEY environment variable.
	cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "ASSEMBLYAI_API_KEY")
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.assemblyai.com/v2"
	}

	// An explicit endpoint that is invalid is an error on every request that uses
	// it (the raw value is kept: never a default host).
	baseErr := providerutils.CheckBaseURLField("baseURL", cfg.BaseURL)
	speechErr := providerutils.CheckBaseURLField("speechBaseURL", cfg.SpeechBaseURL)
	newClient := func(baseURL, baseURLField string, urlErr error) *http.Client {
		return http.NewClient(http.Config{
			HTTPClient:   cfg.HTTPClient,
			BaseURL:      baseURL,
			BaseURLField: baseURLField,
			Headers: version.WithUserAgentSuffix(http.MergeHeaders(map[string]string{
				"Authorization": cfg.APIKey,
				"Content-Type":  "application/json",
			}, cfg.Headers), version.ProviderUserAgent("assemblyai")),
			// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
			HeadersFunc: func() (map[string]string, error) {
				if urlErr != nil {
					return nil, urlErr
				}
				return providerutils.RequestAuthHeader(cfg.Headers, cfg.APIKey, "ASSEMBLYAI_API_KEY", "AssemblyAI", "Authorization", "")
			},
		})
	}
	speechBaseURL := providerutils.WithoutTrailingSlash(cfg.SpeechBaseURL)
	if speechErr != nil {
		speechBaseURL = cfg.SpeechBaseURL
	} else if speechBaseURL == "" {
		speechBaseURL = DefaultSpeechBaseURL
	}

	return &Provider{
		config:       cfg,
		client:       newClient(baseURL, "baseURL", baseErr),
		speechClient: newClient(speechBaseURL, "speechBaseURL", speechErr),
	}
}

// streamingBaseURL returns the configured streaming base URL without a
// trailing slash, or the default.
func (p *Provider) streamingBaseURL() string {
	if u := providerutils.WithoutTrailingSlash(p.config.StreamingBaseURL); u != "" {
		return u
	}
	return DefaultStreamingBaseURL
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "assemblyai"
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: "unknown", ModelType: "languageModel", Message: "AssemblyAI does not provide language models"}
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel returns a speech synthesis model by ID (TS provider.speech /
// speechModel).
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return NewSpeechModel(p, modelID), nil
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	// TS has no default model: an empty ID is sent as given
	// (`speech_models: [""]`) and the API reports it.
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

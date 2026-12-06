// Package cartesia provides a Cartesia speech and transcription provider for
// the Go AI SDK. Cartesia offers text-to-speech (POST /tts/bytes), batch
// speech-to-text (POST /stt), and Ink 2 realtime/streaming transcription
// (WebSocket-based, over /stt/websocket and /stt/turns/websocket) endpoints.
//
// TranscriptionModel.DoTranscribe rejects streaming-only model IDs (ink-2
// and ink-2-*); use TranscriptionModel.DoStream (provider.TranscriptionStreamer)
// for those instead. See transcription_stream.go.
package cartesia

import (
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	stdhttp "net/http"
	"os"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DefaultAPIVersion is the Cartesia API version sent via the
// Cartesia-Version header. See
// https://docs.cartesia.ai/api-reference/api-versioning
const DefaultAPIVersion = "2026-03-01"

// Config holds configuration for the Cartesia provider.
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (TS `fetch`
	// setting). Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Cartesia API key. Falls back to CARTESIA_API_KEY.
	APIKey string

	// BaseURL is the base URL for the Cartesia API (optional).
	BaseURL string

	// APIVersion is the Cartesia API version sent via the Cartesia-Version
	// header (optional, defaults to DefaultAPIVersion).
	APIVersion string

	// Headers are custom HTTP headers sent with every request (TS provider
	// settings `headers`).
	Headers map[string]string `json:"headers,omitempty"`
}

// Provider represents the Cartesia provider.
type Provider struct {
	config Config
	client *internalhttp.Client
}

// New creates a new Cartesia provider instance.
func New(config Config) *Provider {
	if config.BaseURL == "" {
		config.BaseURL = "https://api.cartesia.ai"
	}
	if config.APIVersion == "" {
		config.APIVersion = DefaultAPIVersion
	}
	if config.APIKey == "" {
		config.APIKey = os.Getenv("CARTESIA_API_KEY")
	}

	client := internalhttp.NewClient(internalhttp.Config{
		HTTPClient: config.HTTPClient,
		BaseURL:    config.BaseURL,
		Headers: version.WithUserAgentSuffix(internalhttp.MergeHeaders(map[string]string{
			"Authorization":    "Bearer " + config.APIKey,
			"Cartesia-Version": config.APIVersion,
		}, config.Headers), version.ProviderUserAgent("cartesia")),
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		HeadersFunc: func() (map[string]string, error) {
			return providerutils.RequestAuthHeader(config.Headers, config.APIKey, "CARTESIA_API_KEY", "Cartesia", "Authorization", "Bearer ")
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
	return "cartesia"
}

// LanguageModel returns a language model (not supported by Cartesia).
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "languageModel", Message: "Cartesia does not provide language models"}
}

// EmbeddingModel returns an embedding model (not supported by Cartesia).
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "embeddingModel", Message: "Cartesia does not provide embedding models"}
}

// ImageModel returns an image model (not supported by Cartesia).
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, &providererrors.NoSuchModelError{ModelID: modelID, ModelType: "imageModel", Message: "Cartesia does not provide image models"}
}

// SpeechModel returns a text-to-speech model.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return &SpeechModel{provider: p, modelID: modelID}, nil
}

// TranscriptionModel returns a speech-to-text model.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return &TranscriptionModel{provider: p, modelID: modelID}, nil
}

// RerankingModel returns a reranking model (not supported by Cartesia).
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

package vercel

import (
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	stdhttp "net/http"
)

// Provider implements the provider.Provider interface for Vercel AI
// Vercel AI is OpenAI-compatible, so we use the OpenAI implementation
type Provider struct {
	*openai.Provider
}

// Config contains configuration for the Vercel AI provider
type Config struct {
	// HTTPClient overrides the HTTP client used for requests (Go-only provider:
	// no TS package; same option as every provider that has a TS `fetch`).
	// Nil uses the SDK default client.
	HTTPClient *stdhttp.Client

	// APIKey is the Vercel AI API key
	APIKey string

	// BaseURL is the base URL for the Vercel AI API (optional)
	BaseURL string
}

// New creates a new Vercel AI provider
// Vercel AI uses OpenAI-compatible API
func New(cfg Config) *Provider {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.vercel.com/v1"
	}

	openaiProvider := openai.New(openai.Config{
		APIKey: cfg.APIKey,
		// Never fall back to OPENAI_API_KEY (it would be sent to Vercel).
		APIKeyEnvVar:      "VERCEL_API_KEY",
		APIKeyDescription: "Vercel",
		BaseURL:           baseURL,
		HTTPClient:        cfg.HTTPClient,
		UserAgentName:     "vercel",
		OptionsName:       "vercel",
		// The v0.5.3 wire and TS @ai-sdk/vercel send no stream_options.
		OmitStreamUsage: true,
	})

	return &Provider{
		Provider: openaiProvider,
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "vercel"
}

// LanguageModel returns an OpenAI-compatible Chat Completions model
// (/chat/completions). The embedded openai.Provider.LanguageModel returns the
// OpenAI Responses model, which OpenAI-compatible hosts do not implement.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return p.ChatModel(modelID)
}

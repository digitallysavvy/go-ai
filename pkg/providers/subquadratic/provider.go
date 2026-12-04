package subquadratic

import (
	"context"
	"fmt"
	"net/http"
	"sort"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DefaultBaseURL is the SubQ API base URL.
const DefaultBaseURL = "https://api.subq.ai/v1"

// apiKeyEnvVar is the environment variable read when no API key is set. It is
// read per request.
const apiKeyEnvVar = "SUBQUADRATIC_API_KEY"

// apiKeyDescription names the credential in the missing-key error (TS
// loadApiKey description).
const apiKeyDescription = "SubQ API key"

// Config configures the SubQ provider. Mirrors TS SubquadraticProviderSettings.
type Config struct {
	// APIKey is sent as a Bearer token. Defaults to the SUBQUADRATIC_API_KEY
	// environment variable, read per request. It is never serialized or
	// printed.
	APIKey string `json:"-"`
	// APIKeyFunc resolves the API key for every request instead of APIKey (TS
	// `apiKey` as a function). Its error fails the request and no request is
	// sent; its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError) and the environment is not read. Setting
	// both APIKey and APIKeyFunc fails every request with an
	// InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`
	// BaseURL defaults to https://api.subq.ai/v1; a trailing slash is removed.
	// The API key is sent to whatever host it names.
	BaseURL string `json:"baseURL,omitempty"`
	// Headers are added to every request after Authorization, so they can
	// override it.
	Headers map[string]string `json:"headers,omitempty"`
	// HTTPClient is the underlying HTTP client (TS fetch).
	HTTPClient *http.Client `json:"-"`
}

// String describes the config without its credential or header values.
func (c Config) String() string {
	names := make([]string, 0, len(c.Headers))
	for name := range c.Headers {
		names = append(names, name)
	}
	sort.Strings(names)
	key := "unset"
	if c.APIKey != "" || c.APIKeyFunc != nil {
		key = "[redacted]"
	}
	return fmt.Sprintf("subquadratic.Config{APIKey:%s BaseURL:%q Headers:%v}", key, c.BaseURL, names)
}

// GoString implements fmt.GoStringer (%#v); it is String.
func (c Config) GoString() string { return c.String() }

// Format implements fmt.Formatter so that no verb (%v, %+v, %#v, %s) prints
// the credential or a header value.
func (c Config) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, c.String()) }

// Provider is the SubQ provider.
type Provider struct {
	config  Config
	baseURL string
	chat    *openai.Provider
	client  *internalhttp.Client
}

var _ provider.Provider = (*Provider)(nil)
var _ provider.DecisionModelProvider = (*Provider)(nil)

// New creates a SubQ provider. Mirrors TS createSubquadratic.
func New(cfg Config) *Provider {
	cfg.BaseURL = providerutils.WithoutTrailingSlash(cfg.BaseURL)
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	structuredOutputs := true
	chat := openai.New(openai.Config{
		APIKey:            cfg.APIKey,
		APIKeyFunc:        cfg.APIKeyFunc,
		APIKeyEnvVar:      apiKeyEnvVar,
		APIKeyDescription: apiKeyDescription,
		// BaseURL is always set, so the OPENAI_BASE_URL variable is never read.
		BaseURL:                          baseURL,
		Headers:                          cfg.Headers,
		HTTPClient:                       cfg.HTTPClient,
		Name:                             "subquadratic",
		ChatProviderName:                 chatProviderName,
		OpenAICompatible:                 true,
		IncludeUsage:                     true, // TS includeUsage: true
		SupportsStructuredOutputs:        &structuredOutputs,
		UserAgentName:                    "subquadratic",
		MapReasoning:                     mapReasoning,
		TransformRequestBodyWithWarnings: transformRequestBody,
	})
	return &Provider{
		config:  cfg,
		baseURL: baseURL,
		chat:    chat,
		client:  internalhttp.NewClient(internalhttp.Config{BaseURL: baseURL, HTTPClient: cfg.HTTPClient}),
	}
}

// CreateSubquadratic is New under the TS factory name.
func CreateSubquadratic(cfg Config) *Provider { return New(cfg) }

// Name returns "subquadratic".
func (p *Provider) Name() string { return "subquadratic" }

// String describes the provider without its credential.
func (p Provider) String() string { return "subquadratic.Provider{" + p.config.String() + "}" }

// Format implements fmt.Formatter so that no verb prints the credential.
func (p Provider) Format(f fmt.State, _ rune) { _, _ = fmt.Fprint(f, p.String()) }

// resolveHeaders is TS getHeaders: {Authorization: Bearer <key>,
// ...options.headers} with the ai-sdk-subquadratic user-agent suffix. The key
// is resolved per call, so a missing key surfaces when a decision is made. A
// caller that sets its own Authorization header keeps that credential and the
// key is not required (as for the chat model).
func (p *Provider) resolveHeaders(ctx context.Context) (map[string]string, error) {
	// A base URL of only whitespace fails every request, as for the chat model.
	if err := providerutils.ValidateBaseURL(p.baseURL); err != nil {
		return nil, err
	}
	auth, err := providerutils.RequestAuthHeaderFunc(ctx, p.config.Headers, providerutils.ResolveAPIKeyOptions{
		APIKey:      p.config.APIKey,
		APIKeyFunc:  p.config.APIKeyFunc,
		EnvVar:      apiKeyEnvVar,
		Description: apiKeyDescription,
	}, "Authorization", "Bearer ")
	if err != nil {
		return nil, err
	}
	headers := internalhttp.MergeHeaders(auth, p.config.Headers)
	return version.WithUserAgentSuffix(headers, version.ProviderUserAgent("subquadratic")), nil
}

// LanguageModel returns a SubQ chat model (subq-savant-1.4, subq-savant-latest
// or a custom ID). Mirrors TS languageModel.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	base, err := p.chat.ChatModel(modelID)
	if err != nil {
		return nil, err
	}
	return &LanguageModel{base: base, provider: p, modelID: modelID}, nil
}

// ChatModel is an alias for LanguageModel (TS provider.chatModel).
func (p *Provider) ChatModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

// DecisionModel returns a SubQ decision model (subq-snap-1.2, subq-snap-latest
// or a custom ID). Mirrors TS decisionModel.
func (p *Provider) DecisionModel(modelID string) (provider.DecisionModel, error) {
	return NewDecisionModel(p, modelID), nil
}

// EmbeddingModel is not supported.
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel is not supported.
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel is not supported.
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel is not supported.
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// RerankingModel is not supported.
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

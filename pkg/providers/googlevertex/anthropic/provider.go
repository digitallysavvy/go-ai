package anthropic

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	anthropicprovider "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const (
	DefaultProviderName      = "googleVertex.anthropic.messages"
	DefaultVertexAPIVersion  = "vertex-2023-10-16"
	defaultCloudPlatformAuth = "https://www.googleapis.com/auth/cloud-platform"
)

// GoogleVertexAnthropicProvider routes Claude requests through Vertex AI's
// Anthropic publisher endpoint.
type GoogleVertexAnthropicProvider struct {
	options Options
}

// NewGoogleVertexAnthropicProvider creates a Google Vertex Anthropic provider.
func NewGoogleVertexAnthropicProvider(opts Options) *GoogleVertexAnthropicProvider {
	return &GoogleVertexAnthropicProvider{options: opts}
}

// New is the idiomatic short constructor.
func New(opts Options) *GoogleVertexAnthropicProvider {
	return NewGoogleVertexAnthropicProvider(opts)
}

// CreateGoogleVertexAnthropic mirrors the TypeScript SDK export.
func CreateGoogleVertexAnthropic(opts Options) *GoogleVertexAnthropicProvider {
	return NewGoogleVertexAnthropicProvider(opts)
}

// CreateVertexAnthropic mirrors the TypeScript SDK's deprecated export.
//
// Deprecated: use CreateGoogleVertexAnthropic.
func CreateVertexAnthropic(opts Options) *GoogleVertexAnthropicProvider {
	return CreateGoogleVertexAnthropic(opts)
}

// GoogleVertexAnthropic is the default provider instance.
var GoogleVertexAnthropic = NewGoogleVertexAnthropicProvider(Options{})

// VertexAnthropic is a deprecated alias for GoogleVertexAnthropic.
//
// Deprecated: use GoogleVertexAnthropic.
var VertexAnthropic = GoogleVertexAnthropic

// Name returns the provider name.
func (p *GoogleVertexAnthropicProvider) Name() string {
	return "google-vertex-anthropic"
}

// LanguageModel creates a Claude language model for Vertex Anthropic.
func (p *GoogleVertexAnthropicProvider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModelWithOptions(modelID, nil)
}

// LanguageModelWithOptions creates a Claude language model with Anthropic
// provider-specific settings. The settings surface is inherited from the direct
// Anthropic provider.
func (p *GoogleVertexAnthropicProvider) LanguageModelWithOptions(modelID string, settings *anthropicprovider.ModelOptions) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	baseURL, err := p.baseURL()
	if err != nil {
		return nil, err
	}
	httpClient := p.httpClient(baseURL)

	// Native output is default-denied by GCP policy and requires Claude 4.5+.
	nativeStructuredOutput := p.options.SupportsNativeStructuredOutput && vertexAnthropicSupportsNativeStructuredOutput(modelID)
	supportsImageInput := true
	noMessageThreads := false
	supportsStrictTools := false
	// TS reads a configured anthropic-beta as user-supplied betas
	// (getBetasFromHeaders over the config headers), which take their place
	// in the beta set after the computed and tool betas and before the call
	// and anthropicBeta-option betas. The model sees the static value here,
	// and a HeadersResolver value through ResolveConfigHeaders (resolved
	// once per call, then reused by the auth transport).
	var configBetaHeaders map[string]string
	for k, v := range p.options.Headers {
		if strings.EqualFold(k, "anthropic-beta") {
			configBetaHeaders = map[string]string{"anthropic-beta": v}
		}
	}
	anthropicProvider := anthropicprovider.New(anthropicprovider.Config{
		Name:                           DefaultProviderName,
		Headers:                        configBetaHeaders,
		ResolveConfigHeaders:           resolveConfigHeadersWith(p.options.HeadersResolver),
		BaseURL:                        baseURL,
		OmitAPIVersionHeader:           true,
		HTTPClient:                     httpClient,
		SupportsNativeStructuredOutput: &nativeStructuredOutput,
		SupportsImageInput:             &supportsImageInput,
		SupportsStrictTools:            &supportsStrictTools,
		// Not a platform with Anthropic message threads (TS 6b101ac076).
		SupportsMessageThreads: &noMessageThreads,
		// TS google-vertex-anthropic-provider.ts builds AnthropicLanguageModel
		// directly rather than through createAnthropic, so it never gets
		// @ai-sdk/anthropic's own "ai-sdk-anthropic/VERSION" tag. Only the
		// runtime tag (added centrally downstream) reaches the wire.
		NoUserAgentTag: true,
		NoAPIKey:       true,
		// Vertex-Anthropic forces base64 conversion instead of passing URLs
		// through, matching TS google-vertex-anthropic-provider.ts
		// (`supportedUrls: () => ({})`).
		SupportedURLs: func(string) map[string][]string { return map[string][]string{} },
		MessagesPath: func(id string, stream bool) string {
			action := "rawPredict"
			if stream {
				action = "streamRawPredict"
			}
			return fmt.Sprintf("/%s:%s", id, action)
		},
		TransformRequestHeaders: transformRequestHeadersWith(p.options.Headers),
		TransformRequestBody: func(body map[string]interface{}, stream bool) map[string]interface{} {
			out := make(map[string]interface{}, len(body)+1)
			for k, v := range body {
				if k == "model" {
					continue
				}
				out[k] = v
			}
			out["anthropic_version"] = DefaultVertexAPIVersion
			return out
		},
	})

	return anthropicprovider.NewLanguageModel(anthropicProvider, modelID, settings), nil
}

// ChatModel is an alias for LanguageModel.
func (p *GoogleVertexAnthropicProvider) ChatModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

// Chat is an alias for LanguageModel.
func (p *GoogleVertexAnthropicProvider) Chat(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

// MessagesModel is an alias for LanguageModel.
func (p *GoogleVertexAnthropicProvider) MessagesModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

// Messages is an alias for LanguageModel.
func (p *GoogleVertexAnthropicProvider) Messages(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

func (p *GoogleVertexAnthropicProvider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// TextEmbeddingModel is a deprecated alias for EmbeddingModel.
//
// Deprecated: use EmbeddingModel.
func (p *GoogleVertexAnthropicProvider) TextEmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return p.EmbeddingModel(modelID)
}

func (p *GoogleVertexAnthropicProvider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

func (p *GoogleVertexAnthropicProvider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

func (p *GoogleVertexAnthropicProvider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

func (p *GoogleVertexAnthropicProvider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

func (p *GoogleVertexAnthropicProvider) baseURL() (string, error) {
	if p.options.BaseURL != "" {
		if err := providerutils.CheckBaseURL(p.options.BaseURL); err != nil {
			return "", err
		}
		return strings.TrimSuffix(p.options.BaseURL, "/"), nil
	}

	project := p.options.Project
	if project == "" {
		project = os.Getenv("GOOGLE_VERTEX_PROJECT")
	}
	if project == "" {
		return "", fmt.Errorf("project is required for Google Vertex Anthropic")
	}

	location := p.options.Location
	if location == "" {
		location = os.Getenv("GOOGLE_VERTEX_LOCATION")
	}
	if location == "" {
		return "", fmt.Errorf("location is required for Google Vertex Anthropic")
	}
	// Location is interpolated directly into the request host, so only a
	// single DNS label is accepted; ports TS
	// google-vertex-anthropic-provider.ts (TS #21842).
	if !providerutils.IsValidHostnamePart(location) {
		return "", providererrors.NewArgumentError("location", "Invalid Google Vertex location. Expected a single DNS label (letters, digits, and hyphens). Use `baseURL` for custom endpoints.", nil)
	}

	return fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/publishers/anthropic/models", vertexAnthropicHost(location), project, location), nil
}

func vertexAnthropicHost(location string) string {
	switch location {
	case "global":
		return "aiplatform.googleapis.com"
	case "eu", "us":
		return fmt.Sprintf("aiplatform.%s.rep.googleapis.com", location)
	default:
		return fmt.Sprintf("%s-aiplatform.googleapis.com", location)
	}
}

func (p *GoogleVertexAnthropicProvider) httpClient(baseURL string) *http.Client {
	baseClient := http.DefaultClient
	if p.options.HTTPClient != nil {
		baseClient = p.options.HTTPClient
	}
	clone := *baseClient
	baseTransport := clone.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	if transport, ok := baseTransport.(*http.Transport); ok {
		baseTransport = transport.Clone()
	}

	tokenFunc := p.options.AuthToken
	if tokenFunc == nil {
		tokenFunc = p.lazyAuthToken()
	}

	clone.Transport = &authTransport{
		base:        baseTransport,
		baseURL:     baseURL,
		tokenFunc:   tokenFunc,
		headers:     p.options.Headers,
		headersFunc: p.options.HeadersResolver,
	}
	return &clone
}

// vertexAnthropicNativeOutputModel is TS
// /^claude-[a-z]+-(\d+)(?:-(\d+))?(?:@|$)/.
var vertexAnthropicNativeOutputModel = regexp.MustCompile(`^claude-[a-z]+-(\d+)(?:-(\d+))?(?:@|$)`)

// vertexAnthropicSupportsNativeStructuredOutput reports Claude 4.5 or newer
// (a missing minor version is NaN in TS: false for major 4).
func vertexAnthropicSupportsNativeStructuredOutput(modelID string) bool {
	m := vertexAnthropicNativeOutputModel.FindStringSubmatch(modelID)
	if m == nil {
		return false
	}
	major, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return false
	}
	if major > 4 {
		return true
	}
	if major != 4 || m[2] == "" {
		return false
	}
	minor, err := strconv.ParseFloat(m[2], 64)
	return err == nil && minor >= 5
}

package openai

import (
	"context"
	"fmt"
	stdhttp "net/http"
	"os"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const (
	// DefaultBaseURL is the default OpenAI API base URL
	DefaultBaseURL = "https://api.openai.com/v1"
)

// Provider implements the provider.Provider interface for OpenAI
type Provider struct {
	config Config
	client *http.Client
}

// Config contains configuration for the OpenAI provider
type Config struct {
	// BatchResultDownloads configures JSON Lines batch result downloads, e.g.
	// the maximum bytes per result row (TS `batchResultDownloads`).
	BatchResultDownloads providerutils.BatchResultDownloads

	// APIKey is the OpenAI API key
	APIKey string

	// APIKeyFunc resolves the API key for every request instead of APIKey
	// (TS `apiKey` as a function, 7716e189ee). Its error fails the request;
	// its result is sent as is (an empty or blank result fails the request with a
	// LoadAPIKeyError before any request), and the
	// environment is not read. Setting both APIKey and APIKeyFunc fails
	// every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`

	// APIKeyEnvVar is the environment variable read per request when APIKey is
	// empty (TS loadApiKey environmentVariableName). Defaults to
	// OPENAI_API_KEY, except in OpenAICompatible mode, where no variable is
	// read unless one is named here. Wrapper providers set their own variable so that an
	// OpenAI key is never forwarded to another service.
	APIKeyEnvVar string

	// APIKeyDescription names the provider in the LoadAPIKeyError message
	// (TS loadApiKey description). Defaults to "OpenAI".
	APIKeyDescription string

	// NoAPIKey marks a wrapper that authenticates through its own Headers or
	// HTTP transport (Azure, Vertex MaaS): no API key is loaded or required. It
	// means "wrapper: no OpenAI environment or defaults": OPENAI_API_KEY and
	// OPENAI_BASE_URL are never read and the default host is never used, so a
	// Config with NoAPIKey MUST carry its own BaseURL (an empty one fails every
	// request with an InvalidArgumentError on baseURL before anything is sent),
	// and APIKeyEnvVar must not name OPENAI_API_KEY (any case; the request fails).
	NoAPIKey bool

	// HeadersFunc, when set on a NoAPIKey wrapper, resolves its credential
	// headers for every request (Azure api-key). An error fails the request.
	HeadersFunc func() (map[string]string, error) `json:"-"`

	// HeadersFuncCtx is HeadersFunc with the request's context, for a
	// NoAPIKey wrapper whose credential comes from an APIKeyFunc (Azure,
	// TS 7716e189ee). It is called after HeadersFunc and layered over it.
	HeadersFuncCtx func(ctx context.Context) (map[string]string, error) `json:"-"`

	// Name overrides the provider name returned by Provider.Name().
	// Defaults to "openai".
	Name string

	// OptionsName is the providerOptions key of an OpenAI-compatible host
	// built on this provider (for example "vercel"). Its models fail a call
	// whose options under that key contain a reference cycle, before any
	// request. The key is not otherwise read.
	OptionsName string `json:"-"`

	// BaseURL is the base URL for the OpenAI API (default: https://api.openai.com/v1)
	BaseURL string

	// Organization is the optional organization ID
	Organization string

	// Project is the optional project ID
	Project string

	// HTTPClient overrides the HTTP client used for all requests.
	HTTPClient *stdhttp.Client

	// Headers are custom HTTP headers to include in requests.
	Headers map[string]string `json:"headers,omitempty"`

	// ChatProviderName overrides the provider identifier returned by ChatModel.
	// Defaults to "openai.chat".
	ChatProviderName string

	// Query contains query parameters added to the URL of every model request
	// (TS openai-compatible `queryParams`, one setting for chat, completion,
	// embedding and image URLs; here also the Responses model, which is the
	// default language model, and the audio models). A per-kind field below
	// (ChatQuery, CompletionQuery, EmbeddingQuery, ImageQuery, AudioQuery,
	// ResponsesQuery) extends it key by key: for a key set in both, the
	// per-kind value wins. The query is written with its keys sorted (TS keeps
	// insertion order, which a Go map cannot).
	Query map[string]string

	// ChatQuery contains query parameters added to Chat Completions requests
	// (Azure api-version); see Query for how it combines with the general one.
	ChatQuery map[string]string

	// AudioQuery contains query parameters added to speech and transcription
	// requests (Azure api-version).
	AudioQuery map[string]string

	// ImageQuery contains query parameters added to image generation and edit
	// requests (Azure api-version).
	ImageQuery map[string]string

	// EmbeddingQuery contains query parameters added to embeddings requests
	// (TS openai-compatible queryParams reach the embedding URL like every
	// other model's).
	EmbeddingQuery map[string]string

	// CompletionProviderName overrides the provider identifier returned by
	// CompletionModel. Defaults to "openai.completion".
	CompletionProviderName string

	// CompletionProviderOptionsName selects the providerOptions/providerMetadata
	// namespace used by completion models. Defaults to "azure" when the
	// completion provider name contains "azure", otherwise "openai".
	CompletionProviderOptionsName string

	// CompletionQuery contains query parameters added to Completions API requests.
	CompletionQuery map[string]string

	// ResponsesProviderName overrides the provider identifier returned by
	// ResponsesModel. Defaults to "openai.responses".
	ResponsesProviderName string

	// ResponsesProviderOptionsName selects the providerOptions/providerMetadata
	// namespace used by Responses models. Defaults to "azure" when the
	// Responses provider name contains "azure", otherwise "openai".
	ResponsesProviderOptionsName string

	// ResponsesQuery contains query parameters added to Responses API requests.
	ResponsesQuery map[string]string

	// FileIDPrefixes identifies deprecated string file-data values that should
	// be sent to the Responses API as file_id references instead of base64 data.
	// Nil defaults to []string{"file-"} to match the TypeScript OpenAI provider;
	// set an empty non-nil slice to disable this compatibility path.
	FileIDPrefixes []string

	// SupportsWebSearchSourcesInclude controls whether the Responses API
	// request automatically includes "web_search_call.action.sources" when a
	// web_search tool is present. Defaults to true (nil). Set to a pointer to
	// false for backends that reject that include value (e.g. Amazon Bedrock
	// Mantle). Callers can also override this per-call via the Responses
	// provider option "includeWebSearchSources".
	SupportsWebSearchSourcesInclude *bool

	// ExplicitMessageItemType adds an explicit `"type":"message"` field to
	// system/developer/user Responses input items. Azure AI Foundry projects
	// require this.
	ExplicitMessageItemType bool

	// AllowVideo emits a "video_url" content part for a video/* FileContent
	// (prompt.ToOpenAIMessagesOptions.AllowVideo). OpenAI's own Chat
	// Completions API has no video support, so this defaults to false and
	// must stay false for the openai package's own provider construction.
	// Set true only by wrapper providers whose TS counterpart is an
	// OpenAICompatibleChatLanguageModel subclass reusing Go's openai.Provider
	// as its OpenAI-compatible base (baseten, cerebras, deepinfra).
	AllowVideo bool

	// OpenAICompatible marks a wrapper whose TS counterpart is built on
	// @ai-sdk/openai-compatible's OpenAICompatibleChatLanguageModel (baseten,
	// cerebras, deepinfra, vertex MaaS) rather than OpenAI's own
	// OpenAIChatLanguageModel. Chat requests then use the compatible
	// converter's semantics: tool error outputs are sent verbatim (not
	// wrapped as {"error": ...}), replayed tool-call arguments are not
	// sanitized, no prompt_cache_breakpoint is forwarded, and file
	// references resolve the wrapper's own provider key instead of "openai".
	//
	// Credentials and host come from the Config only, as TS
	// createOpenAICompatible: OPENAI_API_KEY and OPENAI_BASE_URL are never
	// read and the OpenAI default host is never used, so BaseURL is required
	// (an empty one fails every request with an InvalidArgumentError before
	// anything is sent). Without APIKey, APIKeyFunc or APIKeyEnvVar no
	// Authorization header is sent and no error is raised. A wrapper that
	// sets APIKeyEnvVar keeps reading its own variable (a missing key is its
	// LoadAPIKeyError).
	OpenAICompatible bool

	// CompatErrorStructure, for OpenAICompatible wrappers, converts an HTTP
	// error response the way the wrapper's TS errorStructure does (message
	// and data of a matching body, else the status text). Set it to
	// providerutils.OpenAICompatibleAPIError for a wrapper whose TS model
	// uses defaultOpenAICompatibleErrorStructure (deepinfra, together, vertex
	// MaaS). nil keeps the generic extraction (wrappers with their own
	// structure, such as Baseten's string error). Native OpenAI models always
	// use the OpenAI error schema.
	CompatErrorStructure func(provider string, err error) (*providererrors.ProviderError, bool) `json:"-"`

	// SupportsStructuredOutputs, for OpenAI-compatible hosts (TS
	// supportsStructuredOutputs): nil keeps the legacy behavior (json_schema
	// whenever a schema is present); an explicit value follows TS, where
	// false (the TS default) sends json_object and drops the schema.
	SupportsStructuredOutputs *bool

	// SupportsMultiPartToolContent, for OpenAI-compatible hosts (TS
	// supportsMultiPartToolContent): send tool results with file/image
	// content as a content array instead of JSON text.
	SupportsMultiPartToolContent bool

	// IncludeUsage sends stream_options.include_usage on streaming chat
	// requests for OpenAICompatible wrappers (TS openai-compatible
	// `includeUsage`; baseten sets it). Native OpenAI chat always requests
	// usage.
	IncludeUsage bool

	// OmitStreamUsage stops a native-mode (not OpenAICompatible) Chat
	// Completions model from sending stream_options.include_usage, for a
	// wrapper whose API or TS counterpart never sent it (vercel). It has no
	// effect on an OpenAICompatible wrapper, which sends it only with
	// IncludeUsage.
	OmitStreamUsage bool

	// UserAgentName selects the `ai-sdk-<name>/VERSION` User-Agent tag this
	// provider construction adds (version.ProviderUserAgent). Every wrapper
	// provider whose TS counterpart is its own distinct npm package (and
	// therefore its own `ai-sdk-<name>` tag) but is implemented in Go by
	// reusing openai.New as an OpenAI-Chat-Completions-compatible transport
	// (cerebras, deepinfra, baseten, vercel, amazon-bedrock's Mantle gateway,
	// google-vertex's MaaS models) must set this to that TS package's name;
	// leaving it empty here would wrongly tag those providers' requests
	// "ai-sdk-openai". Defaults to "openai" — unless Headers already carries
	// a "user-agent" entry (case-insensitive), meaning the caller (e.g. the
	// azure package, whose own TS package already applies its own
	// `ai-sdk-azure` tag before reaching here) has already tagged the
	// request and no further tag should be appended.
	UserAgentName string

	// TransformRequestBody can rewrite the Chat Completions request body
	// before it is sent, mirroring TS OpenAICompatibleChatLanguageModel's
	// `transformRequestBody` config hook (e.g. cerebras-provider.ts's
	// transformCerebrasRequestBody, which renames max_tokens ->
	// max_completion_tokens and reasoning_content -> reasoning). It runs
	// inside buildRequestBodyWithWarnings, before the body is captured for
	// both the outgoing HTTP request and the optional
	// provider.StreamRequestBody / types.StepRequest.Body exposure, so
	// RequestBody() reflects the same post-transform shape TS's
	// `request: { body }` does.
	TransformRequestBody func(body map[string]interface{}) map[string]interface{} `json:"-"`

	// TransformRequestBodyWithWarnings is like TransformRequestBody but can
	// also report request transformations as warnings (TS #22045
	// transformRequestBody(args, warnings)). It runs after
	// TransformRequestBody; the returned warnings are appended to the call's
	// warnings.
	TransformRequestBodyWithWarnings func(body map[string]interface{}) (map[string]interface{}, []types.Warning) `json:"-"`

	// ConvertUsage, for OpenAICompatible chat models, replaces the default
	// token accounting for providers whose usage means something else (TS
	// OpenAICompatibleChatLanguageModel `convertUsage`). It receives the
	// usage object exactly as the provider sent it and is called once per
	// response (once for the final usage of a stream). Additive: nil keeps
	// the default conversion.
	ConvertUsage func(usage map[string]interface{}) types.Usage `json:"-"`

	// MapReasoning, for OpenAICompatible chat models, maps the top-level
	// reasoning value to the reasoning_effort request value (TS
	// OpenAICompatibleChatLanguageModel `mapReasoning`). It is called only
	// when the caller chose a reasoning value (a level or "none") and no
	// providerOptions reasoningEffort is set (a provider option, an explicit
	// null included, always wins and is sent unchanged). Warnings it appends
	// go to the call's warnings at the position TS reports them (before the
	// topK and message warnings). Returning ok=false sends no
	// reasoning_effort (TS returns undefined). When nil, the reasoning value
	// is sent unchanged. Ignored for native OpenAI.
	MapReasoning func(reasoning types.ReasoningLevel, warnings *[]types.Warning) (effort string, ok bool) `json:"-"`

	// MetadataExtractor, for OpenAICompatible chat models, adds provider
	// metadata read from the raw response: the parsed body of DoGenerate
	// and every parsed stream event, built into the finish part (TS
	// openai-compatible `metadataExtractor`). Ignored for native OpenAI.
	MetadataExtractor MetadataExtractor `json:"-"`
}

// New creates a new OpenAI provider with the given configuration
func New(cfg Config) *Provider {
	baseURL := cfg.BaseURL
	// A wrapper (NoAPIKey) never inherits the OpenAI endpoint (OPENAI_BASE_URL
	// or the default host) nor the OpenAI key variable: without a BaseURL of its
	// own every request fails before anything is sent.
	var wrapperErr error
	emptyEnvBaseURL := false
	// compatOwnAuth: OpenAI-compatible mode without a wrapper's own key
	// variable (TS createOpenAICompatible). Neither OPENAI_API_KEY nor
	// OPENAI_BASE_URL is read: the key is APIKey / APIKeyFunc or nothing
	// (no Authorization header, no error), and the host is BaseURL only.
	compatOwnAuth := cfg.OpenAICompatible && !cfg.NoAPIKey && cfg.APIKeyEnvVar == ""
	if cfg.OpenAICompatible && !cfg.NoAPIKey && baseURL == "" {
		wrapperErr = providererrors.NewArgumentError("baseURL", "an OpenAI-compatible provider (Config.OpenAICompatible) needs its own baseURL: it never uses the OpenAI API URL or OPENAI_BASE_URL", nil)
	}
	if cfg.NoAPIKey {
		if baseURL == "" {
			wrapperErr = providererrors.NewArgumentError("baseURL", "a wrapper provider (Config.NoAPIKey) needs its own baseURL: it never uses the OpenAI API URL or OPENAI_BASE_URL", nil)
		}
		if strings.EqualFold(cfg.APIKeyEnvVar, "OPENAI_API_KEY") { // case-insensitive: Windows environment lookups are
			wrapperErr = providererrors.NewArgumentError("apiKeyEnvVar", "a wrapper provider (Config.NoAPIKey) must not name OPENAI_API_KEY as its key variable", nil)
		}
	} else if baseURL == "" && !cfg.OpenAICompatible {
		// TS loadOptionalSetting reads a set-but-empty OPENAI_BASE_URL as the
		// empty string, which validateBaseURL rejects (os.Getenv cannot
		// tell it from an unset variable).
		if v, ok := os.LookupEnv("OPENAI_BASE_URL"); ok {
			baseURL = v
			emptyEnvBaseURL = v == ""
		}
	}
	// TS validateBaseURL(loadOptionalSetting(...)): a whitespace-only base
	// URL (option or OPENAI_BASE_URL) is an InvalidArgumentError. TS throws
	// from the constructor; New keeps returning a provider (v0.5.2 accepted
	// these values) and every request fails with that error instead.
	baseURLErr := providerutils.ValidateBaseURL(baseURL)
	if emptyEnvBaseURL {
		baseURLErr = providerutils.ErrEmptyBaseURL
	}
	// Go is stricter than TS: a base URL must name a host ("https://", "/" and a
	// relative URL do not). The check runs on the value as given, before the
	// trailing slash is removed, so a value like "/" can never become "".
	hostErr := providerutils.ValidateBaseURLHost(baseURL)
	// The ONE place the default host is used: here, for the plain provider only.
	// Every other read of the base (realtime, uploads, polling, websocket URLs)
	// uses the provider's resolved cfg.BaseURL and never DefaultBaseURL.
	if baseURL == "" && !cfg.NoAPIKey && !cfg.OpenAICompatible {
		baseURL = DefaultBaseURL
	}
	baseURL = providerutils.WithoutTrailingSlash(baseURL) // TS withoutTrailingSlash: one "/"
	cfg.BaseURL = baseURL

	authManaged := cfg.NoAPIKey || cfg.Name == "azure"
	apiKeyEnv, apiKeyDescription := cfg.APIKeyEnvVar, cfg.APIKeyDescription
	if apiKeyEnv == "" {
		apiKeyEnv = "OPENAI_API_KEY"
		if apiKeyDescription == "" {
			apiKeyDescription = "OpenAI"
		}
	}
	if compatOwnAuth && cfg.APIKeyDescription == "" {
		apiKeyDescription = "OpenAI-compatible"
		if cfg.Name != "" {
			apiKeyDescription = cfg.Name
		}
	}
	apiKey := cfg.APIKey
	if apiKey == "" && !authManaged && !compatOwnAuth && cfg.APIKeyFunc == nil {
		apiKey = os.Getenv(apiKeyEnv)
	}
	cfg.APIKey = apiKey

	// Create HTTP client with default headers
	headers := map[string]string{}
	if apiKey != "" {
		headers["Authorization"] = fmt.Sprintf("Bearer %s", apiKey)
	}

	if cfg.Organization != "" {
		headers["OpenAI-Organization"] = cfg.Organization
	}

	if cfg.Project != "" {
		headers["OpenAI-Project"] = cfg.Project
	}

	mergedHeaders := http.MergeHeaders(headers, cfg.Headers)
	uaName := cfg.UserAgentName
	if uaName == "" && !providerutils.HasUserAgent(mergedHeaders) {
		uaName = "openai"
		if cfg.OpenAICompatible {
			// TS createOpenAICompatible: ai-sdk-openai-compatible/<version>.
			uaName = "openai-compatible"
		}
	}
	var uaSuffix string
	if uaName != "" {
		uaSuffix = version.ProviderUserAgent(uaName)
	}
	mergedHeaders = version.WithUserAgentSuffix(mergedHeaders, uaSuffix)

	clientCfg := http.Config{
		BaseURL:    baseURL,
		Headers:    mergedHeaders,
		HTTPClient: cfg.HTTPClient,
	}
	if authManaged {
		clientCfg.HeadersFunc = cfg.HeadersFunc
		clientCfg.HeadersFuncCtx = cfg.HeadersFuncCtx
	} else if compatOwnAuth {
		// TS getHeaders: {...(apiKey && {Authorization: `Bearer ${apiKey}`}),
		// ...headers}. A caller Authorization header wins; an APIKeyFunc
		// that gives no key is still an error (round 117 rule).
		userHeaders, userKey, keyFunc := cfg.Headers, cfg.APIKey, cfg.APIKeyFunc
		clientCfg.HeadersFuncCtx = func(ctx context.Context) (map[string]string, error) {
			for k := range userHeaders {
				if strings.EqualFold(k, "Authorization") {
					return nil, nil
				}
			}
			key, err := providerutils.ResolveAPIKey(ctx, providerutils.ResolveAPIKeyOptions{
				APIKey: userKey, APIKeyFunc: keyFunc, Description: apiKeyDescription, Optional: keyFunc == nil,
			})
			if err != nil || key == "" {
				return nil, err
			}
			return map[string]string{"Authorization": "Bearer " + key}, nil
		}
	} else {
		// TS loadApiKey runs per request: a missing key is a LoadAPIKeyError.
		// An APIKeyFunc is called per request with the request's context
		// (TS 7716e189ee).
		userHeaders, userKey, keyFunc := cfg.Headers, cfg.APIKey, cfg.APIKeyFunc
		clientCfg.HeadersFuncCtx = func(ctx context.Context) (map[string]string, error) {
			if keyFunc != nil {
				return providerutils.RequestAuthHeaderFunc(ctx, userHeaders, providerutils.ResolveAPIKeyOptions{
					APIKey: userKey, APIKeyFunc: keyFunc, EnvVar: apiKeyEnv, Description: apiKeyDescription,
				}, "Authorization", "Bearer ")
			}
			return providerutils.RequestAuthHeader(userHeaders, userKey, apiKeyEnv, apiKeyDescription, "Authorization", "Bearer ")
		}
	}
	if baseURLErr != nil {
		clientCfg.HeadersFunc = func() (map[string]string, error) { return nil, baseURLErr }
	} else if hostErr != nil {
		clientCfg.HeadersFunc = func() (map[string]string, error) { return nil, hostErr }
	} else if wrapperErr != nil {
		clientCfg.HeadersFunc = func() (map[string]string, error) { return nil, wrapperErr }
	}
	client := http.NewClient(clientCfg)

	return &Provider{
		config: cfg,
		client: client,
	}
}

// resolvedClient resolves the provider headers (the API key, an APIKeyFunc
// or a token function) now and returns a client that sends them without
// resolving them again. TS evaluates `headers: combineHeaders(await
// resolve(this.config.headers), ...)` before it downloads URL edit inputs, so
// a missing key is the LoadAPIKeyError even when a download would fail, and
// the key is resolved once per call. The error is returned as is.
func (p *Provider) resolvedClient(ctx context.Context) (*http.Client, error) {
	headers, err := p.client.RequestHeadersCtx(ctx)
	if err != nil {
		return nil, err
	}
	return http.NewClient(http.Config{BaseURL: p.config.BaseURL, Headers: headers, HTTPClient: p.client.HTTPClient()}), nil
}

// CreateOpenAI creates a new OpenAI provider.
//
// It mirrors the TypeScript SDK createOpenAI export while New remains the
// idiomatic Go constructor.
func CreateOpenAI(cfg Config) *Provider {
	return New(cfg)
}

func (p *Provider) responsesFileIDPrefixes() []string {
	if p.config.FileIDPrefixes != nil {
		return p.config.FileIDPrefixes
	}
	return []string{"file-"}
}

func (p *Provider) explicitMessageItemType() bool {
	return p.config.ExplicitMessageItemType
}

func (p *Provider) responsesProviderName() string {
	if p.config.ResponsesProviderName != "" {
		return p.config.ResponsesProviderName
	}
	if name := p.Name(); name != "" && name != "openai" {
		return name + ".responses"
	}
	return "openai.responses"
}

func (p *Provider) responsesQuery() map[string]string { return p.query(p.config.ResponsesQuery) }

func (p *Provider) responsesProviderOptionsName() string {
	if p.config.ResponsesProviderOptionsName != "" {
		return p.config.ResponsesProviderOptionsName
	}
	if strings.Contains(p.responsesProviderName(), "azure") {
		return "azure"
	}
	return "openai"
}

func (p *Provider) completionProviderName() string {
	if p.config.CompletionProviderName != "" {
		return p.config.CompletionProviderName
	}
	if name := p.Name(); name != "" && name != "openai" {
		return name + ".completion"
	}
	return "openai.completion"
}

func (p *Provider) completionQuery() map[string]string { return p.query(p.config.CompletionQuery) }

func (p *Provider) completionProviderOptionsName() string {
	if p.config.CompletionProviderOptionsName != "" {
		return p.config.CompletionProviderOptionsName
	}
	if strings.Contains(p.completionProviderName(), "azure") {
		return "azure"
	}
	if p.config.OpenAICompatible {
		// TS OpenAICompatibleCompletionLanguageModel: provider.split('.')[0].
		name, _, _ := strings.Cut(p.Name(), ".")
		return providerutils.JSTrim(name)
	}
	return "openai"
}

// Name returns the provider name
func (p *Provider) Name() string {
	if p.config.Name != "" {
		return p.config.Name
	}
	return "openai"
}

// LanguageModel returns a language model by ID
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	return p.ResponsesModel(modelID)
}

// ChatModel returns a Chat Completions API language model by ID. It mirrors the
// TypeScript provider.chat factory while LanguageModel follows the TypeScript
// default provider function and returns a Responses API model.
func (p *Provider) ChatModel(modelID string) (provider.LanguageModel, error) {
	// Validate model ID
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	return NewLanguageModel(p, modelID), nil
}

// CompletionModel returns a language model that uses the OpenAI Completions API
// (/v1/completions). This mirrors the TypeScript provider.completion factory for
// instruct-style completion models.
func (p *Provider) CompletionModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	return NewCompletionModel(p, modelID), nil
}

// EmbeddingModel returns an embedding model by ID
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	// Validate model ID
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}

	return NewEmbeddingModel(p, modelID), nil
}

// ImageModel returns an image generation model by ID
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	if modelID == "" {
		modelID = "dall-e-3"
	}

	return NewImageModel(p, modelID), nil
}

// SpeechModel returns a speech synthesis model by ID
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	if modelID == "" {
		modelID = "tts-1"
	}

	return NewSpeechModel(p, modelID), nil
}

// TranscriptionModel returns a speech-to-text model by ID
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	if modelID == "" {
		modelID = "whisper-1"
	}

	return NewTranscriptionModel(p, modelID), nil
}

// RerankingModel returns a reranking model by ID
func (p *Provider) RerankingModel(modelID string) (provider.RerankingModel, error) {
	// OpenAI doesn't provide reranking models
	return nil, providererrors.NewNoSuchModelError(modelID, "rerankingModel")
}

// ResponsesModel returns a language model that uses the OpenAI Responses API
// (/v1/responses) instead of Chat Completions. Use this for models that benefit
// from stateful conversations, tool search, compaction, or Responses-only features.
func (p *Provider) ResponsesModel(modelID string) (provider.LanguageModel, error) {
	if modelID == "" {
		return nil, fmt.Errorf("model ID cannot be empty")
	}
	return NewResponsesLanguageModel(p, modelID), nil
}

// Client returns the HTTP client for making API requests
func (p *Provider) Client() *http.Client {
	return p.client
}

func (p *Provider) Files() provider.FilesAPI {
	return &FilesAPI{provider: p}
}

func (p *Provider) Skills() provider.SkillsAPI {
	return &SkillsAPI{provider: p}
}

// DecisionModel returns an experimental Choice/Score/Boolean decision model
// backed by the OpenAI Decisions API (POST /decisions). Mirrors TypeScript's
// OpenAIProvider.decisionModel, which uses DecisionOpenAIModel.
func (p *Provider) DecisionModel(modelID string) (provider.DecisionModel, error) {
	return NewDecisionModel(p, modelID), nil
}

// ExtractionModel returns an experimental typed field extraction model backed
// by the Responses API structured output. Mirrors TypeScript's
// OpenAIProvider.extractionModel (6d5094711e): the Responses language model
// wrapped in ExtractionLanguageModel, reported as "<name>.extraction".
func (p *Provider) ExtractionModel(modelID string) (provider.ExtractionModel, error) {
	lm, err := p.LanguageModel(modelID)
	if err != nil {
		return nil, err
	}
	return providerutils.NewExtractionLanguageModel(providerutils.ExtractionLanguageModelOptions{
		Model:    lm,
		Provider: p.Name() + ".extraction",
	})
}

// EvaluationModel is the deprecated form of DecisionModel.
//
// Deprecated: Use DecisionModel instead.
func (p *Provider) EvaluationModel(modelID string) (provider.EvaluationModel, error) {
	model, err := p.DecisionModel(modelID)
	if err != nil {
		return nil, err
	}
	return provider.AsEvaluationModel(model), nil
}

// apiError converts an HTTP error response with the model family's TS error
// structure: the OpenAI error schema for native models, the wrapper's
// CompatErrorStructure in OpenAICompatible mode. ok is false when neither
// applies (no HTTP response, or a compat wrapper without a structure).
func (p *Provider) apiError(name string, err error) (*providererrors.ProviderError, bool) {
	if !p.config.OpenAICompatible {
		return providerutils.OpenAICompatibleAPIError(name, err)
	}
	if p.config.CompatErrorStructure != nil {
		return p.config.CompatErrorStructure(name, err)
	}
	return nil, false
}

// query is the query of one model kind: the general Query with the per-kind
// one over it, key by key. nil when both are empty. The result is a copy.
func (p *Provider) query(kind map[string]string) map[string]string {
	if len(p.config.Query) == 0 && len(kind) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.config.Query)+len(kind))
	for k, v := range p.config.Query {
		out[k] = v
	}
	for k, v := range kind {
		out[k] = v
	}
	return out
}

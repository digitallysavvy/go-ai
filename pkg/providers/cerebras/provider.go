package cerebras

import (
	"bytes"
	"io"
	"net/http"
	"sort"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Provider implements the provider.Provider interface for Cerebras
// Cerebras is OpenAI-compatible, so we use the OpenAI implementation
type Provider struct {
	*openai.Provider
}

// Config contains configuration for the Cerebras provider
type Config struct {
	// APIKey is the Cerebras API key
	APIKey string

	// BaseURL is the base URL for the Cerebras API (optional)
	BaseURL string

	// Headers are custom HTTP headers sent with every request (TS provider
	// settings `headers`).
	Headers map[string]string `json:"headers,omitempty"`

	// HTTPClient overrides the HTTP client used for requests.
	HTTPClient *http.Client

	// APIKeyFunc resolves the API key before each request with the
	// request's context (TS `apiKey: Resolvable<string>`, 7716e189ee).
	// CEREBRAS_API_KEY is not read when it is set; setting both APIKey and
	// APIKeyFunc fails every request with an InvalidArgumentError.
	APIKeyFunc providerutils.APIKeyFunc `json:"-"`
}

// New creates a new Cerebras provider
// Cerebras uses OpenAI-compatible API
func New(cfg Config) *Provider {
	// TS loadApiKey: the key defaults to the CEREBRAS_API_KEY environment variable.
	if cfg.APIKeyFunc == nil {
		cfg.APIKey = providerutils.APIKeyOrEnv(cfg.APIKey, "CEREBRAS_API_KEY")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.cerebras.ai/v1"
	}

	structuredOutputs := true
	openaiProvider := openai.New(openai.Config{
		APIKey:            cfg.APIKey,
		APIKeyFunc:        cfg.APIKeyFunc,
		APIKeyEnvVar:      "CEREBRAS_API_KEY",
		APIKeyDescription: "Cerebras API key",
		Name:              "cerebras",
		BaseURL:           baseURL,
		Headers:           cfg.Headers,
		HTTPClient:        withCerebrasTransform(cfg.HTTPClient),
		// TS CerebrasChatLanguageModel extends OpenAICompatibleChatLanguageModel,
		// which supports video_url content parts (7dd9ec320c).
		AllowVideo:                true,
		OpenAICompatible:          true,
		SupportsStructuredOutputs: &structuredOutputs, // TS supportsStructuredOutputs: true
		UserAgentName:             "cerebras",
		// TransformRequestBody applies the structural (provider-options-
		// independent) half of TS transformCerebrasRequestBody: renaming
		// max_tokens -> max_completion_tokens and reasoning_content ->
		// reasoning. It runs before the body is captured for
		// provider.StreamRequestBody / types.StepRequest.Body, so that
		// exposed body matches what's actually sent (mirrors TS's
		// request.body reflecting the post-transform shape). The other half
		// of transformCerebrasRequestBody — merging providerOptions.cerebras
		// extras — needs per-call data buildRequestBodyWithWarnings has no
		// hook to receive (this hook's signature is intentionally the same
		// as TS's, taking only the body), so that half stays in
		// cerebrasTransformTransport, which still receives the per-call
		// extras via context (see cerebrasOptionsContextKey).
		TransformRequestBody: transformCerebrasRequestBody,
		// TS cerebrasMetadataExtractor (4a4e854fa6): the applied service
		// tier as providerMetadata.cerebras.serviceTier.
		MetadataExtractor: cerebrasMetadataExtractor{},
	})

	return &Provider{
		Provider: openaiProvider,
	}
}

// LanguageModel returns a Cerebras language model with Cerebras-specific
// request/response compatibility fixes layered over the OpenAI-compatible
// Chat Completions API (/chat/completions). Cerebras has no Responses API, so
// this must not use openai.Provider.LanguageModel (which returns the
// Responses model); TS createCerebras builds an OpenAICompatibleChatLanguageModel.
func (p *Provider) LanguageModel(modelID string) (provider.LanguageModel, error) {
	base, err := p.Provider.ChatModel(modelID)
	if err != nil {
		return nil, err
	}
	return &LanguageModel{base: base}, nil
}

// ChatModel is an alias for LanguageModel (TS provider.chat).
func (p *Provider) ChatModel(modelID string) (provider.LanguageModel, error) {
	return p.LanguageModel(modelID)
}

func withCerebrasTransform(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	} else {
		clone := *client
		client = &clone
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = cerebrasTransformTransport{base: base}
	return client
}

type cerebrasTransformTransport struct {
	base http.RoundTripper
}

func (t cerebrasTransformTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		return t.base.RoundTrip(req)
	}
	extras, hasExtras := req.Context().Value(cerebrasOptionsContextKey{}).(cerebrasRequestExtras)
	if !hasExtras {
		// renameReasoningContent/renameMaxTokens already ran as
		// openai.Config.TransformRequestBody when the body was built, so
		// with no per-call extras to merge there is nothing left for the
		// transport to rewrite.
		return t.base.RoundTrip(req)
	}
	// A RoundTripper must close the request body, also on error, and must
	// not modify the caller's request: the rewritten body goes on a clone.
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, internalhttp.RejectFetch(err)
	}
	// TS {...restArgs, ...extras}: the body keeps its key order, a key
	// already there keeps its place and the others follow it (a Go map
	// re-encode sorted every key).
	if parsed, ok := jsonorder.Parse(body); ok {
		if obj, isObj := parsed.(*jsonorder.Object); isObj {
			for _, key := range cerebrasExtrasKeyOrder(extras) {
				obj.Set(key, extras[key])
			}
			// The extras were made encodable before the call (a failure
			// there is an error with no request): a failure here is a bug,
			// and sending the body without the caller's options is not an
			// answer to it.
			transformed, err := obj.MarshalJSON()
			if err != nil {
				return nil, internalhttp.RejectFetch(err)
			}
			body = transformed
		}
	}
	clone := req.Clone(req.Context())
	clone.Body = io.NopCloser(bytes.NewReader(body))
	clone.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	clone.ContentLength = int64(len(body))
	return t.base.RoundTrip(clone)
}

// cerebrasOptionsContextKey is the context key LanguageModel uses to hand
// resolved providerOptions.cerebras extras to cerebrasTransformTransport.
// openai.Config.TransformRequestBody (transformCerebrasRequestBody, below)
// now covers the structural half of TS's transformRequestBody hook, but
// it's a static function set once at provider construction with no access
// to a specific call's GenerateOptions, so it can't read per-call
// providerOptions.cerebras extras. This context key carries those extras to
// cerebrasTransformTransport at the HTTP transport layer instead, which
// still has access to the per-request context.
type cerebrasOptionsContextKey struct{}

// transformCerebrasRequestBody is the openai.Config.TransformRequestBody hook
// (TS transformCerebrasRequestBody): the structural, provider-options-
// independent half of Cerebras's request rewriting. It runs inside
// buildRequestBodyWithWarnings, before the body is captured for both the
// outgoing request and the optional provider.StreamRequestBody exposure.
func transformCerebrasRequestBody(body map[string]interface{}) map[string]interface{} {
	renameReasoningContent(body)
	renameMaxTokens(body)
	// The shared chat model forwards unknown providerOptions.cerebras keys
	// verbatim (TS passthrough); TS's transform destructures these camelCase
	// keys out again and re-adds them as snake_case, which
	// cerebrasTransformTransport does per call.
	// queueThreshold goes out as the queue_threshold header instead
	// (TS 4a4e854fa6).
	for _, k := range []string{"parallelToolCalls", "topLogprobs", "logitBias", "serviceTier", "queueThreshold", "reasoningFormat", "promptCacheKey"} {
		delete(body, k)
	}
	return body
}

// renameMaxTokens mirrors TS transformCerebrasRequestBody: Cerebras expects
// max_completion_tokens, not the OpenAI-compatible chat model's max_tokens.
func renameMaxTokens(payload map[string]interface{}) {
	maxTokens, hasMaxTokens := payload["max_tokens"]
	if !hasMaxTokens {
		return
	}
	delete(payload, "max_tokens")
	payload["max_completion_tokens"] = maxTokens
}

// cerebrasExtrasTSOrder is the order TS transformCerebrasRequestBody adds
// the providerOptions.cerebras-derived fields in.
var cerebrasExtrasTSOrder = []string{
	"user", "logprobs", "reasoning_effort", "prediction",
	"parallel_tool_calls", "top_logprobs", "logit_bias", "service_tier", "reasoning_format", "prompt_cache_key",
}

// cerebrasExtrasKeyOrder lists the extras keys (the providerOptions.cerebras-
// derived fields, TS transformCerebrasRequestBody) in TS order, then any
// others sorted. strictJsonSchema is not among these: the base
// OpenAI-compatible chat model already applies it to
// response_format.json_schema.strict when building the body (see
// resolveCerebrasOptions).
func cerebrasExtrasKeyOrder(extras cerebrasRequestExtras) []string {
	keys := make([]string, 0, len(extras))
	seen := make(map[string]bool, len(extras))
	for _, k := range cerebrasExtrasTSOrder {
		if _, ok := extras[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range extras {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

// renameReasoningContent mirrors TS transformCerebrasRequestBody's assistant
// message rewrite: Cerebras expects reasoning history in the `reasoning`
// field, while the shared OpenAI-compatible converter serializes it as
// `reasoning_content`. body["messages"] is []map[string]interface{} when
// this runs as the body-build-time openai.Config.TransformRequestBody hook
// (prompt.ToOpenAIMessages's return type); []interface{} is also accepted
// so the same helper stays safe to reuse against a JSON-decoded body.
func renameReasoningContent(payload map[string]interface{}) {
	forEachMessageMap(payload["messages"], func(msg map[string]interface{}) {
		if role, _ := msg["role"].(string); role != "assistant" {
			return
		}
		reasoning, hasReasoningContent := msg["reasoning_content"]
		if !hasReasoningContent {
			return
		}
		delete(msg, "reasoning_content")
		if _, hasReasoning := msg["reasoning"]; !hasReasoning && reasoning != nil {
			msg["reasoning"] = reasoning
		}
	})
}

// forEachMessageMap calls fn for each message in messages, accepting either
// []map[string]interface{} (the Go request builder's own type) or
// []interface{} of map[string]interface{} (a JSON-decoded body).
func forEachMessageMap(messages interface{}, fn func(map[string]interface{})) {
	switch msgs := messages.(type) {
	case []map[string]interface{}:
		for _, msg := range msgs {
			fn(msg)
		}
	case []interface{}:
		for _, message := range msgs {
			if msg, ok := message.(map[string]interface{}); ok {
				fn(msg)
			}
		}
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "cerebras"
}

// EmbeddingModel returns a NoSuchModelError: Cerebras has no embedding
// models (TS createCerebras embeddingModel throws; provc-05).
func (p *Provider) EmbeddingModel(modelID string) (provider.EmbeddingModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "embeddingModel")
}

// ImageModel returns a NoSuchModelError (TS imageModel throws; provc-05).
func (p *Provider) ImageModel(modelID string) (provider.ImageModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "imageModel")
}

// SpeechModel returns a NoSuchModelError: TS createCerebras has no speech
// factory (provc-05).
func (p *Provider) SpeechModel(modelID string) (provider.SpeechModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "speechModel")
}

// TranscriptionModel returns a NoSuchModelError: TS createCerebras has no
// transcription factory (provc-05).
func (p *Provider) TranscriptionModel(modelID string) (provider.TranscriptionModel, error) {
	return nil, providererrors.NewNoSuchModelError(modelID, "transcriptionModel")
}

// applyCerebrasRequestExtras merges the providerOptions.cerebras-derived
// fields into a request body map (the exposed request body and raw request).
func applyCerebrasRequestExtras(value interface{}, extras cerebrasRequestExtras) {
	payload, ok := value.(map[string]interface{})
	if !ok {
		return
	}
	for key, val := range extras {
		payload[key] = val
	}
}

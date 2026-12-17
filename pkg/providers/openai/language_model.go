package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// LanguageModel implements the provider.LanguageModel interface for OpenAI
type LanguageModel struct {
	provider *Provider
	modelID  string
	// requestModelID, when set, is sent as `model` instead of modelID (TS
	// config.requestModelId; Azure reports the model ID but routes by deployment).
	requestModelID string
}

// WithRequestModelID sets the model ID sent to the API, keeping ModelID() (and
// capability detection) on the reported model ID. It returns m for chaining.
func (m *LanguageModel) WithRequestModelID(id string) *LanguageModel {
	m.requestModelID = id
	return m
}

func (m *LanguageModel) requestModel() string {
	if m.requestModelID != "" {
		return m.requestModelID
	}
	return m.modelID
}

// NewLanguageModel creates a new OpenAI language model
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	return &LanguageModel{
		provider: provider,
		modelID:  modelID,
	}
}

// SpecificationVersion returns the specification version
func (m *LanguageModel) SpecificationVersion() string {
	return "v4"
}

// fileReferenceProvider is the provider key used to resolve provider file
// references (types.FileDataTypeReference) to this model's file IDs. TS
// OpenAI (and Azure) chat resolves the fixed key "openai"; the
// openai-compatible chat models (baseten, deepinfra, cerebras, ...) resolve
// their own provider name, e.g. "baseten" for "baseten.chat" (TS #22466).
func (m *LanguageModel) fileReferenceProvider() string {
	if !m.provider.config.OpenAICompatible {
		return "openai"
	}
	name, _, _ := strings.Cut(m.Provider(), ".")
	name = providerutils.JSTrim(name) // TS provider.split('.')[0].trim()
	if name == "" {
		return "openai"
	}
	return name
}

// Provider returns the provider name
func (m *LanguageModel) Provider() string {
	if m.provider.config.ChatProviderName != "" {
		return m.provider.config.ChatProviderName
	}
	if name := m.provider.Name(); name != "" && name != "openai" {
		return name + ".chat"
	}
	return "openai.chat"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	// Most OpenAI models support tools (gpt-4, gpt-3.5-turbo, etc.)
	return true
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	// Only vision models support images (gpt-4-vision, gpt-4-turbo, etc.)
	return m.modelID == "gpt-4-vision-preview" ||
		m.modelID == "gpt-4-turbo" ||
		m.modelID == "gpt-4o" ||
		m.modelID == "gpt-4o-mini"
}

// SupportedURLs lists the URLs the model accepts directly, without the SDK
// downloading them first (TS supportedUrls).
func (m *LanguageModel) SupportedURLs() map[string][]string {
	if m.provider.config.OpenAICompatible {
		// TS OpenAICompatibleChatLanguageModel defaults supportedUrls to {}.
		return map[string][]string{}
	}
	return map[string][]string{
		"image/*": {`^https?://.*$`},
	}
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := m.provider.checkOptionCycle(opts.ProviderOptions, "openai"); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	opts = normalizedGenerateOptions(opts)
	// Build request body
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, false)
	if err != nil {
		return nil, err
	}

	// Make API request, capturing response headers.
	var response openAIResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/chat/completions",
		Query:            m.provider.query(m.provider.config.ChatQuery),
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), m.responseKind()),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}

	// TS result.response.body: the response as received.
	var rawResponse interface{}
	rawErr := jsonexact.Unmarshal(resp.Body, &rawResponse)
	result, err := m.convertGenerateResponse(ctx, response, resp.Body, rawResponse, opts.ProviderOptions)
	if err != nil {
		return nil, err
	}
	// TS result.request.body / result.response.body: the request as sent and
	// the response as received.
	result.RawRequest = reqBody
	// TS 934100cad4: request: {body, url}; core reduces the URL to its origin.
	result.RequestURL = m.chatRequestURL()
	result.RawResponse = rawResponse
	if rawErr != nil {
		result.RawResponse = response
	}
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	result.ResponseMetadata.Headers = result.ResponseHeaders
	return result, nil
}

// PrepareRequest returns the Chat Completions body and warnings DoGenerate
// would send, without a network call and without stream fields (TS
// OpenAICompatibleChatLanguageModel.prepareRequest, c9c6402cbd). Call
// headers are not applied.
func (m *LanguageModel) PrepareRequest(ctx context.Context, opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	return m.buildRequestBodyWithWarnings(opts, false)
}

// ConvertResponse converts a Chat Completions response body (JSON) into a
// generate result, without a network call (TS
// OpenAICompatibleChatLanguageModel.convertResponse, c9c6402cbd): content,
// finish reason, usage, provider metadata and the response id, model id and
// timestamp. The result has no warnings, request, response headers or
// response body. providerOptions are the request's provider options, so the
// provider metadata key matches DoGenerate. A body that fails the response
// schema returns a *providererrors.ValidationError, one without choices an
// InvalidResponseDataError.
func (m *LanguageModel) ConvertResponse(ctx context.Context, body []byte, providerOptions map[string]interface{}) (*types.GenerateResult, error) {
	if err := streaming.ValidateChatResponseBody(body, m.responseKind()); err != nil {
		return nil, err
	}
	var response openAIResponse
	if err := providerutils.UnmarshalChunk(body, &response); err != nil {
		_, typed := providerutils.ChunkParseFailure(string(body), err)
		return nil, typed
	}
	var rawResponse interface{}
	_ = jsonexact.Unmarshal(body, &rawResponse) //nolint:errcheck // validated above
	result, err := m.convertGenerateResponse(ctx, response, body, rawResponse, providerOptions)
	if err != nil {
		return nil, err
	}
	result.Warnings = []types.Warning{}
	return result, nil
}

// convertGenerateResponse is the response conversion DoGenerate and
// ConvertResponse share (TS convertGenerateResponse).
func (m *LanguageModel) convertGenerateResponse(ctx context.Context, response openAIResponse, body []byte, rawResponse interface{}, providerOptions map[string]interface{}) (*types.GenerateResult, error) {
	// TS: a response without choices is InvalidResponseDataError carrying
	// the raw response.
	if len(response.Choices) == 0 {
		return nil, providererrors.NewInvalidResponseDataError(rawResponse, "Response did not contain any choices.")
	}

	result := m.convertResponse(response)
	result.RawResponse = nil
	m.applyChatLogprobs(result, body)
	if m.provider.config.OpenAICompatible {
		m.applyCompatMetadataKey(result, providerOptions)
		if ex := m.provider.config.MetadataExtractor; ex != nil {
			extracted, err := ex.ExtractMetadata(ctx, rawResponse)
			if err != nil {
				return nil, err
			}
			key := providerutils.ResolveOpenAICompatibleMetadataKey(m.compatName(), providerOptions)
			result.ProviderMetadata = mergeExtractedMetadata(result.ProviderMetadata, key, extracted)
		}
		// The compat usage schema is loose: extra wire fields are kept in raw.
		if raw, ok := rawResponse.(map[string]interface{}); ok {
			if u, ok := raw["usage"].(map[string]interface{}); ok {
				result.Usage.Raw = u
			}
		}
	}
	result.ResponseMetadata = &types.ResponseMetadata{
		ID:      response.ID,
		ModelID: response.Model,
	}
	// TS getResponseMetadata: `created || undefined` -- a missing/zero
	// timestamp stays unset instead of becoming the Unix epoch.
	if response.Created != 0 {
		if t, ok := unixSecondsTime(response.Created); ok {
			result.ResponseMetadata.Timestamp = t.UTC()
		}
	}
	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := m.provider.checkOptionCycle(opts.ProviderOptions, "openai"); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	inner, warnings, err := m.openChatStream(ctx, opts)
	if err != nil {
		return nil, err
	}
	return streaming.NewWarningsStream(inner, warnings), nil
}

// openChatStream posts the streaming request and returns the unwrapped chat
// stream with the call warnings.
func (m *LanguageModel) openChatStream(ctx context.Context, opts *provider.GenerateOptions) (*openAIStream, []types.Warning, error) {
	opts = normalizedGenerateOptions(opts)
	// Build request body with streaming enabled
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, true)
	if err != nil {
		return nil, nil, err
	}

	// Make streaming API request
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/chat/completions",
		Query:   m.provider.query(m.provider.config.ChatQuery),
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, nil, m.handleError(err)
	}

	inner := newOpenAIStreamWithMetadata(httpResp.Body, opts.IncludeRawChunks, m.Provider(), httpResp.Header)
	inner.requestBody = reqBody
	inner.requestURL = m.chatRequestURL()
	inner.compat = m.provider.config.OpenAICompatible
	inner.convertUsageHook = m.provider.config.ConvertUsage
	if inner.compat {
		inner.metaKey = providerutils.ResolveOpenAICompatibleMetadataKey(m.compatName(), opts.ProviderOptions)
		if ex := m.provider.config.MetadataExtractor; ex != nil {
			inner.metaExtractor = ex.CreateStreamExtractor()
		}
		// TS openai-compatible pendingToolCalls: indexed tool call deltas
		// wait for their function.name (native OpenAI throws at once).
		inner.toolCallTracker.BufferNamelessIndexedCalls()
	}
	return inner, warnings, nil
}

// chatRequestURL is the URL DoGenerate and DoStream post to, as TS
// OpenAIChatLanguageModel reports it in `request.url` (934100cad4): the
// base URL, the /chat/completions path and the chat query (Azure
// api-version). The OpenAI-compatible model reports none, as TS
// OpenAICompatibleChatLanguageModel.
func (m *LanguageModel) chatRequestURL() string {
	if m.provider.config.OpenAICompatible {
		return ""
	}
	u := m.provider.config.BaseURL + "/chat/completions"
	if q := m.provider.query(m.provider.config.ChatQuery); len(q) > 0 {
		u += "?" + internalhttp.EncodeQuery(q)
	}
	return u
}

// buildRequestBody builds the OpenAI API request body.
//
// Deprecated: prefer buildRequestBodyWithWarnings, which also surfaces
// capability warnings (serviceTier, reasoningEffort, promptCacheRetention).
// Kept for existing callers/tests that only need the body.
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	body, _, _ := m.buildRequestBodyWithWarnings(opts, stream)
	return body
}

// buildRequestBodyWithWarnings builds the OpenAI Chat Completions API request
// body plus any capability warnings (unsupported serviceTier, reasoningEffort,
// promptCacheRetention on GPT-6+, etc.), mirroring TS's getArgs(). It returns
// an error only for schema normalization failures that TS surfaces as a
// thrown UnsupportedFunctionalityError (d5e3024: a non-string propertyNames
// sub-schema).
func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	opts = normalizedGenerateOptions(opts)
	var warnings []types.Warning
	capabilities := GetLanguageModelCapabilities(m.modelID)
	if m.provider.config.OpenAICompatible {
		// TS OpenAICompatibleChatLanguageModel has no model-id capability
		// logic: no developer role, sampling-parameter removal, GPT-6 effort
		// restrictions or service-tier gating.
		capabilities = LanguageModelCapabilities{
			SystemMessageMode:              "system",
			SupportsFlexProcessing:         true,
			SupportsPriorityProcessing:     true,
			SupportsNonReasoningParameters: true,
			// No model-id capability logic: keep promptCacheRetention and
			// temperature.
			SupportsPromptCacheRetention:            true,
			SupportsChatTemperatureWithoutReasoning: true,
		}
	}
	body := map[string]interface{}{
		"model": m.requestModel(),
	}
	if stream {
		body["stream"] = true
		// TS OpenAIChatLanguageModel always asks for usage; the
		// OpenAI-compatible model only when config.includeUsage is set.
		if (!m.provider.config.OpenAICompatible && !m.provider.config.OmitStreamUsage) || (m.provider.config.OpenAICompatible && m.provider.config.IncludeUsage) {
			body["stream_options"] = map[string]interface{}{"include_usage": true}
		}
	}

	// TS parseProviderOptions: an invalid provider option fails the call.
	if err := m.validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, nil, err
	}

	// Extract the "openai" provider options map once; every option below reads
	// from it.
	var openaiOpts map[string]interface{}
	if opts.ProviderOptions != nil {
		openaiOpts, _ = providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions["openai"])
	}
	// TS 6400cf8b88: on an Azure chat model `openai` and `azure` are merged
	// key by key, `azure` winning.
	optionKeys := m.chatProviderOptionKeys()
	if len(optionKeys) > 1 {
		merged := map[string]interface{}{}
		for _, key := range optionKeys {
			if o, ok := providerutils.NormalizeProviderOptionsObject(opts.ProviderOptions[key]); ok {
				for k, v := range o {
					merged[k] = v
				}
			}
		}
		openaiOpts = merged
	}

	// OpenAI-compatible wrappers (baseten, deepinfra, vertex MaaS, ...) read
	// options from openaiCompatible / <providerName> / <camelCaseName> like
	// TS OpenAICompatibleChatLanguageModel; the legacy "openai" key keeps
	// working underneath. Unknown keys from the provider-named maps are
	// forwarded to the request body (TS passes them through).
	var compatPassthrough map[string]interface{}
	if m.provider.config.OpenAICompatible {
		resolved, resolveWarnings := providerutils.ResolveOpenAICompatibleProviderOptions(m.fileReferenceProvider(), opts.ProviderOptions)
		warnings = append(warnings, resolveWarnings...)
		// Only the options TS OpenAICompatibleChatLanguageModel models itself
		// (user, reasoningEffort, textVerbosity; strictJsonSchema is read
		// separately) are interpreted from the provider-named maps; every
		// other key there is passed through to the body verbatim (below), not
		// also converted into the OpenAI-only snake_case fields. The legacy
		// "openai" key keeps its v0.5.2 native handling.
		merged := make(map[string]interface{}, len(openaiOpts)+3)
		for k, v := range openaiOpts {
			merged[k] = v
		}
		for _, k := range []string{"user", "reasoningEffort", "textVerbosity"} {
			if v, ok := resolved[k]; ok {
				merged[k] = v
			}
		}
		openaiOpts = merged
		compatPassthrough = resolved
	}

	// Extract store flag early — needed before message conversion so we can
	// filter unencrypted reasoning parts from assistant messages when store=false.
	// storeExplicit tracks whether the caller set the flag (so we only send it
	// in the request body when explicitly provided, not by default).
	store := true // effective value; default is server-side persistence
	storeExplicit := false
	if v, ok := openaiOpts["store"].(bool); ok {
		store = v
		storeExplicit = true
	}

	// isReasoningModel (TS getArgs: `openaiOptions.forceReasoning ??
	// modelCapabilities.isReasoningModel`). forceReasoning lets callers treat an
	// unrecognized "stealth" reasoning model ID as one, applying the same
	// parameter-compatibility rules and developer-role default.
	isReasoningModel := capabilities.IsReasoningModel
	if v, ok := openaiOpts["forceReasoning"].(bool); ok {
		isReasoningModel = v
	}

	// Resolve reasoning_effort (TS getArgs, 61a315e333 / d07b475bc8): an
	// explicit providerOptions.openai.reasoningEffort is sent unchanged;
	// otherwise the top-level `reasoning` is rounded to an effort the model
	// supports (resolveOpenAIReasoningEffort; Chat Completions never sends
	// "max" to a model with a known effort list). Models that reject
	// function tools with reasoning in Chat Completions (GPT-5.6+) get
	// "none" when function tools are present and no provider effort is set.
	// The OpenAI-compatible model sends the provider option (an explicit
	// null included, 5006d83c4e) or the top-level value unmapped.
	// Resolved early because the reasoning-model parameter-compatibility
	// gating below needs to know whether the effective effort is "none".
	var providerReasoningEffort *string
	if v, ok := openaiOpts["reasoningEffort"].(string); ok && v != "" {
		providerReasoningEffort = &v
	}
	resolvedReasoningEffort := ""
	compatReasoningEffortNull := false
	if m.provider.config.OpenAICompatible {
		if v, ok := openaiOpts["reasoningEffort"]; ok && v == nil {
			compatReasoningEffortNull = true
		} else if providerReasoningEffort != nil {
			resolvedReasoningEffort = *providerReasoningEffort
		} else if providerutils.IsCustomReasoning(opts.Reasoning) {
			if hook := m.provider.config.MapReasoning; hook != nil {
				if effort, ok := hook(*opts.Reasoning, &warnings); ok {
					resolvedReasoningEffort = effort
				}
			} else {
				resolvedReasoningEffort = string(*opts.Reasoning)
			}
		}
	} else {
		requiresNoReasoningEffort := !capabilities.SupportsChatFunctionToolsWithReasoning &&
			providerReasoningEffort == nil && chatHasFunctionTool(opts.Tools)
		if requiresNoReasoningEffort && capabilities.SupportedReasoningEfforts != nil &&
			!chatEffortListContains(capabilities.SupportedReasoningEfforts, "none") {
			// TS 2c7a5a018c: "none" is not an effort of the model, so function
			// tools cannot be sent in Chat Completions at all.
			return nil, nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: "function tools with " + m.modelID + " in the Chat Completions API; use the Responses API instead",
			}
		}
		if requiresNoReasoningEffort {
			if providerutils.IsCustomReasoning(opts.Reasoning) && *opts.Reasoning != types.ReasoningNone {
				warnings = append(warnings, types.Warning{
					Type:    "compatibility",
					Feature: "reasoning",
					Details: m.modelID + ` does not support function tools with reasoning in the Chat Completions API. reasoning effort set to "none". Use the Responses API to combine reasoning with function tools.`,
				})
			}
			resolvedReasoningEffort = "none"
		} else {
			// Only the Responses API supports "max".
			var supported []string
			if capabilities.SupportedReasoningEfforts != nil {
				supported = make([]string, 0, len(capabilities.SupportedReasoningEfforts))
				for _, e := range capabilities.SupportedReasoningEfforts {
					if e != "max" {
						supported = append(supported, e)
					}
				}
			}
			resolvedReasoningEffort = resolveOpenAIReasoningEffort(providerReasoningEffort, opts.Reasoning, supported, &warnings)
		}
	}

	// TS getArgs warning order: reasoningEffort, topK, reasoningSummary, message
	// warnings, response-format schema warnings, promptCacheRetention, the
	// reasoning-model removals, serviceTier and finally the tool warnings.
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}

	// reasoningSummary is a Responses API option; the chat options schema has
	// no field for it, so it would otherwise be silently dropped. Warn
	// instead (TS commit 5b8e63bad8, #21178). The message is provider-neutral
	// because azure.chat() shares this code path.
	if chatRawOptionSet(opts.ProviderOptions, optionKeys, "reasoningSummary") {
		warnings = append(warnings, types.Warning{
			Type:    "unsupported",
			Feature: "reasoningSummary",
			Details: "reasoningSummary is only supported by the Responses API, not the Chat Completions API",
		})
	}

	// Convert messages, filtering unencrypted reasoning from assistant messages
	// when store=false. Without server-side persistence the API cannot reconstruct
	// the reasoning context in subsequent turns, making these parts useless.
	convertMessages := func(msgs []types.Message) []types.Message {
		if store {
			return msgs
		}
		filtered := make([]types.Message, len(msgs))
		copy(filtered, msgs)
		for i, msg := range filtered {
			if msg.Role == types.RoleAssistant {
				filtered[i].Content = filterUnencryptedReasoningParts(msg.Content, false)
			}
		}
		return filtered
	}

	// SanitizeReplayedToolCallArguments matches TS's OpenAI-only
	// serializeToolCallArguments (convert-to-openai-chat-messages.ts): a
	// replayed tool-call RawArguments string that doesn't parse to a JSON
	// object is sent as "{}" rather than forwarded verbatim. This is unique
	// to OpenAI's own chat conversion -- other ToOpenAIMessages callers
	// (Groq/DeepSeek/openai-compatible/Alibaba/...) must not opt in.
	native := !m.provider.config.OpenAICompatible
	// A prompt with neither messages nor text (e.g. system-only) must still
	// carry a concrete message slice for the system-message prepend below.
	body["messages"] = []map[string]interface{}{}
	toOpenAIMessagesOpts := prompt.ToOpenAIMessagesOptions{ThoughtSignatureKey: m.thoughtSignatureKey(), SanitizeReplayedToolCallArguments: native, IncludePromptCacheBreakpoint: native, WrapToolErrorOutputs: native, AllowVideo: m.provider.config.AllowVideo || m.provider.config.OpenAICompatible, SupportsMultiPartToolContent: m.provider.config.SupportsMultiPartToolContent, Provider: m.fileReferenceProvider()}
	toOpenAIMessagesOpts.FileParts = prompt.FilePartsOpenAIChat
	// TS: both the OpenAI chat and the OpenAI-compatible chat converters
	// encode tool values with stringifyWithBigIntAndCycles.
	toOpenAIMessagesOpts.StringifyBigIntAndCycles = true
	if !native {
		toOpenAIMessagesOpts.ReasoningKey = "reasoning_content"
		toOpenAIMessagesOpts.SpreadCompatMetadata = true
		toOpenAIMessagesOpts.FileParts = prompt.FilePartsOpenAICompatible
	} else {
		// TS 243bf221a8: providerOptions.openai.name per message (OpenAI and
		// Azure chat; the openai-compatible converter does not read it).
		toOpenAIMessagesOpts.MessageNameKey = "openai"
	}
	if opts.Prompt.IsMessages() {
		converted, messageWarnings, convErr := prompt.ToOpenAIMessagesWithWarnings(convertMessages(opts.Prompt.Messages), toOpenAIMessagesOpts)
		if convErr != nil {
			return nil, nil, convErr
		}
		warnings = append(warnings, messageWarnings...)
		body["messages"] = converted
	} else if opts.Prompt.IsSimple() {
		converted, messageWarnings, convErr := prompt.ToOpenAIMessagesWithWarnings(prompt.SimpleTextToMessages(opts.Prompt.Text), toOpenAIMessagesOpts)
		if convErr != nil {
			return nil, nil, convErr
		}
		warnings = append(warnings, messageWarnings...)
		body["messages"] = converted
	}

	// Add system message if present.
	// Reasoning models (o1, o3, o4-mini, gpt-5.x non-chat, GPT-6+) require the
	// "developer" role instead of "system" per OpenAI's API specification
	// (34c53c0: GetLanguageModelCapabilities.SystemMessageMode). A caller may
	// override the mode explicitly via providerOptions.openai.systemMessageMode
	// (TS convertToOpenAIChatMessages: 'system' | 'developer' | 'remove'),
	// which takes precedence over the capability-derived default (TS getArgs:
	// `openaiOptions.systemMessageMode ?? (isReasoningModel ? 'developer' :
	// modelCapabilities.systemMessageMode)`).
	// The same mode applies to system-role messages carried in Messages (TS
	// convertToOpenAIChatMessages handles every system message alike).
	systemRole := capabilities.SystemMessageMode
	if isReasoningModel {
		systemRole = "developer"
	}
	if v, ok := openaiOpts["systemMessageMode"].(string); ok && v != "" {
		systemRole = v
	}
	if msgs, ok := body["messages"].([]map[string]interface{}); ok {
		kept := make([]map[string]interface{}, 0, len(msgs))
		removed := 0
		for _, mm := range msgs {
			if mm["role"] == "system" {
				switch systemRole {
				case "developer":
					mm["role"] = "developer"
				case "remove":
					removed++
					continue
				}
			}
			kept = append(kept, mm)
		}
		body["messages"] = kept
		// TS warns once per removed system message
		// (convert-to-openai-chat-messages.ts:115-120).
		for i := 0; i < removed; i++ {
			warnings = append(warnings, types.Warning{
				Type:    "other",
				Message: "system messages are removed for this model",
				Details: "system messages are removed for this model",
			})
		}
	}
	if opts.Prompt.System != "" {
		messages, _ := body["messages"].([]map[string]interface{})
		role := systemRole
		switch role {
		case "remove":
			warnings = append(warnings, types.Warning{
				Type:    "other",
				Message: "system messages are removed for this model",
				Details: "system messages are removed for this model",
			})
			body["messages"] = messages
		default:
			systemMsg := map[string]interface{}{
				"role":    role,
				"content": opts.Prompt.System,
			}
			body["messages"] = append([]map[string]interface{}{systemMsg}, messages...)
		}
	}

	// Add response format if present
	// Response format (TS openai-chat-language-model.ts): json_schema when a
	// schema is present (strictJsonSchema defaults to true), else json_object.
	// The schema is normalized for OpenAI structured outputs first (d5e3024,
	// 411b3f2: drop propertyNames / lookaround patterns).
	responseFormat := opts.ResponseFormat
	if m.provider.config.OpenAICompatible {
		supportsStructured := m.provider.config.SupportsStructuredOutputs != nil && *m.provider.config.SupportsStructuredOutputs // TS default false
		// OpenAICompatibleChatLanguageModel: json_schema only when
		// supportsStructuredOutputs and a schema is present (no strict flag, no
		// OpenAI schema normalization), else json_object.
		if responseFormat != nil && responseFormat.Type == "json" {
			schema := providerutils.ResponseFormatJSONSchema(responseFormat.Schema)
			if supportsStructured && schema != nil {
				name := responseFormat.Name
				if name == "" {
					name = "response"
				}
				strict := true
				cname, _, _ := strings.Cut(m.provider.Name(), ".")
				if resolved, _ := providerutils.ResolveOpenAICompatibleProviderOptions(providerutils.JSTrim(cname), opts.ProviderOptions); resolved != nil {
					if v, ok := resolved["strictJsonSchema"].(bool); ok {
						strict = v
					}
				}
				js := map[string]interface{}{"schema": schema, "strict": strict, "name": name}
				if responseFormat.Description != "" {
					js["description"] = responseFormat.Description
				}
				body["response_format"] = map[string]interface{}{"type": "json_schema", "json_schema": js}
			} else {
				body["response_format"] = map[string]interface{}{"type": "json_object"}
				if schema != nil {
					warnings = append(warnings, types.Warning{
						Type:    "unsupported",
						Feature: "responseFormat",
						Details: "JSON response format schema is only supported with structuredOutputs",
					})
				}
			}
		}
	} else {
		if responseFormat != nil && responseFormat.Type == "json" {
			if rawSchema := providerutils.ResponseFormatJSONSchemaOrdered(responseFormat.Schema); rawSchema != nil {
				{
					normalizedSchema, schemaWarnings, normErr := NormalizeOpenAISchemaValue(rawSchema)
					if normErr != nil {
						return nil, nil, normErr
					}
					warnings = append(warnings, schemaWarnings...)
					rfCopy := *responseFormat
					rfCopy.Schema = normalizedSchema
					responseFormat = &rfCopy
				}
			}
		}
		if format, fmtWarnings := providerutils.ChatResponseFormat(responseFormat, providerutils.ChatResponseFormatOptions{
			StructuredOutputs: true,
			StrictJSONSchema:  m.strictJSONSchema(opts.ProviderOptions),
		}); format != nil {
			body["response_format"] = format
			warnings = append(warnings, fmtWarnings...)
		}
	}

	// Apply OpenAI-specific provider options
	// Add prompt cache retention if present.
	// Supports "in_memory" (default) and "24h" (for gpt-5.1 series).
	// GPT-6+ models don't support it; use promptCacheOptions instead
	// (b2b1bb9).
	if promptCacheRetention, ok := openaiOpts["promptCacheRetention"].(string); ok && promptCacheRetention != "" {
		// TS promptCache.retention is false for GPT-6 and later models.
		if !capabilities.SupportsPromptCacheRetention {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "promptCacheRetention",
				Details: "promptCacheRetention is not supported by GPT-6 and later models; use promptCacheOptions instead",
			})
		} else {
			body["prompt_cache_retention"] = promptCacheRetention
		}
	}

	// Add optional parameters
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.MaxTokens != nil {
		body["max_tokens"] = *opts.MaxTokens
	}
	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	if opts.StopSequences != nil { // TS != null: an empty array counts
		body["stop"] = opts.StopSequences
	}
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}
	// maxCompletionTokens (TS: openaiOptions.maxCompletionTokens, useful for
	// reasoning models). Forwarded unconditionally like TS baseArgs; the
	// reasoning-model gating below only backfills max_completion_tokens from
	// max_tokens when this was not already explicitly set.
	if v, ok := openaiOpts["maxCompletionTokens"]; ok && v != nil {
		if n, ok := responsesJSNumber(v); ok { // z.number(): a fraction is sent as is
			body["max_completion_tokens"] = n
		}
	}
	// logitBias forwards as-is (TS: z.record(coerced numeric token id, bias)).
	if v, ok := openaiOpts["logitBias"]; ok && v != nil {
		body["logit_bias"] = v
	}
	// logprobs / top_logprobs (TS getArgs):
	//   logprobs: true when openaiOptions.logprobs === true or is a number.
	//   top_logprobs: the number when openaiOptions.logprobs is a number;
	//   0 when it is boolean true; omitted otherwise.
	if v, ok := openaiOpts["logprobs"]; ok && v != nil {
		switch lp := v.(type) {
		case bool:
			if lp {
				body["logprobs"] = true
				body["top_logprobs"] = 0
			}
		default:
			if n, ok := responsesJSNumber(v); ok { // z.number(): a fraction is sent as is
				body["logprobs"] = true
				body["top_logprobs"] = n
			}
		}
	}
	if v, ok := openaiOpts["parallelToolCalls"].(bool); ok {
		body["parallel_tool_calls"] = v
	}
	if v, ok := openaiOpts["user"].(string); ok { // z.string(): "" is forwarded like TS
		body["user"] = v
	}
	if v, ok := openaiOpts["metadata"]; ok && v != nil {
		body["metadata"] = v
	}
	if v, ok := openaiOpts["prediction"]; ok && v != nil {
		body["prediction"] = v
	}
	if v, ok := openaiOpts["safetyIdentifier"].(string); ok { // z.string(): "" is forwarded like TS
		body["safety_identifier"] = v
	}
	if v, ok := openaiOpts["promptCacheKey"].(string); ok { // z.string(): "" is forwarded like TS
		body["prompt_cache_key"] = v
	}

	// Remove unsupported sampling settings for reasoning models (TS getArgs;
	// see https://platform.openai.com/docs/guides/reasoning#limitations).
	// GPT-5.1+ (but not GPT-6+) models allow temperature/topP/logprobs when
	// reasoningEffort resolves to "none"
	// (GetLanguageModelCapabilities.SupportsNonReasoningParameters).
	if isReasoningModel {
		if resolvedReasoningEffort != "none" || !capabilities.SupportsNonReasoningParameters {
			if _, ok := body["temperature"]; ok {
				delete(body, "temperature")
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "temperature",
					Details: "temperature is not supported for reasoning models",
				})
			}
			if _, ok := body["top_p"]; ok {
				delete(body, "top_p")
				warnings = append(warnings, types.Warning{
					Type:    "unsupported",
					Feature: "topP",
					Details: "topP is not supported for reasoning models",
				})
			}
			if _, ok := body["logprobs"]; ok {
				delete(body, "logprobs")
				warnings = append(warnings, types.Warning{
					Type:    "other",
					Message: "logprobs is not supported for reasoning models",
					Details: "logprobs is not supported for reasoning models",
				})
			}
		}

		if _, ok := body["frequency_penalty"]; ok {
			delete(body, "frequency_penalty")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "frequencyPenalty",
				Details: "frequencyPenalty is not supported for reasoning models",
			})
		}
		if _, ok := body["presence_penalty"]; ok {
			delete(body, "presence_penalty")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "presencePenalty",
				Details: "presencePenalty is not supported for reasoning models",
			})
		}
		if _, ok := body["logit_bias"]; ok {
			delete(body, "logit_bias")
			warnings = append(warnings, types.Warning{
				Type:    "other",
				Message: "logitBias is not supported for reasoning models",
				Details: "logitBias is not supported for reasoning models",
			})
		}
		if _, ok := body["top_logprobs"]; ok {
			delete(body, "top_logprobs")
			warnings = append(warnings, types.Warning{
				Type:    "other",
				Message: "topLogprobs is not supported for reasoning models",
				Details: "topLogprobs is not supported for reasoning models",
			})
		}

		// Reasoning models use max_completion_tokens instead of max_tokens.
		if maxTokens, ok := body["max_tokens"]; ok {
			if _, hasMCT := body["max_completion_tokens"]; !hasMCT {
				body["max_completion_tokens"] = maxTokens
			}
			delete(body, "max_tokens")
		}
	} else if !capabilities.SupportsChatTemperatureWithoutReasoning {
		if _, ok := body["temperature"]; ok {
			delete(body, "temperature")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "temperature",
				Details: "temperature is not supported for the search preview models and has been removed.",
			})
		}
	}

	if resolvedReasoningEffort != "" {
		body["reasoning_effort"] = resolvedReasoningEffort
	} else if compatReasoningEffortNull {
		body["reasoning_effort"] = nil
	}

	// promptCacheOptions (b2b1bb9): {mode, ttl} forwarded as-is to
	// prompt_cache_options.
	if promptCacheOptions, ok := openaiOpts["promptCacheOptions"]; ok && promptCacheOptions != nil {
		// zod's object schema drops unknown keys before TS sends it
		// (openai-chat-language-model-options.ts:180-185: mode, ttl).
		if m, isMap := promptCacheOptions.(map[string]interface{}); isMap {
			known := make(map[string]interface{}, len(m))
			for _, k := range []string{"mode", "ttl"} {
				if v, has := m[k]; has {
					known[k] = v
				}
			}
			promptCacheOptions = known
		}
		body["prompt_cache_options"] = promptCacheOptions
	}
	// serviceTier (17d3436/4cd4548): flex requires supportsFlexProcessing;
	// priority/fast require supportsPriorityProcessing.
	if serviceTier, ok := openaiOpts["serviceTier"].(string); ok && serviceTier != "" {
		switch {
		case serviceTier == "flex" && !capabilities.SupportsFlexProcessing:
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "serviceTier",
				Details: "flex processing is only available for o3, o4-mini, and gpt-5 models",
			})
		case (serviceTier == "priority" || serviceTier == "fast") && !capabilities.SupportsPriorityProcessing:
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "serviceTier",
				Details: "priority processing is only available for supported models (gpt-4, gpt-5, gpt-5-mini, o3, o4-mini) and requires Enterprise access. gpt-5-nano is not supported",
			})
		default:
			body["service_tier"] = serviceTier
		}
	}
	// Add tools if present. Function tool parameter schemas are normalized
	// for OpenAI structured outputs (d5e3024, 411b3f2), mirroring TS
	// prepareChatTools -- kept local to the OpenAI chat model rather than the
	// shared tool.ToOpenAIFormat helper, which other OpenAI-compatible
	// providers also use.
	if len(opts.Tools) > 0 {
		// Provider-defined tools are not Chat Completions tools: TS warns
		// `tool type: provider` (native) / `provider-defined tool <id>`
		// (openai-compatible) and drops them.
		var label func(types.Tool) string
		if !m.provider.config.OpenAICompatible {
			label = func(types.Tool) string { return "tool type: provider" }
		}
		if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
			return nil, nil, err
		}
		functionTools, droppedTools := tool.DropProviderDefinedTools(opts.Tools, label)
		warnings = append(warnings, droppedTools...)
		openaiTools := tool.ToOpenAIFormat(functionTools)
		normalizedTools, toolSchemaWarnings, normErr := normalizeOpenAIChatToolSchemas(openaiTools)
		if normErr != nil {
			return nil, nil, normErr
		}
		warnings = append(warnings, toolSchemaWarnings...)
		body["tools"] = normalizedTools
		// TS prepareChatTools / openai-compatible prepareTools throw for an
		// unknown tool choice type.
		if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
			return nil, nil, err
		}
		if opts.ToolChoice.Type != "" {
			body["tool_choice"] = tool.ConvertToolChoiceToOpenAI(opts.ToolChoice)
		}
	}

	// Forward store only when explicitly set (already extracted above).
	if storeExplicit {
		body["store"] = store
	}
	// textVerbosity controls the length/detail of the model's text response.
	// Maps to top-level "verbosity" in the Chat Completions API.
	textVerbositySet := false
	if v, ok := openaiOpts["textVerbosity"].(string); ok {
		body["verbosity"] = v
		textVerbositySet = true
	}

	for k, v := range compatPassthrough {
		switch k {
		case "user", "reasoningEffort", "textVerbosity", "strictJsonSchema",
			"messages", "tools", "tool_choice":
			continue
		case "stream", "stream_options":
			// TS doStream writes them after the spread; doGenerate posts
			// the raw values as given.
			if stream {
				continue
			}
		case "verbosity":
			// TS add01abd2c: verbosity is written after the passthrough only
			// when textVerbosity is set, so a raw verbosity survives otherwise.
			if textVerbositySet {
				continue
			}
		case "reasoning_effort":
			// TS 5006d83c4e: reasoning_effort is written after the
			// passthrough only when it has a value, so a raw
			// reasoning_effort (null included) is no longer overwritten.
			if resolvedReasoningEffort != "" || compatReasoningEffortNull {
				continue
			}
		}
		body[k] = v
	}

	if m.provider.config.TransformRequestBody != nil {
		body = m.provider.config.TransformRequestBody(body)
	}
	if m.provider.config.TransformRequestBodyWithWarnings != nil {
		var transformWarnings []types.Warning
		body, transformWarnings = m.provider.config.TransformRequestBodyWithWarnings(body)
		warnings = append(warnings, transformWarnings...)
	}

	return body, warnings, nil
}

// chatHasFunctionTool reports whether any tool is a function tool (TS
// `tools?.some(tool => tool.type === 'function')`).
func chatHasFunctionTool(tools []types.Tool) bool {
	for _, t := range tools {
		if !providerutils.IsProviderToolType(t) {
			return true
		}
	}
	return false
}

// convertUsage converts the wire usage with the model's token accounting.
func (m *LanguageModel) convertUsage(usage openAIUsage) types.Usage {
	if m.provider.config.OpenAICompatible {
		if hook := m.provider.config.ConvertUsage; hook != nil {
			return hook(compatUsageObject(usage))
		}
		return convertCompatUsage(usage)
	}
	return convertOpenAIUsage(usage)
}

// compatUsageObject is the usage object as the provider sent it (the typed
// fields when the wire object was not kept).
func compatUsageObject(usage openAIUsage) map[string]interface{} {
	if usage.rawFull != nil {
		return usage.rawFull
	}
	obj := map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	}
	return obj
}

// convertResponse converts an OpenAI response to GenerateResult
// Updated in v6.0 to support detailed usage tracking
func (m *LanguageModel) convertResponse(response openAIResponse) *types.GenerateResult {
	result := &types.GenerateResult{
		Usage:       m.convertUsage(response.Usage),
		RawResponse: response,
	}

	// Extract content from first choice
	if len(response.Choices) > 0 {
		choice := response.Choices[0]

		// Extract text: prefer message content, falling back to the audio
		// transcript for audio-output models (6d1f881).
		if choice.Message.Content != "" {
			result.Text = choice.Message.Content
		} else if choice.Message.Audio != nil && choice.Message.Audio.Transcript != "" {
			result.Text = choice.Message.Audio.Transcript
		}

		// Reasoning text from OpenAI-compatible hosts comes first (TS
		// openai-compatible content order: reasoning, text, tool calls).
		if m.provider.config.OpenAICompatible {
			// content may carry thinking parts (TS convertOpenAICompatibleContent).
			if choice.Message.ContentThinking != "" {
				result.Content = append(result.Content, types.ReasoningContent{Text: choice.Message.ContentThinking})
			}
			reasoning := choice.Message.ReasoningContent
			if reasoning == nil {
				reasoning = choice.Message.Reasoning
			}
			if reasoning != nil && *reasoning != "" {
				result.Content = append(result.Content, types.ReasoningContent{Text: *reasoning})
			}
		}

		// TS f6dbf04b5d / 646a7e3c2e: a refusal is returned as text. When the
		// model refuses after answering, the content text and the refusal are
		// two text parts (content first); Text joins them.
		refusal := chatRefusalText(choice.Message.Refusal)
		hasRefusal := refusal != ""
		if hasRefusal {
			if result.Text != "" {
				result.Content = append(result.Content, types.TextContent{Text: result.Text})
			}
			result.Content = append(result.Content, types.TextContent{Text: refusal})
			result.Text += refusal
		}

		// Extract tool calls
		if len(choice.Message.ToolCalls) > 0 {
			result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
			for i, tc := range choice.Message.ToolCalls {
				var args map[string]interface{}
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args) //nolint:errcheck

				id := tc.ID
				if id == "" {
					// TS: toolCall.id ?? generateId().
					id = streaming.GenerateID()
				}
				result.ToolCalls[i] = types.ToolCall{
					ID:        id,
					ToolName:  tc.Function.Name,
					Arguments: args,
					// Wire text keeps the key order TS keeps (JSON.stringify of the parsed input).
					RawArguments: tc.Function.Arguments,
				}
				if m.provider.config.OpenAICompatible && tc.ExtraContent != nil && tc.ExtraContent.Google != nil &&
					tc.ExtraContent.Google.ThoughtSignature != nil && *tc.ExtraContent.Google.ThoughtSignature != "" {
					sig := *tc.ExtraContent.Google.ThoughtSignature
					key := m.compatName()
					result.ToolCalls[i].ThoughtSignature = sig
					result.ToolCalls[i].ProviderMetadata = map[string]interface{}{key: map[string]interface{}{"thoughtSignature": sig}}
				}
			}
		}

		// url_citation annotations become url sources (TS OpenAIChatLanguageModel).
		if !m.provider.config.OpenAICompatible {
			for _, ann := range choice.Message.Annotations {
				if ann.Type == "url_citation" && ann.URLCitation != nil {
					result.Content = append(result.Content, types.SourceContent{
						SourceType: "url",
						ID:         streaming.GenerateID(),
						URL:        ann.URLCitation.URL,
						Title:      ann.URLCitation.Title,
					})
				}
			}
		}

		// Extract finish reason
		result.FinishReason = mapOpenAIChatFinishReason(choice.FinishReason, hasRefusal)
		result.RawFinishReason = choice.FinishReason

		result.ProviderMetadata = m.chatProviderMetadata(response.Usage.CompletionTokensDetails, nil)
	} else {
		result.ProviderMetadata = m.chatProviderMetadata(response.Usage.CompletionTokensDetails, nil)
	}

	return result
}

// chatProviderOptionKeys are the providerOptions namespaces the native chat
// model reads: "openai", plus "azure" (winning) when the provider string
// includes "azure" (TS 6400cf8b88 resolveProviderOptions merge). The
// openai-compatible mode resolves its own keys.
func (m *LanguageModel) chatProviderOptionKeys() []string {
	if !m.provider.config.OpenAICompatible && strings.Contains(m.Provider(), "azure") {
		return []string{"openai", "azure"}
	}
	return []string{"openai"}
}

// chatRawOptionSet reports whether any of keys holds a non-null option
// (TS providerOptionsNames.some(name => providerOptions?.[name]?.[option] != null)).
func chatRawOptionSet(providerOptions map[string]interface{}, keys []string, option string) bool {
	for _, key := range keys {
		if o, ok := providerutils.NormalizeProviderOptionsObject(providerOptions[key]); ok && o[option] != nil {
			return true
		}
	}
	return false
}

// applyChatLogprobs adds choices[0].logprobs to the provider metadata (TS
// providerMetadata.openai.logprobs; native OpenAI chat only): the content
// logprobs followed by the refusal logprobs when either is non-null
// (646a7e3c2e). An explicitly empty list is reported as [].
func (m *LanguageModel) applyChatLogprobs(result *types.GenerateResult, body []byte) {
	if m.provider.config.OpenAICompatible {
		return
	}
	var wire struct {
		Choices []struct {
			Logprobs *struct {
				Content json.RawMessage `json:"content"`
				Refusal json.RawMessage `json:"refusal"`
			} `json:"logprobs"`
		} `json:"choices"`
	}
	if jsonexact.Unmarshal(body, &wire) != nil || len(wire.Choices) == 0 || wire.Choices[0].Logprobs == nil {
		return
	}
	lp := wire.Choices[0].Logprobs
	combined, ok := concatChatLogprobs(lp.Content, lp.Refusal)
	if !ok {
		return
	}
	if meta, ok := result.ProviderMetadata["openai"].(map[string]interface{}); ok {
		meta["logprobs"] = combined
	}
}

// concatChatLogprobs returns [...content ?? [], ...refusal ?? []] and true
// when either list is non-null.
func concatChatLogprobs(content, refusal json.RawMessage) ([]json.RawMessage, bool) {
	isNull := func(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }
	if isNull(content) && isNull(refusal) {
		return nil, false
	}
	out := []json.RawMessage{}
	for _, raw := range []json.RawMessage{content, refusal} {
		if isNull(raw) {
			continue
		}
		// TS schema output: {token, logprob, top_logprobs: [{token, logprob}]}
		// (other wire keys such as bytes are dropped).
		var items []json.RawMessage
		if json.Unmarshal(normalizeResponsesLogprobs(raw), &items) == nil {
			out = append(out, items...)
		}
	}
	return out, true
}

// chatProviderMetadata builds the provider metadata TS OpenAIChatLanguageModel
// (key "openai") and OpenAICompatibleChatLanguageModel (key = providerOptions
// name) attach to results: accepted/rejected prediction tokens and logprobs.
func (m *LanguageModel) chatProviderMetadata(details *struct {
	ReasoningTokens          *int `json:"reasoning_tokens,omitempty"`
	AcceptedPredictionTokens *int `json:"accepted_prediction_tokens,omitempty"`
	RejectedPredictionTokens *int `json:"rejected_prediction_tokens,omitempty"`
}, logprobs json.RawMessage) map[string]interface{} {
	key := "openai"
	if m.provider.config.OpenAICompatible {
		key = m.compatName()
	}
	meta := map[string]interface{}{}
	if details != nil {
		if details.AcceptedPredictionTokens != nil {
			meta["acceptedPredictionTokens"] = *details.AcceptedPredictionTokens
		}
		if details.RejectedPredictionTokens != nil {
			meta["rejectedPredictionTokens"] = *details.RejectedPredictionTokens
		}
	}
	if len(logprobs) > 0 && !m.provider.config.OpenAICompatible {
		meta["logprobs"] = logprobs
	}
	return map[string]interface{}{key: meta}
}

// convertOpenAIUsage converts OpenAI usage to detailed Usage struct
// Implements the v6.0 detailed token tracking with cache and reasoning tokens
func convertOpenAIUsage(usage openAIUsage) types.Usage {
	// TS: a response without a usage object yields the null usage (unknown
	// token counts), not zero tokens.
	if usage.rawWire == nil && usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.TotalTokens == 0 &&
		usage.PromptTokensDetails == nil && usage.CompletionTokensDetails == nil {
		return types.Usage{}
	}
	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	// TS core totalTokens = input total + output total (wire total_tokens is
	// optional and ignored).
	totalTokens := promptTokens + completionTokens

	result := types.Usage{
		InputTokens:  &promptTokens,
		OutputTokens: &completionTokens,
		TotalTokens:  &totalTokens,
	}

	// Calculate cached tokens (cache read)
	var read, write *int
	if usage.PromptTokensDetails != nil {
		read = usage.PromptTokensDetails.CachedTokens
		write = usage.PromptTokensDetails.CacheWriteTokens
	}

	// Extract text and image tokens
	var textTokens *int64
	var imageTokens *int64
	if usage.PromptTokensDetails != nil {
		if usage.PromptTokensDetails.TextTokens != nil {
			textVal := int64(*usage.PromptTokensDetails.TextTokens)
			textTokens = &textVal
		}
		if usage.PromptTokensDetails.ImageTokens != nil {
			imageVal := int64(*usage.PromptTokensDetails.ImageTokens)
			imageTokens = &imageVal
		}
	}

	// Calculate reasoning tokens
	var reasoningTokens int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		reasoningTokens = int64(*usage.CompletionTokensDetails.ReasoningTokens)
	}

	// Set input token details
	result.InputDetails = providerutils.OpenAIChatInputTokenDetails(promptTokens, read, write)
	result.InputDetails.TextTokens = textTokens
	result.InputDetails.ImageTokens = imageTokens

	// Set output token details
	{
		textTokens := completionTokens - reasoningTokens
		if textTokens < 0 {
			textTokens = 0
		}
		result.OutputDetails = &types.OutputTokenDetails{
			TextTokens:      &textTokens,
			ReasoningTokens: &reasoningTokens,
		}
	}

	// Store raw usage for provider-specific details
	result.Raw = map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	}

	if usage.PromptTokensDetails != nil {
		result.Raw["prompt_tokens_details"] = usage.PromptTokensDetails
	}
	if usage.CompletionTokensDetails != nil {
		result.Raw["completion_tokens_details"] = usage.CompletionTokensDetails
	}
	if usage.rawWire != nil {
		result.Raw = usage.rawWire
	}

	return result
}

// convertCompatUsage preserves the loose usage object used by
// convertOpenAICompatibleChatUsage.
func convertCompatUsage(usage openAIUsage) types.Usage {
	u := convertOpenAIUsage(usage)
	if usage.rawFull != nil {
		u.Raw = usage.rawFull
	}
	return u
}

// handleError converts various errors to provider errors
func (m *LanguageModel) handleError(err error) error {
	if cause, ok := internalhttp.FetchRejectionCause(err); ok {
		return cause // TS: a rejected fetch wrapper or headers() resolution is returned unchanged
	}
	if noResp, ok := internalhttp.NoResponseError(err); ok {
		return noResp // TS handleFetchError: an abort or timeout is returned unchanged
	}
	if providererrors.IsLoadAPIKeyError(err) {
		return err // TS throws LoadAPIKeyError unwrapped
	}
	if providerutils.IsInvalidJSONResponse(err) {
		return err // TS createJsonResponseHandler failure
	}
	// Try to parse as OpenAI error response
	if pe, ok := m.provider.apiError(m.Provider(), err); ok {
		return pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
	}
	return providererrors.NewProviderError(m.Provider(), 0, "", err.Error(), err)
}

// openAIResponse represents the OpenAI API response
// Updated in v6.0 to support detailed token usage
type openAIResponse struct {
	ID      string  `json:"id"`
	Object  string  `json:"object"`
	Created float64 `json:"created"`
	Model   string  `json:"model"`
	Choices []struct {
		Index        int           `json:"index"`
		Message      openAIMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
	Usage openAIUsage `json:"usage"`
}

// openAIUsage represents OpenAI usage information with detailed token tracking
type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`

	// Detailed token breakdown (v6.0)
	PromptTokensDetails *struct {
		CachedTokens     *int `json:"cached_tokens,omitempty"`
		CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
		AudioTokens      *int `json:"audio_tokens,omitempty"`
		TextTokens       *int `json:"text_tokens,omitempty"`
		ImageTokens      *int `json:"image_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`

	CompletionTokensDetails *struct {
		ReasoningTokens          *int `json:"reasoning_tokens,omitempty"`
		AcceptedPredictionTokens *int `json:"accepted_prediction_tokens,omitempty"`
		RejectedPredictionTokens *int `json:"rejected_prediction_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`

	// rawWire is the usage object as the TS OpenAI chat schema keeps it
	// (unmodeled keys stripped); rawFull is the object exactly as sent, which
	// the loose openai-compatible schema keeps (TS usage.raw).
	rawWire map[string]interface{}
	rawFull map[string]interface{}
}

// UnmarshalJSON decodes the usage and keeps the wire object so Usage.Raw is
// the provider payload verbatim, not a re-encoding of the typed fields.
func (u *openAIUsage) UnmarshalJSON(b []byte) error {
	type plain openAIUsage
	var p plain
	// TS z.number(): a fractional count decodes (truncated into the int
	// fields), while the raw objects keep the exact number.
	if err := providerutils.UnmarshalChunk(b, &p); err != nil {
		return err
	}
	*u = openAIUsage(p)
	var raw map[string]interface{}
	if jsonexact.Unmarshal(b, &raw) == nil && raw != nil {
		u.rawWire = filterChatUsageRaw(raw)
		u.rawFull = raw
	}
	return nil
}

// filterChatUsageRaw keeps only the keys the TS openai chat usage schema
// declares: its zod parse strips the rest (e.g. audio_tokens) from usage.raw.
func filterChatUsageRaw(raw map[string]interface{}) map[string]interface{} {
	pick := func(m map[string]interface{}, keys ...string) map[string]interface{} {
		o := map[string]interface{}{}
		for _, k := range keys {
			if v, ok := m[k]; ok {
				o[k] = v
			}
		}
		return o
	}
	out := pick(raw, "prompt_tokens", "completion_tokens", "total_tokens")
	if d, ok := raw["prompt_tokens_details"].(map[string]interface{}); ok {
		out["prompt_tokens_details"] = pick(d, "cached_tokens", "cache_write_tokens")
	} else if v, ok := raw["prompt_tokens_details"]; ok {
		out["prompt_tokens_details"] = v
	}
	if d, ok := raw["completion_tokens_details"].(map[string]interface{}); ok {
		out["completion_tokens_details"] = pick(d, "reasoning_tokens", "accepted_prediction_tokens", "rejected_prediction_tokens")
	} else if v, ok := raw["completion_tokens_details"]; ok {
		out["completion_tokens_details"] = v
	}
	return out
}

// openAIMessage represents an OpenAI message
type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// ContentThinking is the reasoning text carried by "thinking" content
	// parts (OpenAI-compatible hosts); Content holds the text parts.
	ContentThinking string           `json:"-"`
	ToolCalls       []openAIToolCall `json:"tool_calls,omitempty"`
	// Audio carries the transcript for audio-output chat completions
	// (gpt-4o-audio-preview etc.); used as fallback text when Content is
	// empty (6d1f881).
	Audio *struct {
		Transcript string `json:"transcript"`
	} `json:"audio,omitempty"`
	// ReasoningContent / Reasoning carry reasoning text from
	// OpenAI-compatible hosts (TS openai-compatible: reasoning_content ??
	// reasoning).
	ReasoningContent *string `json:"reasoning_content,omitempty"`
	Reasoning        *string `json:"reasoning,omitempty"`
	// Annotations carries url_citation entries (OpenAI web search).
	Annotations []openAIAnnotation `json:"annotations,omitempty"`
	// Refusal is set instead of content when the model refuses to answer
	// (TS openaiChatResponseSchema message.refusal, f6dbf04b5d; the
	// openai-compatible schema ignores non-string values, 646a7e3c2e).
	Refusal json.RawMessage `json:"refusal,omitempty"`
}

// chatRefusalText returns a JSON string value, or "" for null, absent or a
// non-string value (TS openai-compatible refusal transform).
func chatRefusalText(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// mapOpenAIChatFinishReason is TS mapOpenAIFinishReason({finishReason,
// hasRefusal}) and mapOpenAICompatibleFinishReason(raw, {hasRefusal})
// (f6dbf04b5d, 646a7e3c2e): OpenAI reports a completed response for a
// refusal, so `stop` with a refusal is content-filter.
func mapOpenAIChatFinishReason(raw string, hasRefusal bool) types.FinishReason {
	if raw == "stop" && hasRefusal {
		return types.FinishReasonContentFilter
	}
	return providerutils.MapOpenAIFinishReason(raw)
}

// openAIAnnotation is a chat completion message/delta annotation.
type openAIAnnotation struct {
	Type        string `json:"type"`
	URLCitation *struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	} `json:"url_citation,omitempty"`
}

// openAIToolCall represents an OpenAI tool call
type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // JSON string
	} `json:"function"`
	// ExtraContent carries Gemini thought signatures on OpenAI-compatible
	// endpoints (extra_content.google.thought_signature).
	ExtraContent *struct {
		Google *struct {
			ThoughtSignature *string `json:"thought_signature"`
		} `json:"google"`
	} `json:"extra_content,omitempty"`
}

// filterUnencryptedReasoningParts removes ReasoningContent parts that have no
// EncryptedContent when store=false. Without server-side storage the API cannot
// reconstruct the reasoning context in subsequent turns, so these parts are
// useless and should be dropped from the returned content.
//
// When store is true (or the store flag is not set), the slice is returned unchanged.
func filterUnencryptedReasoningParts(content []types.ContentPart, store bool) []types.ContentPart {
	if store {
		return content
	}
	result := make([]types.ContentPart, 0, len(content))
	for _, part := range content {
		if rc, ok := part.(types.ReasoningContent); ok {
			if rc.EncryptedContent == "" {
				// Drop: no encrypted content, cannot be replayed without storage.
				continue
			}
		}
		result = append(result, part)
	}
	return result
}

// isReasoningModel reports whether modelID is a reasoning model that requires
// the "developer" role for system messages instead of "system".
//
// Delegates to GetLanguageModelCapabilities (34c53c0), which ports
// TypeScript's regex-based GPT/o-series version parsing (correctly handling
// GPT-6+ and GPT-5.6 models) instead of the previous ad-hoc prefix list.
func isReasoningModel(modelID string) bool {
	return GetLanguageModelCapabilities(modelID).IsReasoningModel
}

// supportsNonReasoningParameters reports whether a reasoning model accepts
// standard sampling parameters when reasoning effort is disabled.
//
// Delegates to GetLanguageModelCapabilities (34c53c0).
func supportsNonReasoningParameters(modelID string) bool {
	return GetLanguageModelCapabilities(modelID).SupportsNonReasoningParameters
}

// openAIStream implements provider.TextStream for OpenAI streaming
type openAIStream struct {
	reader           io.ReadCloser
	parser           *streaming.SSEParser
	err              error
	toolCallTracker  *streaming.StreamingToolCallTracker
	flushQueue       []*provider.StreamChunk // fully assembled chunks ready to emit
	includeRawChunks bool
	metadataEmitted  bool
	pendingRaw       []*provider.StreamChunk
	pendingMetadata  *provider.StreamChunk
	// outputStarted is set once the stream is past TS
	// throwIfOpenAIStreamErrorBeforeOutput's peek: a chunk with content, tool
	// calls or annotations arrived, a chunk failed to parse, or the stream
	// ended. Until then an error frame fails the call and nothing is handed out
	// (held keeps the chunks produced so far).
	outputStarted   bool
	held            []*provider.StreamChunk
	providerName    string
	responseHeaders http.Header
	requestBody     interface{}
	requestURL      string

	// compat marks an OpenAI-compatible wrapper (reasoning deltas, no
	// annotations/logprobs); metaKey is the providerMetadata namespace.
	compat  bool
	metaKey string
	// convertUsageHook is Config.ConvertUsage (compat only).
	convertUsageHook func(map[string]interface{}) types.Usage
	// metaExtractor is the Config.MetadataExtractor stream extractor
	// (compat only).
	metaExtractor StreamMetadataExtractor

	// The terminal finish chunk is held back until the stream ends so a
	// trailing usage-only chunk (stream_options.include_usage) can be merged
	// into it, as TS does in flush().
	finishRaw         string
	finishSeen        bool // a choice carried a non-null finish_reason
	finishErrored     bool // TS finishReason={unified:'error'} after an unparsable/error chunk
	finished          bool
	isActiveReasoning bool
	// isActiveText: TS isActiveText, the open text block ("0" for OpenAI,
	// "txt-0" for the OpenAI-compatible model).
	isActiveText bool
	usage        *openAIUsage
	// logprobs collects the logprobs of every chunk, content then refusal
	// per chunk (TS streamedLogprobs, 646a7e3c2e); hasLogprobs is set once
	// any chunk carried a non-null list.
	logprobs    []json.RawMessage
	hasLogprobs bool
	// hasRefusal: a non-empty refusal delta was streamed (TS hasRefusal);
	// a `stop` finish then maps to content-filter.
	hasRefusal bool
}

// newOpenAIStream creates a new OpenAI stream
func newOpenAIStream(reader io.ReadCloser, includeRawChunks ...bool) *openAIStream {
	emitRaw := len(includeRawChunks) > 0 && includeRawChunks[0]
	return newOpenAIStreamWithMetadata(reader, emitRaw, "openai.chat", nil)
}

func newOpenAIStreamWithMetadata(reader io.ReadCloser, emitRaw bool, providerName string, headers http.Header) *openAIStream {
	if providerName == "" {
		providerName = "openai.chat"
	}
	return &openAIStream{
		reader:           reader,
		parser:           streaming.NewSSEParser(reader),
		toolCallTracker:  newOpenAIToolCallTracker(),
		includeRawChunks: emitRaw,
		providerName:     providerName,
		responseHeaders:  headers,
	}
}

// chunkShape selects the TS chunk schema for this stream: the OpenAI chat
// schema, or openai-compatible's chunkBaseSchema (with the provider's error
// member) for compat wrappers.
func (s *openAIStream) chunkShape() providerutils.ChatChunkShape {
	if !s.compat {
		return providerutils.ChatChunkShape{Kind: providerutils.ChunkKindOpenAI}
	}
	name, _, _ := strings.Cut(s.providerName, ".")
	return providerutils.ChatChunkShape{Error: providerutils.ChunkErrorKindForProvider(providerutils.JSTrim(name))}
}

// contentParts reads a delta's `content` (already schema-validated): a string,
// or for compat wrappers an array of text / thinking parts.
func (s *openAIStream) contentParts(raw json.RawMessage) []streaming.CompatContentPart {
	if s.compat {
		parts, _ := streaming.OpenAICompatContentParts(raw)
		return parts
	}
	// TS OpenAIChatLanguageModel: `delta.content != null` opens the text
	// block and emits a text-delta, even for the empty string OpenAI sends in
	// its role chunk (the TS test expects { delta: '' } first).
	var text string
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &text) != nil {
		return nil
	}
	return []streaming.CompatContentPart{{Text: text}}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that opened this stream in types.StepRequest.Body for
// streaming calls, matching TS doStream()'s {request: {body}} (hand-off:
// "stream request body field").
func (s *openAIStream) RequestBody() interface{} {
	return s.requestBody
}

// RequestURL returns the URL the stream was opened with (TS doStream
// request.url, 934100cad4; the provider.StreamRequestURL capability); pkg/ai
// reduces it to its origin. Empty for the OpenAI-compatible model.
func (s *openAIStream) RequestURL() string {
	return s.requestURL
}

// ResponseHeaders implements provider.StreamResponseHeaders (TS doStream
// response.headers).
func (s *openAIStream) ResponseHeaders() map[string]string {
	return s.headerMap()
}

// Close implements io.Closer
func (s *openAIStream) Close() error {
	return s.reader.Close()
}

// Next returns the next chunk in the stream
func (s *openAIStream) Next() (*provider.StreamChunk, error) {
	for {
		s.settleHeld()

		// Emit any fully-assembled chunks before reading more SSE events.
		if len(s.flushQueue) > 0 {
			chunk := s.flushQueue[0]
			s.flushQueue = s.flushQueue[1:]
			return chunk, nil
		}

		if s.err != nil {
			return nil, s.err
		}

		// Get next SSE event
		event, err := s.parser.Next()
		if err != nil {
			if err == io.EOF {
				s.endStream()
				continue
			}
			s.err = err
			return nil, err
		}

		// TS parseJsonEventStream drops the [DONE] frame and keeps reading;
		// flush() runs at the end of the body (the io.EOF branch above).
		if streaming.IsStreamDone(event) {
			continue
		}
		// Parse the event data as JSON.
		// Tool call deltas carry an "index" field not present in non-streaming responses,
		// so we use an inline struct here instead of the shared openAIToolCall type.
		var chunkData struct {
			ID      string  `json:"id"`
			Model   string  `json:"model"`
			Created float64 `json:"created"`
			Choices []struct {
				Delta struct {
					Content          json.RawMessage `json:"content"`
					ReasoningContent *string         `json:"reasoning_content,omitempty"`
					Reasoning        *string         `json:"reasoning,omitempty"`
					ToolCalls        []struct {
						Index    *int    `json:"index"`
						ID       *string `json:"id"`
						Type     *string `json:"type"` // nullable: OpenAI may send null for type in streaming deltas (#12901)
						Function struct {
							Name      streaming.WireName `json:"name"`
							Arguments *string            `json:"arguments"`
						} `json:"function"`
						// ExtraContent carries a Gemini thought signature on
						// OpenAI-compatible endpoints.
						ExtraContent *struct {
							Google *struct {
								ThoughtSignature *string `json:"thought_signature"`
							} `json:"google"`
						} `json:"extra_content,omitempty"`
					} `json:"tool_calls,omitempty"`
					Annotations []openAIAnnotation `json:"annotations,omitempty"`
					// Refusal is streamed instead of content when the model
					// refuses (TS delta.refusal; compat ignores non-strings).
					Refusal json.RawMessage `json:"refusal,omitempty"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
				Logprobs     *struct {
					Content json.RawMessage `json:"content"`
					Refusal json.RawMessage `json:"refusal"`
				} `json:"logprobs,omitempty"`
			} `json:"choices"`
			Usage *openAIUsage    `json:"usage,omitempty"`
			Error json.RawMessage `json:"error,omitempty"`
		}

		// TS openaiChatChunkSchema (openai-compatible chunkBaseSchema for
		// compat wrappers): a frame that is not valid JSON or fails the schema
		// is an error part carrying a typed error. The schema also accepts the
		// provider's error envelope, which is routed below.
		msg, perr := providerutils.CheckChatChunk(event.Data, s.chunkShape())
		if perr == nil {
			if derr := providerutils.UnmarshalChunk([]byte(event.Data), &chunkData); derr != nil {
				msg, perr = providerutils.ChunkParseFailure(event.Data, derr)
			}
		}
		if perr != nil {
			// TS returns the stream from the peek on a chunk that fails to parse.
			s.outputStarted = true
			s.queueRawChunk(event.Data)
			s.finishErrored = true
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			})
			continue
		}
		rawChunk := s.rawChunk(event.Data)
		if s.metaExtractor != nil {
			// TS metadataExtractor.processChunk(chunk.rawValue) for every
			// chunk that passes the schema, before the error check.
			var parsed interface{}
			if jsonexact.Unmarshal([]byte(event.Data), &parsed) == nil {
				s.metaExtractor.ProcessChunk(parsed)
			}
		}
		// TS openaiChatChunkSchema's data member is a z.object, which strips
		// an `error` key: a frame matching it is a data chunk, not an error
		// (openai-compatible's looseObject keeps the key).
		if len(chunkData.Error) > 0 && !s.compat && chatChunkMatchesDataMember(event.Data, s.chunkShape()) {
			chunkData.Error = nil
		}
		if len(chunkData.Error) > 0 {
			// TS throwIfOpenAIStreamErrorBeforeOutput wraps only the native OpenAI
			// models; the openai-compatible chat model emits an error part.
			if !s.outputStarted && !s.compat {
				s.flushQueue = nil
				s.held = nil
				s.pendingRaw = nil
				s.pendingMetadata = nil
				s.err = newOpenAIStreamProviderError(s.providerName, openAIErrorField(chunkData.Error), s.responseHeaders) // TS getError: chunk.error
				return nil, s.err
			}
			if rawChunk != nil {
				s.flushQueue = append(s.flushQueue, rawChunk)
			}
			s.finishErrored = true
			errorChunk := &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: openAIStreamErrorText(chunkData.Error),
				// P1-1c part 2: attach a structured StreamProviderError (mirrors
				// TS createOpenAIProviderStreamError) so streamRetries/IsRetryable
				// see the real type/code/statusCode/isRetryable instead of
				// falling back to generic text-based inference.
				Err: newOpenAIStreamProviderErrorChunk(s.providerName, openAIErrorField(chunkData.Error)),
			}
			if len(s.flushQueue) > 0 {
				s.flushQueue = append(s.flushQueue, errorChunk)
				continue
			}
			return errorChunk, nil
		}

		if !s.metadataEmitted && (chunkData.ID != "" || chunkData.Model != "" || chunkData.Created != 0) {
			metadata := &provider.ResponseMetadata{
				ID:      chunkData.ID,
				ModelID: chunkData.Model,
				// TS doStream returns response: { headers }; Go carries them
				// on the response-metadata part.
				Headers: s.headerMap(),
			}
			if chunkData.Created != 0 {
				metadata.Timestamp, _ = unixSecondsTime(chunkData.Created)
			}
			s.pendingMetadata = &provider.StreamChunk{
				Type:             provider.ChunkTypeResponseMetadata,
				ResponseMetadata: metadata,
			}
			s.metadataEmitted = true
		}

		// Usage may arrive on any chunk, typically a trailing choices-less one;
		// the latest value wins (TS: if (value.usage != null) usage = ...).
		if chunkData.Usage != nil {
			s.usage = chunkData.Usage
		}

		// TS isOpenAIChatOutputChunk: any choice with content, tool calls or
		// annotations ends the peek for an error frame.
		for _, c := range chunkData.Choices {
			var text string
			_ = json.Unmarshal(c.Delta.Content, &text) //nolint:errcheck // null / non-string content is not output
			if text != "" || chatRefusalText(c.Delta.Refusal) != "" || len(c.Delta.ToolCalls) > 0 || len(c.Delta.Annotations) > 0 {
				s.outputStarted = true
				break
			}
		}

		produced := false
		emit := func(c *provider.StreamChunk) {
			if !produced {
				produced = true
				if rawChunk != nil {
					s.pendingRaw = append(s.pendingRaw, rawChunk)
				}
				s.flushPendingMetadata()
			}
			s.flushQueue = append(s.flushQueue, c)
		}

		if len(chunkData.Choices) > 0 {
			choice := chunkData.Choices[0]

			// TS 646a7e3c2e: collect the logprobs of all chunks (content
			// then refusal) and report the complete list at the end.
			if choice.Logprobs != nil {
				if items, ok := concatChatLogprobs(choice.Logprobs.Content, choice.Logprobs.Refusal); ok {
					s.hasLogprobs = true
					s.logprobs = append(s.logprobs, items...)
				}
			}

			// Reasoning text (OpenAI-compatible hosts): reasoning_content ?? reasoning.
			if s.compat {
				reasoning := choice.Delta.ReasoningContent
				if reasoning == nil {
					reasoning = choice.Delta.Reasoning
				}
				if reasoning != nil && *reasoning != "" {
					s.endText(emit)
					if !s.isActiveReasoning {
						s.isActiveReasoning = true
						emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-0"})
					}
					emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoning, Reasoning: *reasoning, ID: "reasoning-0"})
				}
			}

			// Text chunk: a string, or (compat) an array of text / thinking
			// parts as TS convertOpenAICompatibleContent reads it.
			refusal := chatRefusalText(choice.Delta.Refusal)
			parts := s.contentParts(choice.Delta.Content)
			if refusal != "" {
				s.hasRefusal = true
				// TS f6dbf04b5d (native): an empty `content: ""` delta is
				// emitted only when no other text delta is in the chunk.
				if !s.compat && len(parts) == 1 && parts[0].Text == "" && !parts[0].Reasoning {
					parts = nil
				}
				// The refusal is appended to the same text block, after the
				// content (native) or after content and reasoning (compat
				// enqueueTextDelta), and before tool calls.
				parts = append(parts, streaming.CompatContentPart{Text: refusal})
			}
			for _, part := range parts {
				if part.Reasoning {
					// TS openai-compatible enqueueReasoningDelta ends the
					// text block first.
					s.endText(emit)
					if !s.isActiveReasoning {
						s.isActiveReasoning = true
						emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-0"})
					}
					emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoning, Reasoning: part.Text, ID: "reasoning-0"})
					continue
				}
				if s.isActiveReasoning {
					s.isActiveReasoning = false
					emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				}
				if !s.isActiveText {
					s.isActiveText = true
					emit(&provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: s.textID()})
				}
				emit(&provider.StreamChunk{
					Type: provider.ChunkTypeText,
					Text: part.Text,
					ID:   s.textID(),
				})
			}

			// Tool call delta — accumulate partial arguments by index.
			// OpenAI sends: first delta has id + name + empty/partial args;
			// subsequent deltas for the same index carry argument fragments only.
			// TS compat: an active reasoning block ends before tool calls start.
			if len(choice.Delta.ToolCalls) > 0 && s.isActiveReasoning {
				s.isActiveReasoning = false
				emit(&provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
			}
			for _, tc := range choice.Delta.ToolCalls {
				// TS openai chat rejects a present non-function type;
				// openai-compatible does not validate it.
				toolCallType := ""
				if !s.compat && tc.Type != nil {
					toolCallType = *tc.Type
				}
				d := streaming.ToolCallDelta{Index: tc.Index, Name: tc.Function.Name.Value, Type: toolCallType,
					// TS openai-compatible pendingToolCalls keeps the first
					// non-null id and extra_content.
					IDPresent: tc.ID != nil, MetadataPresent: tc.ExtraContent != nil}
				if tc.ID != nil {
					d.ID = *tc.ID
				}
				if tc.Function.Arguments != nil {
					d.ArgumentsDelta, d.ArgumentsPresent = *tc.Function.Arguments, true
				}
				if providerutils.JSTrim(tc.Function.Name.Value) == "" {
					d.NameBlank, d.NameAbsent = tc.Function.Name.Present, !tc.Function.Name.Present
				}
				// TS openai-compatible extractMetadata: the delta's
				// extra_content.google.thought_signature becomes the tool
				// call's providerMetadata[providerOptionsName].
				if s.compat && tc.ExtraContent != nil && tc.ExtraContent.Google != nil &&
					tc.ExtraContent.Google.ThoughtSignature != nil && *tc.ExtraContent.Google.ThoughtSignature != "" {
					d.ProviderMetadata = map[string]interface{}{s.metaKey: map[string]interface{}{"thoughtSignature": *tc.ExtraContent.Google.ThoughtSignature}}
				}
				for _, chunk := range s.toolCallTracker.TrackDelta(d) {
					c := chunk
					emit(&c)
				}
				if s.toolCallTracker.Failed() {
					break
				}
			}
			if s.toolCallTracker.Failed() {
				// TS toolCallTracker.processDelta threw ("Expected
				// 'function.name' to be a string." or "Expected 'function'
				// type."): the parts before it and the error end the stream;
				// no later part, tool call or finish follows.
				s.outputStarted = true
				s.finished = true
				s.err = io.EOF
				continue
			}

			// url_citation annotations become url sources (native chat only).
			if !s.compat {
				for _, ann := range choice.Delta.Annotations {
					if ann.Type == "url_citation" && ann.URLCitation != nil {
						emit(&provider.StreamChunk{
							Type: provider.ChunkTypeSource,
							SourceContent: &types.SourceContent{
								SourceType: "url",
								ID:         streaming.GenerateID(),
								URL:        ann.URLCitation.URL,
								Title:      ann.URLCitation.Title,
							},
						})
					}
				}
			}

			// Finish reason: only recorded. TS closes blocks, finalizes tool
			// calls and enqueues finish in flush(), so deltas and usage that
			// arrive after finish_reason still count.
			if choice.FinishReason != nil {
				if !produced {
					produced = true
					if rawChunk != nil {
						s.pendingRaw = append(s.pendingRaw, rawChunk)
					}
					s.flushPendingMetadata()
				}
				s.finishErrored = false
				s.finishSeen = true
				s.finishRaw = *choice.FinishReason
			}
		}

		if produced {
			continue
		}
		if rawChunk != nil {
			s.pendingRaw = append(s.pendingRaw, rawChunk)
		}
		// Empty chunk, get next
		continue

	}
}

// settleHeld holds the chunks produced before the first output chunk of a
// native OpenAI stream, so an error frame arriving first can still fail the
// call with nothing handed out (TS throwIfOpenAIStreamErrorBeforeOutput), and
// releases them in order once the peek is over.
func (s *openAIStream) settleHeld() {
	if s.compat || s.outputStarted {
		if len(s.held) > 0 {
			s.flushQueue = append(s.held, s.flushQueue...)
			s.held = nil
		}
		return
	}
	if len(s.flushQueue) > 0 {
		s.held = append(s.held, s.flushQueue...)
		s.flushQueue = nil
	}
}

// headerMap is the HTTP response headers as a map, nil when there are none.
func (s *openAIStream) headerMap() map[string]string {
	if len(s.responseHeaders) == 0 {
		return nil
	}
	return providerutils.ExtractHeaders(s.responseHeaders)
}

func (s *openAIStream) flushPendingMetadata() {
	if len(s.pendingRaw) > 0 {
		s.flushQueue = append(s.flushQueue, s.pendingRaw...)
		s.pendingRaw = nil
	}
	if s.pendingMetadata != nil {
		s.flushQueue = append(s.flushQueue, s.pendingMetadata)
		s.pendingMetadata = nil
	}
}

func (s *openAIStream) queueRawChunk(data string) {
	if raw := s.rawChunk(data); raw != nil {
		s.flushQueue = append(s.flushQueue, raw)
	}
}

func (s *openAIStream) rawChunk(data string) *provider.StreamChunk {
	if !s.includeRawChunks {
		return nil
	}
	raw := streaming.RawChunkValue(data)
	return &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw}
}

func openAIStreamErrorText(raw json.RawMessage) string {
	var withMessage struct {
		Message string `json:"message"`
	}
	if err := jsonexact.Unmarshal(raw, &withMessage); err == nil && withMessage.Message != "" {
		return withMessage.Message
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	return string(raw)
}

// Err returns any error that occurred during streaming
func (s *openAIStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// textID is the TS text block id: "0" (openai-chat-language-model.ts) or
// "txt-0" for the OpenAI-compatible model.
func (s *openAIStream) textID() string {
	if s.compat {
		return "txt-0"
	}
	return "0"
}

// endText closes an open text block (TS text-end).
func (s *openAIStream) endText(emit func(*provider.StreamChunk)) {
	if s.isActiveText {
		s.isActiveText = false
		emit(&provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: s.textID()})
	}
}

// closeBlocksAndToolCalls ends an open reasoning block and emits the finalized
// tool calls (TS flush(): tool-call parts are emitted when the stream ends).
// It reports whether the tracker failed (a tool call whose function.name
// never arrived): TS toolCallTracker.flush() throws there, so flush() never
// reaches its finish part.
func (s *openAIStream) closeBlocksAndToolCalls() (toolCallErrored bool) {
	if s.isActiveReasoning {
		s.isActiveReasoning = false
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
	}
	s.endText(func(c *provider.StreamChunk) { s.flushQueue = append(s.flushQueue, c) })
	for _, chunk := range s.toolCallTracker.Flush() {
		c := chunk
		s.flushQueue = append(s.flushQueue, &c)
		if c.Type == provider.ChunkTypeError {
			toolCallErrored = true
		}
	}
	return toolCallErrored
}

// endStream queues the terminal finish chunk (usage, provider metadata) once
// the SSE stream has ended, then marks the stream as complete.
func (s *openAIStream) endStream() {
	// TS returns the stream from the peek when the source ends.
	s.outputStarted = true
	if !s.finished {
		s.finished = true
		s.flushPendingMetadata()
		// No chunk carried response metadata: TS emits no response-metadata
		// part; the headers reach the caller through ResponseHeaders (TS
		// doStream response.headers, review round 87e).
		if s.closeBlocksAndToolCalls() {
			s.err = io.EOF
			return
		}
		if s.compat && !s.finishSeen && !s.finishErrored {
			// TS OpenAICompatibleChatLanguageModel flush(): a stream that
			// ends without any finish_reason is an invalid response.
			msg := "Response stream ended without a finish reason."
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  providererrors.NewInvalidResponseDataError(nil, msg),
			})
			s.finishErrored = true
		}
		finish := &provider.StreamChunk{
			Type:            provider.ChunkTypeFinish,
			FinishReason:    mapOpenAIChatFinishReason(s.finishRaw, s.hasRefusal),
			RawFinishReason: s.finishRaw,
		}
		if !s.compat && !s.finishSeen {
			// A clean end without the provider's completion signal is
			// interrupted (TS #23814); OpenAI-compatible keeps its error.
			finish.FinishReason = types.FinishReasonInterrupted
		}
		if s.finishErrored {
			finish.FinishReason, finish.RawFinishReason = types.FinishReasonError, ""
		}
		var details *struct {
			ReasoningTokens          *int `json:"reasoning_tokens,omitempty"`
			AcceptedPredictionTokens *int `json:"accepted_prediction_tokens,omitempty"`
			RejectedPredictionTokens *int `json:"rejected_prediction_tokens,omitempty"`
		}
		if s.usage != nil {
			convert := convertOpenAIUsage
			if s.compat {
				convert = convertCompatUsage
			}
			u := convert(*s.usage)
			if s.compat && s.convertUsageHook != nil {
				u = s.convertUsageHook(compatUsageObject(*s.usage))
			}
			finish.Usage = &u
			details = s.usage.CompletionTokensDetails
		}
		key := s.metaKey
		if key == "" {
			key = "openai"
		}
		meta := map[string]interface{}{}
		if details != nil {
			if details.AcceptedPredictionTokens != nil {
				meta["acceptedPredictionTokens"] = *details.AcceptedPredictionTokens
			}
			if details.RejectedPredictionTokens != nil {
				meta["rejectedPredictionTokens"] = *details.RejectedPredictionTokens
			}
		}
		if s.hasLogprobs && !s.compat {
			if s.logprobs == nil {
				s.logprobs = []json.RawMessage{}
			}
			meta["logprobs"] = s.logprobs
		}
		all := map[string]interface{}{key: meta}
		if s.metaExtractor != nil {
			all = mergeExtractedMetadata(all, key, s.metaExtractor.BuildMetadata())
		}
		if raw, err := jsonstr.Marshal(all); err == nil {
			finish.ProviderMetadata = raw
		}
		s.flushQueue = append(s.flushQueue, finish)
	}
	s.err = io.EOF
}

// strictJSONSchema reads the strictJsonSchema provider option (default true).
// OpenAI-compatible hosts built on this model (e.g. Cerebras, Baseten,
// DeepInfra) read it from their own provider options key, like the TS
// openai-compatible chat model; the "openai" key is always honoured.
func (m *LanguageModel) strictJSONSchema(providerOptions map[string]interface{}) bool {
	strict := true
	for _, key := range []string{"openai", m.provider.Name(), providerutils.ToOpenAICompatibleCamelCase(m.provider.Name())} {
		if opts, ok := providerutils.NormalizeProviderOptionsObject(providerOptions[key]); ok {
			if v, ok := opts["strictJsonSchema"].(bool); ok {
				strict = v
			}
		}
	}
	return strict
}

// UnmarshalJSON accepts a string, null, or (on OpenAI-compatible hosts) an
// array of text / thinking parts for "content" (TS
// convertOpenAICompatibleContent); unknown parts are ignored.
func (m *openAIMessage) UnmarshalJSON(b []byte) error {
	type plain openAIMessage
	aux := struct {
		*plain
		Content json.RawMessage `json:"content"`
	}{plain: (*plain)(m)}
	if err := jsonexact.Unmarshal(b, &aux); err != nil {
		return err
	}
	m.Content, m.ContentThinking = "", ""
	if len(aux.Content) == 0 || string(aux.Content) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(aux.Content, &s); err == nil {
		m.Content = s
		return nil
	}
	var parts []struct {
		Type     string          `json:"type"`
		Text     json.RawMessage `json:"text"`
		Thinking json.RawMessage `json:"thinking"`
	}
	if err := jsonexact.Unmarshal(aux.Content, &parts); err != nil {
		return err
	}
	var text, thinking strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			var t string
			if json.Unmarshal(p.Text, &t) == nil {
				text.WriteString(t)
			}
		case "thinking":
			var chunks []json.RawMessage
			if json.Unmarshal(p.Thinking, &chunks) != nil {
				continue // not an array of chunks: ignored like TS
			}
			for _, raw := range chunks {
				var chunk struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if jsonexact.Unmarshal(raw, &chunk) == nil && chunk.Type == "text" {
					thinking.WriteString(chunk.Text)
				}
			}
		}
	}
	m.Content, m.ContentThinking = text.String(), thinking.String()
	return nil
}

// thoughtSignatureKey is the providerOptions key holding a replayed tool
// call's thoughtSignature on OpenAI-compatible hosts (TS providerOptionsKey);
// empty for native OpenAI.
func (m *LanguageModel) thoughtSignatureKey() string {
	if !m.provider.config.OpenAICompatible {
		return ""
	}
	name, _, _ := strings.Cut(m.provider.Name(), ".")
	return providerutils.JSTrim(name)
}

// compatName is the provider name used for provider options and metadata on
// OpenAI-compatible hosts (TS providerOptionsName: provider.split('.')[0]).
func (m *LanguageModel) compatName() string {
	name, _, _ := strings.Cut(m.provider.Name(), ".")
	return providerutils.JSTrim(name)
}

// applyCompatMetadataKey moves the camelCase namespace convertResponse uses
// for compat metadata to the key TS resolves from the call's provider options.
func (m *LanguageModel) applyCompatMetadataKey(result *types.GenerateResult, providerOptions map[string]interface{}) {
	from := m.compatName()
	to := providerutils.ResolveOpenAICompatibleMetadataKey(from, providerOptions)
	if to == from {
		return
	}
	move := func(md map[string]interface{}) {
		if v, ok := md[from]; ok {
			delete(md, from)
			md[to] = v
		}
	}
	move(result.ProviderMetadata)
	for i := range result.ToolCalls {
		move(result.ToolCalls[i].ProviderMetadata)
	}
}

// responseKind selects the TS response schema of a non-streaming chat call:
// openaiChatResponseSchema, or OpenAICompatibleChatResponseSchema for the
// openai-compatible wrappers.
func (m *LanguageModel) responseKind() providerutils.ChatResponseKind {
	if m.provider.config.OpenAICompatible {
		return providerutils.ResponseKindOpenAICompatible
	}
	return providerutils.ResponseKindOpenAI
}

// chatChunkMatchesDataMember reports whether a stream frame with an `error`
// key also passes the data member of shape's chunk union. TS tries the data
// member first, and its z.object strips the key, so `'error' in value` is
// false for such a frame. The frame is checked without the key: the error
// member requires it, so the union then passes only through the data member.
func chatChunkMatchesDataMember(data string, shape providerutils.ChatChunkShape) bool {
	var fields map[string]json.RawMessage
	if jsonexact.Unmarshal([]byte(data), &fields) != nil {
		return false
	}
	if _, ok := fields["error"]; !ok {
		return false
	}
	delete(fields, "error")
	stripped, err := json.Marshal(fields)
	if err != nil {
		return false
	}
	return providerutils.ValidateChatChunk(stripped, shape) == nil
}

// newOpenAIToolCallTracker rejects a present tool call type that is not
// "function" (TS openai chat typeValidation: 'if-present').
func newOpenAIToolCallTracker() *streaming.StreamingToolCallTracker {
	t := streaming.NewStreamingToolCallTracker()
	t.SetTypeValidation(streaming.TypeValidationIfPresent)
	return t
}

// chatEffortListContains reports whether efforts lists effort.
func chatEffortListContains(efforts []string, effort string) bool {
	for _, e := range efforts {
		if e == effort {
			return true
		}
	}
	return false
}

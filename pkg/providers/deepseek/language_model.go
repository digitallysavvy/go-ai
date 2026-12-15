package deepseek

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// deepseekUserIDPattern validates providerOptions.deepseek.userId.
var deepseekUserIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// LanguageModel implements the provider.LanguageModel interface for Deepseek
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Deepseek language model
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

// Provider returns the provider name
//
// Mirrors TS config.provider: "deepseek.chat" by default; a host that
// supplies its own Config.Name (for example azure's "azure.deepseek")
// provides the full identifier.
func (m *LanguageModel) Provider() string {
	if m.provider.config.Name != "" {
		return m.provider.config.Name
	}
	return "deepseek.chat"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return true
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return true
}

// SupportsImageInput returns whether the model accepts image inputs.
// DeepSeek chat models declare image/* support unconditionally (matches the
// TypeScript SDK's supportedUrls); whether a given deployment actually
// accepts images is a model-serving concern, not something the SDK gates.
func (m *LanguageModel) SupportsImageInput() bool {
	return true
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, false)
	if err != nil {
		return nil, err
	}
	var response deepseekResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             m.provider.chatCompletionsPath(),
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindDeepSeek),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, err
	}
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS result.request.body: the request as sent.
	result.RawRequest = reqBody
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	responseMetadata := providerutils.BuildResponseMetadata(response.ID, response.Model, 0)
	if response.Created != nil {
		// TS createLanguageModelResponseMetadata: created != null, so 0 is the epoch.
		responseMetadata.Timestamp = deepseekCreatedTimestamp(*response.Created)
	}
	responseMetadata.Headers = result.ResponseHeaders
	result.ResponseMetadata = responseMetadata
	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.buildRequestBodyWithWarnings(opts, true)
	if err != nil {
		return nil, err
	}
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    m.provider.chatCompletionsPath(),
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newDeepseekStream(httpResp.Body, opts.IncludeRawChunks)
	inner.requestBody = reqBody
	inner.responseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	inner.providerOptionsName = m.provider.providerOptionsName()
	return streaming.NewWarningsStream(inner, warnings), nil
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	body, _, _ := m.buildRequestBodyWithWarnings(opts, stream)
	return body
}

func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning, error) {
	// TS parseProviderOptions: an invalid provider option fails the call.
	if err := m.validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, nil, err
	}
	var warnings []types.Warning
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
		body["stream_options"] = map[string]interface{}{"include_usage": true}
	}

	var messages []types.Message
	if opts.Prompt.IsMessages() {
		messages = opts.Prompt.Messages
	} else if opts.Prompt.IsSimple() {
		messages = prompt.SimpleTextToMessages(opts.Prompt.Text)
	}
	if opts.Prompt.System != "" {
		systemMsg := types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: opts.Prompt.System}}}
		messages = append([]types.Message{systemMsg}, messages...)
	}
	// TS convertToDeepSeekChatMessages: JSON mode without a schema is
	// steered by a leading system message; a schema is injected the same way
	// when the endpoint cannot take json_schema.
	if rf := opts.ResponseFormat; rf != nil && rf.Type == "json" {
		var instruction string
		if rf.Schema == nil {
			instruction = "Return JSON."
		} else if !m.provider.supportsStructuredOutputs() {
			schemaJSON, _ := jsonstr.Marshal(rf.Schema)
			instruction = "Return JSON that conforms to the following schema: " + string(schemaJSON)
			warnings = append(warnings, types.Warning{
				Type:    "compatibility",
				Feature: "responseFormat JSON schema",
				Details: "JSON response schema is injected into the system message.",
			})
		}
		if instruction != "" {
			messages = append([]types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: instruction}}}}, messages...)
		}
	}
	convertedMessages, msgWarnings, err := m.convertMessages(messages)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, msgWarnings...)
	body["messages"] = convertedMessages

	// TS getArgs: topK and seed are not supported by DeepSeek.
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	if opts.Seed != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "seed"})
	}

	if opts.MaxTokens != nil {
		body["max_tokens"] = *opts.MaxTokens
	}
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}
	if opts.TopP != nil {
		body["top_p"] = *opts.TopP
	}
	if opts.StopSequences != nil { // TS != null: an empty array counts
		body["stop"] = opts.StopSequences
	}

	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	deepseekTools, toolChoiceValue, toolWarnings, err := m.prepareDeepSeekTools(opts.Tools, opts.ToolChoice)
	if err != nil {
		return nil, nil, err
	}
	// TS appends the tool warnings last: [...allWarnings, ...toolWarnings].
	if deepseekTools != nil {
		body["tools"] = deepseekTools
	}
	if toolChoiceValue != nil {
		body["tool_choice"] = toolChoiceValue
	}

	deepseekOptions, optionWarnings := providerutils.ResolveOpenAICompatibleProviderOptions(m.provider.providerOptionsName(), opts.ProviderOptions)
	warnings = append(warnings, optionWarnings...)

	// frequency_penalty/presence_penalty are deprecated by the upstream
	// DeepSeek API, but Azure-hosted DeepSeek deployments still accept them
	// (TS: deepseek-chat-language-model.ts supportsPenaltySampling).
	supportsPenaltySampling := m.provider.supportsPenaltySampling()
	if supportsPenaltySampling {
		if opts.FrequencyPenalty != nil {
			body["frequency_penalty"] = *opts.FrequencyPenalty
		}
		if opts.PresencePenalty != nil {
			body["presence_penalty"] = *opts.PresencePenalty
		}
	} else {
		if opts.FrequencyPenalty != nil {
			const msg = "frequencyPenalty is deprecated by DeepSeek and has been omitted. Remove frequencyPenalty from the request."
			warnings = append(warnings, types.Warning{
				Type:    "deprecated",
				Setting: "frequencyPenalty",
				Details: msg,
				Message: msg,
			})
		}
		if opts.PresencePenalty != nil {
			const msg = "presencePenalty is deprecated by DeepSeek and has been omitted. Remove presencePenalty from the request."
			warnings = append(warnings, types.Warning{
				Type:    "deprecated",
				Setting: "presencePenalty",
				Details: msg,
				Message: msg,
			})
		}
	}

	// response_format: Azure-hosted DeepSeek deployments support json_schema
	// structured outputs; the upstream DeepSeek API only supports json_object
	// (TS: deepseek-chat-language-model.ts supportsStructuredOutputs).
	if opts.ResponseFormat != nil {
		switch {
		case opts.ResponseFormat.Type == "json" && m.provider.supportsStructuredOutputs() && opts.ResponseFormat.Schema != nil:
			name := opts.ResponseFormat.Name
			if name == "" {
				name = "response"
			}
			strict := true
			if v, ok := providerutils.OpenAICompatibleStringOption(deepseekOptions, "strictJsonSchema"); ok {
				strict = v == "true"
			} else if v, ok := deepseekOptions["strictJsonSchema"].(bool); ok {
				strict = v
			}
			jsonSchema := map[string]interface{}{
				"schema": opts.ResponseFormat.Schema,
				"strict": strict,
				"name":   name,
			}
			if opts.ResponseFormat.Description != "" {
				jsonSchema["description"] = opts.ResponseFormat.Description
			}
			body["response_format"] = map[string]interface{}{
				"type":        "json_schema",
				"json_schema": jsonSchema,
			}
		case opts.ResponseFormat.Type == "json":
			body["response_format"] = map[string]interface{}{"type": "json_object"}
		}
		// TS: `responseFormat?.type === 'json' ? ... : undefined` -- a text
		// response format sends no response_format at all.
	}
	_, hasProviderReasoningEffort := providerutils.OpenAICompatibleStringOption(deepseekOptions, "reasoningEffort")
	// TS computes the reasoning-effort warnings after the thinking, temperature
	// and topP warnings.
	var effortWarnings []types.Warning

	// Map top-level Reasoning to DeepSeek thinking + reasoning_effort (TS
	// parity). Without a provider reasoningEffort, the level is rounded onto
	// DeepSeek's {low, high, max} (TS 61a315e333: medium -> low, xhigh ->
	// high, minimal -> low, each with a compatibility warning).
	if providerutils.IsCustomReasoning(opts.Reasoning) {
		if *opts.Reasoning == types.ReasoningNone {
			if m.provider.supportsThinking() {
				body["thinking"] = map[string]interface{}{"type": "disabled"}
			}
		} else {
			if m.provider.supportsThinking() {
				body["thinking"] = map[string]interface{}{"type": "enabled"}
			}
			if !hasProviderReasoningEffort {
				n := len(effortWarnings)
				if effort, ok := providerutils.MapReasoningToProviderEffort(opts.Reasoning, map[types.ReasoningLevel]string{
					types.ReasoningLow: "low", types.ReasoningHigh: "high", types.ReasoningMax: "max",
				}, nil, &effortWarnings); ok {
					body["reasoning_effort"] = effort
				}
				// v0.5 also set Message on this warning.
				for i := n; i < len(effortWarnings); i++ {
					effortWarnings[i].Message = effortWarnings[i].Details
				}
			}
		}
	}

	if thinking, ok := deepseekOptions["thinking"].(map[string]interface{}); ok {
		if thinkingType, ok := providerutils.OpenAICompatibleStringOption(thinking, "type"); ok {
			mappedType := thinkingType
			if thinkingType == "adaptive" {
				mappedType = "enabled"
				// TS warns whether or not the endpoint accepts `thinking`
				// (Azure sets supportsThinking: false).
				warnings = append(warnings, types.Warning{
					Type:    "compatibility",
					Feature: "thinking.type",
					Details: `thinking.type "adaptive" is not a canonical DeepSeek value. mapped to "enabled".`,
					Message: `thinking.type "adaptive" is not a canonical DeepSeek value. mapped to "enabled".`,
				})
			}
			if m.provider.supportsThinking() {
				body["thinking"] = map[string]interface{}{"type": mappedType}
			}
		}
	}
	if effort, ok := providerutils.OpenAICompatibleStringOption(deepseekOptions, "reasoningEffort"); ok {
		mapped, remapped := deepseekProviderReasoningEffort(effort)
		if remapped {
			details := fmt.Sprintf("reasoningEffort \"%s\" is not a canonical DeepSeek value. mapped to \"%s\".", effort, mapped)
			effortWarnings = append(effortWarnings, types.Warning{Type: "compatibility", Feature: "reasoningEffort", Details: details, Message: details})
		}
		body["reasoning_effort"] = mapped
	}
	thinkingDisabled := false
	if thinking, ok := body["thinking"].(map[string]interface{}); ok {
		if thinking["type"] == "disabled" {
			thinkingDisabled = true
			delete(body, "reasoning_effort")
		}
	}

	// TS: temperature/topP have no effect once DeepSeek thinking is enabled
	// (and are omitted from the wire body, with an "unsupported" warning),
	// where isThinkingEnabled is true whenever thinking wasn't explicitly
	// disabled and either a thinking object was resolved above or the model
	// defaults to thinking (deepseek-reasoner, or any V4 model).
	isThinkingEnabled := m.provider.supportsThinking() && !thinkingDisabled &&
		(body["thinking"] != nil || m.modelID == "deepseek-reasoner" || isDeepSeekV4Model(m.modelID))
	if isThinkingEnabled {
		if _, has := body["temperature"]; has {
			delete(body, "temperature")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "temperature",
				Details: "temperature has no effect when DeepSeek thinking is enabled. Set providerOptions.deepseek.thinking.type to 'disabled' to use temperature.",
				Message: "temperature has no effect when DeepSeek thinking is enabled. Set providerOptions.deepseek.thinking.type to 'disabled' to use temperature.",
			})
		}
		if _, has := body["top_p"]; has {
			delete(body, "top_p")
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "topP",
				Details: "topP has no effect when DeepSeek thinking is enabled. Set providerOptions.deepseek.thinking.type to 'disabled' to use topP.",
				Message: "topP has no effect when DeepSeek thinking is enabled. Set providerOptions.deepseek.thinking.type to 'disabled' to use topP.",
			})
		}
	}

	warnings = append(warnings, effortWarnings...)
	warnings = append(warnings, toolWarnings...)

	// userId (providerOptions.deepseek.userId): opaque end-user identifier.
	if userID, ok := providerutils.OpenAICompatibleStringOption(deepseekOptions, "userId"); ok {
		if !deepseekUserIDPattern.MatchString(userID) {
			return nil, nil, &providererrors.InvalidArgumentError{
				Field:   "providerOptions.deepseek.userId",
				Message: "userId must match /^[a-zA-Z0-9_-]+$/",
			}
		}
		if len(userID) > 512 {
			return nil, nil, &providererrors.InvalidArgumentError{
				Field:   "providerOptions.deepseek.userId",
				Message: "userId must be at most 512 characters long",
			}
		}
		body["user_id"] = userID
	}

	// logprobs / topLogprobs.
	logprobsFlag, hasLogprobsFlag := providerutils.OpenAICompatibleBoolOption(deepseekOptions, "logprobs")
	if _, hasTopLogprobs := deepseekOptions["topLogprobs"]; hasTopLogprobs {
		topLogprobs, ok := providerutils.OpenAICompatibleIntOption(deepseekOptions, "topLogprobs")
		if !ok || topLogprobs < 0 || topLogprobs > 20 {
			return nil, nil, &providererrors.InvalidArgumentError{
				Field:   "providerOptions.deepseek.topLogprobs",
				Message: "topLogprobs must be an integer between 0 and 20.",
			}
		}
		body["logprobs"] = true
		body["top_logprobs"] = topLogprobs
	} else if hasLogprobsFlag && logprobsFlag {
		body["logprobs"] = true
	}

	return body, warnings, nil
}

// deepseekProviderReasoningEffort remaps legacy providerOptions.deepseek.reasoningEffort
// values to DeepSeek's canonical set ({low, high, max}), mirroring the
// TypeScript SDK's mapDeepSeekProviderReasoningEffort. remapped is true when
// the input was not already canonical (used to decide whether to warn).
func deepseekProviderReasoningEffort(effort string) (mapped string, remapped bool) {
	switch effort {
	case "medium":
		return "high", true
	case "xhigh":
		return "max", true
	default:
		return effort, false
	}
}

func (m *LanguageModel) convertResponse(response deepseekResponse) (*types.GenerateResult, error) {
	if len(response.Choices) == 0 {
		return nil, providererrors.NewInvalidResponseDataError(response, "Response did not contain any choices.")
	}
	choice := response.Choices[0]
	result := &types.GenerateResult{
		Text:            choice.Message.Content,
		FinishReason:    mapDeepSeekFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertDeepseekUsage(response.Usage),
		RawResponse:     response,
	}
	if choice.Message.ReasoningContent != "" {
		result.Content = append(result.Content, types.ReasoningContent{Text: choice.Message.ReasoningContent})
	}
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			if tc.Function.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args)
			}
			id := tc.ID
			if id == "" {
				// e6087c9/f807e45: some DeepSeek-compatible endpoints omit
				// tool call IDs on non-streaming responses; generate one
				// rather than sending an empty tool_call_id back on the next
				// turn.
				id = streaming.GenerateID()
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:        id,
				ToolName:  tc.Function.Name,
				Arguments: args,
				// Wire text keeps the key order TS keeps (JSON.stringify of the parsed input).
				RawArguments: tc.Function.Arguments,
			}
			// TS pushes the tool calls before the text
			// (deepseek-chat-language-model.ts:449-472).
			result.Content = append(result.Content, types.ToolCallContent{
				ToolCallID: id,
				ToolName:   tc.Function.Name,
				Input:      tc.Function.Arguments,
				Arguments:  args,
			})
		}
	}
	if choice.Message.Content != "" {
		result.Content = append(result.Content, types.TextContent{Text: choice.Message.Content})
	}

	meta := map[string]interface{}{}
	hitTokens, missTokens := deepseekPromptCacheTokens(response.Usage)
	if hitTokens != nil {
		meta["promptCacheHitTokens"] = *hitTokens
	}
	if missTokens != nil {
		meta["promptCacheMissTokens"] = *missTokens
	}
	// TS responseBody.usage?.prompt_cache_hit_tokens (no ?? undefined here,
	// unlike the stream): a present null is kept as null.
	if len(response.Usage) > 0 {
		var usageKeys map[string]json.RawMessage
		if jsonexact.Unmarshal(response.Usage, &usageKeys) == nil {
			for wire, key := range map[string]string{"prompt_cache_hit_tokens": "promptCacheHitTokens", "prompt_cache_miss_tokens": "promptCacheMissTokens"} {
				if string(usageKeys[wire]) == "null" {
					meta[key] = nil
				}
			}
		}
	}
	if response.Object != "" {
		meta["responseObject"] = response.Object
	}
	// TS: `choice.index != null` (the schema makes index nullish).
	if choice.Index != nil {
		meta["choiceIndex"] = *choice.Index
	}
	if choice.Message.Role != "" {
		meta["messageRole"] = choice.Message.Role
	}
	// TS: `choice.message.tool_calls != null` keeps toolCallTypes (possibly
	// empty) and `choice.logprobs != null` keeps the logprobs object.
	if choice.Message.ToolCalls != nil {
		toolCallTypes := make([]string, 0, len(choice.Message.ToolCalls))
		for _, tc := range choice.Message.ToolCalls {
			if tc.Type != "" {
				toolCallTypes = append(toolCallTypes, tc.Type)
			}
		}
		meta["toolCallTypes"] = toolCallTypes
	}
	if choice.Logprobs != nil {
		// TS logprobs: choice.logprobs, the parsed object (a null member
		// is kept as null).
		lp := map[string]interface{}{}
		if choice.Logprobs.Content != nil {
			lp["content"] = choice.Logprobs.Content
		} else if choice.Logprobs.contentNull {
			lp["content"] = nil
		}
		if choice.Logprobs.ReasoningContent != nil {
			lp["reasoning_content"] = choice.Logprobs.ReasoningContent
		} else if choice.Logprobs.reasoningNull {
			lp["reasoning_content"] = nil
		}
		meta["logprobs"] = lp
	}
	if response.SystemFingerprint != nil { // TS != null: a present "" is kept
		meta["systemFingerprint"] = *response.SystemFingerprint
	}
	result.ProviderMetadata = map[string]interface{}{m.provider.providerOptionsName(): meta}

	return result, nil
}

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
	if pe, ok := providerutils.OpenAICompatibleAPIError("deepseek", err); ok {
		return pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
	}
	// TS handleFetchError: a failure without an HTTP response (abort, deadline, the "Cannot connect to API" error) is returned unchanged
	return err
}

// convertDeepseekUsage decodes the DeepSeek usage object twice: once into a
// typed struct for computing normalized token metrics, and once into a
// map[string]interface{} so Usage.Raw preserves every field the API
// returned (not just the ones the typed struct declares).
// deepseekPromptCacheTokens extracts prompt_cache_hit_tokens/
// prompt_cache_miss_tokens from a raw usage object for providerMetadata.
// deepseek.{promptCacheHitTokens,promptCacheMissTokens}, mirroring TS
// deepseek-chat-language-model.ts's responseBody.usage?.prompt_cache_hit_tokens
// / prompt_cache_miss_tokens (always present on providerMetadata, even when
// undefined — Go omits the key instead of including it with a nil value).
func deepseekPromptCacheTokens(raw json.RawMessage) (hit, miss *int) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var usage deepseekUsage
	// TS z.number(): a fractional count decodes (truncated into the int).
	if err := providerutils.UnmarshalChunk(raw, &usage); err != nil {
		return nil, nil
	}
	return usage.PromptCacheHitTokens, usage.PromptCacheMissTokens
}

func convertDeepseekUsage(raw json.RawMessage) types.Usage {
	if len(raw) == 0 || string(raw) == "null" {
		return types.Usage{}
	}

	var usage deepseekUsage
	// TS z.number(): a fractional count decodes (truncated into the int
	// Usage fields) instead of zeroing the field.
	_ = providerutils.UnmarshalChunk(raw, &usage)

	p, c := int64(usage.PromptTokens), int64(usage.CompletionTokens)
	t := p + c // TS core: input total + output total
	result := types.Usage{InputTokens: &p, OutputTokens: &c, TotalTokens: &t}
	// Prefer DeepSeek's native prompt_cache_hit_tokens; fall back to the
	// OpenAI-compatible prompt_tokens_details.cached_tokens when the native
	// counter is absent (e.g. Azure-hosted DeepSeek deployments).
	var cached int64
	if usage.PromptCacheHitTokens != nil {
		cached = int64(*usage.PromptCacheHitTokens)
	} else if usage.PromptTokensDetails != nil && usage.PromptTokensDetails.CachedTokens != nil {
		cached = int64(*usage.PromptTokensDetails.CachedTokens)
	}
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
	var reasoning int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		reasoning = int64(*usage.CompletionTokensDetails.ReasoningTokens)
	}
	// TS convertDeepSeekUsage always reports the breakdown (zeros included).
	noCache := p - cached
	result.InputDetails = &types.InputTokenDetails{NoCacheTokens: &noCache, CacheReadTokens: &cached, CacheWriteTokens: nil, TextTokens: textTokens, ImageTokens: imageTokens}
	// Clamp at 0: a provider-reported reasoning token count that exceeds
	// completion_tokens must not produce a negative text token count.
	text := c - reasoning
	if text < 0 {
		text = 0
	}
	result.OutputDetails = &types.OutputTokenDetails{TextTokens: &text, ReasoningTokens: &reasoning}

	var rawMap map[string]interface{}
	_ = jsonexact.Unmarshal(raw, &rawMap)
	result.Raw = rawMap

	return result
}

type deepseekResponse struct {
	ID                string   `json:"id"`
	Object            string   `json:"object"`
	Created           *float64 `json:"created"`
	Model             string   `json:"model"`
	SystemFingerprint *string  `json:"system_fingerprint"`
	Choices           []struct {
		Index        *int   `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"` // thinking mode
			ToolCalls        []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		Logprobs *deepseekLogprobs `json:"logprobs,omitempty"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
}

// deepseekLogprobEntry mirrors a single DeepSeek chat completion logprob
// entry (present on both non-streaming responses and stream chunks).
type deepseekLogprobEntry struct {
	Token       string  `json:"token"`
	Logprob     float64 `json:"logprob"`
	Bytes       []int   `json:"bytes"`
	TopLogprobs []struct {
		Token   string  `json:"token"`
		Logprob float64 `json:"logprob"`
		Bytes   []int   `json:"bytes"`
	} `json:"top_logprobs"`
}

// deepseekLogprobs mirrors DeepSeek's per-choice logprobs object.
type deepseekLogprobs struct {
	Content          []deepseekLogprobEntry `json:"content,omitempty"`
	ReasoningContent []deepseekLogprobEntry `json:"reasoning_content,omitempty"`

	// contentNull / reasoningNull record a present null member: TS keeps
	// the parsed logprobs object (nullish members) in the provider metadata.
	contentNull, reasoningNull bool
}

// UnmarshalJSON decodes the members and records which were null.
func (l *deepseekLogprobs) UnmarshalJSON(b []byte) error {
	type plain deepseekLogprobs
	var p plain
	if err := jsonexact.Unmarshal(b, &p); err != nil {
		return err
	}
	*l = deepseekLogprobs(p)
	var keys map[string]json.RawMessage
	if jsonexact.Unmarshal(b, &keys) == nil {
		l.contentNull = string(keys["content"]) == "null"
		l.reasoningNull = string(keys["reasoning_content"]) == "null"
	}
	return nil
}

type deepseekUsage struct {
	PromptTokens          int  `json:"prompt_tokens"`
	CompletionTokens      int  `json:"completion_tokens"`
	TotalTokens           int  `json:"total_tokens"`
	PromptCacheHitTokens  *int `json:"prompt_cache_hit_tokens,omitempty"`
	PromptCacheMissTokens *int `json:"prompt_cache_miss_tokens,omitempty"`
	PromptTokensDetails   *struct {
		CachedTokens *int `json:"cached_tokens,omitempty"`
		AudioTokens  *int `json:"audio_tokens,omitempty"`
		TextTokens   *int `json:"text_tokens,omitempty"`
		ImageTokens  *int `json:"image_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens          *int `json:"reasoning_tokens,omitempty"`
		AcceptedPredictionTokens *int `json:"accepted_prediction_tokens,omitempty"`
		RejectedPredictionTokens *int `json:"rejected_prediction_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
}

type deepseekStreamChunk struct {
	ID                string          `json:"id"`
	Object            string          `json:"object"`
	Created           *float64        `json:"created"`
	Model             string          `json:"model"`
	SystemFingerprint *string         `json:"system_fingerprint"`
	Error             json.RawMessage `json:"error,omitempty"`
	Choices           []struct {
		Index        *int    `json:"index"`
		FinishReason *string `json:"finish_reason"`
		Delta        struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"` // thinking mode
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      streaming.WireName `json:"name"`
					Arguments *string            `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		Logprobs *deepseekLogprobs `json:"logprobs,omitempty"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage,omitempty"`
}

type deepseekStream struct {
	reader              io.ReadCloser
	parser              *streaming.SSEParser
	err                 error
	toolCallTracker     *streaming.StreamingToolCallTracker
	flushQueue          []*provider.StreamChunk
	isActiveReasoning   bool
	isActiveText        bool // TS isActiveText: a "txt-0" text block is open
	includeRawChunks    bool
	responseHeaders     map[string]string
	metadataEmitted     bool
	providerOptionsName string

	// The Finish chunk is only built when the body ends (a [DONE] frame is skipped,
	// as in TS) so a trailing usage-only chunk (stream_options.include_usage)
	// is attached to it. finishRaw is the last finish_reason seen; finishErrored is set by a
	// parse/error chunk after it; endQueued guards queueEnd.
	finishRaw     string
	finishSeen    bool // a non-null finish_reason arrived (TS != null: "" counts)
	finishErrored bool
	endQueued     bool

	// State accumulated across the stream for the Finish chunk's
	// providerMetadata and usage.
	usageRaw          json.RawMessage
	responseObject    string
	systemFingerprint *string
	choiceIndex       *int
	messageRole       string
	toolCallTypes     map[int]string
	contentLogprobs   []deepseekLogprobEntry
	reasoningLogprobs []deepseekLogprobEntry

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *deepseekStream) RequestBody() interface{} { return s.requestBody }

func newDeepseekStream(reader io.ReadCloser, includeRawChunks ...bool) *deepseekStream {
	emitRaw := len(includeRawChunks) > 0 && includeRawChunks[0]
	return &deepseekStream{
		reader:              reader,
		parser:              streaming.NewSSEParser(reader),
		toolCallTracker:     streaming.NewStreamingToolCallTracker(),
		includeRawChunks:    emitRaw,
		providerOptionsName: "deepseek",
		toolCallTypes:       map[int]string{},
	}
}

func (s *deepseekStream) Close() error { return s.reader.Close() }

// emitParsedChunk decides how a freshly built chunk should be delivered:
// returned immediately (chunk, true) if nothing is queued ahead of it, or
// appended behind the pending flushQueue (nil, false) for the caller's
// Next() loop to continue draining. This used to recurse by calling
// s.Next() directly in the queued case; see the comment on Next() for why
// that could grow the goroutine stack without bound.
func (s *deepseekStream) emitParsedChunk(chunk *provider.StreamChunk) (*provider.StreamChunk, bool) {
	if len(s.flushQueue) == 0 {
		return chunk, true
	}
	s.flushQueue = append(s.flushQueue, chunk)
	return nil, false
}

func (s *deepseekStream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.flushQueue) > 0 {
			chunk := s.flushQueue[0]
			s.flushQueue = s.flushQueue[1:]
			return chunk, nil
		}
		if s.err != nil {
			return nil, s.err
		}
		event, err := s.parser.Next()
		if err != nil {
			if err == io.EOF && s.queueEnd() {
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
		rawQueued := false
		if s.includeRawChunks {
			raw := streaming.RawChunkValue(event.Data)
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type: provider.ChunkTypeRaw,
				Raw:  raw,
			})
			rawQueued = true
		}
		var chunkData deepseekStreamChunk
		// TS deepseekChatChunkSchema: invalid JSON or a schema mismatch is an error part
		// carrying a typed error; the error envelope is routed below.
		msg, perr := providerutils.CheckChatChunk(event.Data, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindDeepSeek})
		if perr == nil {
			if derr := providerutils.UnmarshalChunk([]byte(event.Data), &chunkData); derr != nil {
				msg, perr = providerutils.ChunkParseFailure(event.Data, derr)
			}
		}
		if perr != nil {
			s.finishErrored = true
			errorChunk := &provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: msg,
				Err:  perr,
			}
			if rawQueued {
				s.flushQueue = append(s.flushQueue, errorChunk)
				continue
			}
			return errorChunk, nil
		}
		// TS deepseekChatChunkSchema's data member is a z.object, which
		// strips an `error` key: a frame matching it is a data chunk.
		if len(chunkData.Error) > 0 && deepseekChunkMatchesDataMember(event.Data) {
			chunkData.Error = nil
		}
		if len(chunkData.Error) > 0 {
			s.finishErrored = true
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: deepseekStreamErrorText(chunkData.Error),
				// P1-1c part 2: attach the structured StreamProviderError (TS
				// createDeepSeekStreamError) so streamRetries/IsRetryable see the
				// real type/code/statusCode/isRetryable instead of generic
				// text-based inference.
				Err: newDeepSeekStreamProviderErrorChunk(chunkData.Error, json.RawMessage(event.Data)),
			})
			if ok {
				return chunk, nil
			}
			continue
		}
		if len(chunkData.Usage) > 0 && string(chunkData.Usage) != "null" {
			s.usageRaw = chunkData.Usage
		}
		if chunkData.Object != "" {
			s.responseObject = chunkData.Object
		}
		if chunkData.SystemFingerprint != nil { // TS != null: a present "" is kept
			s.systemFingerprint = chunkData.SystemFingerprint
		}
		// TS isFirstChunk: the first valid chunk always yields response-metadata.
		if !s.metadataEmitted {
			metadata := &provider.ResponseMetadata{
				ID:      chunkData.ID,
				ModelID: chunkData.Model,
				Headers: s.responseHeaders,
			}
			if chunkData.Created != nil { // TS created != null: 0 is the epoch
				metadata.Timestamp = deepseekCreatedTimestamp(*chunkData.Created)
			}
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type:             provider.ChunkTypeResponseMetadata,
				ResponseMetadata: metadata,
			})
			s.metadataEmitted = true
		}
		if len(chunkData.Choices) > 0 {
			choice := chunkData.Choices[0]

			if choice.Index != nil {
				idx := *choice.Index
				s.choiceIndex = &idx
			}
			if choice.Delta.Role != "" {
				s.messageRole = choice.Delta.Role
			}
			if choice.Logprobs != nil {
				s.contentLogprobs = append(s.contentLogprobs, choice.Logprobs.Content...)
				s.reasoningLogprobs = append(s.reasoningLogprobs, choice.Logprobs.ReasoningContent...)
			}
			for _, tc := range choice.Delta.ToolCalls {
				if tc.Type != "" && tc.Index != nil {
					s.toolCallTypes[*tc.Index] = tc.Type
				}
			}

			// TS records finish_reason before inspecting the delta.
			if choice.FinishReason != nil {
				s.finishRaw, s.finishSeen = *choice.FinishReason, true
				s.finishErrored = false
			}

			// TS handles reasoning, content and tool calls independently, in
			// that order; chunks are appended behind anything already queued
			// for this event (response-metadata).
			if choice.Delta.ReasoningContent != "" {
				if !s.isActiveReasoning {
					s.isActiveReasoning = true
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-0"})
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:      provider.ChunkTypeReasoning,
					Reasoning: choice.Delta.ReasoningContent,
					ID:        "reasoning-0",
				})
			}
			if choice.Delta.Content != "" {
				// TS opens the "txt-0" text block before it ends the
				// reasoning block (deepseek-chat-language-model.ts).
				if !s.isActiveText {
					s.isActiveText = true
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "txt-0"})
				}
				if s.isActiveReasoning {
					s.isActiveReasoning = false
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeText, Text: choice.Delta.Content, ID: "txt-0"})
			}
			// Tool call deltas accumulate by index; the tracker finalizes them
			// at stream end (TS flush()).
			if len(choice.Delta.ToolCalls) > 0 {
				if s.isActiveReasoning {
					s.isActiveReasoning = false
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				}
				for _, tc := range choice.Delta.ToolCalls {
					for _, chunk := range s.toolCallTracker.TrackWirePtr(tc.Index, tc.ID, tc.Function.Name, tc.Function.Arguments) {
						c := chunk
						s.flushQueue = append(s.flushQueue, &c)
					}
					if s.toolCallTracker.Failed() {
						// TS processDelta threw: the stream ends with the
						// error (no later part, tool call or finish).
						s.err = io.EOF
						break
					}
				}
			}
		}
		continue

	}
}

// deepseekChunkMatchesDataMember reports whether a stream frame with an
// `error` key also passes the data member of the chunk union. TS tries the
// data member first and its z.object strips the key, so `'error' in value`
// is false. The frame is checked without the key: the error member requires
// it, so the union then passes only through the data member.
func deepseekChunkMatchesDataMember(data string) bool {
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
	return providerutils.ValidateChatChunk(stripped, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindDeepSeek}) == nil
}

func deepseekStreamErrorText(raw json.RawMessage) string {
	// TS deepSeekErrorSchema: error.message is a required string, so an
	// empty one is the message.
	var withMessage struct {
		Message *string `json:"message"`
	}
	if err := jsonexact.Unmarshal(raw, &withMessage); err == nil && withMessage.Message != nil {
		return *withMessage.Message
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	return string(raw)
}

// queueEnd mirrors TS flush(): close the reasoning block, finalize tool calls
// and enqueue the terminal finish part (reason "interrupted" when no finish_reason
// arrived, "error" after a parse/error chunk). It reports whether it queued
// anything; it queues at most once.
func (s *deepseekStream) queueEnd() bool {
	if s.endQueued {
		return false
	}
	s.endQueued = true
	if s.isActiveReasoning {
		s.isActiveReasoning = false
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
	}
	if s.isActiveText {
		s.isActiveText = false
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "txt-0"})
	}
	for _, chunk := range s.toolCallTracker.Flush() {
		c := chunk
		s.flushQueue = append(s.flushQueue, &c)
	}
	finish := &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonInterrupted}
	if s.finishSeen {
		finish.FinishReason = mapDeepSeekFinishReason(s.finishRaw)
		finish.RawFinishReason = s.finishRaw
	}
	if s.finishErrored {
		finish.FinishReason = types.FinishReasonError
		finish.RawFinishReason = ""
	}
	s.attachFinishMetadata(finish)
	s.flushQueue = append(s.flushQueue, finish)
	return true
}

// attachFinishMetadata populates usage and providerMetadata on the deferred
// Finish chunk from state accumulated across the stream.
func (s *deepseekStream) attachFinishMetadata(chunk *provider.StreamChunk) {
	if len(s.usageRaw) > 0 {
		usage := convertDeepseekUsage(s.usageRaw)
		chunk.Usage = &usage
	}

	meta := map[string]interface{}{}
	if hitTokens, missTokens := deepseekPromptCacheTokens(s.usageRaw); hitTokens != nil || missTokens != nil {
		if hitTokens != nil {
			meta["promptCacheHitTokens"] = *hitTokens
		}
		if missTokens != nil {
			meta["promptCacheMissTokens"] = *missTokens
		}
	}
	if s.responseObject != "" {
		meta["responseObject"] = s.responseObject
	}
	if s.choiceIndex != nil {
		meta["choiceIndex"] = *s.choiceIndex
	}
	if s.messageRole != "" {
		meta["messageRole"] = s.messageRole
	}
	if len(s.toolCallTypes) > 0 {
		indices := make([]int, 0, len(s.toolCallTypes))
		for idx := range s.toolCallTypes {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		toolCallTypes := make([]string, 0, len(indices))
		for _, idx := range indices {
			toolCallTypes = append(toolCallTypes, s.toolCallTypes[idx])
		}
		meta["toolCallTypes"] = toolCallTypes
	}
	if len(s.contentLogprobs) > 0 || len(s.reasoningLogprobs) > 0 {
		lp := map[string]interface{}{}
		if len(s.contentLogprobs) > 0 {
			lp["content"] = s.contentLogprobs
		}
		if len(s.reasoningLogprobs) > 0 {
			lp["reasoning_content"] = s.reasoningLogprobs
		}
		meta["logprobs"] = lp
	}
	if s.systemFingerprint != nil {
		meta["systemFingerprint"] = *s.systemFingerprint
	}
	// TS always attaches providerMetadata[name] to the finish part, even when
	// every entry is undefined.
	providerOptionsName := s.providerOptionsName
	if providerOptionsName == "" {
		providerOptionsName = "deepseek"
	}
	if raw, err := jsonstr.Marshal(map[string]interface{}{providerOptionsName: meta}); err == nil {
		chunk.ProviderMetadata = raw
	}
}

func (s *deepseekStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// mapDeepSeekFinishReason mirrors TS mapDeepSeekFinishReason: no legacy
// function_call, and insufficient_system_resource maps to error.
func mapDeepSeekFinishReason(reason string) types.FinishReason {
	switch reason {
	case "stop":
		return types.FinishReasonStop
	case "length":
		return types.FinishReasonLength
	case "content_filter":
		return types.FinishReasonContentFilter
	case "tool_calls":
		return types.FinishReasonToolCalls
	case "insufficient_system_resource":
		return types.FinishReasonError
	default:
		return types.FinishReasonOther
	}
}

// deepseekCreatedTimestamp converts a response's `created` (unix seconds, TS z.number()) as
// TS createLanguageModelResponseMetadata does: new Date(created * 1000), so a
// fractional value keeps its milliseconds (truncated) and 0 is the epoch. A
// value outside the JS Date range is an Invalid Date in TS: no timestamp.
func deepseekCreatedTimestamp(created float64) time.Time {
	ms := created * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}

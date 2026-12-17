package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// mistralProviderOptions mirrors mistralLanguageModelChatOptions in
// ai/packages/mistral/src/mistral-chat-language-model-options.ts.
type mistralProviderOptions struct {
	ReasoningEffort    string
	PromptCacheKey     *string // nil when absent; "" is forwarded (TS `!== undefined`)
	SafePrompt         *bool
	DocumentImageLimit *float64
	DocumentPageLimit  *float64
	ParallelToolCalls  *bool
}

// LanguageModel implements the provider.LanguageModel interface for Mistral AI
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Mistral AI language model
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
func (m *LanguageModel) Provider() string {
	return "mistral.chat"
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

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	return false
}

// mistralEffortSet names the reasoning_effort values a chat model accepts
// (TS mistral-model-catalog.ts createLanguageModelEntry).
type mistralEffortSet int

const (
	// mistralEffortNoneHigh: none and high (the default).
	mistralEffortNoneHigh mistralEffortSet = iota
	// mistralEffortLowHighMax: GLM-5.3 (TS modelsWithLowHighMaxReasoningEffort).
	mistralEffortLowHighMax
	// mistralEffortLowMediumHigh: Mistral Large 4 (TS
	// modelsWithLowMediumHighReasoningEffort, 9ab42ea99a).
	mistralEffortLowMediumHigh
)

// reasoningEffortSet returns the reasoning_effort values the chat model
// accepts.
func (m *LanguageModel) reasoningEffortSet() mistralEffortSet {
	switch {
	case mistralModelsWithLowHighMaxReasoningEffort[m.modelID]:
		return mistralEffortLowHighMax
	case mistralModelsWithLowMediumHighReasoningEffort[m.modelID]:
		return mistralEffortLowMediumHigh
	}
	return mistralEffortNoneHigh
}

// supportsReasoningEffort returns true for Mistral models that accept reasoning_effort.
func (m *LanguageModel) supportsReasoningEffort() bool {
	return !mistralModelsWithoutReasoningEffort[m.modelID]
}

// checkReasoningWarnings returns warnings for options Mistral does not
// support: topK (mirrors TS's unconditional `if (topK != null)` warning) and
// reasoning configuration on models that do not accept reasoning_effort.
func (m *LanguageModel) checkReasoningWarnings(opts *provider.GenerateOptions) []types.Warning {
	var warnings []types.Warning
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	if prov, err := extractMistralProviderOptions(opts); err == nil {
		warnings = append(warnings, mistralReasoningMapWarningsFor(m.supportsReasoningEffort(), m.reasoningEffortSet(), prov.ReasoningEffort, opts.Reasoning)...)
	}
	// TS mistral prepareTools: provider-defined tools are dropped with a warning.
	_, dropped := tool.DropProviderDefinedTools(opts.Tools, nil)
	return append(warnings, dropped...)
}

// mistralReasoningMapWarnings returns the warnings TS emits for the top-level
// reasoning setting on a model without the low/high/max effort set (the
// Conversations API).
func mistralReasoningMapWarnings(supported bool, explicitEffort string, reasoning *types.ReasoningLevel) []types.Warning {
	return mistralReasoningMapWarningsFor(supported, mistralEffortNoneHigh, explicitEffort, reasoning)
}

// mistralReasoningEffortMap is the set of reasoning_effort values a model
// accepts (TS 61a315e333, 9ab42ea99a): low/high/max on GLM-5.3,
// low/medium/high on Mistral Large 4, none/high elsewhere. The shared helper
// rounds the other levels to the nearest of them.
func mistralReasoningEffortMap(set mistralEffortSet) map[types.ReasoningLevel]string {
	switch set {
	case mistralEffortLowHighMax:
		return map[types.ReasoningLevel]string{
			types.ReasoningLow: "low", types.ReasoningHigh: "high", types.ReasoningMax: "max",
		}
	case mistralEffortLowMediumHigh:
		return map[types.ReasoningLevel]string{
			types.ReasoningLow: "low", types.ReasoningMedium: "medium", types.ReasoningHigh: "high",
		}
	}
	return map[types.ReasoningLevel]string{
		types.ReasoningNone: "none", types.ReasoningHigh: "high",
	}
}

// mistralResolveReasoningEffort mirrors the TS chat and conversation
// resolution: on a model that accepts reasoning_effort, an explicit
// providerOptions.mistral.reasoningEffort is sent as is, otherwise the
// top-level reasoning is rounded with mapReasoningToProviderEffort; on other
// models a custom reasoning value gets an "unsupported" warning.
func mistralResolveReasoningEffort(supported bool, set mistralEffortSet, explicitEffort string, reasoning *types.ReasoningLevel) (string, []types.Warning) {
	var warnings []types.Warning
	if !supported {
		if providerutils.IsCustomReasoning(reasoning) {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoning",
				Details: "This model does not support reasoning configuration.",
			})
		}
		return "", warnings
	}
	var explicit *string
	if explicitEffort != "" {
		explicit = &explicitEffort
	}
	effort, _ := providerutils.MapReasoningToProviderEffort(reasoning, mistralReasoningEffortMap(set), explicit, &warnings)
	return effort, warnings
}

// mistralReasoningMapWarningsFor returns the warnings of
// mistralResolveReasoningEffort.
func mistralReasoningMapWarningsFor(supported bool, set mistralEffortSet, explicitEffort string, reasoning *types.ReasoningLevel) []types.Warning {
	_, warnings := mistralResolveReasoningEffort(supported, set, explicitEffort, reasoning)
	return warnings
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
	// Typed-option ruling: read Go-typed option literals in their JSON form.
	if opts != nil && opts.ProviderOptions != nil {
		normalized := *opts
		optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
		if optsErr1 != nil {
			return nil, optsErr1
		}
		normalized.ProviderOptions = optsChecked1
		opts = &normalized
	}
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	messages, messageWarnings, err := convertMistralChatMessages(mistralPromptMessages(opts.Prompt))
	if err != nil {
		return nil, err
	}
	if _, err := extractMistralProviderOptions(opts); err != nil {
		return nil, err
	}
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, err
	}
	// TS mistral prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	warnings := append(m.checkReasoningWarnings(opts), messageWarnings...)
	reqBody := m.buildRequestBodyWithMessages(opts, false, messages)
	var response mistralResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/v1/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindMistral),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	if len(response.Choices) == 0 {
		// TS doGenerate reads response.choices[0].message without a guard: an
		// empty choices array passes mistralChatResponseSchema and then throws
		// a TypeError.
		return nil, errors.New("Cannot read properties of undefined (reading 'message')") //nolint:staticcheck // ST1005: TypeError text from TS
	}
	result := m.convertResponse(response)
	result.RawRequest = reqBody
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	responseMetadata := providerutils.BuildResponseMetadata(response.ID, response.Model, 0)
	responseMetadata.Timestamp = mistralCreatedTimestamp(response.Created)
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
	// Typed-option ruling: read Go-typed option literals in their JSON form.
	if opts != nil && opts.ProviderOptions != nil {
		normalized := *opts
		optsChecked2, optsErr2 := providerutils.NormalizeOptionsJSONChecked(opts.ProviderOptions)
		if optsErr2 != nil {
			return nil, optsErr2
		}
		normalized.ProviderOptions = optsChecked2
		opts = &normalized
	}
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	messages, messageWarnings, err := convertMistralChatMessages(mistralPromptMessages(opts.Prompt))
	if err != nil {
		return nil, err
	}
	if _, err := extractMistralProviderOptions(opts); err != nil {
		return nil, err
	}
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, err
	}
	// TS mistral prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	warnings := append(m.checkReasoningWarnings(opts), messageWarnings...)
	reqBody := m.buildRequestBodyWithMessages(opts, true, messages)
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/v1/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newMistralStream(httpResp.Body, opts.IncludeRawChunks)
	inner.generateID = m.provider.generateID
	inner.toolCallTracker = streaming.NewStreamingToolCallTrackerWithIDGenerator(m.provider.config.GenerateID)
	inner.requestBody = reqBody
	inner.responseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

func extractMistralProviderOptions(opts *provider.GenerateOptions) (mistralProviderOptions, error) {
	result := mistralProviderOptions{}
	if opts == nil || opts.ProviderOptions == nil {
		return result, nil
	}
	raw, ok := opts.ProviderOptions["mistral"]
	if !ok || raw == nil {
		return result, nil
	}
	mistralOpts, ok := raw.(map[string]interface{})
	if !ok {
		return result, fmt.Errorf("invalid mistral provider options: expected object")
	}

	if value, ok := mistralOpts["reasoningEffort"]; ok && value != nil {
		effort, ok := value.(string)
		if !ok {
			return result, fmt.Errorf("invalid mistral reasoningEffort: expected string")
		}
		switch effort {
		case "high", "none", "low", "medium", "max":
			result.ReasoningEffort = effort
		default:
			return result, fmt.Errorf("invalid mistral reasoningEffort %q: expected \"high\", \"none\", \"low\", \"medium\" or \"max\"", effort)
		}
	}

	if value, ok := mistralOpts["promptCacheKey"].(string); ok {
		result.PromptCacheKey = &value
	}
	if value, ok := mistralOpts["safePrompt"].(bool); ok {
		result.SafePrompt = &value
	}
	if value, ok := mistralOptionNumber(mistralOpts["documentImageLimit"]); ok {
		result.DocumentImageLimit = &value
	}
	if value, ok := mistralOptionNumber(mistralOpts["documentPageLimit"]); ok {
		result.DocumentPageLimit = &value
	}
	if value, ok := mistralOpts["parallelToolCalls"].(bool); ok {
		result.ParallelToolCalls = &value
	}

	return result, nil
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	return m.buildRequestBodyWithMessages(opts, stream, ConvertToMistralChatMessages(mistralPromptMessages(opts.Prompt)))
}

func mistralPromptMessages(p types.Prompt) []types.Message {
	if !p.IsMessages() && p.IsSimple() {
		return prompt.SimpleTextToMessages(p.Text)
	}
	return p.Messages
}

func (m *LanguageModel) buildRequestBodyWithMessages(opts *provider.GenerateOptions, stream bool, messages []map[string]interface{}) map[string]interface{} {
	provOpts, _ := extractMistralProviderOptions(opts)

	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
	}
	if opts.Prompt.IsMessages() || opts.Prompt.IsSimple() {
		body["messages"] = messages
	}
	if opts.Prompt.System != "" {
		messages, _ := body["messages"].([]map[string]interface{})
		systemMsg := map[string]interface{}{
			"role":    "system",
			"content": opts.Prompt.System,
		}
		body["messages"] = append([]map[string]interface{}{systemMsg}, messages...)
	}
	if provOpts.SafePrompt != nil {
		body["safe_prompt"] = *provOpts.SafePrompt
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
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	// TS sends stopSequences as given: an empty list is kept.
	if opts.StopSequences != nil {
		body["stop"] = opts.StopSequences
	}
	if opts.Seed != nil {
		body["random_seed"] = *opts.Seed
	}
	if provOpts.DocumentImageLimit != nil {
		body["document_image_limit"] = *provOpts.DocumentImageLimit
	}
	if provOpts.DocumentPageLimit != nil {
		body["document_page_limit"] = *provOpts.DocumentPageLimit
	}
	if provOpts.PromptCacheKey != nil {
		body["prompt_cache_key"] = *provOpts.PromptCacheKey
	}
	if len(opts.Tools) > 0 {
		tools, _ := tool.DropProviderDefinedTools(opts.Tools, nil)
		if opts.ToolChoice.Type != "" {
			// TS mistral prepareTools (a7f8478781): required forces 'any';
			// a specific tool is the native {type:'function', function:{name}}
			// choice and every tool is still sent.
			switch opts.ToolChoice.Type {
			case types.ToolChoiceAuto, types.ToolChoiceNone:
				body["tool_choice"] = string(opts.ToolChoice.Type)
			case types.ToolChoiceRequired:
				body["tool_choice"] = "any"
			case types.ToolChoiceTool:
				body["tool_choice"] = mistralFunctionToolChoice{Type: "function", Function: mistralFunctionName{Name: opts.ToolChoice.ToolName}}
			}
		}
		body["tools"] = tool.ToOpenAIFormat(tools)
		if provOpts.ParallelToolCalls != nil {
			body["parallel_tool_calls"] = *provOpts.ParallelToolCalls
		}
	}
	// Response format (TS mistral-chat-language-model.ts): structuredOutputs
	// defaults to true, strictJsonSchema defaults to false. JSON mode without a
	// schema also injects a JSON instruction into the system message.
	mistralOptions, _ := opts.ProviderOptions["mistral"].(map[string]interface{})
	structuredOutputs := providerutils.BoolOption(mistralOptions, "structuredOutputs", true)
	if format, _ := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs: structuredOutputs,
		StrictJSONSchema:  providerutils.BoolOption(mistralOptions, "strictJsonSchema", false),
	}); format != nil {
		body["response_format"] = format
		// JSON Object mode is used whenever structuredOutputs is disabled
		// (even with a schema) or no schema was supplied; the schema is then
		// discarded from response_format, so inject it into the prompt
		// instead so the model still sees the intended shape (TS commit
		// 5fa97cd0af, #21744).
		schema := providerutils.ResponseFormatSchemaOrRaw(opts.ResponseFormat.Schema)
		if !structuredOutputs || schema == nil || opts.ResponseFormat.Type == "json_object" {
			injectMistralJSONInstruction(body, schema)
		}
	}
	// Map top-level Reasoning to Mistral reasoning_effort (TS 61a315e333).
	// Only selected Mistral models support reasoning_effort; other models
	// emit a warning in checkReasoningWarnings instead.
	if effort, _ := mistralResolveReasoningEffort(m.supportsReasoningEffort(), m.reasoningEffortSet(), provOpts.ReasoningEffort, opts.Reasoning); effort != "" {
		body["reasoning_effort"] = effort
	}
	return body
}

func (m *LanguageModel) convertResponse(response mistralResponse) *types.GenerateResult {
	if len(response.Choices) == 0 {
		return &types.GenerateResult{
			Text:         "",
			FinishReason: types.FinishReasonOther,
		}
	}
	choice := response.Choices[0]
	text, contentParts := parseMistralMessageContent(choice.Message.Content)
	result := &types.GenerateResult{
		Text:            text,
		FinishReason:    mapMistralFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertMistralUsage(response.Usage),
		RawResponse:     response,
	}
	result.Content = contentParts
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			if tc.Function.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args)
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:        tc.ID,
				ToolName:  tc.Function.Name,
				Arguments: args,
				// Wire text keeps the key order TS keeps (JSON.stringify of the parsed input).
				RawArguments: tc.Function.Arguments,
			}
		}
	}
	return result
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
	return providererrors.NewSchemaProviderError("mistral", err, mistralErrorSchema)
}

// mistralErrorSchema is TS mistralFailedResponseHandler (mistral-error.ts):
// {object: "error", message, type: string, param, code: string | null},
// errorToMessage data.message.
func mistralErrorSchema(body interface{}) (string, interface{}, bool) {
	obj, ok := body.(map[string]interface{})
	if !ok || obj["object"] != "error" {
		return "", nil, false
	}
	msg, okMsg := obj["message"].(string)
	typ, okType := obj["type"].(string)
	if !okMsg || !okType {
		return "", nil, false
	}
	data := map[string]interface{}{"object": "error", "message": msg, "type": typ}
	for _, k := range []string{"param", "code"} {
		v, present := obj[k]
		if !present {
			return "", nil, false
		}
		if _, isStr := v.(string); v != nil && !isStr {
			return "", nil, false
		}
		data[k] = v
	}
	return msg, data, true
}

// convertMistralUsage converts Mistral usage to detailed Usage struct
// Implements v6.0 detailed token tracking with optional detailed fields.
//
// raw is the full JSON-decoded usage object exactly as Mistral sent it. It is
// decoded twice here: once into the typed mistralUsage struct used to derive
// the InputDetails/OutputDetails breakdown below, and once into a generic
// map[string]interface{} stored verbatim on Usage.Raw (matching TS
// convertMistralUsage, which sets `raw: usage` to the whole decoded object,
// not a hand-picked subset of fields).
func convertMistralUsage(raw json.RawMessage) types.Usage {
	// TS convertMistralUsage(undefined | null) is the null usage (token counts
	// unknown), not zero tokens.
	if len(raw) == 0 || string(raw) == "null" {
		return types.Usage{}
	}
	var usage mistralUsage
	if len(raw) > 0 {
		// TS z.number(): a fractional count decodes (truncated into the
		// int Usage fields) instead of zeroing the field.
		_ = providerutils.UnmarshalChunk(raw, &usage)
	}

	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	totalTokens := promptTokens + completionTokens // TS core: input total + output total

	result := types.Usage{
		InputTokens:  &promptTokens,
		OutputTokens: &completionTokens,
		TotalTokens:  &totalTokens,
	}

	// cacheRead precedence exactly matches TS convertMistralUsage:
	// num_cached_tokens ?? prompt_tokens_details.cached_tokens ??
	// prompt_token_details.cached_tokens ?? 0. Mistral has no cache-write
	// concept and never reports reasoning/text/image token breakdowns, so
	// those are intentionally not derived here (TS always leaves cacheWrite
	// and outputTokens.reasoning undefined).
	var cachedTokens int64
	switch {
	case usage.NumCachedTokens != nil:
		cachedTokens = int64(*usage.NumCachedTokens)
	case usage.PromptTokensDetails != nil && usage.PromptTokensDetails.CachedTokens != nil:
		cachedTokens = int64(*usage.PromptTokensDetails.CachedTokens)
	case usage.PromptTokenDetails != nil && usage.PromptTokenDetails.CachedTokens != nil:
		cachedTokens = int64(*usage.PromptTokenDetails.CachedTokens)
	}

	noCacheTokens := promptTokens - cachedTokens
	inputDetails := &types.InputTokenDetails{NoCacheTokens: &noCacheTokens}
	// TS: cacheRead: cacheReadTokens || undefined (0 is falsy -> omitted).
	if cachedTokens != 0 {
		inputDetails.CacheReadTokens = &cachedTokens
	}
	result.InputDetails = inputDetails

	// TS: outputTokens.text is always the full completion token count;
	// outputTokens.reasoning is always undefined.
	result.OutputDetails = &types.OutputTokenDetails{TextTokens: &completionTokens}

	// Store the full raw usage object (every field Mistral returned), not a
	// hand-picked subset, matching TS convertMistralUsage's `raw: usage`.
	var rawMap map[string]interface{}
	if len(raw) > 0 {
		_ = jsonexact.Unmarshal(raw, &rawMap)
	}
	if rawMap == nil {
		rawMap = map[string]interface{}{}
	}
	result.Raw = rawMap

	return result
}

// mapMistralFinishReason mirrors TS mapMistralFinishReason, including
// "model_length", a Mistral-specific variant of "length", and "error", which
// maps to the unified "error" value rather than falling through to "other"
// (TS commit c636bb4453, #21745).
func mapMistralFinishReason(reason string) types.FinishReason {
	// TS mapMistralFinishReason: only stop/length/model_length/tool_calls/error
	// are recognised; content_filter and function_call map to "other".
	switch reason {
	case "stop":
		return types.FinishReasonStop
	case "length", "model_length":
		return types.FinishReasonLength
	case "tool_calls":
		return types.FinishReasonToolCalls
	case "error":
		return types.FinishReasonError
	default:
		return types.FinishReasonOther
	}
}

type mistralResponse struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created *float64 `json:"created"`
	Model   string   `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role string `json:"role"`
			// Content is either a plain string or an array of content parts
			// (type "text"/"thinking") for thinking-enabled models; see
			// parseMistralMessageContent.
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
}

// mistralContentPart is one element of a Mistral message content array, used
// by thinking-enabled models. Only the fields needed to extract visible text
// and reasoning are modeled here.
type mistralContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Thinking []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"thinking"`
}

// parseMistralMessageContent parses a Mistral chat message's "content" field,
// which is either a plain string or an array of content parts (text/thinking).
// Like TS doGenerate it returns the content parts in wire order: each
// non-empty "thinking" part (the "text" chunks of its thinking array, joined)
// becomes a reasoning part and each non-empty "text" part a text part. text is
// the concatenation of the text parts.
func parseMistralMessageContent(raw json.RawMessage) (text string, parts []types.ContentPart) {
	if len(raw) == 0 {
		return "", nil
	}
	switch raw[0] {
	case '"':
		_ = json.Unmarshal(raw, &text)
		if text != "" {
			parts = append(parts, types.TextContent{Text: text})
		}
		return text, parts
	case '[':
		var wire []mistralContentPart
		if err := jsonexact.Unmarshal(raw, &wire); err != nil {
			return "", nil
		}
		var textBuilder strings.Builder
		for _, part := range wire {
			switch part.Type {
			case "text":
				if part.Text != "" {
					textBuilder.WriteString(part.Text)
					parts = append(parts, types.TextContent{Text: part.Text})
				}
			case "thinking":
				var thinkingText strings.Builder
				for _, t := range part.Thinking {
					if t.Type == "text" {
						thinkingText.WriteString(t.Text)
					}
				}
				if thinkingText.Len() > 0 {
					parts = append(parts, types.ReasoningContent{Text: thinkingText.String()})
				}
			}
		}
		return textBuilder.String(), parts
	default:
		return "", nil
	}
}

// mistralUsage represents Mistral usage information
// mistralUsage mirrors the declared fields of TS mistralUsageSchema
// (convert-mistral-usage.ts) exactly. Mistral returns more fields than
// declared here (service_tier, request_count, prompt_audio_seconds, ...);
// convertMistralUsage separately decodes the same bytes into a generic map
// for Usage.Raw so nothing is dropped.
type mistralUsage struct {
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	TotalTokens      int  `json:"total_tokens"`
	NumCachedTokens  *int `json:"num_cached_tokens,omitempty"`

	PromptTokensDetails *struct {
		CachedTokens *int `json:"cached_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`

	// Legacy Mistral spelling kept for API compatibility.
	PromptTokenDetails *struct {
		CachedTokens *int `json:"cached_tokens,omitempty"`
	} `json:"prompt_token_details,omitempty"`
}

// mistralStream implements provider.TextStream for Mistral AI SSE responses.
// It handles delta.content as either a plain string or an array of content
// parts (type "text" or "thinking") for thinking-enabled models.
type mistralStream struct {
	reader            io.ReadCloser
	parser            *streaming.SSEParser
	err               error
	toolCallTracker   *streaming.StreamingToolCallTracker
	flushQueue        []*provider.StreamChunk
	isActiveReasoning bool
	// reasoningID is the open reasoning block's id: TS activeReasoningId =
	// generateId() for every new block.
	reasoningID             string
	generateID              func() string
	isActiveText            bool // TS activeText: the text block "0" is open
	includeRawChunks        bool
	responseHeaders         map[string]string
	responseMetadataEmitted bool
	// The finish part is emitted when the stream ends (TS flush()), so usage
	// arriving on any chunk is merged into it.
	finishRaw    string
	finishSeen   bool
	finishQueued bool
	// finishErrored mirrors TS finishReason={unified:"error"} after a parse
	// error chunk (TS #23814); a later finish_reason overrides it.
	finishErrored bool
	pendingUsage  json.RawMessage
	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *mistralStream) RequestBody() interface{} { return s.requestBody }

func newMistralStream(reader io.ReadCloser, includeRawChunks ...bool) *mistralStream {
	emitRaw := len(includeRawChunks) > 0 && includeRawChunks[0]
	return &mistralStream{
		reader:           reader,
		parser:           streaming.NewSSEParser(reader),
		toolCallTracker:  streaming.NewStreamingToolCallTracker(),
		includeRawChunks: emitRaw,
	}
}

func (s *mistralStream) Close() error { return s.reader.Close() }
func (s *mistralStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

func (s *mistralStream) Next() (*provider.StreamChunk, error) {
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
			if err == io.EOF && s.queueFinishAtEnd() {
				continue
			}
			s.err = err
			return nil, err
		}
		if streaming.IsStreamDone(event) {
			// TS parseJsonEventStream drops the [DONE] frame and keeps reading;
			// the end-of-body branch above does the end work.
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

		// Parse using a struct where content is json.RawMessage to handle
		// both plain-string and content-array formats.
		var chunkData struct {
			ID      string          `json:"id"`
			Model   string          `json:"model"`
			Created *float64        `json:"created"`
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   json.RawMessage `json:"content"`
					ToolCalls []struct {
						// Index is nullish in TS's mistralChatChunkSchema
						// (index: z.number().nullish()); a *int (rather than a
						// bare int defaulting to 0) preserves "omitted" as
						// distinct from index 0 for the tracker's lookup order.
						Index    *int   `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      streaming.WireName `json:"name"`
							Arguments *string            `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		// TS mistralChatChunkSchema has no error member: a frame without
		// `choices` (for example an {"error": ...} envelope) or with a mistyped
		// member is a parse failure carrying a typed error.
		msg, perr := providerutils.CheckChatChunk(event.Data, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindMistral})
		if perr == nil {
			if derr := providerutils.UnmarshalChunk([]byte(event.Data), &chunkData); derr != nil {
				msg, perr = providerutils.ChunkParseFailure(event.Data, derr)
			}
		}
		if perr != nil {
			s.finishSeen = false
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
		if len(chunkData.Usage) > 0 && string(chunkData.Usage) != "null" {
			s.pendingUsage = chunkData.Usage
		}
		// TS emits response-metadata on the first valid chunk, even when it has
		// no id, model or created.
		if !s.responseMetadataEmitted {
			s.responseMetadataEmitted = true
			meta := &provider.ResponseMetadata{
				ID:      chunkData.ID,
				ModelID: chunkData.Model,
				Headers: s.responseHeaders,
			}
			meta.Timestamp = mistralCreatedTimestamp(chunkData.Created)
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type:             provider.ChunkTypeResponseMetadata,
				ResponseMetadata: meta,
			})
		}

		if len(chunkData.Choices) == 0 {
			// TS reads value.choices[0].delta without a guard: an empty choices
			// array passes mistralChatChunkSchema and then throws a TypeError
			// that errors the whole stream (no error part, no finish part). The
			// parts this chunk already queued (raw, response-metadata) are
			// delivered first.
			s.err = errors.New("Cannot read properties of undefined (reading 'delta')") //nolint:staticcheck // ST1005: TypeError text from TS
			continue
		}
		choice := chunkData.Choices[0]

		// Parse delta content: try plain string first, then array of parts.
		contentRaw := choice.Delta.Content
		if len(contentRaw) > 0 && contentRaw[0] == '[' {
			// Array of content parts — used in thinking mode.
			var parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"thinking"`
			}
			if err := jsonexact.Unmarshal(contentRaw, &parts); err == nil {
				// Mirrors TS mistral-chat-language-model.ts: every thinking
				// part in the delta is emitted as reasoning first, then all
				// text parts are joined into one text delta (ending any
				// active reasoning), and the delta's tool calls and finish
				// reason are still processed below.
				for _, part := range parts {
					if part.Type != "thinking" {
						continue
					}
					var thinkingText strings.Builder
					for _, t := range part.Thinking {
						thinkingText.WriteString(t.Text)
					}
					if thinkingText.Len() == 0 {
						continue
					}
					if !s.isActiveReasoning {
						// TS ends an open text block before reasoning starts.
						s.endText()
						s.isActiveReasoning = true
						s.reasoningID = s.newReasoningID()
						s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: s.reasoningID})
					}
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
						Type:      provider.ChunkTypeReasoning,
						Reasoning: thinkingText.String(),
						ID:        s.reasoningID,
					})
				}
				var text strings.Builder
				for _, part := range parts {
					if part.Type == "text" {
						text.WriteString(part.Text)
					}
				}
				if text.Len() > 0 {
					s.queueText(text.String())
				}
			}
		} else if len(contentRaw) > 0 && contentRaw[0] == '"' {
			// Plain string content.
			var text string
			if err := json.Unmarshal(contentRaw, &text); err == nil && text != "" {
				s.queueText(text)
			}
		}

		// Tool call deltas — tracked via the shared StreamingToolCallTracker
		// (TS mistral-chat-language-model.ts uses the same tracker), which emits
		// tool-input-start/delta chunks as arguments arrive and only finalizes
		// into a tool-call chunk on Flush (never mid-stream, matching Mistral's
		// finish-time-only semantics).
		if len(choice.Delta.ToolCalls) > 0 {
			for _, tc := range choice.Delta.ToolCalls {
				for _, chunk := range s.toolCallTracker.TrackWirePtr(tc.Index, tc.ID, tc.Function.Name, tc.Function.Arguments) {
					c := chunk
					s.flushQueue = append(s.flushQueue, &c)
				}
				if s.toolCallTracker.Failed() {
					// TS processDelta threw: the stream ends with the error
					// (no later part, tool call or finish).
					s.err = io.EOF
					break
				}
			}
		}

		// finish_reason is only recorded; tool calls are finalized and the
		// finish part is emitted when the stream ends (TS flush()).
		if choice.FinishReason != "" {
			s.finishSeen = true
			s.finishErrored = false
			s.finishRaw = choice.FinishReason
		}

		continue

	}
}

// queueText queues a text delta in the text block "0": TS ends an open
// reasoning block and starts the text block when no text block is open.
func (s *mistralStream) queueText(text string) {
	if !s.isActiveText {
		if s.isActiveReasoning {
			s.isActiveReasoning = false
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: s.reasoningID})
		}
		s.isActiveText = true
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "0"})
	}
	s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeText, Text: text, ID: "0"})
}

// endText closes the open text block "0" (TS text-end).
func (s *mistralStream) endText() {
	if s.isActiveText {
		s.isActiveText = false
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "0"})
	}
}

// newReasoningID is TS generateId() for a new reasoning block.
func (s *mistralStream) newReasoningID() string {
	if s.generateID != nil {
		return s.generateID()
	}
	return streaming.GenerateID()
}

func (s *mistralStream) closeReasoningAndTools() {
	if s.isActiveReasoning {
		s.isActiveReasoning = false
		s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: s.reasoningID})
	}
	s.endText()
	for _, chunk := range s.toolCallTracker.Flush() {
		c := chunk
		s.flushQueue = append(s.flushQueue, &c)
	}
}

// queueFinishAtEnd queues the terminal finish part (TS flush(): reason
// "interrupted" when none arrived, usage from the last chunk that carried it).
func (s *mistralStream) queueFinishAtEnd() bool {
	if s.finishQueued {
		return false
	}
	s.finishQueued = true
	s.closeReasoningAndTools()
	finish := &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonInterrupted}
	if s.finishSeen {
		finish.FinishReason = mapMistralFinishReason(s.finishRaw)
		finish.RawFinishReason = s.finishRaw
	} else if s.finishErrored {
		finish.FinishReason = types.FinishReasonError
	}
	if len(s.pendingUsage) > 0 {
		u := convertMistralUsage(s.pendingUsage)
		finish.Usage = &u
	}
	s.flushQueue = append(s.flushQueue, finish)
	return true
}

// injectMistralJSONInstruction mirrors injectJsonInstructionIntoMessages
// (provider-utils): the JSON-mode instruction -- with the supplied schema
// serialized into it when non-nil (TS commit 5fa97cd0af, #21744), or a
// generic "answer with JSON" instruction otherwise -- is merged into the
// leading system message (or a new one).
//
// TS always merges into a single system message because its
// LanguageModelV4Message system role only ever carries string content. Go's
// unified Message allows a system message with multiple content parts (e.g.
// several TextContent parts), which ToOpenAIMessages then serializes as a
// []map[string]interface{} content array rather than a string. That case
// must still be merged into the existing leading system message -- by
// appending a text part -- rather than falling through to prepending a
// second system message.
func injectMistralJSONInstruction(body map[string]interface{}, schema interface{}) {
	messages, _ := body["messages"].([]map[string]interface{})
	if len(messages) > 0 && messages[0]["role"] == "system" {
		switch content := messages[0]["content"].(type) {
		case string:
			messages[0]["content"] = providerutils.InjectJSONInstructionSchema(content, schema, providerutils.InjectJSONInstructionOptions{})
			return
		case []map[string]interface{}:
			instruction := providerutils.InjectJSONInstructionSchema("", schema, providerutils.InjectJSONInstructionOptions{})
			messages[0]["content"] = append(content, map[string]interface{}{"type": "text", "text": instruction})
			return
		case nil:
			messages[0]["content"] = providerutils.InjectJSONInstructionSchema("", schema, providerutils.InjectJSONInstructionOptions{})
			return
		}
	}
	instruction := providerutils.InjectJSONInstructionSchema("", schema, providerutils.InjectJSONInstructionOptions{})
	body["messages"] = append([]map[string]interface{}{{"role": "system", "content": instruction}}, messages...)
}

// mistralOptionNumber reads a numeric provider option given as any Go numeric
// type (or json.Number), not only the float64 encoding/json produces: every
// value the z.number() validation accepts.
func mistralOptionNumber(v interface{}) (float64, bool) {
	if n, ok := v.(json.Number); ok {
		f, err := n.Float64()
		return f, err == nil
	}
	if v == nil {
		return 0, false
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}

// mistralCreatedTimestamp converts a response's `created` (unix seconds) as TS
// createLanguageModelResponseMetadata does: a present value, 0 included, is
// new Date(created * 1000) (milliseconds truncated); an absent or null one is
// no timestamp. A value outside the JS Date range is an Invalid Date in TS:
// no timestamp.
func mistralCreatedTimestamp(created *float64) time.Time {
	if created == nil {
		return time.Time{}
	}
	// A value outside the JS Date range (TS TimeClip, |t| > 8.64e15 ms) is
	// an Invalid Date in TS: no timestamp.
	ms := *created * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}

// mistralFunctionToolChoice is the native specific tool choice, in TS key
// order: { type: 'function', function: { name } }.
type mistralFunctionToolChoice struct {
	Type     string              `json:"type"`
	Function mistralFunctionName `json:"function"`
}

type mistralFunctionName struct {
	Name string `json:"name"`
}

package together

import (
	"context"
	"io"
	"net/http"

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

// LanguageModel implements the provider.LanguageModel interface for Together AI
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Together AI language model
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
	return "togetherai.chat"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	return true
}

// SupportsStructuredOutput returns whether the model supports json_schema
// structured outputs (TS supportsStructuredOutputs for Together AI).
func (m *LanguageModel) SupportsStructuredOutput() bool {
	return SupportsStructuredOutputs(m.modelID)
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	return false
}

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("togetherai", opts.ProviderOptions["togetherai"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("together", opts.ProviderOptions["together"]); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.PrepareRequest(ctx, opts)
	if err != nil {
		return nil, err
	}
	var response togetherResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/v1/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindOpenAICompatible),
	}, &streaming.OpenAICompatChatDecoder{Target: &response})
	if err != nil {
		return nil, m.handleError(err)
	}
	result, err := m.convertGenerateResponse(response, resp.Body, providerutils.ExtractHeaders(resp.Headers))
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
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "togetherai"); err != nil {
		return nil, nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "togetherai"); err != nil {
		return nil, nil, err
	}
	// TS openai-compatible prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	reqBody, warnings := m.buildRequestBodyWithWarnings(opts, false)
	return reqBody, warnings, nil
}

// ConvertResponse converts a Chat Completions response body (JSON) into a
// generate result, without a network call (TS
// OpenAICompatibleChatLanguageModel.convertResponse, c9c6402cbd): content,
// finish reason, usage, provider metadata and the response id, model id and
// timestamp. The result has no warnings, request, response headers or
// response body. The provider metadata key is "togetherai" (its raw and
// camelCase provider options names are the same, so providerOptions does not
// change it). A body that fails the response schema returns a
// *providererrors.ValidationError, one without choices an
// InvalidResponseDataError.
func (m *LanguageModel) ConvertResponse(ctx context.Context, body []byte, providerOptions map[string]interface{}) (*types.GenerateResult, error) {
	if err := streaming.ValidateChatResponseBody(body, providerutils.ResponseKindOpenAICompatible); err != nil {
		return nil, err
	}
	var response togetherResponse
	if err := streaming.DecodeChatResponseBody(body, &response); err != nil {
		_, typed := providerutils.ChunkParseFailure(string(body), err)
		return nil, typed
	}
	result, err := m.convertGenerateResponse(response, body, nil)
	if err != nil {
		return nil, err
	}
	result.RawResponse = nil
	result.Warnings = []types.Warning{}
	return result, nil
}

// convertGenerateResponse is the response conversion DoGenerate and
// ConvertResponse share (TS convertGenerateResponse).
func (m *LanguageModel) convertGenerateResponse(response togetherResponse, body []byte, headers map[string]string) (*types.GenerateResult, error) {
	result := m.convertResponse(response)
	if err := streaming.ApplyOpenAICompatibleChatResponse(result, body, headers, "togetherai"); err != nil {
		return nil, err
	}
	providerutils.ApplyWireUsageRaw(result, body)
	return result, nil
}

// DoStream performs streaming text generation
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if opts != nil {
		if err := providerutils.CheckOptionCycle("togetherai", opts.ProviderOptions["togetherai"]); err != nil {
			return nil, err
		}
		if err := providerutils.CheckOptionCycle("together", opts.ProviderOptions["together"]); err != nil {
			return nil, err
		}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "togetherai"); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "togetherai"); err != nil {
		return nil, err
	}
	// TS openai-compatible prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	reqBody, warnings := m.buildRequestBodyWithWarnings(opts, true)
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/v1/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newTogetherStream(httpResp.Body)
	inner.SetRequestBody(reqBody)
	inner.IncludeRawChunks = opts.IncludeRawChunks
	inner.HTTPResponseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) map[string]interface{} {
	body, _ := m.buildRequestBodyWithWarnings(opts, stream)
	return body
}

func (m *LanguageModel) buildRequestBodyWithWarnings(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning) {
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
		// Without stream_options.include_usage, streaming responses report no
		// token usage at all.
		body["stream_options"] = map[string]interface{}{"include_usage": true}
	}
	// AllowVideo: true -- Together wraps @ai-sdk/openai-compatible's
	// OpenAICompatibleChatLanguageModel in TS, which supports video_url
	// content parts (7dd9ec320c).
	toOpenAIMessagesOpts := prompt.ToOpenAIMessagesOptions{AllowVideo: true, Provider: "togetherai", ThoughtSignatureKey: "togetherai", ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible, StringifyBigIntAndCycles: true}
	var messageWarnings []types.Warning
	if opts.Prompt.IsMessages() {
		// A conversion error was already returned by ValidateOpenAIFileParts.
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(opts.Prompt.Messages, toOpenAIMessagesOpts)
	} else if opts.Prompt.IsSimple() {
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(prompt.SimpleTextToMessages(opts.Prompt.Text), toOpenAIMessagesOpts)
	}
	if opts.Prompt.System != "" {
		// A System-only prompt has no messages yet (TS sends [{role: system}]).
		messages, _ := body["messages"].([]map[string]interface{})
		systemMsg := map[string]interface{}{
			"role":    "system",
			"content": opts.Prompt.System,
		}
		body["messages"] = append([]map[string]interface{}{systemMsg}, messages...)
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
	var toolWarnings []types.Warning
	if len(opts.Tools) > 0 {
		functionTools, dropped := tool.DropProviderDefinedTools(opts.Tools, nil)
		toolWarnings = dropped
		body["tools"] = tool.ToOpenAIFormat(functionTools)
		if opts.ToolChoice.Type != "" {
			body["tool_choice"] = tool.ConvertToolChoiceToOpenAI(opts.ToolChoice)
		}
	}
	compatibleOptions, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("together", opts.ProviderOptions)
	warnings = append(warnings, providerutils.ApplyOpenAICompatibleCallSettings(body, opts.FrequencyPenalty, opts.PresencePenalty, opts.Seed, opts.TopK, "togetherai", opts.ProviderOptions)...)
	mergeTogetherAIProviderOptions(compatibleOptions, opts.ProviderOptions)
	// Response format (TS openai-compatible chat model with
	// supportsStructuredOutputs = getModelStructuredOutputSupport(modelId)):
	// only structured-output models get json_schema; others fall back to
	// json_object with a warning when a schema was supplied.
	responseFormat, formatWarnings := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs:         SupportsStructuredOutputs(m.modelID),
		StrictJSONSchema:          togetherStrictJSONSchema(opts.ProviderOptions, compatibleOptions),
		WarnWhenSchemaUnsupported: true,
	})
	if responseFormat != nil {
		body["response_format"] = responseFormat
	}
	warnings = append(warnings, formatWarnings...)
	// TS: reasoning_effort = compatibleOptions.reasoningEffort ??
	// (isCustomReasoning(reasoning) ? reasoning : undefined), the raw level.
	if opts.Reasoning != nil && *opts.Reasoning != types.ReasoningDefault {
		body["reasoning_effort"] = string(*opts.Reasoning)
	}
	providerutils.ApplyOpenAICompatibleCommonRequestOptions(body, compatibleOptions)
	return body, append(append(messageWarnings, warnings...), toolWarnings...)
}

func (m *LanguageModel) convertResponse(response togetherResponse) *types.GenerateResult {
	if len(response.Choices) == 0 {
		return &types.GenerateResult{
			Text:         "",
			FinishReason: types.FinishReasonOther,
		}
	}
	choice := response.Choices[0]
	result := &types.GenerateResult{
		Text:            choice.Message.Content,
		FinishReason:    providerutils.MapOpenAIFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertTogetherUsagePtr(response.Usage),
		RawResponse:     response,
	}
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			if tc.Function.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args) //nolint:errcheck
			}
			// TS openai-compatible chat: `toolCall.id || generateId()`.
			id := tc.ID
			if id == "" {
				id = streaming.GenerateID()
			}
			result.ToolCalls[i] = types.ToolCall{
				ID:        id,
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
	if pe, ok := providerutils.OpenAICompatibleAPIError("together", err); ok {
		return pe // TS openaiFailedResponseHandler / defaultOpenAICompatibleErrorStructure
	}
	// TS handleFetchError: a failure without an HTTP response (abort, deadline, the "Cannot connect to API" error) is returned unchanged
	return err
}

// convertTogetherUsage converts Together AI usage to detailed Usage struct
// Implements v6.0 detailed token tracking (OpenAI-compatible format)
// convertTogetherUsagePtr is TS convert usage of a possibly missing wire usage: an
// absent or null usage object yields the null usage (unknown token counts),
// not zero tokens.
func convertTogetherUsagePtr(usage *togetherUsage) types.Usage {
	if usage == nil {
		return types.Usage{}
	}
	return convertTogetherUsage(*usage)
}

func convertTogetherUsage(usage togetherUsage) types.Usage {
	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	totalTokens := promptTokens + completionTokens // TS core: input total + output total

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

	// Store raw usage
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

	return result
}

type togetherResponse struct {
	ID      string  `json:"id"`
	Object  string  `json:"object"`
	Created float64 `json:"created"` // TS z.number()
	Model   string  `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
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
	Usage *togetherUsage `json:"usage"`
}

// togetherUsage represents Together AI usage information with detailed token tracking
type togetherUsage struct {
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
}

type togetherStream struct {
	*streaming.OpenAICompatStream
}

func newTogetherStream(reader io.ReadCloser) *togetherStream {
	s := &togetherStream{
		OpenAICompatStream: streaming.NewOpenAICompatStream(reader, providerutils.MapOpenAIFinishReason),
	}
	s.MetadataKey = "togetherai"
	return s
}

// SupportsStructuredOutputs reports whether a Together AI chat model supports
// json_schema structured outputs. Mirrors getModelStructuredOutputSupport in
// packages/togetherai/src/togetherai-provider.ts.
func SupportsStructuredOutputs(modelID string) bool {
	return jsonSchemaModelIDs[modelID]
}

// jsonSchemaModelIDs are the chat models verified to honor
// response_format json_schema (TS jsonSchemaModelIds in
// togetherai-model-catalog.ts, 146396263d). Every other model ID gets
// json_object and the schema is dropped.
var jsonSchemaModelIDs = map[string]bool{
	"deepseek-ai/DeepSeek-V4-Flash-0731":   true,
	"deepseek-ai/DeepSeek-V4.1-Flash":      true,
	"deepseek-ai/DeepSeek-V4.1-Flash-1017": true,
	"openai/gpt-oss-120b":                  true,
	"zai-org/GLM-5.2":                      true,
	"zai-org/GLM-5.3-Flash":                true,
	"moonshotai/Kimi-K3":                   true,
	"MiniMaxAI/MiniMax-M3.1-Flash":         true,
}

// togetherStrictJSONSchema reads strictJsonSchema (default true) from the
// "together" options and the TS provider options key "togetherai".
func togetherStrictJSONSchema(_, compatibleOptions map[string]interface{}) bool {
	// mergeTogetherAIProviderOptions has already folded providerOptions.togetherai
	// (the TS provider options key) into compatibleOptions by the time this runs.
	return providerutils.BoolOption(compatibleOptions, "strictJsonSchema", true)
}

// mergeTogetherAIProviderOptions merges providerOptions.togetherai into an
// already-resolved compatibleOptions map (in place), giving it precedence.
// TS's provider config name is "togetherai.chat"
// (togetherai-provider.ts:150), so its OpenAICompatibleChatLanguageModel's
// providerOptionsName (config.provider.split('.')[0]) is "togetherai" — not
// "together", which is this Go SDK's own package/provider-name convention.
// ResolveOpenAICompatibleProviderOptions only ever resolves the literal name
// passed to it (plus its camelCase form, which is a no-op here), so a caller
// following TS docs/examples and writing providerOptions.togetherai.* would
// otherwise be silently ignored.
func mergeTogetherAIProviderOptions(compatibleOptions, providerOptions map[string]interface{}) {
	togetherAI, ok := providerutils.NormalizeProviderOptionsObject(providerOptions["togetherai"])
	if !ok {
		return
	}
	for k, v := range togetherAI {
		compatibleOptions[k] = v
	}
}

package gmicloud

import (
	"context"
	"io"
	stdhttp "net/http"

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

// LanguageModel implements the provider.LanguageModel interface for GMI
// Cloud chat completions. GMI Cloud is fully OpenAI-compatible (TS builds on
// @ai-sdk/openai-compatible with no behavior overrides besides the error
// structure), so this mirrors the fireworks/together Go providers: its own
// request/response handling plus the shared OpenAICompatStream base for
// streaming (accumulate + flush tool calls, no per-delta emission).
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new GMI Cloud language model.
func NewLanguageModel(provider *Provider, modelID string) *LanguageModel {
	return &LanguageModel{provider: provider, modelID: modelID}
}

// SpecificationVersion returns the specification version.
func (m *LanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns the provider name.
func (m *LanguageModel) Provider() string { return "gmicloud.chat" }

// ModelID returns the model ID.
func (m *LanguageModel) ModelID() string { return m.modelID }

// SupportsTools returns whether the model supports tool calling.
func (m *LanguageModel) SupportsTools() bool { return true }

// SupportsStructuredOutput returns whether the model supports json_schema
// structured outputs. GMI Cloud's OpenAICompatibleChatLanguageModel
// configuration does not set supportsStructuredOutputs, so it defaults to
// false (JSON mode always falls back to {"type":"json_object"}).
func (m *LanguageModel) SupportsStructuredOutput() bool { return false }

// SupportsImageInput returns whether the model accepts image inputs.
func (m *LanguageModel) SupportsImageInput() bool { return false }

// DoGenerate performs non-streaming text generation.
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	reqBody, warnings, err := m.PrepareRequest(ctx, opts)
	if err != nil {
		return nil, err
	}
	var response gmicloudResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           stdhttp.MethodPost,
		Path:             "/chat/completions",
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
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "gmicloud"); err != nil {
		return nil, nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "gmicloud"); err != nil {
		return nil, nil, err
	}
	// TS openai-compatible prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	reqBody, warnings := m.buildRequestBody(opts, false)
	return reqBody, warnings, nil
}

// ConvertResponse converts a Chat Completions response body (JSON) into a
// generate result, without a network call (TS
// OpenAICompatibleChatLanguageModel.convertResponse, c9c6402cbd): content,
// finish reason, usage, provider metadata and the response id, model id and
// timestamp. The result has no warnings, request, response headers or
// response body. The provider metadata key is "gmicloud" (its raw and
// camelCase provider options names are the same, so providerOptions does not
// change it). A body that fails the response schema returns a
// *providererrors.ValidationError, one without choices an
// InvalidResponseDataError.
func (m *LanguageModel) ConvertResponse(ctx context.Context, body []byte, providerOptions map[string]interface{}) (*types.GenerateResult, error) {
	if err := streaming.ValidateChatResponseBody(body, providerutils.ResponseKindOpenAICompatible); err != nil {
		return nil, err
	}
	var response gmicloudResponse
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
func (m *LanguageModel) convertGenerateResponse(response gmicloudResponse, body []byte, headers map[string]string) (*types.GenerateResult, error) {
	result := m.convertResponse(response)
	if err := streaming.ApplyOpenAICompatibleChatResponse(result, body, headers, "gmicloud"); err != nil {
		return nil, err
	}
	providerutils.ApplyWireUsageRaw(result, body)
	return result, nil
}

// DoStream performs streaming text generation.
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchemaWithBigIntAndCycles(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := providerutils.ValidateOpenAICompatibleChatOptions(opts.ProviderOptions, "gmicloud"); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsOpenAICompatible, "gmicloud"); err != nil {
		return nil, err
	}
	// TS openai-compatible prepareTools throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	reqBody, warnings := m.buildRequestBody(opts, true)
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  stdhttp.MethodPost,
		Path:    "/chat/completions",
		Body:    reqBody,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, m.handleError(err)
	}
	inner := newGmicloudStream(httpResp.Body)
	inner.SetRequestBody(reqBody)
	inner.IncludeRawChunks = opts.IncludeRawChunks
	inner.HTTPResponseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	return streaming.NewWarningsStream(inner, warnings), nil
}

func isCustomReasoning(r *types.ReasoningLevel) bool {
	return r != nil && *r != types.ReasoningDefault
}

func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, stream bool) (map[string]interface{}, []types.Warning) {
	body := map[string]interface{}{
		"model": m.modelID,
	}
	if stream {
		body["stream"] = true
		// TS createGmicloud sets includeUsage: true.
		body["stream_options"] = map[string]interface{}{"include_usage": true}
	}
	// AllowVideo: true -- gmicloud wraps @ai-sdk/openai-compatible's
	// OpenAICompatibleChatLanguageModel in TS, which supports video_url
	// content parts (7dd9ec320c).
	toOpenAIMessagesOpts := prompt.ToOpenAIMessagesOptions{AllowVideo: true, Provider: "gmicloud", ThoughtSignatureKey: "gmicloud", ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible, StringifyBigIntAndCycles: true}
	var messageWarnings []types.Warning
	if opts.Prompt.IsMessages() {
		// A conversion error was already returned by ValidateOpenAIFileParts.
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(opts.Prompt.Messages, toOpenAIMessagesOpts)
	} else if opts.Prompt.IsSimple() {
		body["messages"], messageWarnings, _ = prompt.ToOpenAIMessagesWithWarnings(prompt.SimpleTextToMessages(opts.Prompt.Text), toOpenAIMessagesOpts)
	}
	if opts.Prompt.System != "" {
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
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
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

	// GmicloudLanguageModelChatOptions is Record<string, never> in TS: GMI
	// Cloud has no provider-specific options of its own. Only the shared
	// OpenAI-compatible common options (user, reasoningEffort, textVerbosity,
	// strictJsonSchema) apply, resolved from providerOptions.gmicloud.
	compatibleOptions, warnings := providerutils.ResolveOpenAICompatibleProviderOptions("gmicloud", opts.ProviderOptions)
	warnings = append(warnings, providerutils.ApplyOpenAICompatibleCallSettings(body, nil, nil, nil, opts.TopK, "gmicloud", opts.ProviderOptions)...)

	responseFormat, formatWarnings := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs:         false,
		StrictJSONSchema:          providerutils.BoolOption(compatibleOptions, "strictJsonSchema", true),
		WarnWhenSchemaUnsupported: true,
	})
	if responseFormat != nil {
		body["response_format"] = responseFormat
	}
	warnings = append(warnings, formatWarnings...)

	// Map top-level Reasoning to reasoning_effort when the caller hasn't set
	// providerOptions.gmicloud.reasoningEffort explicitly (TS: reasoning_effort:
	// compatibleOptions.reasoningEffort ?? (isCustomReasoning(reasoning) ?
	// reasoning : undefined) — the raw reasoning string, unmapped).
	if isCustomReasoning(opts.Reasoning) {
		body["reasoning_effort"] = string(*opts.Reasoning)
	}
	providerutils.ApplyOpenAICompatibleCommonRequestOptions(body, compatibleOptions)

	return body, append(append(messageWarnings, warnings...), toolWarnings...)
}

// convertResponse maps the finish reason and usage. Everything else (text
// and thinking parts, reasoning, tool calls, response metadata) comes from
// streaming.ApplyOpenAICompatibleChatResponse (TS openai-compatible
// doGenerate).
func (m *LanguageModel) convertResponse(response gmicloudResponse) *types.GenerateResult {
	if len(response.Choices) == 0 {
		return &types.GenerateResult{FinishReason: types.FinishReasonOther}
	}
	choice := response.Choices[0]
	return &types.GenerateResult{
		FinishReason:    providerutils.MapOpenAIFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertGmicloudUsagePtr(response.Usage),
	}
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
	if parsed := parseGmicloudProviderError(err); parsed != nil {
		return parsed
	}
	// Not an HTTP response: TS postJsonToApi lets a transport failure
	// propagate unchanged.
	return err
}

// convertGmicloudUsagePtr is TS convertOpenAICompatibleChatUsage of a possibly
// missing wire usage: an absent or null usage object is the null usage
// (unknown token counts), not zero tokens.
func convertGmicloudUsagePtr(usage *gmicloudUsage) types.Usage {
	if usage == nil {
		return types.Usage{}
	}
	return convertGmicloudUsage(*usage)
}

func convertGmicloudUsage(usage gmicloudUsage) types.Usage {
	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	totalTokens := promptTokens + completionTokens // TS core: input total + output total
	result := types.Usage{
		InputTokens:  &promptTokens,
		OutputTokens: &completionTokens,
		TotalTokens:  &totalTokens,
	}
	var read, write *int
	if usage.PromptTokensDetails != nil {
		read = usage.PromptTokensDetails.CachedTokens
		write = usage.PromptTokensDetails.CacheWriteTokens
	}

	result.InputDetails = providerutils.OpenAIChatInputTokenDetails(promptTokens, read, write)
	var reasoningTokens int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		reasoningTokens = int64(*usage.CompletionTokensDetails.ReasoningTokens)
	}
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
	result.Raw = map[string]interface{}{
		"prompt_tokens":     usage.PromptTokens,
		"completion_tokens": usage.CompletionTokens,
		"total_tokens":      usage.TotalTokens,
	}
	return result
}

type gmicloudResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *gmicloudUsage `json:"usage"`
}

type gmicloudUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens     *int `json:"cached_tokens,omitempty"`
		CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int `json:"reasoning_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
}

type gmicloudStream struct {
	*streaming.OpenAICompatStream
}

func newGmicloudStream(reader io.ReadCloser) *gmicloudStream {
	s := &gmicloudStream{
		OpenAICompatStream: streaming.NewOpenAICompatStream(reader, providerutils.MapOpenAIFinishReason),
	}
	s.MetadataKey = "gmicloud"
	s.ChunkErrorKind = providerutils.ChunkErrorGmicloud
	s.OnReasoningDelta = func(eventBytes []byte) (string, bool) {
		var chunk struct {
			Choices []struct {
				Delta struct {
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := jsonexact.Unmarshal(eventBytes, &chunk); err != nil || len(chunk.Choices) == 0 {
			return "", false
		}
		rc := chunk.Choices[0].Delta.ReasoningContent
		return rc, rc != ""
	}
	return s
}

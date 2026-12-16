package groq

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// LanguageModel implements the provider.LanguageModel interface for Groq
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new Groq language model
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
	return "groq.chat"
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

// DoGenerate performs non-streaming text generation
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	if err := providerutils.CheckResponseFormatSchema(opts); err != nil {
		return nil, err
	}
	opts = providerutils.WithoutTypedNilSchemas(opts)
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsGroq, ""); err != nil {
		return nil, err
	}
	if err := validateGroqToolChoice(opts); err != nil {
		return nil, err
	}
	reqBody, warnings := m.buildRequestBodyWithWarnings(opts, false)
	var response groqResponse
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/v1/chat/completions",
		Body:             reqBody,
		Headers:          opts.Headers,
		ValidateResponse: providerutils.ChatResponseValidator(m.Provider(), providerutils.ResponseKindGroq),
	}, &response)
	if err != nil {
		return nil, m.handleError(err)
	}
	result, err := m.convertResponse(response)
	if err != nil {
		return nil, err
	}
	providerutils.ApplyWireUsageRawSchema(result, resp.Body, providerutils.UsageRawSchema{
		Keys: []string{"prompt_tokens", "completion_tokens", "total_tokens"},
		Nested: map[string][]string{
			"prompt_tokens_details":     {"cached_tokens"},
			"completion_tokens_details": {"reasoning_tokens"},
		},
	})
	result.RawRequest = groqRequestBodyText(reqBody)
	applyJSONResponseToolResult(result, response, m.jsonResponseToolName(opts))
	result.Warnings = append(warnings, result.Warnings...)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	// TS response.body is the raw parsed JSON, not the schema-filtered value.
	if len(resp.Body) > 0 {
		result.RawResponse = providerutils.RawJSONBody(resp.Body)
	}
	responseMetadata := providerutils.BuildResponseMetadata(response.ID, response.Model, 0)
	responseMetadata.Timestamp = groqCreatedTimestamp(response.Created)
	responseMetadata.Headers = result.ResponseHeaders
	result.ResponseMetadata = responseMetadata
	return result, nil
}

// groqRequestBodyText is the request body as TS groq reports it: request.body
// is the JSON text of the body (JSON.stringify(args)), where the other
// providers report the object. The text is the JSON the request sent; a Go
// map has no key order, so the keys are not in TS construction order.
func groqRequestBodyText(body map[string]interface{}) interface{} {
	b, err := jsonstr.Marshal(body)
	if err != nil {
		return body
	}
	return string(b)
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
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if err := prompt.RejectProviderReferenceFiles(opts.Prompt.Messages); err != nil {
		return nil, err
	}
	if err := prompt.ValidateOpenAIFileParts(opts.Prompt.Messages, prompt.FilePartsGroq, ""); err != nil {
		return nil, err
	}
	if err := validateGroqToolChoice(opts); err != nil {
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
	inner := newGroqStream(httpResp.Body, opts.IncludeRawChunks)
	inner.requestBody = groqRequestBodyText(reqBody)
	inner.responseHeaders = providerutils.ExtractHeaders(httpResp.Header)
	var textStream provider.TextStream = inner
	if name := m.jsonResponseToolName(opts); name != "" {
		textStream = streaming.NewJSONResponseToolStream(textStream, name).WithExactArguments()
	}
	return streaming.NewWarningsStream(textStream, warnings), nil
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
	}
	// AssistantToolCallContentMode: Text -- Groq's own TS converter
	// (convert-to-groq-chat-messages.ts) always sets `content: text`
	// unconditionally, never null, even when tool calls are present and no
	// text was generated.
	toOpenAIMessagesOpts := prompt.ToOpenAIMessagesOptions{AssistantToolCallContentMode: prompt.AssistantToolCallContentText, ReasoningKey: "reasoning", FileParts: prompt.FilePartsGroq}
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
	// TS sends stopSequences as given: an empty list is kept.
	if opts.StopSequences != nil {
		body["stop"] = opts.StopSequences
	}
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}
	// TS sends frequency_penalty / presence_penalty and warns that topK is
	// unsupported.
	if opts.FrequencyPenalty != nil {
		body["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		body["presence_penalty"] = *opts.PresencePenalty
	}
	var topKWarnings []types.Warning
	if opts.TopK != nil {
		topKWarnings = append(topKWarnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}
	// Groq rejects JSON response formatting together with function tools, so
	// structured output is requested through a synthetic JSON response tool
	// (TS #21989).
	tools := opts.Tools
	toolChoice := opts.ToolChoice
	var jsonResponseTool *types.Tool
	if providerutils.NeedsJSONResponseTool(opts.ResponseFormat, opts.Tools) {
		t := providerutils.NewJSONResponseTool(opts.ResponseFormat, opts.Tools)
		jsonResponseTool = &t
		tools = append(append([]types.Tool(nil), opts.Tools...), t)
		toolChoice = providerutils.JSONResponseToolChoice(opts.ToolChoice, t.Name)
	}
	var toolPrepWarnings []types.Warning
	if len(tools) > 0 {
		groqTools, groqToolChoice, toolWarnings := prepareTools(m.modelID, tools, toolChoice)
		toolPrepWarnings = toolWarnings
		body["tools"] = groqTools
		if groqToolChoice != nil {
			body["tool_choice"] = groqToolChoice
		}
	}
	// TS reads providerOptions.groq only (groqLanguageModelChatOptions, a
	// z.object: camelCase keys, unknown keys stripped). The openai-compatible
	// namespaces, snake_case / kebab-case spellings and textVerbosity are not
	// Groq options. The schema check already ran in DoGenerate / DoStream;
	// here the object is only read (typed structs through their JSON form).
	groqOptions, _ := providerutils.ParseProviderOptions("groq", opts.ProviderOptions, providerutils.OptionSchema{})
	// The schema check accepts a named string / bool type (kind-based, like a
	// JSON string); read in JSON form so such a value reaches the wire too.
	groqOptions = providerutils.NormalizeOptionsJSON(groqOptions)
	warnings := topKWarnings
	// Response format (TS groq-chat-language-model.ts): structuredOutputs and
	// strictJsonSchema both default to true; a dropped schema is warned about.
	// TS reports that warning before the reasoning warnings, so it is computed
	// first.
	responseFormat, formatWarnings := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs:         providerutils.BoolOption(groqOptions, "structuredOutputs", true),
		StrictJSONSchema:          providerutils.BoolOption(groqOptions, "strictJsonSchema", true),
		WarnWhenSchemaUnsupported: true,
	})
	if jsonResponseTool == nil {
		warnings = append(warnings, formatWarnings...)
	}
	// Map top-level Reasoning to Groq reasoning_effort (TS 61a315e333). An
	// explicit providerOptions.groq.reasoningEffort always wins (applied below
	// where the options are written, after this).
	// none → "none" for qwen/qwen3.6-27b (the only model that accepts it);
	// GPT-OSS models always reason, so none rounds to their lowest effort;
	// other models do not reason, so none gets an "unsupported" warning.
	// Levels round to the nearest supported effort (low, medium, high).
	if _, hasExplicitReasoningEffort := providerutils.OpenAICompatibleStringOption(groqOptions, "reasoningEffort"); !hasExplicitReasoningEffort && providerutils.IsCustomReasoning(opts.Reasoning) {
		supportsNoneReasoning := m.modelID == "qwen/qwen3.6-27b"
		alwaysReasons := strings.HasPrefix(m.modelID, "openai/gpt-oss")
		if *opts.Reasoning == types.ReasoningNone && !supportsNoneReasoning && !alwaysReasons {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: "reasoning",
				Details: `reasoning "none" is not supported by this model.`,
			})
		} else {
			effortMap := map[types.ReasoningLevel]string{
				types.ReasoningLow:    "low",
				types.ReasoningMedium: "medium",
				types.ReasoningHigh:   "high",
			}
			if supportsNoneReasoning {
				effortMap[types.ReasoningNone] = "none"
			}
			if effort, ok := providerutils.MapReasoningToProviderEffort(opts.Reasoning, effortMap, nil, &warnings); ok {
				body["reasoning_effort"] = effort
			}
		}
	}
	if jsonResponseTool == nil && responseFormat != nil {
		body["response_format"] = responseFormat
	}
	if effort, ok := providerutils.OpenAICompatibleStringOption(groqOptions, "reasoningEffort"); ok {
		body["reasoning_effort"] = effort
	}
	if user, ok := providerutils.OpenAICompatibleStringOption(groqOptions, "user"); ok {
		body["user"] = user
	}
	// Groq performance service tier: on_demand/flex/auto/performance.
	if serviceTier, ok := providerutils.OpenAICompatibleStringOption(groqOptions, "serviceTier"); ok {
		body["service_tier"] = serviceTier
	}
	if parallelToolCalls, ok := providerutils.OpenAICompatibleBoolOption(groqOptions, "parallelToolCalls"); ok {
		body["parallel_tool_calls"] = parallelToolCalls
	}
	if jsonResponseTool != nil {
		body["parallel_tool_calls"] = false
	}
	if reasoningFormat, ok := providerutils.OpenAICompatibleStringOption(groqOptions, "reasoningFormat"); ok {
		body["reasoning_format"] = reasoningFormat
	}
	// TS: warnings: [...warnings, ...toolWarnings].
	return body, append(append(messageWarnings, warnings...), toolPrepWarnings...)
}

// jsonResponseToolName returns the name of the synthetic JSON response tool
// added for this request, or "" when none is needed.
func (m *LanguageModel) jsonResponseToolName(opts *provider.GenerateOptions) string {
	if !providerutils.NeedsJSONResponseTool(opts.ResponseFormat, opts.Tools) {
		return ""
	}
	return providerutils.NewJSONResponseTool(opts.ResponseFormat, opts.Tools).Name
}

// applyJSONResponseToolResult turns the JSON response tool call into the
// result text, drops conversational text, and reports "stop" when the model
// only called the response tool (TS #21989).
func applyJSONResponseToolResult(result *types.GenerateResult, response groqResponse, toolName string) {
	if toolName == "" {
		return
	}
	result.Text = ""
	// Prefer the wire argument string over a re-encoding of the parsed map so
	// the structured text keeps the model's exact output.
	rawByIndex := map[int]string{}
	if len(response.Choices) > 0 {
		for i, tc := range response.Choices[0].Message.ToolCalls {
			rawByIndex[i] = tc.Function.Arguments
		}
	}
	var remaining []types.ToolCall
	hasResponseText := false
	for i, call := range result.ToolCalls {
		if call.ToolName == toolName {
			// TS pushes `toolCall.function.arguments` as is, so an empty
			// argument string stays an empty text part.
			text := call.RawArguments
			if text == "" {
				text = rawByIndex[i]
			}
			result.Text += text
			result.Content = append(result.Content, types.TextContent{Text: text})
			hasResponseText = true
			continue
		}
		remaining = append(remaining, call)
	}
	result.ToolCalls = remaining
	if hasResponseText && len(remaining) == 0 && result.RawFinishReason == "tool_calls" {
		result.FinishReason = types.FinishReasonStop
	}
}

func (m *LanguageModel) convertResponse(response groqResponse) (*types.GenerateResult, error) {
	if len(response.Choices) == 0 {
		return nil, providererrors.NewInvalidResponseDataError(response, "Response did not contain any choices.")
	}
	choice := response.Choices[0]
	result := &types.GenerateResult{
		Text:            choice.Message.Content,
		FinishReason:    providerutils.MapOpenAIFinishReason(choice.FinishReason),
		RawFinishReason: choice.FinishReason,
		Usage:           convertGroqUsagePtr(response.Usage),
		RawResponse:     response,
	}
	if choice.Message.Reasoning != "" {
		result.Content = append(result.Content, types.ReasoningContent{Text: choice.Message.Reasoning})
	}
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			if tc.Function.Arguments != "" {
				_ = jsonexact.Unmarshal([]byte(tc.Function.Arguments), &args) //nolint:errcheck
			}
			id := tc.ID
			if id == "" {
				// e6087c9/f807e45: some Groq-compatible endpoints omit tool
				// call IDs on non-streaming responses; generate one rather
				// than sending an empty tool_call_id back on the next turn.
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
	return result, nil
}

// convertGroqUsagePtr is TS convert usage of a possibly missing wire usage: an
// absent or null usage object yields the null usage (unknown token counts),
// not zero tokens.
func convertGroqUsagePtr(usage *groqUsage) types.Usage {
	if usage == nil {
		return types.Usage{}
	}
	return convertGroqUsage(*usage)
}

func convertGroqUsage(usage groqUsage) types.Usage {
	promptTokens := int64(usage.PromptTokens)
	completionTokens := int64(usage.CompletionTokens)
	totalTokens := promptTokens + completionTokens // TS core: input total + output total
	result := types.Usage{
		InputTokens:  &promptTokens,
		OutputTokens: &completionTokens,
		TotalTokens:  &totalTokens,
	}

	// TS convertGroqUsage: cacheRead and reasoning stay undefined when the
	// wire omits them (a reported 0 stays 0), noCache subtracts only a
	// reported cache count, and text is the full completion count unless
	// reasoning tokens were reported.
	// TS groq usage schema reads only prompt_tokens_details.cached_tokens
	// (text / image token details are stripped).
	var cacheRead *int64
	if usage.PromptTokensDetails != nil && usage.PromptTokensDetails.CachedTokens != nil {
		v := int64(*usage.PromptTokensDetails.CachedTokens)
		cacheRead = &v
	}
	noCacheTokens := promptTokens
	if cacheRead != nil {
		noCacheTokens = promptTokens - *cacheRead
	}
	result.InputDetails = &types.InputTokenDetails{
		NoCacheTokens:    &noCacheTokens,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: nil,
	}

	var reasoning *int64
	if usage.CompletionTokensDetails != nil && usage.CompletionTokensDetails.ReasoningTokens != nil {
		v := int64(*usage.CompletionTokensDetails.ReasoningTokens)
		reasoning = &v
	}
	textOutputTokens := completionTokens
	if reasoning != nil {
		textOutputTokens = completionTokens - *reasoning
		if textOutputTokens < 0 {
			textOutputTokens = 0
		}
	}
	result.OutputDetails = &types.OutputTokenDetails{
		TextTokens:      &textOutputTokens,
		ReasoningTokens: reasoning,
	}

	// usage.raw is the parsed wire usage as the TS zod schema keeps it (unknown
	// keys stripped, absent keys absent, null kept as sent).
	if usage.rawWire != nil {
		result.Raw = filterGroqUsageRaw(usage.rawWire)
		return result
	}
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
	var statusErr *internalhttp.HTTPStatusError
	if errwalk.AsTarget(err, &statusErr) {
		perr, _ := groqHTTPError(statusErr, err)
		return perr
	}
	return providererrors.NewProviderError("groq", 0, "", err.Error(), err)
}

type groqResponse struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created *float64 `json:"created"`
	Model   string   `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			Reasoning string `json:"reasoning"` // reasoning mode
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
	Usage *groqUsage `json:"usage"`
}

type groqUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`

	// Detailed token breakdown (OpenAI-compatible)
	PromptTokensDetails *struct {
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

	// rawWire is the usage object exactly as sent; UnmarshalJSON keeps it so
	// usage.raw can follow the TS schema instead of re-encoding typed fields.
	rawWire map[string]interface{}
}

// UnmarshalJSON decodes the usage and keeps the wire object.
func (u *groqUsage) UnmarshalJSON(b []byte) error {
	type plain groqUsage
	var p plain
	// TS counts are z.number(): a fractional count truncates only in the
	// typed fields (UnmarshalChunk), so the raw object keeps it exact.
	if err := providerutils.UnmarshalChunk(b, &p); err != nil {
		return err
	}
	*u = groqUsage(p)
	var raw map[string]interface{}
	if jsonexact.Unmarshal(b, &raw) == nil && raw != nil {
		u.rawWire = raw
	}
	return nil
}

// filterGroqUsageRaw keeps the keys the TS groq usage schema declares (zod
// strips the rest): token counts, prompt_tokens_details.cached_tokens and
// completion_tokens_details.reasoning_tokens.
func filterGroqUsageRaw(raw map[string]interface{}) map[string]interface{} {
	pick := func(m map[string]interface{}, keys ...string) map[string]interface{} {
		out := map[string]interface{}{}
		for _, k := range keys {
			if v, ok := m[k]; ok {
				out[k] = v
			}
		}
		return out
	}
	out := pick(raw, "prompt_tokens", "completion_tokens", "total_tokens")
	for key, inner := range map[string]string{"prompt_tokens_details": "cached_tokens", "completion_tokens_details": "reasoning_tokens"} {
		v, ok := raw[key]
		if !ok {
			continue
		}
		if d, isMap := v.(map[string]interface{}); isMap {
			out[key] = pick(d, inner)
		} else {
			out[key] = v
		}
	}
	return out
}

type groqStreamChunk struct {
	ID      string          `json:"id"`
	Object  string          `json:"object"`
	Created *float64        `json:"created"`
	Model   string          `json:"model"`
	Error   json.RawMessage `json:"error,omitempty"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			Reasoning string `json:"reasoning"` // Groq uses "reasoning" field
			ToolCalls []struct {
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
	// XGroq carries Groq-specific metadata including streaming usage.
	// Groq does not use stream_options; usage arrives in this envelope instead.
	XGroq *struct {
		Usage *groqUsage `json:"usage,omitempty"`
	} `json:"x_groq,omitempty"`
}

type groqStream struct {
	reader            io.ReadCloser
	parser            *streaming.SSEParser
	err               error
	toolCallTracker   *streaming.StreamingToolCallTracker
	flushQueue        []*provider.StreamChunk
	isActiveReasoning bool
	isActiveText      bool       // TS isActiveText: a "txt-0" text block is open
	pendingUsage      *groqUsage // captured from x_groq.usage
	includeRawChunks  bool
	responseHeaders   map[string]string
	metadataEmitted   bool
	finishEmitted     bool   // a finish chunk has been queued
	finishErrored     bool   // TS finishReason={unified:"error"} after a parse/error chunk
	finishRaw         string // finish_reason seen on the wire; the finish chunk waits for stream end
	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *groqStream) RequestBody() interface{} { return s.requestBody }

func newGroqStream(reader io.ReadCloser, includeRawChunks ...bool) *groqStream {
	emitRaw := len(includeRawChunks) > 0 && includeRawChunks[0]
	return &groqStream{
		reader:           reader,
		parser:           streaming.NewSSEParser(reader),
		toolCallTracker:  newGroqToolCallTracker(),
		includeRawChunks: emitRaw,
	}
}

func (s *groqStream) Close() error { return s.reader.Close() }

// emitParsedChunk decides how a freshly built chunk should be delivered:
// returned immediately (chunk, true) if nothing is queued ahead of it, or
// appended behind the pending flushQueue (nil, false) for the caller's
// Next() loop to continue draining. This used to recurse by calling
// s.Next() directly in the queued case; see the comment on Next() for why
// that could grow the goroutine stack without bound.
func (s *groqStream) emitParsedChunk(chunk *provider.StreamChunk) (*provider.StreamChunk, bool) {
	if len(s.flushQueue) == 0 {
		return chunk, true
	}
	s.flushQueue = append(s.flushQueue, chunk)
	return nil, false
}

func (s *groqStream) Next() (*provider.StreamChunk, error) {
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
		var chunkData groqStreamChunk
		// TS groqChatChunkSchema: invalid JSON or a schema mismatch is an error part
		// carrying a typed error; the error envelope is routed below.
		msg, perr := providerutils.CheckChatChunk(event.Data, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindGroq})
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
		// TS z.union tries the data member first; its z.object strips an
		// `error` key, so a frame that is also a valid chunk is data.
		if len(chunkData.Error) > 0 && groqChunkMatchesDataMember(event.Data) {
			chunkData.Error = nil
		}
		if len(chunkData.Error) > 0 {
			s.finishErrored = true
			chunk, ok := s.emitParsedChunk(&provider.StreamChunk{
				Type: provider.ChunkTypeError,
				Text: groqStreamErrorText(chunkData.Error),
				// P1-1c part 2: attach the structured StreamProviderError (TS
				// createGroqStreamError) so streamRetries/IsRetryable see the
				// real type/statusCode/isRetryable instead of generic inference.
				Err: newGroqStreamProviderErrorChunk(chunkData.Error, json.RawMessage(event.Data)),
			})
			if ok {
				return chunk, nil
			}
			continue
		}
		// TS emits response-metadata on the first valid chunk, even when it has
		// no id, model or created.
		if !s.metadataEmitted {
			metadata := &provider.ResponseMetadata{
				ID:      chunkData.ID,
				ModelID: chunkData.Model,
				Headers: s.responseHeaders,
			}
			metadata.Timestamp = groqCreatedTimestamp(chunkData.Created)
			s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
				Type:             provider.ChunkTypeResponseMetadata,
				ResponseMetadata: metadata,
			})
			s.metadataEmitted = true
		}
		// Capture usage from x_groq envelope (Groq's streaming usage mechanism).
		if chunkData.XGroq != nil && chunkData.XGroq.Usage != nil {
			s.pendingUsage = chunkData.XGroq.Usage
		}
		if len(chunkData.Choices) > 0 {
			choice := chunkData.Choices[0]
			// TS records finish_reason before looking at the delta, so a
			// finish_reason that shares a chunk with content still counts.
			if choice.FinishReason != "" {
				s.recordGroqFinish(choice.FinishReason)
			}

			// TS handles reasoning, content and tool calls independently, in that
			// order, so one chunk may carry several. Everything is appended
			// behind chunks already queued for this event (response-metadata).
			if choice.Delta.Reasoning != "" {
				if !s.isActiveReasoning {
					s.isActiveReasoning = true
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-0"})
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{
					Type:      provider.ChunkTypeReasoning,
					Reasoning: choice.Delta.Reasoning,
					ID:        "reasoning-0",
				})
			}
			if choice.Delta.Content != "" {
				if s.isActiveReasoning {
					s.isActiveReasoning = false
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				}
				// TS: text-start / text-delta / text-end with id "txt-0".
				if !s.isActiveText {
					s.isActiveText = true
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "txt-0"})
				}
				s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeText, Text: choice.Delta.Content, ID: "txt-0"})
			}
			// Tool call delta: accumulate partial arguments by index; the
			// tracker finalizes at stream end (TS flush()).
			if len(choice.Delta.ToolCalls) > 0 {
				if s.isActiveReasoning {
					s.isActiveReasoning = false
					s.flushQueue = append(s.flushQueue, &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-0"})
				}
				for _, tc := range choice.Delta.ToolCalls {
					for _, chunk := range s.toolCallTracker.TrackWireWithTypePtr(tc.Index, tc.ID, tc.Function.Name, tc.Type, tc.Function.Arguments) {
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

func groqStreamErrorText(raw json.RawMessage) string {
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

// queueFinishAtEnd mirrors TS's flush(): when the stream ends without a
// finish_reason the terminal finish part is still emitted (reason "interrupted", or
// "error" after a parse/error chunk). It reports whether it queued anything.
func (s *groqStream) queueFinishAtEnd() bool {
	if s.finishEmitted {
		return false
	}
	s.finishEmitted = true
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
	if s.finishRaw != "" {
		finish.FinishReason = providerutils.MapOpenAIFinishReason(s.finishRaw)
		finish.RawFinishReason = s.finishRaw
	}
	if s.finishErrored {
		finish.FinishReason = types.FinishReasonError
		finish.RawFinishReason = ""
	}
	if s.pendingUsage != nil {
		u := convertGroqUsage(*s.pendingUsage)
		finish.Usage = &u
	}
	s.flushQueue = append(s.flushQueue, finish)
	return true
}

// recordGroqFinish only remembers the finish_reason: TS sets finishReason in
// transform() and closes blocks, finalizes tool calls and enqueues `finish` in
// flush(), so later deltas and the trailing x_groq usage still count.
func (s *groqStream) recordGroqFinish(finishReason string) {
	s.finishRaw = finishReason
	s.finishErrored = false
}

func (s *groqStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// newGroqToolCallTracker requires every new streamed tool call to be of type
// "function" (TS groq typeValidation: 'required').
func newGroqToolCallTracker() *streaming.StreamingToolCallTracker {
	t := streaming.NewStreamingToolCallTracker()
	t.SetTypeValidation(streaming.TypeValidationRequired)
	return t
}

// groqCreatedTimestamp converts a response's `created` (unix seconds) as TS
// createLanguageModelResponseMetadata does: a present value, 0 included, is
// new Date(created * 1000) (milliseconds truncated); an absent or null one is
// no timestamp.
func groqCreatedTimestamp(created *float64) time.Time {
	if created == nil {
		return time.Time{}
	}
	return time.UnixMilli(int64(*created * 1000))
}

// validateGroqToolChoice is the TS groq prepareTools exhaustive check: an
// unknown tool choice type fails with UnsupportedFunctionalityError, unless
// the JSON response tool replaces the tool choice first.
func validateGroqToolChoice(opts *provider.GenerateOptions) error {
	if providerutils.NeedsJSONResponseTool(opts.ResponseFormat, opts.Tools) {
		return nil
	}
	return prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice)
}

// groqChunkMatchesDataMember reports whether a stream frame with an `error`
// key also passes the data member of groqChatChunkSchema. The frame is
// checked without the key: the error member requires it, so the union then
// passes only through the data member.
func groqChunkMatchesDataMember(data string) bool {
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
	return providerutils.ValidateChatChunk(stripped, providerutils.ChatChunkShape{Kind: providerutils.ChunkKindGroq}) == nil
}

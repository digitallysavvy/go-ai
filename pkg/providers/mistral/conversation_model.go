package mistral

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"context"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// conversationReasoningEffortModelIDs mirrors reasoningEffortModelIds in
// ai/packages/mistral/src/mistral-conversation-language-model.ts: models that
// accept reasoning_effort on the Conversations API.
var conversationReasoningEffortModelIDs = map[string]bool{
	ModelGLM52: true, ModelLabsLeanstral15: true, ModelLabsLeanstral151: true,
	ModelMagistralMediumLatest: true, ModelMagistralSmallLatest: true,
	ModelMistralLarge4: true, ModelMistralLarge40: true,
	ModelMistralMediumBare: true, ModelMistralMedium2604: true, ModelMistralMedium3: true,
	ModelMistralMedium35Dashed: true, ModelMistralMedium35: true, ModelMistralMediumLatest: true,
	ModelMistralSmall2603: true, ModelMistralSmallLatest: true,
	ModelMistralVibeCliFast: true, ModelMistralVibeCliLatest: true, ModelMistralVibeCliWithTools: true,
	ModelZaiGLM52: true,
}

// ConversationLanguageModel calls Mistral's Conversations API
// (POST /v1/conversations), which supports the built-in WebSearch and
// WebSearchPremium tools. It mirrors TS MistralConversationLanguageModel.
type ConversationLanguageModel struct {
	provider *Provider
	modelID  string
}

// NewConversationLanguageModel creates a Conversations API language model.
func NewConversationLanguageModel(p *Provider, modelID string) *ConversationLanguageModel {
	return &ConversationLanguageModel{provider: p, modelID: modelID}
}

func (m *ConversationLanguageModel) SpecificationVersion() string { return "v4" }
func (m *ConversationLanguageModel) Provider() string             { return "mistral.conversation" }
func (m *ConversationLanguageModel) ModelID() string              { return m.modelID }
func (m *ConversationLanguageModel) SupportsTools() bool          { return true }
func (m *ConversationLanguageModel) SupportsStructuredOutput() bool {
	return true
}
func (m *ConversationLanguageModel) SupportsImageInput() bool { return false }

// Serialize implements provider.SerializableModel.
func (m *ConversationLanguageModel) Serialize() provider.SerializedModel {
	return provider.SerializedModel{Provider: m.Provider(), ModelID: m.ModelID(), Config: provider.SerializableConfig(m.provider.config)}
}

func (m *ConversationLanguageModel) buildRequest(opts *provider.GenerateOptions) (map[string]interface{}, []types.Warning, error) {
	if err := validateChatProviderOptions(opts.ProviderOptions); err != nil {
		return nil, nil, err
	}
	provOpts, err := extractMistralProviderOptions(opts)
	if err != nil {
		return nil, nil, err
	}
	var warnings []types.Warning
	if opts.TopK != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "topK"})
	}

	effort, reasoningWarnings := mistralResolveReasoningEffort(conversationReasoningEffortModelIDs[m.modelID], mistralEffortNoneHigh, provOpts.ReasoningEffort, opts.Reasoning)
	warnings = append(warnings, reasoningWarnings...)

	messages := opts.Prompt.Messages
	if opts.Prompt.IsSimple() && len(messages) == 0 {
		messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: opts.Prompt.Text}}}}
	}
	if opts.Prompt.System != "" {
		messages = append([]types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: opts.Prompt.System}}}}, messages...)
	}

	mistralOptions, _ := opts.ProviderOptions["mistral"].(map[string]interface{})
	structuredOutputs := providerutils.BoolOption(mistralOptions, "structuredOutputs", true)
	strict := providerutils.BoolOption(mistralOptions, "strictJsonSchema", false)

	completion := map[string]interface{}{}
	if format, _ := providerutils.ChatResponseFormat(opts.ResponseFormat, providerutils.ChatResponseFormatOptions{
		StructuredOutputs: structuredOutputs,
		StrictJSONSchema:  strict,
	}); format != nil {
		completion["response_format"] = format
		schema := providerutils.ResponseFormatSchemaOrRaw(opts.ResponseFormat.Schema)
		if !structuredOutputs || schema == nil || opts.ResponseFormat.Type == "json_object" {
			messages = providerutils.InjectJSONInstructionIntoMessagesSchema(messages, schema, providerutils.InjectJSONInstructionOptions{})
		}
	}

	// TS prepareConversationTools (run before the inputs are converted)
	// throws for an unknown tool choice type.
	if err := prompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, nil, err
	}
	if err := providerutils.ValidateUniqueToolNames(opts.Tools); err != nil {
		return nil, nil, err
	}
	names := newConversationToolNames(opts.Tools)
	inputs, instructions, err := convertToMistralConversationInputs(messages, names)
	if err != nil {
		return nil, nil, err
	}
	wireTools, toolChoice, toolWarnings := prepareConversationTools(opts.Tools, opts.ToolChoice)

	if opts.MaxTokens != nil {
		completion["max_tokens"] = *opts.MaxTokens
	}
	if opts.Temperature != nil {
		completion["temperature"] = *opts.Temperature
	}
	if opts.TopP != nil {
		completion["top_p"] = *opts.TopP
	}
	if opts.FrequencyPenalty != nil {
		completion["frequency_penalty"] = *opts.FrequencyPenalty
	}
	if opts.PresencePenalty != nil {
		completion["presence_penalty"] = *opts.PresencePenalty
	}
	// TS sends stopSequences as given: an empty list is kept.
	if opts.StopSequences != nil {
		completion["stop"] = opts.StopSequences
	}
	if opts.Seed != nil {
		completion["random_seed"] = *opts.Seed
	}
	if effort != "" {
		completion["reasoning_effort"] = effort
	}
	if toolChoice != nil {
		completion["tool_choice"] = toolChoice
	}

	for _, f := range []struct {
		feature string
		set     bool
	}{
		{"safePrompt", provOpts.SafePrompt != nil},
		{"documentImageLimit", provOpts.DocumentImageLimit != nil},
		{"documentPageLimit", provOpts.DocumentPageLimit != nil},
		{"promptCacheKey", provOpts.PromptCacheKey != nil},
		{"parallelToolCalls", provOpts.ParallelToolCalls != nil},
	} {
		if f.set {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: f.feature, Details: "Not supported by the Mistral Conversations API."})
		}
	}

	body := map[string]interface{}{
		"model":           m.modelID,
		"store":           false,
		"inputs":          inputs,
		"completion_args": completion,
	}
	if instructions != "" {
		body["instructions"] = instructions
	}
	if wireTools != nil {
		body["tools"] = wireTools
	}
	return body, append(warnings, toolWarnings...), nil
}

// conversationContent is one content chunk of a message.output entry.
type conversationContent struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Thinking []struct {
		Text string `json:"text"`
	} `json:"thinking"`
	Title *string `json:"title"`
	URL   *string `json:"url"`
}

// parseConversationContent decodes a content value that is either a string or
// a content chunk (or an array of chunks).
func parseConversationContent(raw json.RawMessage) []conversationContent {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return []conversationContent{{Type: "text", Text: s}}
	case '[':
		var list []conversationContent
		_ = jsonexact.Unmarshal(raw, &list)
		return list
	default:
		var one conversationContent
		_ = jsonexact.Unmarshal(raw, &one)
		return []conversationContent{one}
	}
}

type conversationConverter struct {
	names      conversationToolNames
	sourceURLs map[string]bool
	// generateID is TS config.generateId (source ids).
	generateID func() string
}

func newConversationConverter(tools []types.Tool) *conversationConverter {
	return &conversationConverter{names: newConversationToolNames(tools), sourceURLs: map[string]bool{}, generateID: streaming.GenerateID}
}

// newConverter is newConversationConverter with Config.GenerateID (TS
// createContentConverter({generateId})).
func (m *ConversationLanguageModel) newConverter(tools []types.Tool) *conversationConverter {
	c := newConversationConverter(tools)
	c.generateID = m.provider.generateID
	return c
}

type conversationPart struct {
	kind   string // "text", "reasoning", "source"
	text   string
	source *types.SourceContent
}

func (c *conversationConverter) convertChunk(chunk conversationContent) []conversationPart {
	switch chunk.Type {
	case "text":
		if chunk.Text != "" {
			return []conversationPart{{kind: "text", text: chunk.Text}}
		}
	case "thinking":
		text := ""
		for _, t := range chunk.Thinking {
			text += t.Text
		}
		if text != "" {
			return []conversationPart{{kind: "reasoning", text: text}}
		}
	case "tool_reference":
		if chunk.URL == nil || c.sourceURLs[*chunk.URL] {
			return nil
		}
		c.sourceURLs[*chunk.URL] = true
		title := *chunk.URL
		if chunk.Title != nil {
			title = *chunk.Title
		}
		return []conversationPart{{kind: "source", source: &types.SourceContent{
			SourceType: "url", ID: c.generateID(), URL: *chunk.URL, Title: title,
		}}}
	}
	return nil
}

type conversationExecution struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Arguments string                 `json:"arguments"`
	Function  *string                `json:"function"`
	Info      map[string]interface{} `json:"info"`
}

// convertTool builds the provider-executed tool call and result for a
// completed built-in tool execution.
func (c *conversationConverter) convertTool(e conversationExecution) (types.ToolCallContent, types.ToolResultContent) {
	toolName := c.names.customName(e.Name)
	// TS JSON.stringify({arguments}): HTML characters stay literal.
	input, _ := jsonstr.Marshal(map[string]interface{}{"arguments": e.Arguments})
	meta := map[string]interface{}{"type": "tool.execution", "name": e.Name}
	if e.Function != nil {
		meta["function"] = *e.Function
	}
	metaJSON, _ := jsonstr.Marshal(map[string]interface{}{"mistral": meta})
	result := map[string]interface{}{}
	if e.Info != nil {
		result["info"] = e.Info
	}
	return types.ToolCallContent{
			ToolCallID: e.ID, ToolName: toolName, Input: string(input),
			Arguments:        map[string]interface{}{"arguments": e.Arguments},
			ProviderExecuted: true, ProviderMetadata: metaJSON,
		}, types.ToolResultContent{
			ToolCallID: e.ID, ToolName: toolName, Result: result,
		}
}

type conversationResponse struct {
	ConversationID string `json:"conversation_id"`
	Outputs        []struct {
		Type       string                 `json:"type"`
		ID         string                 `json:"id"`
		Name       string                 `json:"name"`
		Arguments  json.RawMessage        `json:"arguments"`
		Function   *string                `json:"function"`
		Info       map[string]interface{} `json:"info"`
		ToolCallID string                 `json:"tool_call_id"`
		Content    json.RawMessage        `json:"content"`
		Model      *string                `json:"model"`
	} `json:"outputs"`
	Usage json.RawMessage `json:"usage"`
}

func (m *ConversationLanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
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
	body, warnings, err := m.buildRequest(opts)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	resp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method: http.MethodPost, Path: "/v1/conversations", Body: body, Headers: opts.Headers,
		// TS createJsonResponseHandler(mistralConversationResponseSchema).
		ValidateResponse: providerutils.MistralConversationResponseValidator(m.Provider()),
	}, &raw)
	if err != nil {
		return nil, (&LanguageModel{provider: m.provider, modelID: m.modelID}).handleError(err)
	}
	var response conversationResponse
	if err := jsonexact.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("mistral: failed to decode conversation response: %w", err)
	}
	converter := m.newConverter(opts.Tools)
	result := &types.GenerateResult{Warnings: warnings, RawRequest: body, RawResponse: raw}
	hasFunctionCalls := false
	modelID := ""
	for _, out := range response.Outputs {
		switch out.Type {
		case "tool.execution":
			var args string
			if err := json.Unmarshal(out.Arguments, &args); err != nil {
				args = string(out.Arguments)
			}
			call, res := converter.convertTool(conversationExecution{ID: out.ID, Name: out.Name, Arguments: args, Function: out.Function, Info: out.Info})
			result.Content = append(result.Content, call, res)
			result.ToolCalls = append(result.ToolCalls, types.ToolCall{
				ID: call.ToolCallID, ToolName: call.ToolName, Arguments: call.Arguments, RawArguments: call.Input, ProviderExecuted: true,
				ProviderMetadata: map[string]interface{}{"mistral": mistralExecutionMetadata(out.Name, out.Function)},
			})
		case "function.call":
			hasFunctionCalls = true
			var argStr string
			if len(out.Arguments) > 0 && out.Arguments[0] == '"' {
				_ = json.Unmarshal(out.Arguments, &argStr)
			} else {
				// TS JSON.stringify(output.arguments) of the parsed value:
				// JS number text, unescaped characters, integer-like keys
				// first (mistral-conversation-language-model.ts:288).
				if v, ok := jsonorder.Parse(out.Arguments); ok {
					argStr = jsonorder.Stringify(v)
				} else {
					argStr = string(out.Arguments)
				}
			}
			var args map[string]interface{}
			_ = jsonexact.Unmarshal([]byte(argStr), &args)
			call := types.ToolCall{ID: out.ToolCallID, ToolName: out.Name, Arguments: args, RawArguments: argStr}
			result.ToolCalls = append(result.ToolCalls, call)
			result.Content = append(result.Content, types.ToolCallContent{ToolCallID: call.ID, ToolName: call.ToolName, Input: argStr, Arguments: args})
		case "message.output":
			if out.Model != nil {
				modelID = *out.Model
			}
			for _, chunk := range parseConversationContent(out.Content) {
				for _, part := range converter.convertChunk(chunk) {
					switch part.kind {
					case "text":
						result.Text += part.text
						result.Content = append(result.Content, types.TextContent{Text: part.text})
					case "reasoning":
						result.Content = append(result.Content, types.ReasoningContent{Text: part.text})
					case "source":
						result.Content = append(result.Content, *part.source)
					}
				}
			}
		}
	}
	result.FinishReason = types.FinishReasonStop
	if hasFunctionCalls {
		result.FinishReason = types.FinishReasonToolCalls
	}
	result.Usage = convertMistralConversationUsage(response.Usage)
	result.ResponseHeaders = providerutils.ExtractHeaders(resp.Headers)
	result.ResponseMetadata = &types.ResponseMetadata{ID: response.ConversationID, ModelID: modelID, Headers: result.ResponseHeaders, Body: raw}
	return result, nil
}

func (m *ConversationLanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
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
	body, warnings, err := m.buildRequest(opts)
	if err != nil {
		return nil, err
	}
	body["stream"] = true
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method: http.MethodPost, Path: "/v1/conversations", Body: body,
		Headers: internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers),
	})
	if err != nil {
		return nil, (&LanguageModel{provider: m.provider, modelID: m.modelID}).handleError(err)
	}
	s := &conversationStream{
		reader:           httpResp.Body,
		parser:           streaming.NewSSEParser(httpResp.Body),
		converter:        m.newConverter(opts.Tools),
		tracker:          streaming.NewStreamingToolCallTrackerWithIDGenerator(m.provider.config.GenerateID),
		executions:       map[string]*conversationExecution{},
		includeRawChunks: opts.IncludeRawChunks,
		requestBody:      body,
		headers:          providerutils.ExtractHeaders(httpResp.Header),
	}
	s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: warnings})
	return s, nil
}

type conversationStream struct {
	reader           io.ReadCloser
	parser           *streaming.SSEParser
	converter        *conversationConverter
	tracker          *streaming.StreamingToolCallTracker
	executions       map[string]*conversationExecution
	queue            []*provider.StreamChunk
	err              error
	includeRawChunks bool
	requestBody      interface{}
	headers          map[string]string

	active           *conversationActive
	usage            json.RawMessage
	hasFunctionCalls bool
	hasError         bool
	isDone           bool
	hasModelID       bool
	finished         bool
}

type conversationActive struct {
	id   string
	kind string // "text" | "reasoning"
}

// RequestBody implements provider.StreamRequestBody.
func (s *conversationStream) RequestBody() interface{} { return s.requestBody }

// ResponseHeaders implements provider.StreamResponseHeaders: TS doStream
// returns response.headers beside the stream, whatever events follow (the
// response-metadata chunk carries them only once conversation.response.started
// arrives).
func (s *conversationStream) ResponseHeaders() map[string]string { return s.headers }

func (s *conversationStream) Close() error { return s.reader.Close() }

func (s *conversationStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

func (s *conversationStream) closeContent() {
	if s.active == nil {
		return
	}
	t := provider.ChunkTypeTextEnd
	if s.active.kind == "reasoning" {
		t = provider.ChunkTypeReasoningEnd
	}
	s.queue = append(s.queue, &provider.StreamChunk{Type: t, ID: s.active.id})
	s.active = nil
}

func (s *conversationStream) Next() (*provider.StreamChunk, error) {
	for {
		if len(s.queue) > 0 {
			c := s.queue[0]
			s.queue = s.queue[1:]
			return c, nil
		}
		if s.err != nil {
			return nil, s.err
		}
		if s.finished {
			s.err = io.EOF
			return nil, io.EOF
		}
		event, err := s.parser.Next()
		if err != nil {
			if err == io.EOF {
				s.flush()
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
		if s.includeRawChunks {
			raw := streaming.RawChunkValue(event.Data)
			s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: raw})
		}
		s.handle(event.Data)
	}
}

func (s *conversationStream) handle(data string) {
	var ev struct {
		Type           string                 `json:"type"`
		ConversationID string                 `json:"conversation_id"`
		CreatedAt      *string                `json:"created_at"`
		Usage          json.RawMessage        `json:"usage"`
		Message        string                 `json:"message"`
		Code           float64                `json:"code"`
		ID             string                 `json:"id"`
		ContentIndex   *float64               `json:"content_index"`
		Content        json.RawMessage        `json:"content"`
		Model          *string                `json:"model"`
		ToolCallID     string                 `json:"tool_call_id"`
		Name           streaming.WireName     `json:"name"`
		Arguments      string                 `json:"arguments"`
		OutputIndex    *float64               `json:"output_index"`
		Function       *string                `json:"function"`
		Info           map[string]interface{} `json:"info"`
	}
	if err := jsonexact.Unmarshal([]byte(data), &ev); err != nil {
		s.hasError = true
		msg, perr := providerutils.ChunkParseFailure(data, err)
		s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
		return
	}
	if field, ok := conversationRequiredFieldsPresent(data, ev.Type); !ok {
		s.hasError = true
		msg, perr := providerutils.ChunkParseFailure(data, fmt.Errorf("%s: Invalid input for %s event", field, ev.Type))
		s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
		return
	}
	// tool.execution.done info is z.record(z.string(), z.json()).nullish():
	// a non-finite number in it (1e400, ruling 4) fails the event.
	if ev.Type == "tool.execution.done" && ev.Info != nil {
		if bad := zodlite.RecordOf(zodlite.JSON)(ev.Info, true, []interface{}{"info"}); bad != nil {
			s.hasError = true
			msg, perr := providerutils.ChunkParseFailure(data, bad)
			s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
			return
		}
	}
	switch ev.Type {
	case "conversation.response.started":
		meta := &provider.ResponseMetadata{ID: ev.ConversationID, Headers: s.headers}
		if ev.CreatedAt != nil {
			// TS new Date(created_at): Date.parse semantics (zone-less
			// local times, date-only UTC, ...).
			if ms, ok := jsdate.Parse(*ev.CreatedAt); ok {
				meta.Timestamp = time.UnixMilli(ms)
			}
		}
		s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: meta})
	case "conversation.response.done":
		if len(ev.Usage) > 0 && string(ev.Usage) != "null" {
			if usageErr := providerutils.MistralConversationUsageError(ev.Usage); usageErr != nil {
				s.hasError = true
				msg, perr := providerutils.ChunkParseFailure(data, usageErr)
				s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
				return
			}
		}
		s.usage = ev.Usage
		s.isDone = true
	case "conversation.response.error":
		s.hasError = true
		// TS enqueues the event object itself as the error, which core
		// normalizes (normalizeStreamProviderError): message, the event
		// type, the numeric code (also an HTTP status when it is one) and
		// the event as data.
		var event map[string]interface{}
		_ = jsonexact.Unmarshal([]byte(data), &event)
		s.queue = append(s.queue, &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: ev.Message,
			Err:  providererrors.NormalizeStreamProviderError(errors.New(ev.Message), "mistral.conversation", event),
		})
	case "message.output.delta":
		// TS: content is a string or a text / thinking / tool_reference chunk.
		var contentErr error
		if len(ev.Content) == 0 {
			contentErr = errors.New("content: Invalid input")
		} else {
			contentErr = providerutils.MistralConversationStreamContentError(ev.Content)
		}
		if contentErr != nil {
			s.hasError = true
			msg, perr := providerutils.ChunkParseFailure(data, contentErr)
			s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
			return
		}
		if !s.hasModelID && ev.Model != nil {
			s.hasModelID = true
			s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ModelID: *ev.Model}})
		}
		// z.number(): content_index may be fractional (`${id}-${index}` in JS).
		idx := "0"
		if ev.ContentIndex != nil {
			idx = providerutils.JSNumberString(*ev.ContentIndex)
		}
		id := ev.ID + "-" + idx
		for _, chunk := range parseConversationContent(ev.Content) {
			for _, part := range s.converter.convertChunk(chunk) {
				switch part.kind {
				case "text", "reasoning":
					if s.active == nil || s.active.id != id || s.active.kind != part.kind {
						s.closeContent()
						s.active = &conversationActive{id: id, kind: part.kind}
						start := provider.ChunkTypeTextStart
						if part.kind == "reasoning" {
							start = provider.ChunkTypeReasoningStart
						}
						s.queue = append(s.queue, &provider.StreamChunk{Type: start, ID: id})
					}
					if part.kind == "text" {
						s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: id, Text: part.text})
					} else {
						s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: part.text})
					}
				case "source":
					s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: part.source})
				}
			}
		}
	case "function.call.delta":
		s.closeContent()
		s.hasFunctionCalls = true
		var outputIndex *int
		if ev.OutputIndex != nil {
			n := int(*ev.OutputIndex) // z.number(): a fractional index is truncated
			outputIndex = &n
		}
		for _, c := range s.tracker.TrackWirePtr(outputIndex, ev.ToolCallID, ev.Name, &ev.Arguments) {
			cc := c
			s.queue = append(s.queue, &cc)
		}
		if s.tracker.Failed() {
			// TS processDelta threw: the stream ends with the error (no
			// later part, tool call or finish).
			s.err = io.EOF
		}
	case "tool.execution.started", "tool.execution.delta":
		s.closeContent()
		if ex, ok := s.executions[ev.ID]; !ok {
			s.executions[ev.ID] = &conversationExecution{ID: ev.ID, Name: ev.Name.Value, Arguments: ev.Arguments, Function: ev.Function}
			s.queue = append(s.queue, &provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputStart,
				ToolCall: &types.ToolCall{ID: ev.ID, ToolName: s.converter.names.customName(ev.Name.Value), ProviderExecuted: true},
			})
		} else {
			ex.Arguments += ev.Arguments
		}
	case "tool.execution.done":
		ex, ok := s.executions[ev.ID]
		if !ok {
			s.hasError = true
			// TS enqueues new Error(...): an Error instance, which core passes
			// on unchanged (not normalized into a StreamProviderError).
			missing := fmt.Errorf("Missing tool execution start for %s", ev.ID) //nolint:staticcheck // ST1005: TS error text
			s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: missing.Error(), Err: missing})
			return
		}
		// TS JSON.stringify({arguments}): HTML characters stay literal.
		delta, _ := jsonstr.Marshal(map[string]interface{}{"arguments": ex.Arguments})
		s.queue = append(s.queue,
			&provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: ev.ID, Text: string(delta)},
			&provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: ev.ID, ToolCall: &types.ToolCall{ID: ev.ID}},
		)
		fn := ev.Function
		if fn == nil {
			fn = ex.Function
		}
		call, res := s.converter.convertTool(conversationExecution{ID: ev.ID, Name: ex.Name, Arguments: ex.Arguments, Function: fn, Info: ev.Info})
		s.queue = append(s.queue,
			&provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{
				ID: call.ToolCallID, ToolName: call.ToolName, Arguments: call.Arguments, RawArguments: call.Input, ProviderExecuted: true,
				ProviderMetadata: map[string]interface{}{"mistral": mistralExecutionMetadata(ex.Name, fn)},
			}},
			&provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{
				ToolCallID: res.ToolCallID, ToolName: res.ToolName, Result: res.Result,
			}},
		)
		delete(s.executions, ev.ID)
	default:
		// TS validates every event against a closed discriminated union; an
		// unknown event type is a parse error that fails the stream.
		s.hasError = true
		msg, perr := providerutils.ChunkParseFailure(data, &providerutils.ChunkSchemaError{
			Code: "invalid_union", Path: []interface{}{"type"}, Message: "Invalid input",
		})
		s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: msg, Err: perr})
	}
}

func mistralExecutionMetadata(name string, function *string) map[string]interface{} {
	meta := map[string]interface{}{"type": "tool.execution", "name": name}
	if function != nil {
		meta["function"] = *function
	}
	return meta
}

func (s *conversationStream) flush() {
	if s.finished {
		return
	}
	s.finished = true
	s.closeContent()
	for _, c := range s.tracker.Flush() {
		cc := c
		s.queue = append(s.queue, &cc)
	}
	reason := types.FinishReasonStop
	switch {
	case s.hasError || !s.isDone || len(s.executions) > 0:
		reason = types.FinishReasonError
	case s.hasFunctionCalls:
		reason = types.FinishReasonToolCalls
	}
	usage := convertMistralConversationUsage(s.usage)
	s.queue = append(s.queue, &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason, Usage: &usage})
}

var _ provider.LanguageModel = (*ConversationLanguageModel)(nil)

// conversationRequiredFieldsPresent mirrors the required members of the TS
// mistralConversationChunkSchema union members (zod rejects a missing or
// ill-typed required field). Unknown types are left to the caller's default
// branch.
func conversationRequiredFieldsPresent(data, eventType string) (string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(data), &m) != nil {
		return "", true
	}
	isStr := func(k string) bool { v := m[k]; return len(v) > 0 && v[0] == '"' }
	isNum := func(k string) bool {
		v := m[k]
		return len(v) > 0 && (v[0] == '-' || (v[0] >= '0' && v[0] <= '9'))
	}
	var strs []string
	var nums []string
	switch eventType {
	case "conversation.response.started":
		strs = []string{"conversation_id"}
	case "conversation.response.error":
		strs, nums = []string{"message"}, []string{"code"}
	case "message.output.delta":
		strs = []string{"id"}
		if len(m["content"]) == 0 {
			return "content", false
		}
	case "function.call.delta":
		strs = []string{"tool_call_id", "name", "arguments"}
	case "tool.execution.started", "tool.execution.delta":
		strs = []string{"id", "name", "arguments"}
	case "tool.execution.done":
		strs = []string{"id", "name"}
	}
	for _, k := range strs {
		if !isStr(k) {
			return k, false
		}
	}
	for _, k := range nums {
		if !isNum(k) {
			return k, false
		}
	}
	return "", true
}

// convertMistralConversationUsage is convertMistralUsage over TS
// mistralConversationUsageSchema, which defaults prompt_tokens,
// completion_tokens and total_tokens to 0: a usage object without them (the
// web search response sends "usage": {}) reports zero tokens, and the parsed
// object (usage.raw) carries the defaulted fields.
func convertMistralConversationUsage(raw json.RawMessage) types.Usage {
	if len(raw) == 0 || string(raw) == "null" {
		return convertMistralUsage(raw)
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return convertMistralUsage(raw)
	}
	changed := false
	for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		if _, ok := m[key]; !ok {
			m[key] = json.RawMessage("0")
			changed = true
		}
	}
	if !changed {
		return convertMistralUsage(raw)
	}
	filled, err := json.Marshal(m)
	if err != nil {
		return convertMistralUsage(raw)
	}
	return convertMistralUsage(filled)
}

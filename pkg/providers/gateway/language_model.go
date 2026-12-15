package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/securejson"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	providerprompt "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// LanguageModel implements the provider.LanguageModel interface for AI Gateway
type LanguageModel struct {
	provider *Provider
	modelID  string
}

// NewLanguageModel creates a new AI Gateway language model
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
	return "gateway"
}

// ModelID returns the model ID
func (m *LanguageModel) ModelID() string {
	return m.modelID
}

// SupportsTools returns whether the model supports tool calling
func (m *LanguageModel) SupportsTools() bool {
	// Gateway passes through to underlying models, assume tools are supported
	return true
}

// SupportsStructuredOutput returns whether the model supports structured output
func (m *LanguageModel) SupportsStructuredOutput() bool {
	// Gateway passes through to underlying models, assume structured output is supported
	return true
}

// SupportsImageInput returns whether the model accepts image inputs
func (m *LanguageModel) SupportsImageInput() bool {
	// Gateway passes through to underlying models, assume image input is supported
	return true
}

// SupportedURLs reports that Gateway can pass through direct file URLs.
func (m *LanguageModel) SupportedURLs() map[string][]string {
	return map[string][]string{
		"*/*": {`.*`},
	}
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
	// Convert options to request body
	reqBody, err := m.buildRequestBody(opts, false)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	// Create headers for the request
	// TS combineHeaders(config, options.headers, model headers, o11y): per-call
	// headers sit between the client's and the model's own.
	headers := gatewayRequestHeaders(ctx, opts.Headers, m.getModelConfigHeaders(false))

	// Make the API request; the body is a LanguageModelV4GenerateResult.
	var raw json.RawMessage
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/language-model",
		Body:    reqBody,
		Headers: headers,
	}, &raw)
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}

	result, err := decodeV4GenerateResult(httpResp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to decode gateway response: %w", err)
	}
	// TS: request { body: args }, response { headers, body: rawResponse }.
	result.RawRequest = reqBody
	result.ResponseHeaders = providerutils.ExtractHeaders(httpResp.Headers)
	var rawResponse interface{}
	if jsonexact.Unmarshal(httpResp.Body, &rawResponse) == nil {
		result.RawResponse = rawResponse
	}
	if result.ResponseMetadata == nil {
		result.ResponseMetadata = &types.ResponseMetadata{}
	}
	result.ResponseMetadata.Headers = result.ResponseHeaders
	return result, nil
}

// parseGatewayWarnings tolerantly decodes a gateway response's "warnings"
// field. TS parity: `responseBody.warnings ?? []` always yields an array;
// Go additionally falls back to an empty (non-nil) slice when the field is
// present but does not parse as []types.Warning, instead of failing the
// entire response decode.
func parseGatewayWarnings(raw json.RawMessage) []types.Warning {
	if len(raw) == 0 || string(raw) == "null" {
		return []types.Warning{}
	}
	var warnings []types.Warning
	if err := jsonexact.Unmarshal(raw, &warnings); err != nil || warnings == nil {
		return []types.Warning{}
	}
	return warnings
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
	// Convert options to request body
	reqBody, err := m.buildRequestBody(opts, true)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	// Create headers for the request
	// TS sends no Accept (the Go streaming default, a known difference): a
	// call header replaces it whatever its case.
	headers := gatewayRequestHeaders(ctx, internalhttp.MergeHeaders(map[string]string{"Accept": "text/event-stream"}, opts.Headers), m.getModelConfigHeaders(true))

	// Make streaming API request
	httpResp, err := m.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  http.MethodPost,
		Path:    "/language-model",
		Body:    reqBody,
		Headers: headers,
	})
	if err != nil {
		return nil, m.handleErrorWithContext(ctx, err)
	}

	// Create streaming parser and wrap it in a proper TextStream implementation
	stream := streaming.NewSSEParser(httpResp.Body)

	// TS: stream result carries response: { headers }.
	return providerutils.WithResponseMetadata(&gatewayTextStream{
		parser:           stream,
		body:             httpResp.Body,
		includeRawChunks: opts.IncludeRawChunks,
		requestBody:      reqBody,
	}, httpResp.Header, m.modelID), nil
}

// gatewayTextStream implements provider.TextStream for Gateway provider
type gatewayTextStream struct {
	parser           *streaming.SSEParser
	body             io.ReadCloser
	err              error
	includeRawChunks bool

	// requestBody is the raw request body this stream was opened with,
	// exposed via RequestBody() (provider.StreamRequestBody, hand-off:
	// "stream request body field").
	requestBody interface{}
}

// RequestBody implements provider.StreamRequestBody, exposing the raw
// request body that was sent to open this stream.
func (s *gatewayTextStream) RequestBody() interface{} { return s.requestBody }

// gatewayStreamErrorPayload is the wire shape of a Gateway `error` stream
// part's `error` field: a ProviderStreamError forwarded verbatim from the
// origin provider (already normalized server-side), mirroring
// pkg/provider/errors.StreamProviderError's fields. Its nested `data` is not
// decoded: the error part's Data is the whole raw error object (see the
// "error" case in convertChunk).
type gatewayStreamErrorPayload struct {
	Message     string          `json:"message"`
	Type        string          `json:"type"`
	Code        json.RawMessage `json:"code"`
	StatusCode  *int            `json:"statusCode"`
	IsRetryable *bool           `json:"isRetryable"`
}

// UnmarshalJSON decodes the error object. TS passes the stream part through
// whatever its `error` holds, so a non-object error (a string such as
// "Internal error", or a number) becomes the message instead of failing
// the whole chunk, and an object field of an unexpected type (a numeric
// message, a string statusCode) is left unset rather than failing it.
func (p *gatewayStreamErrorPayload) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if strings.HasPrefix(trimmed, "{") {
		type plain gatewayStreamErrorPayload
		var v plain
		if err := jsonexact.Unmarshal(b, &v); err == nil {
			*p = gatewayStreamErrorPayload(v)
			return nil
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			return err
		}
		*p = gatewayStreamErrorPayload{Code: fields["code"]}
		_ = json.Unmarshal(fields["message"], &p.Message)
		_ = json.Unmarshal(fields["type"], &p.Type)
		_ = json.Unmarshal(fields["statusCode"], &p.StatusCode)
		_ = json.Unmarshal(fields["isRetryable"], &p.IsRetryable)
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		*p = gatewayStreamErrorPayload{Message: s}
		return nil
	}
	*p = gatewayStreamErrorPayload{Message: trimmed}
	return nil
}

// gatewayStreamChunk represents a chunk from the Gateway streaming API
// This follows the LanguageModelV3StreamPart format
type gatewayStreamChunk struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`

	// For text-delta chunks
	Delta     string `json:"delta,omitempty"`
	TextDelta string `json:"textDelta,omitempty"`

	// For reasoning-delta chunks
	ReasoningDelta string `json:"reasoningDelta,omitempty"`

	// For tool-call chunks
	ToolCallID       string                 `json:"toolCallId,omitempty"`
	ToolCallType     string                 `json:"toolCallType,omitempty"`
	ToolCallName     string                 `json:"toolCallName,omitempty"`
	ToolCallArgs     string                 `json:"toolCallArgs,omitempty"`
	ToolCallArgsText string                 `json:"toolCallArgsText,omitempty"`
	ToolCallArgsJSON map[string]interface{} `json:"-"` // Parsed from ToolCallArgs

	// For finish chunks
	FinishReason v4FinishReason `json:"finishReason,omitempty"`

	// For usage / finish chunks (V4 usage object or the older flat counts)
	Usage *v4Usage `json:"usage,omitempty"`

	// For error chunks. The Gateway server is itself built on this SDK and
	// forwards a stream part shaped exactly like the origin provider's own
	// normalized error (a ProviderStreamError: message/type/code/statusCode/
	// isRetryable/data), not a bare string — mirrors TS
	// gateway-language-model.ts's transform(), which passes `streamPart`
	// through verbatim with no re-parsing. P1-1c part 2: this used to be
	// typed `string`, which fails to unmarshal against a real error object
	// and aborts the whole chunk with a generic parse error before ever
	// reaching `case "error"` below.
	Error *gatewayStreamErrorPayload `json:"error,omitempty"`

	Warnings []types.Warning `json:"warnings,omitempty"`

	// For response-metadata chunks
	ModelID   string `json:"modelId,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`

	// For source chunks
	SourceType       string          `json:"sourceType,omitempty"`
	SourceID         string          `json:"sourceId,omitempty"`
	URL              string          `json:"url,omitempty"`
	MediaType        string          `json:"mediaType,omitempty"`
	Title            string          `json:"title,omitempty"`
	Filename         string          `json:"filename,omitempty"`
	ProviderMetadata json.RawMessage `json:"providerMetadata,omitempty"`

	// For file/custom chunks
	Data            json.RawMessage        `json:"data,omitempty"`
	Kind            string                 `json:"kind,omitempty"`
	ProviderOptions map[string]interface{} `json:"providerOptions,omitempty"`

	raw map[string]interface{}

	// part is the same event decoded with the V4 field names.
	part v4Part
}

// decodeGatewayStreamChunk decodes one stream part. TS parses the parts with
// createEventSourceResponseHandler(z.any()) and enqueues them verbatim, so
// only invalid JSON fails the stream: a field of an unexpected JSON type does
// not fail the part (see decodeGatewayLenient), a non-object part has no type
// and is skipped, and the string fields Go reads (ids, deltas, tool names,
// tool arguments) hold JS String(value) of a non-string value.
func decodeGatewayStreamChunk(data []byte, chunk *gatewayStreamChunk) error {
	// TS safeParseJSON (secureJsonParse): a __proto__ key or a
	// constructor.prototype fails the part with a JSONParseError, which the
	// lenient field-by-field decode below must not swallow.
	if err := securejson.Check(data); err != nil {
		return providererrors.NewJSONParseError(string(data), err)
	}
	if err := decodeGatewayLenient(data, chunk); err != nil {
		return err
	}
	_ = jsonexact.Unmarshal(data, &chunk.raw)
	_ = jsonexact.Unmarshal(data, &chunk.part)
	if chunk.raw == nil {
		return nil
	}
	gatewayJSString(chunk.raw, "id", &chunk.ID)
	gatewayJSString(chunk.raw, "delta", &chunk.Delta)
	gatewayJSString(chunk.raw, "textDelta", &chunk.TextDelta)
	gatewayJSString(chunk.raw, "reasoningDelta", &chunk.ReasoningDelta)
	gatewayJSString(chunk.raw, "toolCallId", &chunk.ToolCallID)
	gatewayJSString(chunk.raw, "toolCallName", &chunk.ToolCallName)
	gatewayJSString(chunk.raw, "toolCallArgs", &chunk.ToolCallArgs)
	chunk.part.jsStrings(chunk.raw)
	return nil
}

// decodeGatewayLenient decodes a gateway JSON object the way TS reads a
// `z.any()` value: only invalid JSON is an error. A field of an unexpected
// JSON type keeps its zero value instead of failing the whole value (the
// object is decoded key by key, in sorted key order, when the one-shot decode
// fails), and a JSON value that is not an object decodes as the zero value.
//
// Keys match exactly (jsonexact), as for every provider response: a key
// that differs from a field's name only in case is not that field.
func decodeGatewayLenient(data []byte, dst interface{}) error {
	err := jsonexact.Unmarshal(data, dst)
	if err == nil {
		return nil
	}
	// TS secureJsonParse: a forbidden prototype key fails the payload; the
	// key-by-key fallback below must not swallow that.
	if errors.Is(err, jsonexact.ErrForbiddenPrototype) {
		return err
	}
	var fields map[string]json.RawMessage
	if ferr := json.Unmarshal(data, &fields); ferr != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(ferr, &typeErr) {
			return nil
		}
		return err
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		one, merr := json.Marshal(map[string]json.RawMessage{k: fields[k]})
		if merr != nil {
			continue
		}
		_ = jsonexact.Unmarshal(one, dst)
	}
	return nil
}

// gatewayJSString sets *dst to JS String(value) when raw[key] holds a
// non-null value that is not a JSON string (a string was decoded already).
func gatewayJSString(raw map[string]interface{}, key string, dst *string) {
	if v, ok := raw[key]; ok && v != nil {
		if _, isString := v.(string); !isString {
			*dst = providerutils.JSString(v)
		}
	}
}

// Close implements io.Closer
func (s *gatewayTextStream) Close() error {
	return s.body.Close()
}

// Next returns the next chunk in the stream
// Next returns the next chunk in the stream.
//
// Implemented as an explicit loop rather than self-recursion: Next()
// tail-called convertChunk(), which itself tail-called back into s.Next()
// whenever a chunk type produced no deliverable chunk (raw chunks when
// includeRawChunks is off, empty usage chunks, unknown chunk types). Go does
// not eliminate tail calls, so a long run of such chunks within one external
// Next() call could grow the goroutine stack without bound and crash the
// process with an unrecoverable stack overflow. convertChunk now returns a
// third bool -- ok meaning "deliver (chunk, err) now" vs continue-the-loop
// -- so this loop drives all looping without adding stack frames through
// the helper.
func (s *gatewayTextStream) Next() (*provider.StreamChunk, error) {
	for {
		if s.err != nil {
			return nil, s.err
		}

		// Get next SSE event
		event, err := s.parser.Next()
		if err != nil {
			s.err = err
			return nil, err
		}

		if streaming.IsStreamDone(event) {
			// TS parseJsonEventStream drops the [DONE] frame and keeps reading;
			// the end-of-body branch above does the end work.
			continue
		}

		// Parse the JSON data from the SSE event
		var chunk gatewayStreamChunk
		if err := decodeGatewayStreamChunk([]byte(event.Data), &chunk); err != nil {
			s.err = fmt.Errorf("failed to parse stream chunk: %w", err)
			return nil, s.err
		}

		// Convert Gateway chunk to provider StreamChunk.
		result, convertErr, ok := s.convertChunk(&chunk)
		if ok {
			return result, convertErr
		}
	}
}

// convertChunk converts a Gateway stream chunk to a provider StreamChunk.
// The returned bool is false when the chunk carries nothing deliverable
// (e.g. a suppressed raw chunk, an empty usage chunk, or an unrecognized
// chunk type); Next()'s loop continues to the next SSE event in that case
// instead of recursing (see the comment on Next()).
func (s *gatewayTextStream) convertChunk(chunk *gatewayStreamChunk) (*provider.StreamChunk, error, bool) {
	switch chunk.Type {
	case "stream-start":
		return &provider.StreamChunk{
			Type:     provider.ChunkTypeStreamStart,
			Warnings: chunk.Warnings,
		}, nil, true

	case "raw":
		if !s.includeRawChunks {
			return nil, nil, false
		}
		// V4 raw part: the origin provider's chunk is `rawValue`.
		var rawValue interface{} = chunk.raw
		if v, ok := chunk.raw["rawValue"]; ok {
			rawValue = v
		}
		return &provider.StreamChunk{
			Type: provider.ChunkTypeRaw,
			Raw:  rawValue,
		}, nil, true

	case "response-metadata":
		metadata := &provider.ResponseMetadata{
			ID:      chunk.ID,
			ModelID: chunk.ModelID,
		}
		if chunk.Timestamp != "" {
			// TS new Date(timestamp): Date.parse, millisecond precision.
			if ms, ok := jsdate.Parse(chunk.Timestamp); ok {
				metadata.Timestamp = time.UnixMilli(ms)
			}
		}
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeResponseMetadata,
			ResponseMetadata: metadata,
		}, nil, true

	case "text-start":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeTextStart,
			ID:               chunk.ID,
			ProviderMetadata: chunk.ProviderMetadata,
		}, nil, true

	case "text-delta":
		text := chunk.TextDelta
		if text == "" {
			text = chunk.Delta
		}
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeText,
			ID:               chunk.ID,
			Text:             text,
			ProviderMetadata: chunk.ProviderMetadata,
		}, nil, true

	case "text-end":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeTextEnd,
			ID:               chunk.ID,
			ProviderMetadata: chunk.ProviderMetadata,
			Citations:        chunk.part.citations(),
		}, nil, true

	case "reasoning-start":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeReasoningStart,
			ID:               chunk.ID,
			ProviderMetadata: chunk.ProviderMetadata,
		}, nil, true

	case "reasoning-delta":
		reasoning := chunk.ReasoningDelta
		if reasoning == "" {
			reasoning = chunk.Delta
		}
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeReasoning,
			ID:               chunk.ID,
			Reasoning:        reasoning,
			ProviderMetadata: chunk.ProviderMetadata,
		}, nil, true

	case "reasoning-end":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeReasoningEnd,
			ID:               chunk.ID,
			ProviderMetadata: chunk.ProviderMetadata,
		}, nil, true

	case "tool-input-start":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeToolInputStart,
			ID:               chunk.part.ID,
			ProviderMetadata: chunk.part.ProviderMetadata,
			ToolCall: &types.ToolCall{
				ID:                  chunk.part.ID,
				ToolName:            chunk.part.ToolName,
				ProviderExecuted:    chunk.part.ProviderExecuted != nil && *chunk.part.ProviderExecuted,
				ProviderExecutedSet: chunk.part.ProviderExecuted != nil,
				Dynamic:             chunk.part.Dynamic,
				Title:               chunk.part.Title,
			},
		}, nil, true

	case "tool-input-delta":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeToolInputDelta,
			ID:               chunk.part.ID,
			Text:             chunk.part.Delta,
			ProviderMetadata: chunk.part.ProviderMetadata,
		}, nil, true

	case "tool-input-end":
		return &provider.StreamChunk{
			Type:             provider.ChunkTypeToolInputEnd,
			ID:               chunk.part.ID,
			ToolCall:         &types.ToolCall{ID: chunk.part.ID},
			ProviderMetadata: chunk.part.ProviderMetadata,
		}, nil, true

	case "tool-call":
		// V4: input is the raw JSON string. The older flat shape carried
		// toolCallArgs / toolCallName.
		if chunk.part.ToolName != "" || len(chunk.part.Input) > 0 {
			tc := chunk.part.toolCall()
			return &provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc}, nil, true
		}
		fallthrough

	case "tool-call-delta":
		// Parse tool call arguments if present
		var args map[string]interface{}
		if chunk.ToolCallArgs != "" {
			_ = jsonexact.Unmarshal([]byte(chunk.ToolCallArgs), &args) //nolint:errcheck
		} else if chunk.ToolCallArgsText != "" {
			_ = jsonexact.Unmarshal([]byte(chunk.ToolCallArgsText), &args) //nolint:errcheck
		}

		return &provider.StreamChunk{
			Type: provider.ChunkTypeToolCall,
			ToolCall: &types.ToolCall{
				ID:        chunk.ToolCallID,
				ToolName:  chunk.ToolCallName,
				Arguments: args,
			},
		}, nil, true

	case "tool-result":
		tr := chunk.part.toolResult()
		return &provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &tr}, nil, true

	case "tool-approval-request":
		return &provider.StreamChunk{
			Type: provider.ChunkTypeToolApprovalRequest,
			ToolApprovalRequest: &types.ToolApprovalRequestContent{
				ApprovalID: chunk.part.ApprovalID,
				ToolCallID: chunk.part.ToolCallID,
			},
		}, nil, true

	case "reasoning-file":
		fd := decodeV4FileData(chunk.part.Data, chunk.part.MediaType)
		return &provider.StreamChunk{
			Type: provider.ChunkTypeReasoningFile,
			ReasoningFileContent: &types.ReasoningFileContent{
				MediaType: chunk.part.MediaType, FileData: fd, ProviderMetadata: chunk.part.ProviderMetadata,
			},
		}, nil, true

	case "finish":
		result := &provider.StreamChunk{
			Type:             provider.ChunkTypeFinish,
			FinishReason:     chunk.FinishReason.toTypes(),
			RawFinishReason:  chunk.FinishReason.Raw,
			ProviderMetadata: chunk.ProviderMetadata,
		}
		if chunk.Usage != nil && chunk.Usage.set {
			u := chunk.Usage.usage
			result.Usage = &u
		}
		return result, nil, true

	case "source":
		sourceID := chunk.SourceID
		if sourceID == "" {
			sourceID = chunk.ID
		}
		return &provider.StreamChunk{
			Type: provider.ChunkTypeSource,
			SourceContent: &types.SourceContent{
				SourceType:       chunk.SourceType,
				ID:               sourceID,
				URL:              chunk.URL,
				MediaType:        chunk.MediaType,
				Title:            chunk.Title,
				Filename:         chunk.Filename,
				ProviderMetadata: chunk.ProviderMetadata,
			},
		}, nil, true

	case "file":
		file := &types.GeneratedFileContent{
			MediaType:        chunk.MediaType,
			URL:              chunk.URL,
			ProviderMetadata: chunk.ProviderMetadata,
			ProviderOptions:  chunk.ProviderOptions,
		}
		if len(chunk.Data) > 0 {
			var dataString string
			if json.Unmarshal(chunk.Data, &dataString) == nil {
				file.FileData = types.FileData{Type: types.FileDataTypeData, DataString: dataString, MediaType: chunk.MediaType}
			} else {
				var fileData types.FileData
				if jsonexact.Unmarshal(chunk.Data, &fileData) == nil {
					file.FileData = fileData
					file.URL = fileData.URL
				}
			}
		}
		return &provider.StreamChunk{
			Type:                 provider.ChunkTypeFile,
			GeneratedFileContent: file,
		}, nil, true

	case "custom":
		return &provider.StreamChunk{
			Type: provider.ChunkTypeCustom,
			CustomContent: &types.CustomContent{
				Kind:             chunk.Kind,
				ProviderOptions:  chunk.ProviderOptions,
				ProviderMetadata: chunk.ProviderMetadata,
			},
		}, nil, true

	case "usage":
		if chunk.Usage != nil && chunk.Usage.set {
			u := chunk.Usage.usage
			return &provider.StreamChunk{Type: provider.ChunkTypeUsage, Usage: &u}, nil, true
		}
		// Skip empty usage chunks
		return nil, nil, false

	case "error":
		if chunk.Error == nil {
			return &provider.StreamChunk{Type: provider.ChunkTypeError, Text: "stream error", Err: fmt.Errorf("stream error")}, nil, true
		}
		var code interface{}
		if len(chunk.Error.Code) > 0 {
			_ = jsonexact.Unmarshal(chunk.Error.Code, &code)
		}
		// TS parity: the Gateway's `ProviderStreamError` marker (a JS
		// Symbol.for tag set by the origin provider's createProviderStreamError)
		// never survives the JSON round trip over SSE, so on the client
		// normalizeStreamProviderError's isProviderStreamError(error) check is
		// always false for a Gateway-forwarded error. That routes it through
		// the "not already marked" branch, which sets `data` to the *entire*
		// raw error object (message/type/code/statusCode/isRetryable/data all
		// included), not just its nested `data` field — see
		// normalize-stream-provider-error.ts's `data: providerStreamError ?
		// error.data : error` and the "preserves provider type and code as
		// separate discriminators" test. Use the raw decoded map for parity
		// rather than its nested data field alone.
		var rawErr interface{} = chunk.Error
		if m, ok := chunk.raw["error"]; ok {
			rawErr = m
		}
		// The Gateway forwards an already-normalized ProviderStreamError
		// verbatim (see the Error field doc above), so its own
		// statusCode/isRetryable are used as-is (P1-1c part 2) — no
		// discriminator/inference needed, unlike a raw provider frame.
		streamErr := providererrors.NewStreamProviderError(chunk.Error.Message, "gateway", chunk.Error.Type, code, chunk.Error.StatusCode, chunk.Error.IsRetryable, rawErr)
		return &provider.StreamChunk{
			Type:        provider.ChunkTypeError,
			Text:        chunk.Error.Message,
			AbortReason: chunk.Error.Message,
			Err:         streamErr,
		}, nil, true

	case "ping":
		// TS 9754014925: the Gateway passes every server part through, so a
		// forwarded keep-alive is a { type: 'ping' } part (cr-r88-stream-to-provg 1).
		return &provider.StreamChunk{Type: provider.ChunkTypePing}, nil, true

	default:
		// Skip unknown chunk types and get next chunk
		return nil, nil, false
	}
}

// Err implements TextStream
func (s *gatewayTextStream) Err() error {
	return s.err
}

// buildRequestBody converts GenerateOptions to the request body format
func (m *LanguageModel) buildRequestBody(opts *provider.GenerateOptions, streaming bool) (map[string]interface{}, error) {
	body := make(map[string]interface{})

	// The gateway receives LanguageModelV4CallOptions: the prompt is an array of
	// role messages (system content is a plain string), and every setting
	// uses its V4 name.
	prompt, err := m.buildPromptV4(opts)
	if err != nil {
		return nil, err
	}
	body["prompt"] = prompt

	// Add temperature
	if opts.Temperature != nil {
		body["temperature"] = *opts.Temperature
	}

	// Add top-p
	if opts.TopP != nil {
		body["topP"] = *opts.TopP
	}

	// Add top-k
	if opts.TopK != nil {
		body["topK"] = *opts.TopK
	}

	// Add presence penalty
	if opts.PresencePenalty != nil {
		body["presencePenalty"] = *opts.PresencePenalty
	}

	// Add frequency penalty
	if opts.FrequencyPenalty != nil {
		body["frequencyPenalty"] = *opts.FrequencyPenalty
	}

	// Add stop sequences
	// TS forwards the call options as given: an empty list is sent.
	if opts.StopSequences != nil {
		body["stopSequences"] = opts.StopSequences
	}

	// Add max tokens
	if opts.MaxTokens != nil {
		body["maxOutputTokens"] = *opts.MaxTokens
	}

	// Add seed
	if opts.Seed != nil {
		body["seed"] = *opts.Seed
	}

	// Add response format
	if opts.ResponseFormat != nil {
		format := map[string]interface{}{
			"type": opts.ResponseFormat.Type,
		}
		if opts.ResponseFormat.Schema != nil {
			format["schema"] = opts.ResponseFormat.Schema
		}
		if opts.ResponseFormat.Name != "" {
			format["name"] = opts.ResponseFormat.Name
		}
		if opts.ResponseFormat.Description != "" {
			format["description"] = opts.ResponseFormat.Description
		}
		body["responseFormat"] = format
	}

	// Add tools (V4 function / provider tools)
	if len(opts.Tools) > 0 {
		tools := make([]map[string]interface{}, 0, len(opts.Tools))
		for _, tool := range opts.Tools {
			toolMap := map[string]interface{}{"name": tool.Name}
			if providerutils.IsProviderToolType(tool) {
				toolMap["type"] = types.ToolTypeProviderDefined
				toolMap["id"] = providerutils.ProviderToolID(tool)
				if tool.ProviderArgs != nil {
					toolMap["args"] = tool.ProviderArgs
				} else {
					toolMap["args"] = map[string]interface{}{}
				}
				tools = append(tools, toolMap)
				continue
			}
			toolMap["type"] = "function"
			if tool.Description != "" {
				toolMap["description"] = tool.Description
			}
			toolMap["inputSchema"] = gatewayInputSchema(tool.Parameters)
			if tool.Strict != nil {
				toolMap["strict"] = *tool.Strict
			}
			// TS passes the tool as given: an empty list is sent too.
			if tool.InputExamples != nil {
				toolMap["inputExamples"] = tool.InputExamples
			}
			// LanguageModelV4FunctionTool.providerOptions: TS sends the
			// tool's provider options (e.g. a cacheControl) to the gateway.
			if po, ok := tool.ProviderOptions.(map[string]interface{}); ok {
				if po = gatewayWireProviderOptions(po); len(po) > 0 {
					toolMap["providerOptions"] = po
				}
			}
			tools = append(tools, toolMap)
		}
		body["tools"] = tools
	}

	// Add tool choice
	if err := providerprompt.ValidateToolChoiceType(opts.Tools, opts.ToolChoice); err != nil {
		return nil, err
	}
	if opts.ToolChoice.Type != "" {
		choice := map[string]interface{}{"type": string(opts.ToolChoice.Type)}
		if opts.ToolChoice.Type == types.ToolChoiceTool {
			choice["toolName"] = opts.ToolChoice.ToolName
		}
		body["toolChoice"] = choice
	}

	if opts.Reasoning != nil {
		body["reasoning"] = string(*opts.Reasoning)
	}
	if streaming {
		// TS streamText always passes includeRawChunks (default false).
		body["includeRawChunks"] = opts.IncludeRawChunks
	} else if opts.IncludeRawChunks {
		body["includeRawChunks"] = true
	}

	// TS getArgs sends the call options as given (minus abortSignal): a
	// caller's empty headers map is sent as {}.
	if opts.Headers != nil {
		body["headers"] = opts.Headers
	}

	// TS forwards the call's providerOptions as given: a caller's empty map
	// is sent as {}; only an omitted map (with no config gateway options) is
	// left out.
	if err := checkWireProviderOptions(opts.ProviderOptions); err != nil {
		return nil, err
	}
	if providerOptions := m.providerOptions(opts); providerOptions != nil {
		body["providerOptions"] = providerOptions
	}

	return body, nil
}

func (m *LanguageModel) providerOptions(opts *provider.GenerateOptions) map[string]interface{} {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	// Typed-option ruling: Go-typed option literals (a GatewayProviderOptions
	// value, map[string]string, ...) are read in their JSON form, so they merge
	// with the config options like TS values. The options are forwarded as
	// given (TS getArgs): a gateway.serviceTier does not remove another
	// provider's tier option; the Gateway applies the override server-side.
	callerOptions := providerutils.NormalizeOptionsJSON(gatewayWireProviderOptions(opts.ProviderOptions))
	configGatewayOptions := m.provider.configGatewayProviderOptions()
	if callerOptions == nil && configGatewayOptions == nil {
		return nil
	}
	providerOptions := cloneProviderOptions(callerOptions)
	if len(configGatewayOptions) > 0 {
		providerOptions["gateway"] = configGatewayOptions
	}
	if gatewayOptions, ok := callerOptions["gateway"]; ok {
		if configGatewayOptions == nil {
			providerOptions["gateway"] = gatewayOptions
			return providerOptions
		}
		if callerGatewayOptions, ok := gatewayOptions.(map[string]interface{}); ok {
			merged := cloneMapStringInterface(configGatewayOptions)
			for k, v := range callerGatewayOptions {
				merged[k] = v
			}
			providerOptions["gateway"] = merged
		} else {
			providerOptions["gateway"] = gatewayOptions
		}
	}
	return providerOptions
}

func (p *Provider) configGatewayProviderOptions() map[string]interface{} {
	out := map[string]interface{}{}
	if p.config.DisallowPromptTraining {
		out["disallowPromptTraining"] = true
	}
	if p.config.QuotaEntityID != "" {
		out["quotaEntityId"] = p.config.QuotaEntityID
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneProviderOptions(in map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range in {
		if nested, ok := v.(map[string]interface{}); ok {
			out[k] = cloneMapStringInterface(nested)
		} else {
			out[k] = v
		}
	}
	return out
}

func cloneMapStringInterface(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// convertContentPart converts a content part to the gateway format
func (m *LanguageModel) convertContentPart(part types.ContentPart) (map[string]interface{}, error) {
	switch v := part.(type) {
	case types.TextContent:
		result := map[string]interface{}{
			"type": "text",
			"text": v.Text,
		}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.ImageContent:
		// V4 has no image part: images are file parts with an image media type.
		mediaType := v.MimeType
		if mediaType == "" {
			mediaType = "image" // TS: part.mediaType ?? 'image'
		}
		result := map[string]interface{}{"type": "file", "mediaType": mediaType}
		if v.URL != "" {
			result["data"] = map[string]interface{}{"type": "url", "url": v.URL}
		} else {
			result["data"] = map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(v.Image)}
		}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.FileContent:
		data, err := gatewayFileDataMap(v.FileData, v.Data, v.URL, v.Reference, v.Text)
		if err != nil {
			return nil, err
		}
		result := map[string]interface{}{
			"type": "file",
			"data": data,
		}

		mediaType := v.MediaType
		if mediaType == "" {
			mediaType = v.MimeType
		}
		if mediaType != "" {
			result["mediaType"] = mediaType
		}
		if v.Filename != "" {
			result["filename"] = v.Filename
		}
		addProviderOptions(result, v.ProviderOptions)

		return result, nil

	case types.ReasoningFileContent:
		data, err := gatewayFileDataMap(v.FileData, v.Data, "", "", "")
		if err != nil {
			return nil, err
		}
		result := map[string]interface{}{
			"type":      "reasoning-file",
			"data":      data,
			"mediaType": v.MediaType,
		}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.ToolResultContent:
		return gatewayToolResultMap(v)

	case types.ReasoningContent:
		result := map[string]interface{}{"type": "reasoning", "text": v.Text}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.ToolCallContent:
		input := gatewayToolCallInput(v.Input, v.Arguments)
		result := map[string]interface{}{
			"type":       "tool-call",
			"toolCallId": v.ToolCallID,
			"toolName":   v.ToolName,
			"input":      input,
		}
		if v.ProviderExecuted {
			result["providerExecuted"] = true
		}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.CustomContent:
		result := map[string]interface{}{"type": "custom", "kind": v.Kind}
		addProviderOptions(result, v.ProviderOptions)
		return result, nil

	case types.ToolApprovalResponseContent:
		result := map[string]interface{}{"type": "tool-approval-response", "approvalId": v.ApprovalID, "approved": v.Approved}
		if v.HasReason() {
			result["reason"] = v.Reason
		}
		return result, nil

	case types.ToolApprovalRequestContent:
		return nil, nil // not part of the V4 prompt

	default:
		return nil, fmt.Errorf("unsupported content part type: %s", part.ContentType())
	}
}

func gatewayFileDataMap(fileData types.FileData, legacyData []byte, legacyURL, legacyReference, legacyText string) (map[string]interface{}, error) {
	fileType := fileData.Type
	switch {
	case fileType == "" && fileData.DataString != "":
		fileType = types.FileDataTypeData
	case fileType == "" && len(fileData.Data) > 0:
		fileType = types.FileDataTypeData
	case fileType == "" && len(legacyData) > 0:
		fileType = types.FileDataTypeData
	case fileType == "" && fileData.URL != "":
		fileType = types.FileDataTypeURL
	case fileType == "" && legacyURL != "":
		fileType = types.FileDataTypeURL
	case fileType == "" && len(fileData.Reference) > 0:
		fileType = types.FileDataTypeReference
	case fileType == "" && legacyReference != "":
		fileType = types.FileDataTypeReference
	case fileType == "" && fileData.Text != "":
		fileType = types.FileDataTypeText
	case fileType == "" && legacyText != "":
		fileType = types.FileDataTypeText
	}

	switch fileType {
	case types.FileDataTypeData, "":
		dataString := fileData.DataString
		if dataString == "" {
			data := fileData.Data
			if len(data) == 0 {
				data = legacyData
			}
			dataString = base64.StdEncoding.EncodeToString(data)
		}
		return map[string]interface{}{"type": "data", "data": dataString}, nil
	case types.FileDataTypeURL:
		url := fileData.URL
		if url == "" {
			url = legacyURL
		}
		return map[string]interface{}{"type": "url", "url": url}, nil
	case types.FileDataTypeReference:
		reference := fileData.Reference
		if len(reference) == 0 && legacyReference != "" {
			reference = types.ProviderReference{"provider": legacyReference}
		}
		return map[string]interface{}{"type": "reference", "reference": reference}, nil
	case types.FileDataTypeText:
		text := fileData.Text
		if text == "" {
			text = legacyText
		}
		return map[string]interface{}{"type": "text", "text": text}, nil
	default:
		return nil, fmt.Errorf("unsupported file data type: %s", fileType)
	}
}

func gatewayToolResultMap(part types.ToolResultContent) (map[string]interface{}, error) {
	result := map[string]interface{}{
		"type":       "tool-result",
		"toolCallId": part.ToolCallID,
		"toolName":   part.ToolName,
	}
	// LanguageModelV4ToolResultPart carries only toolCallId, toolName, output
	// and providerOptions.
	addProviderOptions(result, part.ProviderOptions)

	switch {
	case part.Output != nil:
		output, err := gatewayToolResultOutputMap(*part.Output)
		if err != nil {
			return nil, err
		}
		result["output"] = output
	case part.Error != "":
		result["output"] = map[string]interface{}{"type": "error-text", "value": part.Error}
	case part.Result != nil:
		result["output"] = map[string]interface{}{"type": "json", "value": part.Result}
	}

	return result, nil
}

func gatewayToolResultOutputMap(output types.ToolResultOutput) (map[string]interface{}, error) {
	result := map[string]interface{}{"type": string(output.Type)}
	switch output.Type {
	case types.ToolResultOutputExecutionDenied, types.ToolResultOutputContent:
		// execution-denied is {type, reason?}; content is set below.
		if output.Value != nil {
			result["value"] = output.Value
		}
	default:
		// TS text/json/error-text/error-json outputs always carry value; a
		// tool that returned nothing is {type: "json", value: null}
		// (createToolModelOutput toJSONValue(undefined)), which the gateway
		// schema requires.
		result["value"] = output.Value
	}
	if output.HasReason() {
		result["reason"] = output.Reason
	}
	addProviderOptions(result, output.ProviderOptions)

	// A content output's value is its part array, [] when empty (TS).
	if len(output.Content) > 0 || (output.Type == types.ToolResultOutputContent && output.Value == nil) {
		content := make([]map[string]interface{}, 0, len(output.Content))
		for _, block := range output.Content {
			converted, err := gatewayToolResultContentBlockMap(block)
			if err != nil {
				return nil, err
			}
			content = append(content, converted)
		}
		result["value"] = content
	}
	return result, nil
}

func gatewayToolResultContentBlockMap(block types.ToolResultContentBlock) (map[string]interface{}, error) {
	switch b := block.(type) {
	case types.TextContentBlock:
		result := map[string]interface{}{"type": "text", "text": b.Text}
		addProviderOptions(result, b.ProviderOptions)
		return result, nil
	case types.ImageContentBlock:
		// V4 has no image tool-output part: images are file parts.
		mediaType := b.MediaType
		if mediaType == "" {
			mediaType = "image"
		}
		result := map[string]interface{}{
			"type":      "file",
			"data":      map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(b.Data)},
			"mediaType": mediaType,
		}
		addProviderOptions(result, b.ProviderOptions)
		return result, nil
	case types.FileContentBlock:
		data, err := gatewayFileDataMap(b.FileData, b.Data, b.URL, b.Reference, b.Text)
		if err != nil {
			return nil, err
		}
		result := map[string]interface{}{
			"type": "file",
			"data": data,
		}
		if b.MediaType != "" {
			result["mediaType"] = b.MediaType
		}
		if b.Filename != "" {
			result["filename"] = b.Filename
		}
		addProviderOptions(result, b.ProviderOptions)
		return result, nil
	case types.CustomContentBlock:
		return map[string]interface{}{
			"type":            "custom",
			"providerOptions": gatewayWireProviderOptions(b.ProviderOptions),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported tool result content block type: %s", block.ToolResultContentType())
	}
}

func addProviderOptions(result map[string]interface{}, options map[string]interface{}) {
	options = gatewayWireProviderOptions(options)
	if len(options) > 0 {
		result["providerOptions"] = options
	}
}

// getModelConfigHeaders returns headers specific to the gateway model configuration
func (m *LanguageModel) getModelConfigHeaders(streaming bool) map[string]string {
	return map[string]string{
		"ai-language-model-specification-version": "4",
		"ai-language-model-id":                    m.modelID,
		"ai-language-model-streaming":             fmt.Sprintf("%t", streaming),
	}
}

func (m *LanguageModel) handleErrorWithContext(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	// Caller cancellation is not a gateway failure (TS 9ca8bcf731).
	if isGatewayCallerCancellation(ctx, err) {
		return err
	}

	// Check if it's a timeout error and convert to GatewayTimeoutError
	if gatewayerrors.IsTimeoutError(err) {
		return gatewayerrors.ConvertToGatewayTimeoutError(err, "gateway")
	}

	if ge, ok := gatewayErrorIn(err); ok {
		return ge
	}

	if converted, ok := m.provider.gatewayInvalidJSONError(ctx, err); ok {
		return converted
	}

	// Check if it's already a provider error
	if providererrors.IsProviderError(err) {
		return err
	}

	var httpStatusErr *internalhttp.HTTPStatusError
	if errors.As(err, &httpStatusErr) {
		return m.provider.gatewayAPIErrorWithContext(ctx, httpStatusErr.Response())
	}

	return m.provider.gatewayUnknownError(err)
}

// gatewayInputSchema returns a tool's JSON schema, defaulting to an empty
// object schema like TS (inputSchema is required there).
func gatewayInputSchema(parameters interface{}) interface{} {
	if parameters == nil {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	}
	return parameters
}

// buildPromptV4 converts the SDK prompt into the LanguageModelV4Prompt the
// gateway expects: system content is a string; user parts are text/file;
// assistant parts are text/file/reasoning/tool-call/...; tool messages carry
// tool-result / tool-approval-response parts.
func (m *LanguageModel) buildPromptV4(opts *provider.GenerateOptions) ([]map[string]interface{}, error) {
	var prompt []map[string]interface{}
	if opts.Prompt.System != "" {
		prompt = append(prompt, map[string]interface{}{"role": "system", "content": opts.Prompt.System})
	}
	if opts.Prompt.IsSimple() {
		prompt = append(prompt, map[string]interface{}{
			"role":    "user",
			"content": []map[string]interface{}{{"type": "text", "text": opts.Prompt.Text}},
		})
		return prompt, nil
	}
	for _, msg := range opts.Prompt.Messages {
		message := map[string]interface{}{"role": string(msg.Role)}
		if msgOptions := gatewayWireProviderOptions(msg.ProviderOptions); len(msgOptions) > 0 {
			message["providerOptions"] = msgOptions
		}
		if msg.Role == types.RoleSystem {
			var text strings.Builder
			for _, part := range msg.Content {
				if t, ok := part.(types.TextContent); ok {
					text.WriteString(t.Text)
				}
			}
			message["content"] = text.String()
			prompt = append(prompt, message)
			continue
		}
		content := make([]map[string]interface{}, 0, len(msg.Content))
		hasToolCallPart := false
		for _, part := range msg.Content {
			if _, ok := part.(types.ToolCallContent); ok {
				hasToolCallPart = true
			}
			contentPart, err := m.convertContentPart(part)
			if err != nil {
				return nil, err
			}
			if contentPart != nil {
				content = append(content, contentPart)
			}
		}
		if msg.Role == types.RoleAssistant && !hasToolCallPart {
			for _, tc := range msg.ToolCalls {
				part := map[string]interface{}{"type": "tool-call", "toolCallId": tc.ID, "toolName": tc.ToolName, "input": gatewayToolCallInput(tc.RawArguments, tc.Arguments)}
				if tc.ProviderExecuted {
					part["providerExecuted"] = true
				}
				content = append(content, part)
			}
		}
		message["content"] = content
		prompt = append(prompt, message)
	}
	return prompt, nil
}

// gatewayToolCallInput is the `input` of an assistant tool-call part: the
// parsed JSON the call arrived with, in its wire key order (TS keeps the
// parsed object's insertion order); a Go map has no order, so it is sorted.
func gatewayToolCallInput(raw string, args map[string]interface{}) interface{} {
	if raw != "" && json.Valid([]byte(raw)) {
		return json.RawMessage(providerutils.CompactJSON(json.RawMessage(raw)))
	}
	if args == nil {
		return map[string]interface{}{}
	}
	return args
}

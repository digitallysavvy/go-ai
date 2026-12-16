package huggingface

import (
	"encoding/json"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// hfStream implements provider.TextStream for the Hugging Face Responses
// API's SSE stream, mirroring TS doStream's TransformStream: it reads one
// SSE event per iteration and emits zero or more LanguageModelV4StreamPart
// (StreamChunk) values, finishing with a single "finish" chunk once the
// underlying HTTP body is exhausted (TS's flush()).
type hfStream struct {
	reader io.ReadCloser
	parser *streaming.SSEParser

	warnings     []types.Warning
	providerName string

	pending         []*provider.StreamChunk
	streamStartSent bool
	finished        bool
	// closed is set by Close, which may run on another goroutine while
	// Next is consuming the stream (StreamTextResult.Close); finished is
	// only touched by the goroutine calling Next.
	closed atomic.Bool
	err    error

	responseID      string
	finishReason    types.FinishReason
	rawFinishReason string
	usage           *hfUsage

	// requestBody/responseHeaders expose the raw request body and response
	// headers to pkg/ai/stream.go via the optional StreamRequestBody
	// interface and the response-metadata chunk respectively.
	requestBody     interface{}
	responseHeaders map[string]string
}

// newHFStream creates a new Hugging Face Responses SSE stream wrapper.
func newHFStream(reader io.ReadCloser, warnings []types.Warning, providerName string) *hfStream {
	return &hfStream{
		reader:       reader,
		parser:       streaming.NewSSEParser(reader),
		warnings:     warnings,
		providerName: providerName,
		finishReason: types.FinishReasonInterrupted,
	}
}

// RequestBody implements provider.StreamRequestBody.
func (s *hfStream) RequestBody() interface{} { return s.requestBody }

// Close implements provider.TextStream.
func (s *hfStream) Close() error {
	s.closed.Store(true)
	return s.reader.Close()
}

// Err implements provider.TextStream.
func (s *hfStream) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// Next implements provider.TextStream.
func (s *hfStream) Next() (*provider.StreamChunk, error) {
	// A closed stream serves nothing more, not even chunks it had queued.
	if s.closed.Load() {
		return nil, io.EOF
	}
	if len(s.pending) > 0 {
		chunk := s.pending[0]
		s.pending = s.pending[1:]
		return chunk, nil
	}

	if !s.streamStartSent {
		s.streamStartSent = true
		return &provider.StreamChunk{Type: provider.ChunkTypeStreamStart, Warnings: s.warnings}, nil
	}

	if s.finished {
		// a failure stays the stream's answer: do not turn it into a clean end
		if s.err != nil {
			return nil, s.err
		}
		return nil, io.EOF
	}

	for {
		event, err := s.parser.Next()
		if err != nil {
			s.finished = true
			if errwalk.Is(err, io.EOF) {
				return s.buildFinishChunk(), nil
			}
			s.err = err
			return nil, err
		}
		if streaming.IsStreamDone(event) {
			// TS parseJsonEventStream drops the [DONE] frame and keeps reading;
			// the finish part comes at the end of the body (the io.EOF branch
			// above).
			continue
		}

		chunk, err := s.handleEvent(event.Data)
		if err != nil {
			s.finished = true
			s.err = err
			return nil, err
		}
		if chunk != nil {
			return chunk, nil
		}
		// No chunk for this event (e.g. response.completed, an unrecognized
		// item/event type) -- continue reading the next SSE event, matching
		// TS's transform() returning without calling controller.enqueue().
	}
}

// handleEvent processes one SSE event's raw JSON data and returns the
// StreamChunk to emit (nil if the event produces no chunk). Additional
// chunks beyond the first are queued on s.pending.
func (s *hfStream) handleEvent(data string) (*provider.StreamChunk, error) {
	var raw map[string]interface{}
	if err := jsonexact.Unmarshal([]byte(data), &raw); err != nil {
		// Mirrors TS's `if (!chunk.success) { ... enqueue({type:'error', error: chunk.error}); return; }`
		s.finishReason = types.FinishReasonError
		s.rawFinishReason = ""
		msg, perr := providerutils.ChunkParseFailure(data, err)
		return &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: msg,
			Err:  perr,
		}, nil
	}

	// TS huggingfaceResponsesChunkSchema ends in `z.object({type: z.string()})
	// .loose()`: every frame must be an object with a string `type`, anything
	// else fails the parse and becomes an error part.
	if _, ok := raw["type"].(string); !ok {
		msg, perr := providerutils.CheckTypedFrame(data)
		s.finishReason = types.FinishReasonError
		s.rawFinishReason = ""
		return &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: msg,
			Err:  perr,
		}, nil
	}

	if streamErr := createHFStreamError(raw, s.providerName); streamErr != nil {
		s.finishReason = types.FinishReasonError
		if streamErr.Code != nil {
			// TS String(streamError.code): JS number text (1000000, not 1e+06).
			s.rawFinishReason = providerutils.JSString(streamErr.Code)
		} else {
			s.rawFinishReason = streamErr.Type
		}
		return &provider.StreamChunk{
			Type: provider.ChunkTypeError,
			Text: streamErr.Message,
			Err:  streamErr,
		}, nil
	}

	// A frame with a string type always passes TS's chunk schema (its last
	// member is the loose {type} fallback), and transform then reads the
	// members as sent: keep what decodes (a fractional count truncated into
	// the int fields) instead of skipping the frame.
	var event hfStreamEvent
	// A member that is not an object decodes as an empty struct: TS reads
	// undefined from each of its fields (no TypeError).
	_ = providerutils.UnmarshalChunk([]byte(data), &event)

	// TS reads value.response.* / value.item.* of a frame that matched the
	// loose {type} fallback member: a missing or null member is a TypeError
	// that errors the stream.
	switch event.Type {
	case "response.created", "response.completed":
		if err := hfMemberTypeError(raw, "response", "id"); err != nil {
			return nil, err
		}
	case "response.output_item.added", "response.output_item.done":
		if err := hfMemberTypeError(raw, "item", "type"); err != nil {
			return nil, err
		}
	}

	switch event.Type {
	case "response.created":
		if event.Response != nil {
			s.responseID = event.Response.ID
			return &provider.StreamChunk{
				Type: provider.ChunkTypeResponseMetadata,
				ResponseMetadata: &provider.ResponseMetadata{
					ID:        event.Response.ID,
					Timestamp: hfStreamCreatedTimestamp(event.Response.CreatedAt),
					ModelID:   event.Response.Model,
					Headers:   s.responseHeaders,
				},
			}, nil
		}
		return nil, nil

	case "response.output_item.added":
		if event.Item == nil {
			return nil, nil
		}
		switch event.Item.Type {
		case "message":
			if event.Item.Role == "assistant" {
				return &provider.StreamChunk{
					Type:             provider.ChunkTypeTextStart,
					ID:               event.Item.ID,
					ProviderMetadata: hfItemMetadata(event.Item.ID),
				}, nil
			}
		case "function_call":
			return &provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputStart,
				ToolCall: &types.ToolCall{ID: event.Item.CallID, ToolName: event.Item.Name},
			}, nil
		case "reasoning":
			return &provider.StreamChunk{
				Type:             provider.ChunkTypeReasoningStart,
				ID:               event.Item.ID,
				ProviderMetadata: hfItemMetadata(event.Item.ID),
			}, nil
		}
		return nil, nil

	case "response.output_item.done":
		if event.Item == nil {
			return nil, nil
		}
		switch event.Item.Type {
		case "message":
			if event.Item.Role == "assistant" {
				return &provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: event.Item.ID}, nil
			}
		case "function_call":
			var args map[string]interface{}
			_ = jsonexact.Unmarshal([]byte(event.Item.Arguments), &args) //nolint:errcheck

			extra := []*provider.StreamChunk{
				{
					Type: provider.ChunkTypeToolCall,
					ToolCall: &types.ToolCall{
						ID:           event.Item.CallID,
						ToolName:     event.Item.Name,
						Arguments:    args,
						RawArguments: event.Item.Arguments,
					},
				},
			}
			if event.Item.Output != "" {
				extra = append(extra, &provider.StreamChunk{
					Type: provider.ChunkTypeToolResult,
					ToolResult: &types.ToolResult{
						ToolCallID: event.Item.CallID,
						ToolName:   event.Item.Name,
						Result:     event.Item.Output,
					},
				})
			}
			s.pending = append(s.pending, extra...)
			return &provider.StreamChunk{
				Type:     provider.ChunkTypeToolInputEnd,
				ToolCall: &types.ToolCall{ID: event.Item.CallID},
			}, nil
		}
		return nil, nil

	case "response.completed":
		if event.Response != nil {
			s.responseID = event.Response.ID
			reason := "stop"
			if event.Response.IncompleteDetails != nil && event.Response.IncompleteDetails.Reason != nil {
				reason = *event.Response.IncompleteDetails.Reason
				s.rawFinishReason = reason
			} else {
				s.rawFinishReason = ""
			}
			s.finishReason = mapHuggingFaceResponsesFinishReason(reason)
			if event.Response.Usage != nil {
				s.usage = event.Response.Usage
			}
		}
		return nil, nil

	case "response.reasoning_text.delta":
		return &provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: event.ItemID, Reasoning: event.Delta}, nil

	case "response.reasoning_text.done":
		return &provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: event.ItemID}, nil

	case "response.output_text.delta":
		return &provider.StreamChunk{Type: provider.ChunkTypeText, ID: event.ItemID, Text: event.Delta}, nil

	default:
		return nil, nil
	}
}

// hfMemberTypeError is the TypeError TS raises reading property prop of a
// missing (undefined) or null frame member key; nil when the member is set.
func hfMemberTypeError(raw map[string]interface{}, key, prop string) error {
	v, ok := raw[key]
	if ok && v != nil {
		return nil
	}
	what := "undefined"
	if ok {
		what = "null"
	}
	return fmt.Errorf("Cannot read properties of %s (reading '%s')", what, prop) //nolint:staticcheck // ST1005: TypeError text from TS
}

// buildFinishChunk mirrors TS's flush(): always exactly one terminal
// "finish" chunk carrying the finishReason/usage/providerMetadata state
// accumulated across every event seen so far.
func (s *hfStream) buildFinishChunk() *provider.StreamChunk {
	var responseID interface{}
	if s.responseID != "" {
		responseID = s.responseID
	}
	meta, _ := jsonstr.Marshal(map[string]interface{}{
		hfProviderOptionsKey: map[string]interface{}{"responseId": responseID},
	})
	usage := convertHuggingFaceResponsesUsage(s.usage)
	return &provider.StreamChunk{
		Type:             provider.ChunkTypeFinish,
		FinishReason:     s.finishReason,
		RawFinishReason:  s.rawFinishReason,
		Usage:            &usage,
		ProviderMetadata: meta,
	}
}

// createHFStreamError mirrors TS createHuggingFaceResponsesStreamError. It
// inspects the raw decoded event for a `type: "error"` or `type:
// "response.failed"` envelope carrying a `message` string, and if found
// returns a *providererrors.StreamProviderError with Data set to the whole
// raw event (matching TS's `data: event`). Returns nil when the event isn't
// a recognized stream error shape.
func createHFStreamError(raw map[string]interface{}, providerName string) *providererrors.StreamProviderError {
	outerType, _ := raw["type"].(string)
	if outerType != "error" && outerType != "response.failed" {
		return nil
	}

	var details map[string]interface{}
	switch outerType {
	case "response.failed":
		if resp, ok := raw["response"].(map[string]interface{}); ok {
			if errObj, ok := resp["error"].(map[string]interface{}); ok {
				details = errObj
			}
		}
	case "error":
		if errObj, ok := raw["error"].(map[string]interface{}); ok {
			details = errObj
		} else {
			details = raw
		}
	}

	if details == nil {
		return nil
	}
	message, ok := details["message"].(string)
	if !ok { // TS typeof details.message !== 'string'; an empty message is still an error
		return nil
	}

	var code interface{}
	switch c := details["code"].(type) {
	case string:
		code = c
	case float64:
		code = c
	}

	return providererrors.NewStreamProviderError(message, providerName, outerType, code, nil, nil, raw)
}

// hfStreamCreatedTimestamp is TS new Date(value.response.created_at * 1000)
// for a response.created chunk. The chunk union ends in a loose fallback, so
// the value is not validated: a number is the timestamp, null is the epoch
// (null * 1000 is 0), and an absent or non-numeric one is an Invalid Date
// (no timestamp).
func hfStreamCreatedTimestamp(raw json.RawMessage) time.Time {
	if len(raw) == 0 {
		return time.Time{}
	}
	var v *float64
	if json.Unmarshal(raw, &v) != nil {
		return time.Time{}
	}
	if v == nil {
		return time.UnixMilli(0).UTC()
	}
	return hfCreatedTimestamp(*v)
}

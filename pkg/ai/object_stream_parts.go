package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ObjectStreamPartType is the type of an ObjectStreamPart (TS
// ObjectStreamPart['type']).
type ObjectStreamPartType string

// Object stream part types.
const (
	ObjectStreamPartObject    ObjectStreamPartType = "object"
	ObjectStreamPartTextDelta ObjectStreamPartType = "text-delta"
	ObjectStreamPartError     ObjectStreamPartType = "error"
	ObjectStreamPartFinish    ObjectStreamPartType = "finish"
)

// ObjectStreamPart is one part of StreamObject's full stream (TS
// ObjectStreamPart). Object is set on an "object" part, TextDelta on a
// "text-delta" part, Error on an "error" part, and FinishReason, Usage,
// Response and ProviderMetadata on the "finish" part.
type ObjectStreamPart struct {
	Type             ObjectStreamPartType
	Object           interface{}
	TextDelta        string
	Error            error
	FinishReason     types.FinishReason
	Usage            types.Usage
	Response         GenerateStepResponse
	ProviderMetadata map[string]interface{}
}

// FullStream returns the parts of the object stream StreamObject recorded, in
// order (TS result.fullStream). StreamObject is not lazy: the parts are a
// record of the finished stream; OnStreamPart receives them as they happen.
// A GenerateObject result has none.
func (r *GenerateObjectResult) FullStream() []ObjectStreamPart {
	if r == nil {
		return nil
	}
	return append([]ObjectStreamPart(nil), r.streamParts...)
}

// TextStream returns the text deltas of the object stream (TS
// result.textStream): the JSON text of each new partial object, and in array
// mode only complete elements ("[", then the elements, then "]").
func (r *GenerateObjectResult) TextStream() []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, part := range r.streamParts {
		if part.Type == ObjectStreamPartTextDelta {
			out = append(out, part.TextDelta)
		}
	}
	return out
}

// ElementStream returns the array elements of an array-mode StreamObject
// result one by one, in the order they were completed (TS
// result.elementStream). TS throws UnsupportedFunctionalityError for the other
// modes; ElementStream returns an error there.
func (r *GenerateObjectResult) ElementStream() ([]interface{}, error) {
	if r == nil || r.outputMode != ObjectModeArray {
		return nil, fmt.Errorf("element streams are only supported in array mode")
	}
	var out []interface{}
	published := 0
	for _, part := range r.streamParts {
		if part.Type != ObjectStreamPartObject {
			continue
		}
		array, ok := part.Object.([]interface{})
		if !ok {
			return nil, fmt.Errorf("element streams are only supported in array mode")
		}
		for ; published < len(array); published++ {
			out = append(out, array[published])
		}
	}
	return out, nil
}

// textStreamChunks replays the text deltas as text chunks.
func (r *GenerateObjectResult) textStreamChunks() provider.TextStream {
	deltas := r.TextStream()
	chunks := make([]provider.StreamChunk, 0, len(deltas))
	for _, delta := range deltas {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, Text: delta})
	}
	return SimulateReadableStream(chunks, 0)
}

// ToTextStreamResponse returns an HTTP response whose body is the text stream
// (TS result.toTextStreamResponse): status 200 and Content-Type text/plain;
// charset=utf-8 unless init overrides them.
func (r *GenerateObjectResult) ToTextStreamResponse(ctx context.Context, init *TextStreamResponseInit) (*http.Response, error) {
	if r == nil {
		return nil, fmt.Errorf("result is required")
	}
	return CreateTextStreamResponseFromStream(ctx, r.textStreamChunks(), init)
}

// PipeTextStreamToResponse writes the text stream to w (TS
// result.pipeTextStreamToResponse). When w is an http.ResponseWriter it first
// writes status 200 and Content-Type text/plain; charset=utf-8, unless init
// overrides them.
func (r *GenerateObjectResult) PipeTextStreamToResponse(ctx context.Context, w io.Writer, init *TextStreamResponseInit) error {
	if r == nil {
		return fmt.Errorf("result is required")
	}
	if w == nil {
		return fmt.Errorf("writer is required")
	}
	status, _, headers := textStreamResponseHead(init)
	writeResponseHead(w, status, headers)
	return PipeTextStreamToWriter(ctx, r.textStreamChunks(), w)
}

// ToJSONResponse returns an HTTP response whose body is the generated value
// as JSON (TS generateObject result.toJsonResponse): status 200 and
// Content-Type application/json; charset=utf-8 unless init overrides them.
// The value is Object, or Array in array mode, or EnumValue in enum mode.
// TS JSON.stringify(undefined) has no text; a nil value is "null" here.
func (r *GenerateObjectResult) ToJSONResponse(init *TextStreamResponseInit) (*http.Response, error) {
	if r == nil {
		return nil, fmt.Errorf("result is required")
	}
	body, err := jsonstr.Marshal(objectResultValue(r.outputMode, r))
	if err != nil {
		return nil, err
	}
	status, statusText, headers := textStreamResponseHead(init)
	if init == nil || !initSetsHeader(init, "Content-Type") {
		headers.Set("Content-Type", "application/json; charset=utf-8")
	}
	return &http.Response{
		StatusCode:    status,
		Status:        statusText,
		Header:        headers,
		Body:          io.NopCloser(strings.NewReader(string(body))),
		ContentLength: int64(len(body)),
	}, nil
}

// initSetsHeader reports whether init gives a value for name through Headers
// or HeaderValues, in any key spelling (TS prepareHeaders reads the merged
// header set).
func initSetsHeader(init *TextStreamResponseInit, name string) bool {
	if hasHeader(init.Headers, name) {
		return true
	}
	for key, values := range init.HeaderValues {
		if len(values) > 0 && http.CanonicalHeaderKey(key) == http.CanonicalHeaderKey(name) {
			return true
		}
	}
	return false
}

func hasHeader(headers map[string]string, name string) bool {
	for key := range headers {
		if http.CanonicalHeaderKey(key) == http.CanonicalHeaderKey(name) {
			return true
		}
	}
	return false
}

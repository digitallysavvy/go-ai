package anthropic

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/eventstream"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// EventStreamDecoder decodes the AWS event-stream binary format used by
// Bedrock's invoke-with-response-stream action. It is a thin adapter over the
// shared pkg/providers/bedrock/eventstream decoder (built for WG-B1's
// Converse rewrite), so Bedrock-Anthropic and the Converse client share a
// single, hardened implementation: prelude/message CRC verification, a
// "N buffered bytes remain" truncated-frame error, and decode errors are
// always surfaced rather than silently dropped (TS rows 1ac9af8 / e0776b9).
type EventStreamDecoder struct {
	decoder *eventstream.Decoder
}

// NewEventStreamDecoder creates a new event stream decoder.
func NewEventStreamDecoder(r io.Reader) *EventStreamDecoder {
	return &EventStreamDecoder{decoder: eventstream.NewDecoder(r)}
}

// EventStreamEvent represents a decoded event from the stream.
type EventStreamEvent struct {
	MessageType   string // "event" or "exception"
	EventType     string // ":event-type" header, e.g. "chunk", "messageStop"
	ExceptionType string // ":exception-type" header, e.g. "throttlingException"
	Data          string // Event payload as a JSON string
	// HasEventType / HasExceptionType report whether the header was
	// present (an empty value included).
	HasEventType     bool
	HasExceptionType bool
}

// ReadEvent reads and decodes a single event from the stream.
// Returns io.EOF when the stream is complete.
func (d *EventStreamDecoder) ReadEvent() (*EventStreamEvent, error) {
	event, err := d.decoder.Next()
	if err != nil {
		return nil, err
	}
	return &EventStreamEvent{
		MessageType:   event.MessageType,
		EventType:     event.EventType,
		ExceptionType: event.ExceptionType,
		// TS createAmazonBedrockEventStreamDecoder: textDecoder.decode(body).
		Data:             prompt.DecodeUTF8Text(event.Data),
		HasEventType:     event.HasEventType,
		HasExceptionType: event.HasExceptionType,
	}, nil
}

// transformStreamBody is anthropic.Config.TransformStreamBody: TS
// createAmazonBedrockAnthropicFetch converts only a response whose content
// type includes application/vnd.amazon.eventstream (any other body reaches
// the SSE parser as is) and reports the converted response with
// content-type text/event-stream, so header is updated in place.
func transformStreamBody(body io.ReadCloser, header http.Header) io.ReadCloser {
	// TS response.headers.get('content-type'): repeated values joined by ", ".
	if !strings.Contains(strings.Join(header.Values("Content-Type"), ", "), "application/vnd.amazon.eventstream") {
		return body
	}
	if header != nil {
		header.Set("Content-Type", "text/event-stream")
	}
	return transformEventStreamToSSE(body, header)
}

// transformEventStreamToSSE wraps a Bedrock event-stream response body,
// producing a text/event-stream-formatted reader for the shared Anthropic SSE
// parser. Mirrors amazon-bedrock-anthropic-fetch.ts
// transformAmazonBedrockEventStreamToSSE (ai@7.0.113). Registered as
// anthropic.Config.TransformStreamBody (through transformStreamBody).
func transformEventStreamToSSE(body io.ReadCloser, _ http.Header) io.ReadCloser {
	pr, pw := io.Pipe()
	var streamErr error
	// The body is the response body of the caller's HTTP client: its Read
	// and Close run here. A panic or a runtime.Goexit in them is the
	// stream's read error (round 118), not the end of the process or a
	// reader that waits for ever.
	guard.Go("response body", func() {
		decoder := NewEventStreamDecoder(body)
		var err error
		for {
			var event *EventStreamEvent
			event, err = decoder.ReadEvent()
			if err != nil {
				break
			}
			if writeErr := writeSSEEvent(pw, event); writeErr != nil {
				err = writeErr
				break
			}
		}
		if err == io.EOF {
			err = nil
		}
		streamErr = err
	}, func(f *guard.Fault) {
		if f != nil {
			streamErr = f
		}
		_ = pw.CloseWithError(streamErr)
		body.Close() //nolint:errcheck // last: the caller's Close may fault or block
	})
	return pr
}

// writeSSEEvent writes one decoded Bedrock event-stream event as an SSE
// "data: ...\n\n" line.
func writeSSEEvent(w io.Writer, event *EventStreamEvent) error {
	switch event.MessageType {
	case "event":
		switch event.EventType {
		case "chunk":
			// TS safeParseJSON accepts any JSON value, then reads
			// `parsed.value.bytes`: a JSON null throws (erroring the stream),
			// a truthy non-string `bytes` throws inside
			// convertBase64ToUint8Array, and anything else without a non-empty
			// string `bytes` falls back to the raw payload.
			var parsed interface{}
			if err := jsonexact.Unmarshal([]byte(event.Data), &parsed); err == nil && parsed == nil {
				return errors.New("Cannot read properties of null (reading 'bytes')") //nolint:staticcheck // TS TypeError text
			}
			var bytesValue interface{}
			if m, ok := parsed.(map[string]interface{}); ok {
				bytesValue = m["bytes"]
			}
			chunkBytes, isString := bytesValue.(string)
			if !isString && jsTruthy(bytesValue) {
				return errors.New("base64String.replace is not a function")
			}
			if chunkBytes == "" {
				// Malformed or bytes-less chunk: fall back to the raw payload,
				// matching TS's fallback behavior.
				_, err := fmt.Fprintf(w, "data: %s\n\n", event.Data)
				return err
			}
			// TS convertBase64ToUint8Array (atob) throws on invalid base64,
			// which errors the stream; it does not fall back to the payload.
			decoded, err := convertBase64ToBytes(chunkBytes)
			if err != nil {
				return err // the atob error errors the stream as is
			}
			// TS new TextDecoder().decode(convertBase64ToUint8Array(bytes)).
			_, err = fmt.Fprintf(w, "data: %s\n\n", prompt.DecodeUTF8Text(decoded))
			return err
		case "messageStop":
			_, err := fmt.Fprint(w, "data: [DONE]\n\n")
			return err
		}
		return nil

	case "exception":
		var data interface{}
		message := event.Data
		if err := jsonexact.Unmarshal([]byte(event.Data), &data); err == nil {
			if m, ok := data.(map[string]interface{}); ok {
				if msg, ok := m["message"].(string); ok {
					message = msg
				}
			}
		} else {
			data = event.Data
		}
		// TS `event.eventType ?? event.exceptionType ?? 'error'`: a present
		// header wins even when its value is empty.
		errType := "error"
		switch {
		case event.HasEventType:
			errType = event.EventType
		case event.HasExceptionType:
			errType = event.ExceptionType
		}
		errBody := map[string]interface{}{
			"type":    errType,
			"message": message,
			"data":    data,
		}
		// TS spreads getAmazonBedrockStreamErrorMetadata(type) into the error.
		if status, retryable, ok := bedrockStreamErrorMetadata(errType); ok {
			errBody["statusCode"] = status
			errBody["isRetryable"] = retryable
		}
		payload := map[string]interface{}{
			"type":  "error",
			"error": errBody,
		}
		encoded, err := jsonstr.Marshal(payload)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "data: %s\n\n", string(encoded))
		return err
	}
	return nil
}

// jsTruthy reports whether a decoded JSON value is truthy in JavaScript.
func jsTruthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	default:
		return true // objects and arrays
	}
}

// convertBase64ToBytes ports TS convertBase64ToUint8Array: base64url
// characters are mapped to the standard alphabet and the result is decoded
// with the WHATWG forgiving-base64 rules of atob (ASCII whitespace ignored,
// padding optional, length 1 mod 4 or any non-alphabet byte is an error).
func convertBase64ToBytes(s string) ([]byte, error) {
	return fileutil.ConvertBase64ToBytes(s)
}

// bedrockStreamErrorMetadata ports TS getAmazonBedrockStreamErrorMetadata.
func bedrockStreamErrorMetadata(errType string) (statusCode int, isRetryable bool, ok bool) {
	switch errType {
	case "internalServerException", "InternalServerException":
		return 500, true, true
	case "modelStreamErrorException", "ModelStreamErrorException":
		return 424, true, true
	case "serviceUnavailableException", "ServiceUnavailableException":
		return 503, true, true
	case "throttlingException", "ThrottlingException":
		return 429, true, true
	case "validationException", "ValidationException":
		return 400, false, true
	}
	return 0, false, false
}

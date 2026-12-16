package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// WebSocketChatTransportRequest is a client-to-server frame of the TS
// WebSocketChatTransport protocol, as a Go WebSocket chat server receives it.
// Type is "send", "resume" or "abort". An abort frame has only RequestID.
// MessageID and LastSequence are nil when the frame leaves them out.
type WebSocketChatTransportRequest struct {
	Type         string
	RequestID    string
	ID           string
	Trigger      string
	MessageID    *string
	Messages     []UIMessage
	LastSequence *int64
	Headers      map[string]string
	Body         map[string]interface{}
	Metadata     interface{}
}

// SafeValidateWebSocketChatTransportRequestResult is the result of
// SafeValidateWebSocketChatTransportRequest.
type SafeValidateWebSocketChatTransportRequestResult struct {
	Success bool
	Data    *WebSocketChatTransportRequest
	Error   error
}

// SafeValidateWebSocketChatTransportRequest validates an untrusted
// client-to-server WebSocket chat frame (TS
// safeValidateWebSocketChatTransportRequest). value is the decoded JSON frame
// (map[string]interface{}), or its JSON text as json.RawMessage, []byte or
// string. A send frame's messages are validated with SafeValidateUIMessages.
// A key that is present with JSON null is not a missing key: a null
// messageId or lastSequence is rejected, as in TS (only undefined is allowed).
func SafeValidateWebSocketChatTransportRequest(ctx context.Context, value interface{}) SafeValidateWebSocketChatTransportRequestResult {
	request, err := validateWebSocketChatTransportRequest(ctx, value)
	if err != nil {
		return SafeValidateWebSocketChatTransportRequestResult{Error: err}
	}
	return SafeValidateWebSocketChatTransportRequestResult{Success: true, Data: request}
}

func validateWebSocketChatTransportRequest(ctx context.Context, value interface{}) (*WebSocketChatTransportRequest, error) {
	var text []byte
	switch v := value.(type) {
	case json.RawMessage:
		text = v
	case []byte:
		text = v
	case string:
		text = []byte(v)
	}
	if text != nil {
		var decoded interface{}
		if err := jsonexact.UnmarshalPlain(text, &decoded); err != nil {
			return nil, errors.New("Invalid WebSocket chat request frame.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		value = decoded
	}
	frame, ok := value.(map[string]interface{})
	if !ok {
		return nil, errors.New("Invalid WebSocket chat request frame.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	frameType, ok := frame["type"].(string)
	if !ok {
		return nil, errors.New("Invalid WebSocket chat request frame.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	requestID, requestIDOK := frame["requestId"].(string)
	if frameType == "abort" {
		if !requestIDOK {
			return nil, errors.New("Invalid WebSocket chat abort request.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		return &WebSocketChatTransportRequest{Type: frameType, RequestID: requestID}, nil
	}
	id, idOK := frame["id"].(string)
	headers, headersOK := wsChatStringRecord(frame["headers"])
	body, bodyOK := frame["body"].(map[string]interface{})
	if !requestIDOK || !idOK || !headersOK || !bodyOK {
		return nil, errors.New("Invalid WebSocket chat request frame.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	request := &WebSocketChatTransportRequest{Type: frameType, RequestID: requestID, ID: id, Headers: headers, Body: body, Metadata: frame["metadata"]}
	if frameType == "resume" {
		if raw, present := frame["lastSequence"]; present {
			sequence, ok := wsChatSequence(raw)
			if !ok {
				return nil, errors.New("Invalid WebSocket chat resume sequence.") //nolint:staticcheck // matches TS SDK's exact error text
			}
			request.LastSequence = &sequence
		}
		return request, nil
	}
	trigger, _ := frame["trigger"].(string)
	if frameType != "send" || (trigger != "submit-message" && trigger != "regenerate-message") {
		return nil, errors.New("Invalid WebSocket chat send request.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if raw, present := frame["messageId"]; present {
		messageID, ok := raw.(string)
		if !ok {
			return nil, errors.New("Invalid WebSocket chat send request.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		request.MessageID = &messageID
	}
	request.Trigger = trigger
	messages := SafeValidateUIMessages(ctx, ValidateUIMessagesOptions{Messages: wsChatMessagesValue(frame)})
	if !messages.Success {
		return nil, &wsChatMessagesError{cause: messages.Error}
	}
	request.Messages = messages.Data
	return request, nil
}

// wsChatMessagesError is TS `new Error('Invalid UI messages in WebSocket chat
// request.', { cause })`: the message is the TS text and the cause is
// reachable through errors.Unwrap.
type wsChatMessagesError struct{ cause error }

func (e *wsChatMessagesError) Error() string {
	return "Invalid UI messages in WebSocket chat request."
}
func (e *wsChatMessagesError) Unwrap() error { return e.cause }

// wsChatMessagesValue is the frame's messages, with a missing key passed as
// JSON null so it is validated as a value (TS validates value.messages,
// undefined included) rather than read as "not provided".
func wsChatMessagesValue(frame map[string]interface{}) interface{} {
	messages, present := frame["messages"]
	if !present || messages == nil {
		return json.RawMessage("null")
	}
	return messages
}

// wsChatStringRecord is TS isStringRecord: an object whose values are all
// strings.
func wsChatStringRecord(value interface{}) (map[string]string, bool) {
	record, ok := value.(map[string]interface{})
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(record))
	for key, item := range record {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		out[key] = text
	}
	return out, true
}

// wsChatSequence is TS isSequence: a safe integer >= 0.
func wsChatSequence(value interface{}) (int64, bool) {
	var number float64
	switch v := value.(type) {
	case float64:
		number = v
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	const maxSafeInteger = 1<<53 - 1
	if number < 0 || number > maxSafeInteger || number != math.Trunc(number) {
		return 0, false
	}
	return int64(number), true
}

package ai

import (
	"context"
	"errors"
	"testing"
)

// TS `metadata: undefined` is a key Go JSON cannot hold: it is left out of
// the decoded frame (an absent key is TS undefined).

// TS: packages/ai/src/ui/websocket-chat-transport.test.ts :: safeValidateWebSocketChatTransportRequest > validates UI messages and rejects malformed envelopes
func TestV060Core3WebSocketChatRequestValidatesUIMessages(t *testing.T) {
	ok := SafeValidateWebSocketChatTransportRequest(context.Background(), `{"type":"send","requestId":"request-1","id":"chat-1","trigger":"submit-message","messages":[{"id":"message-1","role":"user","parts":[{"type":"text","text":"hello"}]}],"headers":{},"body":{}}`)
	if !ok.Success || ok.Data == nil || ok.Data.Type != "send" || ok.Data.RequestID != "request-1" || ok.Data.ID != "chat-1" ||
		ok.Data.Trigger != "submit-message" || ok.Data.MessageID != nil || len(ok.Data.Messages) != 1 || ok.Data.Messages[0].ID != "message-1" {
		t.Fatalf("valid frame = %+v (%v)", ok.Data, ok.Error)
	}
	bad := SafeValidateWebSocketChatTransportRequest(context.Background(), map[string]interface{}{
		"type": "send", "requestId": "request-1", "id": "chat-1", "trigger": "submit-message",
		"messages": []interface{}{map[string]interface{}{"role": "user", "parts": []interface{}{}}},
		"headers":  map[string]interface{}{}, "body": map[string]interface{}{},
	})
	if bad.Success || bad.Error == nil || bad.Error.Error() != "Invalid UI messages in WebSocket chat request." || errors.Unwrap(bad.Error) == nil {
		t.Fatalf("malformed messages = success %v err %v", bad.Success, bad.Error)
	}
}

func TestV060Core3WebSocketChatRequestRejects(t *testing.T) {
	cases := []struct{ name, frame string }{
		// TS: packages/ai/src/ui/websocket-chat-transport.test.ts :: safeValidateWebSocketChatTransportRequest > rejects $name
		{"null resume sequence", `{"type":"resume","requestId":"request-1","id":"chat-1","lastSequence":null,"headers":{},"body":{}}`},
		{"null send message id", `{"type":"send","requestId":"request-1","id":"chat-1","trigger":"submit-message","messageId":null,"messages":[],"headers":{},"body":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if r := SafeValidateWebSocketChatTransportRequest(context.Background(), tc.frame); r.Success || r.Error == nil {
				t.Fatalf("result = %+v, want failure", r)
			}
		})
	}
}

// TestV060Core3WebSocketChatRequestFrames covers the other TS branches with
// their error texts, and the accepted resume and abort frames.
func TestV060Core3WebSocketChatRequestFrames(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		frame   interface{}
		wantErr string
	}{
		{`[]`, "Invalid WebSocket chat request frame."},
		{`not json`, "Invalid WebSocket chat request frame."},
		{`{"requestId":"r"}`, "Invalid WebSocket chat request frame."},
		{`{"type":"abort"}`, "Invalid WebSocket chat abort request."},
		{`{"type":"resume","requestId":"r","id":"c","headers":{"a":1},"body":{}}`, "Invalid WebSocket chat request frame."},
		{`{"type":"resume","requestId":"r","id":"c","headers":{},"body":[]}`, "Invalid WebSocket chat request frame."},
		{`{"type":"resume","requestId":"r","id":"c","headers":{},"body":{},"lastSequence":-1}`, "Invalid WebSocket chat resume sequence."},
		{`{"type":"resume","requestId":"r","id":"c","headers":{},"body":{},"lastSequence":1.5}`, "Invalid WebSocket chat resume sequence."},
		{`{"type":"resume","requestId":"r","id":"c","headers":{},"body":{},"lastSequence":9007199254740992}`, "Invalid WebSocket chat resume sequence."},
		{`{"type":"other","requestId":"r","id":"c","headers":{},"body":{}}`, "Invalid WebSocket chat send request."},
		{`{"type":"send","requestId":"r","id":"c","trigger":"x","headers":{},"body":{},"messages":[]}`, "Invalid WebSocket chat send request."},
		{`{"type":"send","requestId":"r","id":"c","trigger":"submit-message","headers":{},"body":{}}`, "Invalid UI messages in WebSocket chat request."},
	}
	for _, tc := range cases {
		r := SafeValidateWebSocketChatTransportRequest(ctx, tc.frame)
		if r.Success || r.Error == nil || r.Error.Error() != tc.wantErr {
			t.Fatalf("%v: result = %+v, want %q", tc.frame, r, tc.wantErr)
		}
	}
	abort := SafeValidateWebSocketChatTransportRequest(ctx, []byte(`{"type":"abort","requestId":"r"}`))
	if !abort.Success || abort.Data.Type != "abort" || abort.Data.RequestID != "r" {
		t.Fatalf("abort = %+v", abort)
	}
	resume := SafeValidateWebSocketChatTransportRequest(ctx, `{"type":"resume","requestId":"r","id":"c","headers":{"x":"y"},"body":{"k":1},"lastSequence":7,"metadata":{"m":true}}`)
	if !resume.Success || resume.Data.LastSequence == nil || *resume.Data.LastSequence != 7 || resume.Data.Headers["x"] != "y" || resume.Data.Body["k"] != float64(1) {
		t.Fatalf("resume = %+v (%v)", resume.Data, resume.Error)
	}
	noSeq := SafeValidateWebSocketChatTransportRequest(ctx, `{"type":"resume","requestId":"r","id":"c","headers":{},"body":{}}`)
	if !noSeq.Success || noSeq.Data.LastSequence != nil {
		t.Fatalf("resume without sequence = %+v", noSeq)
	}
	withID := SafeValidateWebSocketChatTransportRequest(ctx, `{"type":"send","requestId":"r","id":"c","trigger":"regenerate-message","messageId":"m1","messages":[{"id":"m1","role":"user","parts":[{"type":"text","text":"hi"}]}],"headers":{},"body":{}}`)
	if !withID.Success || withID.Data.MessageID == nil || *withID.Data.MessageID != "m1" || withID.Data.Trigger != "regenerate-message" {
		t.Fatalf("send with message id = %+v (%v)", withID.Data, withID.Error)
	}
}

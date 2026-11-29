package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convert-to-model-messages.ts: `requestReason != null ? { reason } : {}`
// keeps a given "" on the model's tool-approval-request; the UI approval
// round-trips the empty requestReason.
func TestR100integUIApprovalEmptyRequestReasonReachesTheModelMessage(t *testing.T) {
	raw := `[{"id":"m1","role":"assistant","parts":[{"type":"tool-t","toolCallId":"c1","state":"approval-requested","input":{},"approval":{"id":"a1","requestReason":""}}]}]`
	var msgs []UIMessage
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"requestReason":""`) {
		t.Fatalf("re-marshaled UI message lost requestReason: %s", b)
	}
	model, err := ConvertToModelMessages(context.Background(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range model {
		for _, p := range m.Content {
			if req, ok := p.(types.ToolApprovalRequestContent); ok {
				found = true
				if !req.HasReason() {
					t.Fatalf("request = %+v, want a given empty reason", req)
				}
			}
		}
	}
	if !found {
		t.Fatalf("no approval request in %+v", model)
	}

	// Without requestReason the request carries no reason.
	raw = strings.Replace(raw, `,"requestReason":""`, "", 1)
	msgs = nil
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
		t.Fatal(err)
	}
	model, err = ConvertToModelMessages(context.Background(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range model {
		for _, p := range m.Content {
			if req, ok := p.(types.ToolApprovalRequestContent); ok && req.HasReason() {
				t.Fatalf("unset requestReason became given: %+v", req)
			}
		}
	}
}

// TS to-ui-message-chunk: the tool-approval-request chunk carries `reason`
// when it is defined, "" included.
func TestR100integUIChunkApprovalRequestKeepsGivenEmptyReason(t *testing.T) {
	chunks := convertProviderChunkToUIMessageChunks(provider.StreamChunk{
		Type:                provider.ChunkTypeToolApprovalRequest,
		ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "c1", ReasonSet: true},
	}, resultChunkConversionOptions{})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %v", chunks)
	}
	if r, ok := chunks[0]["reason"]; !ok || r != "" {
		t.Fatalf("chunk = %v, want reason \"\"", chunks[0])
	}
}

// TS workflow-chat-transport.stream-repair.test.ts 'consumes a raw interleaved
// text stream as one completed part' and its reasoning twin: a finish-step
// that lands inside a text or reasoning part reusing id "0" does not split or
// fail the part; the message ends with one completed part.
func TestR100integReadUIMessagesInterleavedPartStaysOne(t *testing.T) {
	for _, kind := range []string{"text", "reasoning"} {
		t.Run(kind, func(t *testing.T) {
			src := make(chan UIMessageChunk)
			go func() {
				defer close(src)
				for _, c := range []UIMessageChunk{
					{"type": "start", "messageId": "m1"},
					{"type": "start-step"},
					{"type": kind + "-start", "id": "0"},
					{"type": kind + "-delta", "id": "0", "delta": "Hello"},
					{"type": "finish-step"},
					{"type": kind + "-delta", "id": "0", "delta": " world"},
					{"type": kind + "-end", "id": "0"},
					{"type": "finish"},
				} {
					src <- c
				}
			}()
			var errs []error
			msgs, readErrs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{Stream: src, OnError: func(e error) { errs = append(errs, e) }})
			var last UIMessage
			for m := range msgs {
				last = m
			}
			for e := range readErrs {
				t.Fatalf("read error: %v", e)
			}
			if len(errs) != 0 {
				t.Fatalf("processing errors: %v", errs)
			}
			b, err := json.Marshal(last.Parts)
			if err != nil {
				t.Fatal(err)
			}
			// TS ReasoningUIPart keeps the chunk id; a text part has none.
			want := `[{"type":"step-start"},{"type":"text","text":"Hello world","state":"done"}]`
			if kind == "reasoning" {
				want = `[{"type":"step-start"},{"type":"reasoning","id":"0","text":"Hello world","state":"done"}]`
			}
			if string(b) != want {
				t.Fatalf("parts = %s, want %s", b, want)
			}
		})
	}
}

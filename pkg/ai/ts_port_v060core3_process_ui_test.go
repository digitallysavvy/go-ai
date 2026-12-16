package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// processUIMessageStream cases ported against ReadUIMessages: TS writeCalls
// are the snapshots ReadUIMessages sends, and the TS final state is the last
// snapshot. TS `undefined` fields are left out of the expected JSON.

func v060c3Chunks(t *testing.T, js string) <-chan UIMessageChunk {
	t.Helper()
	var chunks []UIMessageChunk
	if err := json.Unmarshal([]byte(js), &chunks); err != nil {
		t.Fatal(err)
	}
	ch := make(chan UIMessageChunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch
}

// v060c3Read reads every snapshot (watchdog: 20s) and fails on any error.
func v060c3Read(t *testing.T, opts ReadUIMessagesOptions) []string {
	t.Helper()
	opts.OnError = func(err error) { t.Errorf("onError: %v", err) }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, errs := ReadUIMessages(ctx, opts)
	var snapshots []string
	for msg := range out {
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		snapshots = append(snapshots, string(b))
	}
	if err := <-errs; err != nil {
		t.Fatalf("read error: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog: the reader did not finish")
	}
	return snapshots
}

func v060c3SameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("got: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want: %v", err)
	}
	return reflect.DeepEqual(g, w)
}

const v060c3ToolCallStream = `[{"type":"start","messageId":"msg-123"},{"type":"start-step"},
	{"type":"tool-input-available","toolCallId":"tool-call-id","toolName":"tool-name","input":{"city":"London"}},
	{"type":"finish-step"},{"type":"finish"}]`

const v060c3ToolCallFinal = `{"id":"msg-123","role":"assistant","parts":[{"type":"step-start"},
	{"type":"tool-tool-name","toolCallId":"tool-call-id","state":"input-available","input":{"city":"London"}}]}`

func TestV060Core3ProcessUIOnToolCallIsExecuted(t *testing.T) {
	run := func(t *testing.T) ([]string, []UIMessageChunk) {
		var calls []UIMessageChunk
		var mu sync.Mutex
		snapshots := v060c3Read(t, ReadUIMessagesOptions{Stream: v060c3Chunks(t, v060c3ToolCallStream),
			OnToolCall: func(c UIMessageChunk) { mu.Lock(); calls = append(calls, c); mu.Unlock() }})
		mu.Lock()
		defer mu.Unlock()
		return snapshots, calls
	}
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > onToolCall is executed > should call the update function twice with the correct arguments
	t.Run("update function twice", func(t *testing.T) {
		snapshots, calls := run(t)
		if len(snapshots) != 2 || !v060c3SameJSON(t, snapshots[0], `{"id":"msg-123","role":"assistant","parts":[]}`) || !v060c3SameJSON(t, snapshots[1], v060c3ToolCallFinal) {
			t.Fatalf("snapshots = %q", snapshots)
		}
		if len(calls) != 1 || calls[0]["toolCallId"] != "tool-call-id" {
			t.Fatalf("onToolCall calls = %v", calls)
		}
	})
	// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > onToolCall is executed > should have the correct final message state
	t.Run("final message state", func(t *testing.T) {
		snapshots, _ := run(t)
		if len(snapshots) == 0 || !v060c3SameJSON(t, snapshots[len(snapshots)-1], v060c3ToolCallFinal) {
			t.Fatalf("final = %q", snapshots)
		}
	})
}

// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > should call onToolCall for client-executed tools
func TestV060Core3ProcessUIOnToolCallClientExecuted(t *testing.T) {
	invoked := false
	snapshots := v060c3Read(t, ReadUIMessagesOptions{Stream: v060c3Chunks(t, `[{"type":"start","messageId":"msg-123"},{"type":"start-step"},
		{"type":"tool-input-available","toolCallId":"tool-call-id","toolName":"tool-name","input":{"query":"test"}},
		{"type":"finish-step"},{"type":"finish"}]`), OnToolCall: func(UIMessageChunk) { invoked = true }})
	if !invoked {
		t.Fatal("onToolCall was not called")
	}
	want := `{"id":"msg-123","role":"assistant","parts":[{"type":"step-start"},{"type":"tool-tool-name","toolCallId":"tool-call-id","state":"input-available","input":{"query":"test"}}]}`
	if !v060c3SameJSON(t, snapshots[len(snapshots)-1], want) {
		t.Fatalf("final = %s", snapshots[len(snapshots)-1])
	}
}

func TestV060Core3ProcessUIOnToolCallSkipsProviderExecuted(t *testing.T) {
	stream := func(dynamic string) string {
		return `[{"type":"start","messageId":"msg-123"},{"type":"start-step"},
		{"type":"tool-input-start","toolCallId":"tool-call-1","toolName":"tool-name","providerExecuted":true` + dynamic + `},
		{"type":"tool-input-delta","toolCallId":"tool-call-1","inputTextDelta":"{ \"query\": \"test\" }"},
		{"type":"tool-input-available","toolCallId":"tool-call-1","toolName":"tool-name","input":{"query":"test"},"providerExecuted":true` + dynamic + `},
		{"type":"tool-output-available","toolCallId":"tool-call-1","output":{"result":"provider-result"},"providerExecuted":true` + dynamic + `},
		{"type":"tool-input-available","toolCallId":"tool-call-2","toolName":"tool-name","input":{"query":"test"},"providerExecuted":true` + dynamic + `},
		{"type":"tool-output-error","toolCallId":"tool-call-2","errorText":"error-text","providerExecuted":true` + dynamic + `},
		{"type":"finish-step"},{"type":"finish"}]`
	}
	for _, tc := range []struct{ name, dynamic string }{
		// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed static tools > should not call onToolCall
		{"static", ""},
		// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > provider-executed dynamic tools > should not call onToolCall
		{"dynamic", `,"dynamic":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invoked := false
			v060c3Read(t, ReadUIMessagesOptions{Stream: v060c3Chunks(t, stream(tc.dynamic)), OnToolCall: func(UIMessageChunk) { invoked = true }})
			if invoked {
				t.Fatal("onToolCall was called for a provider-executed tool")
			}
		})
	}
}

// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > dynamic tools > should invoke onToolCall for dynamic tools
func TestV060Core3ProcessUIOnToolCallDynamicTools(t *testing.T) {
	var calls []string
	v060c3Read(t, ReadUIMessagesOptions{Stream: v060c3Chunks(t, `[{"type":"start","messageId":"msg-123"},{"type":"start-step"},
		{"type":"tool-input-start","toolCallId":"tool-call-1","toolName":"t1","dynamic":true},
		{"type":"tool-input-delta","toolCallId":"tool-call-1","inputTextDelta":"{ \"query\": \"test\" }"},
		{"type":"tool-input-available","toolCallId":"tool-call-1","toolName":"t1","input":{"query":"test"},"dynamic":true},
		{"type":"tool-input-available","toolCallId":"tool-call-2","toolName":"t1","input":{"query":"test"},"dynamic":true},
		{"type":"tool-output-available","toolCallId":"tool-call-1","output":{"result":"provider-result"},"dynamic":true},
		{"type":"tool-output-error","toolCallId":"tool-call-2","errorText":"error-text","dynamic":true},
		{"type":"finish-step"},{"type":"finish"}]`), OnToolCall: func(c UIMessageChunk) { calls = append(calls, stringValue(c["toolCallId"])) }})
	if !reflect.DeepEqual(calls, []string{"tool-call-1", "tool-call-2"}) {
		t.Fatalf("onToolCall calls = %v", calls)
	}
}

func TestV060Core3ProcessUIOnData(t *testing.T) {
	for _, tc := range []struct {
		name, transient, want string
	}{
		// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (single part) > should call the onData callback with the correct arguments
		{"single part", "", `[{"type":"data-test","data":"example-data-can-be-anything"}]`},
		// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > data ui parts (transient part) > should call the onData callback with the transient part
		{"transient part", `,"transient":true`, `[{"type":"data-test","data":"example-data-can-be-anything","transient":true}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []UIMessageChunk
			snapshots := v060c3Read(t, ReadUIMessagesOptions{Stream: v060c3Chunks(t, `[{"type":"start","messageId":"msg-123"},{"type":"start-step"},
				{"type":"data-test","data":"example-data-can-be-anything"`+tc.transient+`},{"type":"finish-step"},{"type":"finish"}]`),
				OnData: func(c UIMessageChunk) { calls = append(calls, c) }})
			got, _ := json.Marshal(calls)
			if !v060c3SameJSON(t, string(got), tc.want) {
				t.Fatalf("onData calls = %s, want %s", got, tc.want)
			}
			// A transient part is not added to the message (no snapshot has
			// it); a single part is.
			added := strings.Contains(snapshots[len(snapshots)-1], `"data-test"`)
			if added == (tc.transient != "") {
				t.Fatalf("snapshots = %q", snapshots)
			}
		})
	}
}

// TS: packages/ai/src/ui/process-ui-message-stream.test.ts :: processUIMessageStream > replay start > resets existing state only on the first start with message ID %s
//
// The TS case also seeds the internal activeTextParts / activeReasoningParts
// / partialToolCalls / finishReason state and asserts they are empty after
// the replay; ReadUIMessages has no access to that state, so those four
// assertions are not made (the final text part shows the active text part
// survived the second start).
func TestV060Core3ProcessUIReplayStart(t *testing.T) {
	for _, tc := range []struct{ name, messageID string }{
		{"msg-123", `,"messageId":"msg-123"`},
		{"undefined", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := &UIMessage{}
			if err := json.Unmarshal([]byte(`{"id":"msg-123","role":"assistant","metadata":{"stale":true},"parts":[{"type":"text","text":"old text","state":"streaming"}]}`), seed); err != nil {
				t.Fatal(err)
			}
			snapshots := v060c3Read(t, ReadUIMessagesOptions{Message: seed, ResetStateOnFirstMessageStart: true,
				Stream: v060c3Chunks(t, `[{"type":"start"`+tc.messageID+`},{"type":"start-step"},
				{"type":"text-start","id":"text-1"},{"type":"text-delta","id":"text-1","delta":"Hello"},
				{"type":"start"`+tc.messageID+`,"messageMetadata":{"fresh":true}},
				{"type":"text-delta","id":"text-1","delta":" world!"},{"type":"text-end","id":"text-1"}]`)})
			if len(snapshots) == 0 || !v060c3SameJSON(t, snapshots[0], `{"id":"msg-123","role":"assistant","parts":[]}`) {
				t.Fatalf("first write = %q", snapshots)
			}
			want := `{"id":"msg-123","role":"assistant","metadata":{"fresh":true},"parts":[{"type":"step-start"},{"type":"text","text":"Hello world!","state":"done"}]}`
			if !v060c3SameJSON(t, snapshots[len(snapshots)-1], want) {
				t.Fatalf("final = %s, want %s", snapshots[len(snapshots)-1], want)
			}
		})
	}
}

// TestV060Core3ProcessUIOrdinaryInput is the differential case: without the
// new options the snapshots are those of the plain reader, and a seeded
// message is continued on a start without a new ID.
func TestV060Core3ProcessUIOrdinaryInput(t *testing.T) {
	seed := &UIMessage{}
	_ = json.Unmarshal([]byte(`{"id":"msg-123","role":"assistant","parts":[{"type":"text","text":"old","state":"done"}]}`), seed)
	snapshots := v060c3Read(t, ReadUIMessagesOptions{Message: seed, Stream: v060c3Chunks(t, `[{"type":"start"},{"type":"text-start","id":"t"},{"type":"text-delta","id":"t","delta":"new"},{"type":"text-end","id":"t"}]`)})
	want := `{"id":"msg-123","role":"assistant","parts":[{"type":"text","text":"old","state":"done"},{"type":"text","text":"new","state":"done"}]}`
	if !v060c3SameJSON(t, snapshots[len(snapshots)-1], want) {
		t.Fatalf("final = %s", snapshots[len(snapshots)-1])
	}
}

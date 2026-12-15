package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// Ports of packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts.
// The Go counterpart of handleUIMessageStreamFinish is the processing inside
// CreateUIMessageStreamWithOptions: the TS input stream is an Execute that
// writes the chunks, TS `messageId` is GenerateMessageID, `getOutcome` is
// writer.SetOutcome, a thrown callback is a panic, and the reader cancel is a
// ctx cancel. Every wait has a watchdog.

type core24HandleIn struct {
	chunks     []UIMessageChunk
	messageID  string
	original   []UIMessageChunk
	outcome    *UIMessageStreamOutcome
	onEnd      func(map[string]interface{})
	onFinish   func(map[string]interface{})
	onStepEnd  func(map[string]interface{})
	onStepFin  func(map[string]interface{})
	onError    func(error) string
	errorCalls *int
}

// core24Run drains the stream and returns the chunks and the stream error.
func core24Run(t *testing.T, in core24HandleIn) ([]UIMessageChunk, error) {
	t.Helper()
	opts := UIMessageStreamOptions{
		Execute: func(w UIMessageStreamWriter) {
			for _, c := range in.chunks {
				w.Write(c)
			}
			if in.outcome != nil {
				w.SetOutcome(*in.outcome)
			}
		},
		OriginalMessages: in.original,
		OnEnd:            in.onEnd,
		OnFinish:         in.onFinish,
		OnStepEnd:        in.onStepEnd,
		OnStepFinish:     in.onStepFin,
		OnError:          in.onError,
	}
	if in.messageID != "" {
		id := in.messageID
		opts.GenerateMessageID = func() string { return id }
	}
	ch, errs := CreateUIMessageStreamWithOptions(context.Background(), opts)
	var out []UIMessageChunk
	timeout := time.After(20 * time.Second)
	for {
		select {
		case c, ok := <-ch:
			if !ok {
				select {
				case err := <-errs:
					return out, err
				case <-timeout:
					t.Fatal("watchdog: error channel never delivered")
				}
			}
			out = append(out, c)
		case <-timeout:
			t.Fatal("watchdog: stream never closed")
		}
	}
}

func core24Chunks(ts ...string) []UIMessageChunk {
	var out []UIMessageChunk
	for _, ty := range ts {
		out = append(out, UIMessageChunk{"type": ty})
	}
	return out
}

func core24TextChunks(msgID string, tail ...UIMessageChunk) []UIMessageChunk {
	out := []UIMessageChunk{
		{"type": "start", "messageId": msgID},
		{"type": "text-start", "id": "text-1"},
		{"type": "text-delta", "id": "text-1", "delta": "Hello"},
		{"type": "text-end", "id": "text-1"},
	}
	return append(out, tail...)
}

func core24User(id, text string) UIMessageChunk {
	return UIMessageChunk{"id": id, "role": "user", "parts": []interface{}{map[string]interface{}{"type": "text", "text": text}}}
}

func core24Equal(t *testing.T, got, want []UIMessageChunk) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %v\nwant    = %v", got, want)
	}
}

// core24Capture returns a callback storing its calls under a mutex.
func core24Capture() (func(map[string]interface{}), func() []map[string]interface{}) {
	var mu sync.Mutex
	var calls []map[string]interface{}
	return func(e map[string]interface{}) { mu.Lock(); calls = append(calls, e); mu.Unlock() },
		func() []map[string]interface{} {
			mu.Lock()
			defer mu.Unlock()
			return append([]map[string]interface{}(nil), calls...)
		}
}

func core24ResponseMessage(t *testing.T, e map[string]interface{}) UIMessageChunk {
	t.Helper()
	m, ok := e["responseMessage"].(UIMessageChunk)
	if !ok {
		t.Fatalf("responseMessage = %T, want UIMessageChunk", e["responseMessage"])
	}
	return m
}

func core24Messages(t *testing.T, e map[string]interface{}) []UIMessageChunk {
	t.Helper()
	m, ok := e["messages"].([]UIMessageChunk)
	if !ok {
		t.Fatalf("messages = %T, want []UIMessageChunk", e["messages"])
	}
	return m
}

func core24NoErrorCalls(t *testing.T, n int) {
	t.Helper()
	if n != 0 {
		t.Fatalf("onError calls = %d, want 0", n)
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream pass-through without onFinish > should pass through stream chunks without processing when onFinish is not provided
func TestTSPortCore24HandleFinishPassThroughWithoutOnFinish(t *testing.T) {
	in := core24TextChunks("msg-123", UIMessageChunk{"type": "finish"})
	var errs int
	got, err := core24Run(t, core24HandleIn{chunks: in, messageID: "msg-123", original: []UIMessageChunk{},
		onError: func(error) string { errs++; return "" }})
	if err != nil {
		t.Fatal(err)
	}
	core24Equal(t, got, in)
	core24NoErrorCalls(t, errs)
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream pass-through without onFinish > should inject messageId when not present in start chunk
func TestTSPortCore24HandleFinishInjectsMessageID(t *testing.T) {
	in := []UIMessageChunk{{"type": "start"}, {"type": "text-start", "id": "text-1"}, {"type": "text-delta", "id": "text-1", "delta": "Test"}, {"type": "text-end", "id": "text-1"}, {"type": "finish"}}
	got, err := core24Run(t, core24HandleIn{chunks: in, messageID: "injected-123", original: []UIMessageChunk{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(in) {
		t.Fatalf("got %d chunks, want %d", len(got), len(in))
	}
	core24Equal(t, got[:1], []UIMessageChunk{{"type": "start", "messageId": "injected-123"}})
	core24Equal(t, got[1:], in[1:])
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should process stream and call onFinish with correct parameters
func TestTSPortCore24HandleFinishOnFinishParameters(t *testing.T) {
	in := core24TextChunks("msg-456", UIMessageChunk{"type": "finish"})
	orig := []UIMessageChunk{core24User("user-msg-1", "Hello")}
	capFn, calls := core24Capture()
	got, err := core24Run(t, core24HandleIn{chunks: in, messageID: "msg-456", original: orig, onFinish: capFn})
	if err != nil {
		t.Fatal(err)
	}
	core24Equal(t, got, in)
	cs := calls()
	if len(cs) != 1 {
		t.Fatalf("onFinish calls = %d, want 1", len(cs))
	}
	e := cs[0]
	rm := core24ResponseMessage(t, e)
	msgs := core24Messages(t, e)
	if e["isContinuation"] != false || rm["id"] != "msg-456" || rm["role"] != "assistant" || len(msgs) != 2 {
		t.Fatalf("event = %v", e)
	}
	if !reflect.DeepEqual(msgs[0], orig[0]) || !reflect.DeepEqual(msgs[1], rm) {
		t.Fatalf("messages = %v, want [original[0], responseMessage]", msgs)
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should prefer onEnd over deprecated onFinish
func TestTSPortCore24HandleFinishPrefersOnEnd(t *testing.T) {
	endFn, endCalls := core24Capture()
	finFn, finCalls := core24Capture()
	_, err := core24Run(t, core24HandleIn{chunks: core24TextChunks("msg-456", UIMessageChunk{"type": "finish"}), messageID: "msg-456", onEnd: endFn, onFinish: finFn})
	if err != nil {
		t.Fatal(err)
	}
	if len(endCalls()) != 1 || len(finCalls()) != 0 {
		t.Fatalf("onEnd calls = %d, onFinish calls = %d, want 1 and 0", len(endCalls()), len(finCalls()))
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should pass the stream owner outcome to onEnd
func TestTSPortCore24HandleFinishPassesOwnerOutcome(t *testing.T) {
	failure := errors.New("stream failed")
	endFn, endCalls := core24Capture()
	_, err := core24Run(t, core24HandleIn{
		chunks:    []UIMessageChunk{{"type": "start", "messageId": "msg-456"}, {"type": "error", "errorText": "masked error"}},
		messageID: "msg-456", onEnd: endFn,
		outcome: &UIMessageStreamOutcome{Status: UIMessageStreamOutcomeFailed, Error: failure},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := endCalls()
	if len(cs) != 1 {
		t.Fatalf("onEnd calls = %d, want 1", len(cs))
	}
	outcome, _ := cs[0]["outcome"].(map[string]interface{})
	if cs[0]["isAborted"] != false || outcome["status"] != "failed" || outcome["error"] != error(failure) {
		t.Fatalf("isAborted = %v, outcome = %v, want false and failed with the error", cs[0]["isAborted"], cs[0]["outcome"])
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should report UI message processing failures before and after a declared outcome
func TestTSPortCore24HandleFinishReportsProcessingFailures(t *testing.T) {
	for i, in := range [][]UIMessageChunk{
		{{"type": "text-delta", "id": "missing", "delta": "text"}},
		{{"type": "finish"}, {"type": "text-delta", "id": "missing", "delta": "text"}},
	} {
		endFn, endCalls := core24Capture()
		_, err := core24Run(t, core24HandleIn{chunks: in, messageID: "msg-processing-error", onEnd: endFn,
			outcome: &UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted}})
		if err == nil {
			t.Fatalf("case %d: stream error = nil, want the processing error", i)
		}
		cs := endCalls()
		if len(cs) != 1 {
			t.Fatalf("case %d: onEnd calls = %d, want 1", i, len(cs))
		}
		outcome, _ := cs[0]["outcome"].(map[string]interface{})
		if outcome["status"] != "failed" || outcome["error"] != error(err) {
			t.Fatalf("case %d: outcome = %v, want failed with the stream error %v", i, outcome, err)
		}
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should inject message IDs without mutating frozen start chunks
// Go idiom: no Object.freeze; the assertion that the input chunk is left unchanged is made on the caller's map.
func TestTSPortCore24HandleFinishInjectsWithoutMutatingStart(t *testing.T) {
	start := UIMessageChunk{"type": "start"}
	endFn, endCalls := core24Capture()
	got, err := core24Run(t, core24HandleIn{chunks: []UIMessageChunk{start}, messageID: "msg-injected", onEnd: endFn,
		outcome: &UIMessageStreamOutcome{Status: UIMessageStreamOutcomeCompleted}})
	if err != nil {
		t.Fatal(err)
	}
	core24Equal(t, got, []UIMessageChunk{{"type": "start", "messageId": "msg-injected"}})
	if !reflect.DeepEqual(start, UIMessageChunk{"type": "start"}) {
		t.Fatalf("input start chunk mutated: %v", start)
	}
	cs := endCalls()
	if len(cs) != 1 {
		t.Fatalf("onEnd calls = %d, want 1", len(cs))
	}
	if outcome, _ := cs[0]["outcome"].(map[string]interface{}); outcome["status"] != "completed" {
		t.Fatalf("outcome = %v, want completed", cs[0]["outcome"])
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with onFinish callback > should handle empty original messages array
func TestTSPortCore24HandleFinishEmptyOriginalMessages(t *testing.T) {
	capFn, calls := core24Capture()
	_, err := core24Run(t, core24HandleIn{chunks: core24TextChunks("msg-789", UIMessageChunk{"type": "finish"}), messageID: "msg-789", original: []UIMessageChunk{}, onFinish: capFn})
	if err != nil {
		t.Fatal(err)
	}
	cs := calls()
	if len(cs) != 1 {
		t.Fatalf("onFinish calls = %d, want 1", len(cs))
	}
	msgs := core24Messages(t, cs[0])
	if cs[0]["isContinuation"] != false || len(msgs) != 1 || !reflect.DeepEqual(msgs[0], core24ResponseMessage(t, cs[0])) {
		t.Fatalf("event = %v", cs[0])
	}
}

func core24ContinuationFixture() []UIMessageChunk {
	return []UIMessageChunk{
		core24User("user-msg-1", "Continue this"),
		{"id": "assistant-msg-1", "role": "assistant", "parts": []interface{}{map[string]interface{}{"type": "text", "text": "This is"}}},
	}
}

func core24ContinuationChunks() []UIMessageChunk {
	return []UIMessageChunk{
		{"type": "start", "messageId": "assistant-msg-1"},
		{"type": "text-start", "id": "text-1"},
		{"type": "text-delta", "id": "text-1", "delta": " continued"},
		{"type": "text-end", "id": "text-1"},
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with continuation scenario > should handle continuation when last message is assistant
func TestTSPortCore24HandleFinishContinuation(t *testing.T) {
	orig := core24ContinuationFixture()
	capFn, calls := core24Capture()
	_, err := core24Run(t, core24HandleIn{chunks: append(core24ContinuationChunks(), UIMessageChunk{"type": "finish"}), messageID: "msg-999", original: orig, onFinish: capFn})
	if err != nil {
		t.Fatal(err)
	}
	cs := calls()
	if len(cs) != 1 {
		t.Fatalf("onFinish calls = %d, want 1", len(cs))
	}
	rm, msgs := core24ResponseMessage(t, cs[0]), core24Messages(t, cs[0])
	if cs[0]["isContinuation"] != true || rm["id"] != "assistant-msg-1" || len(msgs) != 2 {
		t.Fatalf("event = %v", cs[0])
	}
	if !reflect.DeepEqual(msgs[0], orig[0]) || !reflect.DeepEqual(msgs[1], rm) {
		t.Fatalf("messages = %v", msgs)
	}
}

// TS: packages/ai/src/ui-message-stream/handle-ui-message-stream-finish.test.ts :: handleUIMessageStreamFinish > stream processing with continuation scenario > should not treat user message as continuation
func TestTSPortCore24HandleFinishUserMessageIsNotContinuation(t *testing.T) {
	orig := []UIMessageChunk{core24User("user-msg-1", "Question"), core24User("user-msg-2", "Another question")}
	capFn, calls := core24Capture()
	in := []UIMessageChunk{{"type": "start", "messageId": "msg-001"}, {"type": "text-start", "id": "text-1"}, {"type": "text-delta", "id": "text-1", "delta": "New response"}, {"type": "text-end", "id": "text-1"}, {"type": "finish"}}
	_, err := core24Run(t, core24HandleIn{chunks: in, messageID: "msg-001", original: orig, onFinish: capFn})
	if err != nil {
		t.Fatal(err)
	}
	cs := calls()
	if len(cs) != 1 {
		t.Fatalf("onFinish calls = %d, want 1", len(cs))
	}
	if cs[0]["isContinuation"] != false || core24ResponseMessage(t, cs[0])["id"] != "msg-001" || len(core24Messages(t, cs[0])) != 3 {
		t.Fatalf("event = %v", cs[0])
	}
}

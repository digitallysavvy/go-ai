package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// tsPortV060CoreReadAll reads every snapshot of ReadUIMessages over chunks.
func tsPortV060CoreReadAll(t *testing.T, opts ReadUIMessagesOptions, chunks ...UIMessageChunk) []UIMessage {
	t.Helper()
	opts.Stream = r76streamChan(chunks...)
	msgs, errs := ReadUIMessages(context.Background(), opts)
	var out []UIMessage
	for m := range msgs {
		out = append(out, m)
	}
	for err := range errs {
		if err != nil {
			t.Fatalf("ReadUIMessages error: %v", err)
		}
	}
	return out
}

// tsPortV060CoreJSON turns any value into its generic JSON form.
func tsPortV060CoreJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tsPortV060CoreWantJSON(t *testing.T, raw string) interface{} {
	t.Helper()
	var out interface{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > should return a ui message object stream for a basic input stream
func TestTSPortV060CoreReadUIMessagesBasicSnapshots(t *testing.T) {
	got := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{},
		UIMessageChunk{"type": "start", "messageId": "msg-123"},
		UIMessageChunk{"type": "start-step"},
		UIMessageChunk{"type": "text-start", "id": "text-1"},
		UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": "Hello, "},
		UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": "world!"},
		UIMessageChunk{"type": "text-end", "id": "text-1"},
		UIMessageChunk{"type": "finish-step"},
		UIMessageChunk{"type": "finish"},
	)
	text := func(s, state string) string {
		return `{"id":"msg-123","role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"` + s + `","state":"` + state + `"}]}`
	}
	want := tsPortV060CoreWantJSON(t, "["+strings.Join([]string{
		`{"id":"msg-123","role":"assistant","parts":[]}`,
		text("", "streaming"),
		text("Hello, ", "streaming"),
		text("Hello, world!", "streaming"),
		text("Hello, world!", "done"),
	}, ",")+"]")
	if g := tsPortV060CoreJSON(t, got); !reflect.DeepEqual(g, want) {
		t.Fatalf("snapshots\n got  %v\n want %v", g, want)
	}
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > should preserve tool parts when tool call ids repeat across steps
func TestTSPortV060CoreReadUIMessagesToolPartsRepeatAcrossSteps(t *testing.T) {
	step := func(n int, item string) []UIMessageChunk {
		return []UIMessageChunk{
			{"type": "start-step"},
			{"type": "tool-input-available", "toolCallId": "call-0", "toolName": "recordStep",
				"input": map[string]interface{}{"step": n}, "providerMetadata": map[string]interface{}{"openai": map[string]interface{}{"itemId": item}}},
			{"type": "tool-output-available", "toolCallId": "call-0", "output": map[string]interface{}{"recorded": n}},
			{"type": "finish-step"},
		}
	}
	chunks := []UIMessageChunk{{"type": "start", "messageId": "msg-123"}}
	chunks = append(chunks, step(1, "fc-step-1")...)
	chunks = append(chunks, step(2, "fc-step-2")...)
	chunks = append(chunks, UIMessageChunk{"type": "finish"})
	got := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{}, chunks...)
	if len(got) == 0 {
		t.Fatal("no snapshots")
	}
	var tools []interface{}
	for _, p := range tsPortV060CoreJSON(t, got[len(got)-1]).(map[string]interface{})["parts"].([]interface{}) {
		if typ, _ := p.(map[string]interface{})["type"].(string); strings.HasPrefix(typ, "tool-") || typ == "dynamic-tool" {
			tools = append(tools, p)
		}
	}
	if len(tools) != 2 {
		t.Fatalf("tool parts = %d, want 2: %v", len(tools), tools)
	}
	for i, n := range []float64{1, 2} {
		p := tools[i].(map[string]interface{})
		item := map[string]interface{}{"openai": map[string]interface{}{"itemId": "fc-step-" + string(rune('0'+int(n)))}}
		if p["type"] != "tool-recordStep" || p["toolCallId"] != "call-0" || p["state"] != "output-available" ||
			!reflect.DeepEqual(p["input"], map[string]interface{}{"step": n}) ||
			!reflect.DeepEqual(p["output"], map[string]interface{}{"recorded": n}) ||
			!reflect.DeepEqual(p["callProviderMetadata"], item) {
			t.Fatalf("tool part %d = %v", i, p)
		}
	}
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > should preserve independent snapshots without cloning accumulated text
// Go: a snapshot is a struct value whose maps and part values are the thing to
// isolate; TS asserts object identity (not.toBe) and Go has no identity for
// maps, so isolation is asserted by changing one snapshot and reading the
// others. The structuredClone path is not a Go concept.
func TestTSPortV060CoreReadUIMessagesIndependentSnapshots(t *testing.T) {
	nestedMetadata := map[string]interface{}{"value": "metadata"}
	nestedData := map[string]interface{}{"value": "data"}
	snapshots := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{
		Message: &UIMessage{ID: "msg-123", Role: "assistant",
			Metadata: map[string]interface{}{"nested": nestedMetadata},
			Parts:    []UIMessagePart{DataUIPart{Type: "data-test", Data: nestedData}}},
	},
		UIMessageChunk{"type": "text-start", "id": "text-1"},
		UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": "Hello"},
		UIMessageChunk{"type": "text-end", "id": "text-1"},
	)
	if len(snapshots) != 3 {
		t.Fatalf("snapshots = %d, want 3", len(snapshots))
	}
	first := snapshots[0]
	first.Metadata.(map[string]interface{})["nested"].(map[string]interface{})["value"] = "changed"
	r76streamDataOf(t, first.Parts[0])["value"] = "changed"
	first.Parts[0] = StepStartUIPart{}
	for i := 1; i < 3; i++ {
		if got := snapshots[i].Metadata.(map[string]interface{})["nested"].(map[string]interface{})["value"]; got != "metadata" {
			t.Errorf("snapshot %d metadata changed through snapshot 0: %v", i, got)
		}
		if got := r76streamDataOf(t, snapshots[i].Parts[0])["value"]; got != "data" {
			t.Errorf("snapshot %d data changed through snapshot 0: %v", i, got)
		}
	}
	if nestedMetadata["value"] != "metadata" || nestedData["value"] != "data" {
		t.Errorf("inputs changed: %v %v", nestedMetadata, nestedData)
	}
	for i, want := range []struct{ text, state string }{{"", "streaming"}, {"Hello", "streaming"}, {"Hello", "done"}} {
		p, ok := snapshots[i].Parts[1].(TextUIPart)
		if !ok {
			pp, ok2 := snapshots[i].Parts[1].(*TextUIPart)
			if !ok2 {
				t.Fatalf("snapshot %d part 1 = %T", i, snapshots[i].Parts[1])
			}
			p = *pp
		}
		if p.Text != want.text || string(p.State) != want.state {
			t.Errorf("snapshot %d text part = %q/%s, want %q/%s", i, p.Text, p.State, want.text, want.state)
		}
	}
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > should exclude accumulated text from structured cloning
// Go: the TS case spies on globalThis.structuredClone to prove that no accumulated
// text is cloned; that is a JS runtime mechanism and is not asserted. What is
// asserted is the observable result: the last snapshot holds the whole text, done.
func TestTSPortV060CoreReadUIMessagesLongTextSnapshot(t *testing.T) {
	chunks := []UIMessageChunk{{"type": "text-start", "id": "text-1"}}
	for i := 0; i < 10; i++ {
		chunks = append(chunks, UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": strings.Repeat("x", 100)})
	}
	chunks = append(chunks, UIMessageChunk{"type": "text-end", "id": "text-1"})
	snapshots := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{}, chunks...)
	if len(snapshots) == 0 {
		t.Fatal("no snapshots")
	}
	want := tsPortV060CoreWantJSON(t, `{"type":"text","text":"`+strings.Repeat("x", 1000)+`","state":"done"}`)
	if got := tsPortV060CoreJSON(t, snapshots[len(snapshots)-1].Parts[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("last part = %v", got)
	}
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > should cancel the input stream when its reader is cancelled
// Go: a reader that cancels is a consumer that cancels the context ReadUIMessages
// runs under; the input channel is then no longer read (a channel has no cancel
// of its own, so the TS cancel-called-once assertion is the "no further read").
func TestTSPortV060CoreReadUIMessagesReaderCancelStopsInput(t *testing.T) {
	in := make(chan UIMessageChunk)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errs := ReadUIMessages(ctx, ReadUIMessagesOptions{Stream: in})
	go func() {
		for _, c := range []UIMessageChunk{{"type": "start", "messageId": "msg-123"}, {"type": "text-start", "id": "text-1"}, {"type": "text-delta", "id": "text-1", "delta": "Hello"}} {
			select {
			case in <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	deadline := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case m, ok := <-out:
			if !ok {
				t.Fatal("snapshots ended before a text part was received")
			}
			for _, p := range m.Parts {
				if uiPartText(p) != "" {
					done = true
				}
			}
		case <-deadline:
			t.Fatal("no text snapshot")
		}
	}
	cancel()
	select {
	case _, ok := <-errs:
		if ok {
			t.Fatal("unexpected error after cancel")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadUIMessages did not stop after the cancel")
	}
	select {
	case in <- UIMessageChunk{"type": "text-delta", "id": "text-1", "delta": " more"}:
		t.Fatal("the input is still read after the cancel")
	case <-time.After(50 * time.Millisecond):
	}
}

// TS: packages/ai/src/ui-message-stream/read-ui-message-stream.test.ts :: readUIMessageStream > resumes raw text input after persistence (dynamic: %s)
func TestTSPortV060CoreReadUIMessagesResumesRawTextInput(t *testing.T) {
	for _, dynamic := range []bool{false, true} {
		t.Run(map[bool]string{false: "dynamic false", true: "dynamic true"}[dynamic], func(t *testing.T) {
			messages := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{},
				UIMessageChunk{"type": "start", "messageId": "message-1"},
				UIMessageChunk{"type": "tool-input-start", "toolCallId": "call-1", "toolName": "exec", "inputEncoding": "text", "dynamic": dynamic},
				UIMessageChunk{"type": "tool-input-delta", "toolCallId": "call-1", "inputTextDelta": `text("`},
			)
			if len(messages) == 0 {
				t.Fatal("no snapshots")
			}
			persisted, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: []UIMessage{messages[len(messages)-1]}})
			if err != nil {
				t.Fatal(err)
			}
			check := func(stage string, parts []UIMessagePart, text string) {
				t.Helper()
				p := tsPortV060CoreJSON(t, parts[0]).(map[string]interface{})
				if p["state"] != "input-streaming" || p["inputEncoding"] != "text" || p["input"] != text || p["rawInput"] != text {
					t.Fatalf("%s part = %v, want input-streaming text %q", stage, p, text)
				}
			}
			check("persisted", persisted[0].Parts, `text("`)
			resumed := tsPortV060CoreReadAll(t, ReadUIMessagesOptions{Message: &persisted[0], TerminateOnError: true},
				UIMessageChunk{"type": "tool-input-delta", "toolCallId": "call-1", "inputTextDelta": "probe\");\n"},
			)
			if len(resumed) == 0 {
				t.Fatal("no resumed snapshots")
			}
			check("resumed", resumed[len(resumed)-1].Parts, "text(\"probe\");\n")
		})
	}
}

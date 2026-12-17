package langchain

import (
	"context"
	"reflect"
	"testing"
)

// Ports of stream-callbacks.test.ts. TS createCallbacksTransformer is an
// internal text transformer that the package does not export, and Go has no
// standalone counterpart: the callbacks it drives (onStart, onToken, onText,
// onFinal) run inside ToUIMessageStream. Each input string is one direct
// model chunk with the same message id, so it becomes one text-delta, and the
// text-delta deltas of the output are the strings that TS passes through.
// Go callbacks have no promise form, so "async" cases run the same callback.

// scRun streams the chunks through the adapter and returns the text deltas.
func scRun(t *testing.T, input []string, cb *StreamCallbacks) []string {
	t.Helper()
	ch := make(chan interface{}, len(input))
	for _, s := range input {
		ch <- h3Map("type", "ai", "id", "msg-1", "content", s)
	}
	close(ch)
	out, errs := ToUIMessageStreamFromAnyWithCallbacks(context.Background(), ch, cb)
	deltas := []string{}
	for _, c := range collectOutputChunks(t, out, errs) {
		if c["type"] == "text-delta" {
			deltas = append(deltas, c["delta"].(string))
		}
	}
	return deltas
}

// scRecorder collects every call of the callbacks it builds.
type scRecorder struct{ starts, tokens, texts, finals []string }

func (r *scRecorder) callbacks() *StreamCallbacks {
	return &StreamCallbacks{
		OnStart: func() error { r.starts = append(r.starts, "start"); return nil },
		OnToken: func(s string) error { r.tokens = append(r.tokens, s); return nil },
		OnText:  func(s string) error { r.texts = append(r.texts, s); return nil },
		OnFinal: func(s string) error { r.finals = append(r.finals, s); return nil },
	}
}

func scWant(t *testing.T, name string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %#v, want %#v", name, got, want)
	}
}

var scHelloWorld = []string{"Hello", " ", "World"}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should pass through messages without callbacks
func TestTSPortH4StreamCallbacksPassThroughWithoutCallbacks(t *testing.T) {
	scWant(t, "deltas", scRun(t, scHelloWorld, nil), scHelloWorld)
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should pass through messages with empty callbacks object
func TestTSPortH4StreamCallbacksPassThroughWithEmptyCallbacks(t *testing.T) {
	scWant(t, "deltas", scRun(t, scHelloWorld, &StreamCallbacks{}), scHelloWorld)
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call onStart once at the beginning
func TestTSPortH4StreamCallbacksOnStartOnce(t *testing.T) {
	var r scRecorder
	scRun(t, scHelloWorld, &StreamCallbacks{OnStart: r.callbacks().OnStart})
	scWant(t, "onStart calls", r.starts, []string{"start"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call async onStart
func TestTSPortH4StreamCallbacksAsyncOnStart(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"Hello"}, &StreamCallbacks{OnStart: r.callbacks().OnStart})
	scWant(t, "onStart calls", r.starts, []string{"start"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call onToken for each message
func TestTSPortH4StreamCallbacksOnTokenEachMessage(t *testing.T) {
	var r scRecorder
	scRun(t, scHelloWorld, &StreamCallbacks{OnToken: r.callbacks().OnToken})
	scWant(t, "onToken calls", r.tokens, scHelloWorld)
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call async onToken
func TestTSPortH4StreamCallbacksAsyncOnToken(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"Hello", "World"}, &StreamCallbacks{OnToken: r.callbacks().OnToken})
	if len(r.tokens) != 2 {
		t.Fatalf("onToken calls = %#v, want 2", r.tokens)
	}
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call onText for each string message
func TestTSPortH4StreamCallbacksOnTextEachMessage(t *testing.T) {
	var r scRecorder
	scRun(t, scHelloWorld, &StreamCallbacks{OnText: r.callbacks().OnText})
	scWant(t, "onText calls", r.texts, scHelloWorld)
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call async onText
func TestTSPortH4StreamCallbacksAsyncOnText(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"Hello"}, &StreamCallbacks{OnText: r.callbacks().OnText})
	scWant(t, "onText calls", r.texts, []string{"Hello"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call onFinal with aggregated response
func TestTSPortH4StreamCallbacksOnFinalAggregated(t *testing.T) {
	var r scRecorder
	scRun(t, scHelloWorld, &StreamCallbacks{OnFinal: r.callbacks().OnFinal})
	scWant(t, "onFinal calls", r.finals, []string{"Hello World"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call async onFinal
func TestTSPortH4StreamCallbacksAsyncOnFinal(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"Hello", "World"}, &StreamCallbacks{OnFinal: r.callbacks().OnFinal})
	scWant(t, "onFinal calls", r.finals, []string{"HelloWorld"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call onFinal with empty string when no messages
func TestTSPortH4StreamCallbacksOnFinalEmptyStream(t *testing.T) {
	var r scRecorder
	scRun(t, nil, &StreamCallbacks{OnFinal: r.callbacks().OnFinal})
	scWant(t, "onFinal calls", r.finals, []string{""})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should call all callbacks in correct order
func TestTSPortH4StreamCallbacksCorrectOrder(t *testing.T) {
	var order []string
	scRun(t, []string{"A", "B"}, &StreamCallbacks{
		OnStart: func() error { order = append(order, "start"); return nil },
		OnToken: func(s string) error { order = append(order, "token:"+s); return nil },
		OnText:  func(s string) error { order = append(order, "text:"+s); return nil },
		OnFinal: func(s string) error { order = append(order, "final:"+s); return nil },
	})
	scWant(t, "order", order, []string{"start", "token:A", "text:A", "token:B", "text:B", "final:AB"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should handle single character messages
func TestTSPortH4StreamCallbacksSingleCharacterMessages(t *testing.T) {
	var r scRecorder
	cb := r.callbacks()
	scRun(t, []string{"a", "b", "c"}, &StreamCallbacks{OnToken: cb.OnToken, OnFinal: cb.OnFinal})
	if len(r.tokens) != 3 {
		t.Fatalf("onToken calls = %#v, want 3", r.tokens)
	}
	scWant(t, "onFinal calls", r.finals, []string{"abc"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should handle messages with special characters
func TestTSPortH4StreamCallbacksSpecialCharacters(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"Hello\n", "World\t", "!"}, &StreamCallbacks{OnFinal: r.callbacks().OnFinal})
	scWant(t, "onFinal calls", r.finals, []string{"Hello\nWorld\t!"})
}

// TS: packages/langchain/src/stream-callbacks.test.ts :: createCallbacksTransformer > should handle unicode characters
func TestTSPortH4StreamCallbacksUnicode(t *testing.T) {
	var r scRecorder
	scRun(t, []string{"こんにちは", " ", "🌍"}, &StreamCallbacks{OnFinal: r.callbacks().OnFinal})
	scWant(t, "onFinal calls", r.finals, []string{"こんにちは 🌍"})
}

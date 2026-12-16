package ai

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// v060c3NotifyWithWatchdog runs Notify and fails if it does not return in 20s.
func v060c3NotifyWithWatchdog[E any](t *testing.T, event E, listeners ...Listener[E]) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		Notify(context.Background(), event, listeners...)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: Notify did not return")
	}
}

// Go Notify runs the listeners concurrently (TS Promise.all starts them in
// array order), so the recorded calls are compared as a set.
func TestV060Core3NotifyListenerArrays(t *testing.T) {
	record := func(calls *[]string, mu *sync.Mutex, name string) func() {
		return func() { mu.Lock(); *calls = append(*calls, name); mu.Unlock() }
	}
	sorted := func(calls []string) []string {
		out := append([]string(nil), calls...)
		sort.Strings(out)
		return out
	}

	// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > array callbacks > should call all onToolExecutionStart listeners in an array
	t.Run("start listeners", func(t *testing.T) {
		var mu sync.Mutex
		var calls []string
		first, second := record(&calls, &mu, "first"), record(&calls, &mu, "second")
		v060c3NotifyWithWatchdog(t, OnToolCallStartEvent{},
			func(context.Context, OnToolCallStartEvent) { first() },
			func(context.Context, OnToolCallStartEvent) { second() })
		if got := sorted(calls); len(got) != 2 || got[0] != "first" || got[1] != "second" {
			t.Fatalf("calls = %v", calls)
		}
	})

	// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > array callbacks > should call all onToolExecutionEnd listeners in an array
	t.Run("end listeners", func(t *testing.T) {
		var mu sync.Mutex
		var calls []string
		first, second := record(&calls, &mu, "first"), record(&calls, &mu, "second")
		v060c3NotifyWithWatchdog(t, OnToolCallFinishEvent{},
			func(context.Context, OnToolCallFinishEvent) { first() },
			func(context.Context, OnToolCallFinishEvent) { second() })
		if got := sorted(calls); len(got) != 2 || got[0] != "first" || got[1] != "second" {
			t.Fatalf("calls = %v", calls)
		}
	})

	// TS: packages/ai/src/generate-text/execute-tool-call.test.ts :: executeToolCall > array callbacks > should not break when one listener in the array throws
	t.Run("one listener throws", func(t *testing.T) {
		var mu sync.Mutex
		var calls []string
		startSecond, finishSecond := record(&calls, &mu, "second-start"), record(&calls, &mu, "second-finish")
		v060c3NotifyWithWatchdog(t, OnToolCallStartEvent{},
			func(context.Context, OnToolCallStartEvent) { panic(errors.New("listener error")) },
			func(context.Context, OnToolCallStartEvent) { startSecond() })
		v060c3NotifyWithWatchdog(t, OnToolCallFinishEvent{},
			func(context.Context, OnToolCallFinishEvent) { panic(errors.New("listener error")) },
			func(context.Context, OnToolCallFinishEvent) { finishSecond() })
		if len(calls) != 2 || calls[0] != "second-start" || calls[1] != "second-finish" {
			t.Fatalf("calls = %v", calls)
		}
	})
}

// v060c3DisconnectWriter accepts the first write; the second write is the
// one pending when the client disconnects: it cancels the request context
// and fails, as a net/http write on a closed connection does.
type v060c3DisconnectWriter struct {
	writes int
	cancel context.CancelFunc
}

func (w *v060c3DisconnectWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes >= 2 {
		w.cancel()
		return 0, errors.New("client disconnected")
	}
	return len(p), nil
}

// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > backpressure handling > should stop waiting for drain when the client disconnects
//
// Go has no drain event: a write blocked on a slow client returns an error
// when the connection closes. TS asserts cancel was called once and no write
// followed the disconnect (writeCallCount 2); the stream stays open (a third
// chunk is never read).
func TestV060Core3PipeTextStopsOnDisconnectDuringWrite(t *testing.T) {
	stream := &closeTrackingTextStream{
		TextStream: testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "chunk1"},
			{Type: provider.ChunkTypeText, Text: "chunk2"},
			{Type: provider.ChunkTypeText, Text: "chunk3"},
		}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &v060c3DisconnectWriter{cancel: cancel}
	if err := PipeTextStreamToWriter(ctx, stream, w); err == nil {
		t.Fatal("expected an error after the client disconnected")
	}
	if stream.closeCalls != 1 {
		t.Fatalf("Close() calls = %d, want 1", stream.closeCalls)
	}
	if w.writes != 2 {
		t.Fatalf("writes = %d, want 2", w.writes)
	}
}

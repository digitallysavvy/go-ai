package ai

import (
	"testing"
	"time"
)

// Go: the idle source is a chunk channel and the timer is the test's own
// (r114keepAliveTimer), fired by hand; the SSE writer is PipeUIMessageChunksToResponse.
// TS: packages/ai/src/ui-message-stream/create-sse-stream-with-keep-alive.test.ts :: createSseStreamWithKeepAlive > should send an opening comment immediately and comments while the source is idle
func TestTSPortV060CoreKeepAliveOpeningThenIdleComments(t *testing.T) {
	keepAlive := 100 * time.Millisecond
	timer := &r114keepAliveTimer{c: make(chan time.Time, 1), resets: make(chan time.Duration, 64)}
	buf := &syncBuffer{}
	chunks := make(chan UIMessageChunk)
	done := make(chan error, 1)
	go func() {
		done <- PipeUIMessageChunksToResponse(chunks, buf, &UIMessageStreamResponseInit{KeepAliveMs: &keepAlive,
			newKeepAliveTimer: func(time.Duration) uiKeepAliveTimer { return timer }})
	}()
	waitForContains(t, buf, []byte(": stream-open\n\n"), 30*time.Second)
	if got := buf.String(); got != ": stream-open\n\n" {
		t.Fatalf("before the timer fires = %q, want only the opening comment", got)
	}
	timer.c <- time.Time{}
	waitForContains(t, buf, []byte(": keep-alive\n\n"), 30*time.Second)
	if got := buf.String(); got != ": stream-open\n\n: keep-alive\n\n" {
		t.Fatalf("after the timer fires = %q", got)
	}
	// TS ends with reader.cancel(); the Go writer ends when the source closes.
	close(chunks)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("writer did not finish")
	}
}

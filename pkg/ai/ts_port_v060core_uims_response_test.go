package ai

import (
	"io"
	"sync"
	"testing"
	"time"
)

// Go: every ConsumeSSEStream callback is a plain function, so the TS callback
// that does not return a promise is a callback that copies the stream
// synchronously and returns nothing but nil. TS starts stream.pipeTo and returns
// without waiting; Go documents that the copy is dropped once the callback
// returns, so this callback reads it before returning (the goroutine-after-return
// form is not supported, see the report).
// TS: packages/ai/src/ui-message-stream/create-ui-message-stream-response.test.ts :: createUIMessageStreamResponse > should handle synchronous consumeSseStream
func TestTSPortV060CoreResponseSynchronousConsumeSSEStream(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	consumed := make(chan string, 1)
	resp, err := CreateUIMessageChunksResponse(
		r76streamChan(UIMessageChunk{"type": "text-delta", "id": "1", "delta": "sync-test"}),
		&UIMessageStreamResponseInit{Status: 200, ConsumeSSEStream: func(r io.Reader) error {
			mu.Lock()
			calls++
			mu.Unlock()
			b, err := io.ReadAll(r)
			consumed <- string(b)
			return err
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	mu.Lock()
	if calls > 1 {
		t.Fatalf("consume calls = %d, want at most 1 before the body is read", calls)
	}
	mu.Unlock()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	const want = "data: {\"type\":\"text-delta\",\"id\":\"1\",\"delta\":\"sync-test\"}\n\ndata: [DONE]\n\n"
	if string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	select {
	case got := <-consumed:
		if got != want {
			t.Fatalf("consumed = %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the callback's copy did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("consume calls = %d, want 1", calls)
	}
}

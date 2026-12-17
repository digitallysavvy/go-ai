package providers_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

// Which layer decides a retry of a stream that broke after it delivered a
// chunk: pkg/ai retries the DoStream call (TS streamText retries the doStream
// call), and DoStream had already returned the open stream; the read failure
// that internalhttp turns into the retryable "Failed to process successful
// response" error reaches the stream's consumer. So the call is made once,
// the delivered text is kept and the error part carries the failure, though
// it is retryable and MaxRetries is 2.
func TestStreamBrokenAfterAChunkIsNotRestartedByTheRetry(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Request-Id", "request-id")
		_, _ = io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"partial"},"finish_reason":null}]}`+"\n\n")
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()
	model, err := openai.New(openai.Config{APIKey: "test-key", BaseURL: srv.URL}).ChatModel("gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	two := 2
	res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "hi", MaxRetries: &two})
	if err != nil {
		t.Fatalf("StreamText: %v", err)
	}
	var text string
	var streamErr error
	for chunk := range res.ChunksContext(ctx) {
		switch chunk.Type {
		case provider.ChunkTypeText:
			text += chunk.Text
		case provider.ChunkTypeError:
			streamErr = chunk.Err
		}
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog: the stream did not end")
	}
	if streamErr == nil {
		streamErr = res.Err()
	}
	if n := posts.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1: a stream that delivered a chunk was restarted", n)
	}
	if text != "partial" {
		t.Fatalf("text = %q, want the delivered chunk", text)
	}
	var pe *providererrors.ProviderError
	if !errors.As(streamErr, &pe) || pe.Message != "Failed to process successful response" || pe.StatusCode != 200 || !pe.IsRetryable() {
		t.Fatalf("stream error = %v (%T), want the retryable \"Failed to process successful response\"", streamErr, streamErr)
	}
	if !errors.Is(streamErr, io.ErrUnexpectedEOF) {
		t.Fatalf("the read error is not reachable: %v", streamErr)
	}
}

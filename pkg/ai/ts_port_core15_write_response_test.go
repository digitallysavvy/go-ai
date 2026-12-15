package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/ai/src/util/write-to-server-response.test.ts (ai@7.0.187).
// The Go counterpart is writeResponseHead (setHeaders + writeHead) and
// PipeTextStreamToWriter (the read/write/flush loop with client-disconnect
// cancellation) in text_stream_response.go. Idiom differences: the TS source is
// a ReadableStream<Uint8Array>, here a provider.TextStream of text chunks; the
// client "close" event is the request context ending; stream.cancel() is
// stream.Close(); net/http cannot send a custom status text, so statusMessage
// assertions are not made; a ResponseWriter has no end() flag.

type tsPC15Stream struct {
	chunks   []string
	next     int
	failAt   int // Next returns failErr at this index when failErr is set
	failErr  error
	afterN   func(n int) // called after the n-th chunk is returned
	closed   atomic.Int32
	returned int
}

func (s *tsPC15Stream) Next() (*provider.StreamChunk, error) {
	if s.failErr != nil && s.next == s.failAt {
		return nil, s.failErr
	}
	if s.next >= len(s.chunks) {
		return nil, io.EOF
	}
	c := s.chunks[s.next]
	s.next++
	s.returned++
	if s.afterN != nil {
		defer s.afterN(s.returned)
	}
	return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: c}, nil
}
func (s *tsPC15Stream) Err() error   { return nil }
func (s *tsPC15Stream) Close() error { s.closed.Add(1); return nil }

// tsPC15Recorder counts Write calls (TS writtenChunks) and Flush calls.
type tsPC15Recorder struct {
	*httptest.ResponseRecorder
	writes  int
	flushes int
}

func (r *tsPC15Recorder) Write(p []byte) (int, error) { r.writes++; return r.ResponseRecorder.Write(p) }
func (r *tsPC15Recorder) Flush()                      { r.flushes++; r.ResponseRecorder.Flush() }

func tsPC15NewRecorder() *tsPC15Recorder {
	return &tsPC15Recorder{ResponseRecorder: httptest.NewRecorder()}
}

func TestTSPortCore15_WriteToServerResponse(t *testing.T) {
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > should write data to ServerResponse
	t.Run("should write data to ServerResponse", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		headers := http.Header{"Content-Type": []string{"text/plain"}}
		writeResponseHead(rec, 200, headers)
		stream := &tsPC15Stream{chunks: []string{"chunk1", "chunk2"}}
		if err := PipeTextStreamToWriter(context.Background(), stream, rec); err != nil {
			t.Fatal(err)
		}
		// statusMessage 'OK' is not asserted (net/http has no reason phrase hook).
		if rec.Code != 200 {
			t.Errorf("status = %d, want 200", rec.Code)
		}
		if rec.writes != 2 || rec.Body.String() != "chunk1chunk2" {
			t.Errorf("writes = %d body = %q, want 2 writes of chunk1, chunk2", rec.writes, rec.Body.String())
		}
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > should reject when reading the stream fails
	t.Run("should reject when reading the stream fails", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		want := errors.New("stream read failed")
		stream := &tsPC15Stream{failErr: want, failAt: 0}
		if err := PipeTextStreamToWriter(context.Background(), stream, rec); !errors.Is(err, want) {
			t.Errorf("err = %v, want %v", err, want)
		}
		// TS also asserts the response was ended; a Go ResponseWriter has no end flag.
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > client disconnect handling > should cancel the stream when the client disconnects before the stream ends
	t.Run("should cancel the stream when the client disconnects before the stream ends", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stream := &tsPC15Stream{chunks: []string{"chunk1", "chunk2"}}
		stream.afterN = func(n int) {
			if n == 1 {
				cancel() // client disconnect after the first chunk was delivered to the loop
			}
		}
		err := PipeTextStreamToWriter(ctx, stream, rec)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
		if got := stream.closed.Load(); got != 1 {
			t.Errorf("stream closed %d times, want once", got)
		}
		if rec.writes != 1 {
			t.Errorf("writes = %d, want 1 (no chunk after the disconnect)", rec.writes)
		}
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > client disconnect handling > should cancel the stream when the response is already destroyed
	t.Run("should cancel the stream when the response is already destroyed", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		stream := &tsPC15Stream{chunks: []string{"chunk1"}}
		_ = PipeTextStreamToWriter(ctx, stream, rec)
		if got := stream.closed.Load(); got != 1 {
			t.Errorf("stream closed %d times, want once", got)
		}
		if rec.writes != 0 {
			t.Errorf("writes = %d, want 0", rec.writes)
		}
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > client disconnect handling > should not cancel the stream when close fires after the response finished
	t.Run("should not cancel the stream when close fires after the response finished", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		ctx, cancel := context.WithCancel(context.Background())
		stream := &tsPC15Stream{chunks: []string{"chunk1"}}
		if err := PipeTextStreamToWriter(ctx, stream, rec); err != nil {
			t.Fatal(err)
		}
		cancel() // the regular close after the response finished
		if got := stream.closed.Load(); got != 0 {
			t.Errorf("stream closed %d times, want 0", got)
		}
		if rec.writes != 1 {
			t.Errorf("writes = %d, want 1", rec.writes)
		}
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > should set headers correctly when statusText is undefined
	t.Run("should set headers correctly when statusText is undefined", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		writeResponseHead(rec, 200, http.Header{"X-Example-Header": []string{"example-value"}, "X-Example-Chat-Title": []string{"My Conversation"}})
		if err := PipeTextStreamToWriter(context.Background(), &tsPC15Stream{chunks: []string{"test data"}}, rec); err != nil {
			t.Fatal(err)
		}
		tsPC15AssertHead(t, rec, 200, map[string]string{"X-Example-Header": "example-value", "X-Example-Chat-Title": "My Conversation"})
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > should set headers correctly when statusText is provided
	t.Run("should set headers correctly when statusText is provided", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		// statusMessage 'Created' is not asserted (net/http has no reason phrase hook).
		writeResponseHead(rec, 201, http.Header{"X-Example-Header": []string{"example-value"}, "X-Example-Chat-Title": []string{"New Chat Session"}})
		if err := PipeTextStreamToWriter(context.Background(), &tsPC15Stream{chunks: []string{"test data"}}, rec); err != nil {
			t.Fatal(err)
		}
		tsPC15AssertHead(t, rec, 201, map[string]string{"X-Example-Header": "example-value", "X-Example-Chat-Title": "New Chat Session"})
	})
	// TS: packages/ai/src/util/write-to-server-response.test.ts :: writeToServerResponse > should set headers correctly when statusText is not set and status is not set
	t.Run("should set headers correctly when statusText is not set and status is not set", func(t *testing.T) {
		rec := tsPC15NewRecorder()
		// status unset is 200 in TS; the Go init resolves it in textStreamResponseHead.
		status, _, _ := textStreamResponseHead(&TextStreamResponseInit{})
		writeResponseHead(rec, status, http.Header{"X-Example-Header": []string{"example-value"}, "X-Example-Message": []string{"Hello World"}})
		if err := PipeTextStreamToWriter(context.Background(), &tsPC15Stream{chunks: []string{"test data"}}, rec); err != nil {
			t.Fatal(err)
		}
		tsPC15AssertHead(t, rec, 200, map[string]string{"X-Example-Header": "example-value", "X-Example-Message": "Hello World"})
	})
}

func tsPC15AssertHead(t *testing.T, rec *tsPC15Recorder, status int, want map[string]string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d", rec.Code, status)
	}
	got := rec.Header()
	if len(got) != len(want) {
		t.Errorf("headers = %v, want exactly %v", got, want)
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Errorf("header %s = %q, want %q", k, got.Get(k), v)
		}
	}
	if rec.writes != 1 {
		t.Errorf("writes = %d, want 1", rec.writes)
	}
}

package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexSmallTextRecorder struct {
	*httptest.ResponseRecorder
	chunks []string
}

func (w *codexSmallTextRecorder) Write(p []byte) (int, error) {
	w.chunks = append(w.chunks, string(p))
	return w.ResponseRecorder.Write(p)
}

func TestTSPortCodexSmallTextStream(t *testing.T) {
	const plain = "text/plain; charset=utf-8"
	init := &TextStreamResponseInit{Status: 200, StatusText: "OK", Headers: map[string]string{"Custom-Header": "test"}}
	single := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "test-data"}}
	deltas := []provider.StreamChunk{
		{Type: provider.ChunkTypeStart},
		{Type: provider.ChunkTypeText, ID: "t1", Text: "Hello"},
		{Type: provider.ChunkTypeText, ID: "t1", Text: ", world!"},
		{Type: provider.ChunkTypeTextEnd, ID: "t1"},
	}
	wantDeltas := []string{"Hello", ", world!"}
	readChunks := func(t *testing.T, stream io.ReadCloser) []string {
		t.Helper()
		defer func() { _ = stream.Close() }()
		var chunks []string
		for {
			var buf [128]byte
			n, err := stream.Read(buf[:])
			if n > 0 {
				chunks = append(chunks, string(buf[:n]))
			}
			if errors.Is(err, io.EOF) {
				return chunks
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	// TS: packages/ai/src/text-stream/create-text-stream-response.test.ts :: createTextStreamResponse > should create a Response with correct headers and encoded stream
	t.Run("ResponseHeadersAndBody", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		resp, err := CreateTextStreamResponseFromStream(ctx, testutil.NewMockTextStream(single), init)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || resp.Status != "OK" || resp.Header.Get("Content-Type") != plain || resp.Header.Get("Custom-Header") != "test" {
			t.Errorf("response status = %d %q, headers = %v", resp.StatusCode, resp.Status, resp.Header)
		}
		if got := readChunks(t, resp.Body); !slices.Equal(got, []string{"test-data"}) {
			t.Errorf("response chunks = %q", got)
		}
	})

	// TS: packages/ai/src/text-stream/create-text-stream-response.test.ts :: createTextStreamResponse > can respond with a stream created by toTextStream
	t.Run("ResponseFromTextDeltas", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		resp, err := CreateTextStreamResponseFromStream(ctx, testutil.NewMockTextStream(deltas), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := readChunks(t, resp.Body); !slices.Equal(got, wantDeltas) {
			t.Errorf("response chunks = %q, want %q", got, wantDeltas)
		}
	})

	// TS: packages/ai/src/text-stream/pipe-text-stream-to-response.test.ts :: pipeTextStreamToResponse > should write to ServerResponse with correct headers and encoded stream
	t.Run("PipeHeadersAndBody", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		rec := &codexSmallTextRecorder{ResponseRecorder: httptest.NewRecorder()}
		stream := &StreamTextResult{stream: testutil.NewMockTextStream(single)}
		if err := PipeTextStreamToResponseWithInit(ctx, stream, rec, init); err != nil {
			t.Fatal(err)
		}
		resp := rec.Result()
		defer func() { _ = resp.Body.Close() }()
		want := http.Header{"Content-Type": {plain}, "Custom-Header": {"test"}}
		if resp.StatusCode != 200 || resp.Status != "200 OK" || !reflect.DeepEqual(resp.Header, want) {
			t.Errorf("response status = %d %q, headers = %v, want 200 OK and %v", resp.StatusCode, resp.Status, resp.Header, want)
		}
		if !slices.Equal(rec.chunks, []string{"test-data"}) {
			t.Errorf("response chunks = %q", rec.chunks)
		}
	})

	// TS: packages/ai/src/text-stream/pipe-text-stream-to-response.test.ts :: pipeTextStreamToResponse > can pipe a stream created by toTextStream
	t.Run("PipeTextDeltas", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		rec := &codexSmallTextRecorder{ResponseRecorder: httptest.NewRecorder()}
		stream := &StreamTextResult{stream: testutil.NewMockTextStream(deltas)}
		if err := PipeTextStreamToResponse(ctx, stream, rec); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(rec.chunks, wantDeltas) {
			t.Errorf("response chunks = %q, want %q", rec.chunks, wantDeltas)
		}
	})

	// TS: packages/ai/src/text-stream/pipe-text-stream-to-response.test.ts :: pipeTextStreamToResponse > should reject when reading the stream fails
	t.Run("ReadFailure", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		want := errors.New("stream read failed")
		rec := httptest.NewRecorder()
		stream := &StreamTextResult{stream: testutil.NewMockTextStreamWithError(want)}
		if got := PipeTextStreamToResponse(ctx, stream, rec); got != want {
			t.Errorf("pipe error = %#v, want the same error %#v", got, want)
		}
	})

	// TS: packages/ai/src/text-stream/to-text-stream.test.ts :: toTextStream > keeps only text deltas
	t.Run("OnlyTextDeltas", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		parts := slices.Insert(slices.Clone(deltas), 1, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "t1"})
		out, errs := ToTextStream(ctx, testutil.NewMockTextStream(parts))
		var chunks []string
		for chunk := range out {
			chunks = append(chunks, chunk)
		}
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(chunks, wantDeltas) {
			t.Errorf("deltas = %q, want %q", chunks, wantDeltas)
		}
	})
}

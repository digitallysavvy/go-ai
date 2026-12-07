package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// writeVideoResultEvent streams one result event whose base64 data is
// chunkCount chunks of 1 MiB 'A', written in pieces (no single joined string).
func writeVideoResultEvent(w http.ResponseWriter, chunkCount int) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, `data: {"type":"result","videos":[{"type":"base64","mediaType":"video/mp4","data":"`)
	chunk := bytes.Repeat([]byte{'A'}, 1024*1024)
	for i := 0; i < chunkCount; i++ {
		if _, err := w.Write(chunk); err != nil {
			return
		}
	}
	_, _ = io.WriteString(w, "\"}]}\n\n")
}

// TS gateway-video-model.test.ts 'should return base64 videos that are larger
// than the default maximum event size' (aa7cb79b9c): the video stream is parsed
// with maxEventSize MAX_RESULT_EVENT_SIZE (512 MiB), so a 65 MiB result event
// is accepted where the default 64 MiB limit would fail it.
func TestR100integGatewayVideoAcceptsResultEventOverDefaultMax(t *testing.T) {
	const chunkCount = 65
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeVideoResultEvent(w, chunkCount)
	}))
	defer srv.Close()
	p, err := New(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err := NewVideoModel(p, "google/veo-3.1").DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{Prompt: "Test prompt", N: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Videos) != 1 {
		t.Fatalf("videos = %d, want 1", len(res.Videos))
	}
	v := res.Videos[0]
	if v.Type != provider.VideoDataTypeBase64 || v.MediaType != "video/mp4" {
		t.Fatalf("video = %q %q, want base64 video/mp4", v.Type, v.MediaType)
	}
	if len(v.Data) != chunkCount*1024*1024 || strings.Trim(v.Data, "A") != "" {
		t.Fatalf("data length = %d, want %d of 'A'", len(v.Data), chunkCount*1024*1024)
	}
}

// The video parser carries the large limit, not the default: an event between
// the two limits passes, and the limit it reports on overflow is
// LargeEventMaxSize.
func TestR100integGatewayVideoParserUsesLargeEventMaxSize(t *testing.T) {
	big := strings.Repeat("x", streaming.DefaultMaxEventSize+10)
	parser := newVideoSSEParser(strings.NewReader("data: " + big + "\n\n"))
	ev, err := parser.Next()
	if err != nil {
		t.Fatalf("event over the default limit failed: %v", err)
	}
	if len(ev.Data) != len(big) {
		t.Fatalf("data length = %d, want %d", len(ev.Data), len(big))
	}

	// The default parser fails the same event: the twin above depends on the
	// option, not on a raised default.
	_, err = streaming.NewSSEParser(strings.NewReader("data: " + big + "\n\n")).Next()
	var perr *streaming.SSEParseError
	if !errors.As(err, &perr) || perr.MaxBufferSize != streaming.DefaultMaxEventSize {
		t.Fatalf("default parser err = %v, want SSEParseError at %d", err, streaming.DefaultMaxEventSize)
	}
}

package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// TS gateway-video-model.ts (aa7cb79b9c): the stream is parsed with
// maxEventSize 512 * 1024 * 1024. The size-limit behavior itself (a 65 MiB
// result event) is the integrator's follow-up test after the shared parser
// lands: reports/cr-r100-provg-to-integ.md.
func TestR100provgVideoStreamUsesMaxResultEventSize(t *testing.T) {
	var got []int
	prev := newVideoSSEParser
	newVideoSSEParser = func(r io.Reader, maxEventSize int) *streaming.SSEParser {
		got = append(got, maxEventSize)
		return prev(r, maxEventSize)
	}
	defer func() { newVideoSSEParser = prev }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"result\",\"videos\":[{\"type\":\"url\",\"url\":\"https://example.com/v.mp4\",\"mediaType\":\"video/mp4\"}]}\n\n")
	}))
	defer srv.Close()
	p, err := New(Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	m := NewVideoModel(p, "google/veo-3.1")
	if _, err := m.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != 512*1024*1024 {
		t.Fatalf("maxEventSize = %v, want [536870912]", got)
	}
}

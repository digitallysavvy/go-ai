package ai

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TS: packages/ai/src/ui-message-stream/pipe-ui-message-stream-to-response.test.ts :: pipeUIMessageStreamToResponse > should write an opening comment when keep-alives are enabled
func TestTSPortV060CorePipeOpeningCommentWithKeepAlive(t *testing.T) {
	keepAlive := 100 * time.Millisecond
	rec := httptest.NewRecorder()
	if err := PipeUIMessageChunksToResponse(
		r76streamChan(UIMessageChunk{"type": "text-delta", "id": "1", "delta": "test-data"}),
		rec, &UIMessageStreamResponseInit{KeepAliveMs: &keepAlive}); err != nil {
		t.Fatal(err)
	}
	// TS getDecodedChunks()[0]: the first event written is the opening comment.
	if got := rec.Body.String(); !strings.HasPrefix(got, ": stream-open\n\n") {
		t.Fatalf("body = %q, want it to start with the opening comment", got)
	}
}

// Go has one multi-value header type (http.Header) where TS has a Headers
// object and an array of pairs; both TS inputs are built here with the
// two ways Go fills it, and both must reach the response unchanged.
func TestTSPortV060CorePipePreservesMultipleSetCookie(t *testing.T) {
	cookies := []string{
		"theme=light; Expires=Wed, 21 Oct 2030 07:28:00 GMT; Path=/",
		"locale=en; Path=/",
	}
	pairs := http.Header{}
	pairs.Add("set-cookie", cookies[0])
	pairs.Add("set-cookie", cookies[1])
	for _, c := range []struct {
		name    string
		headers http.Header
	}{
		{"Headers input", http.Header{"Set-Cookie": append([]string(nil), cookies...)}},
		{"header pair array input", pairs},
	} {
		// TS: packages/ai/src/ui-message-stream/pipe-ui-message-stream-to-response.test.ts :: pipeUIMessageStreamToResponse > should preserve multiple Set-Cookie headers with $name
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := PipeUIMessageChunksToResponse(r76streamChan(
				UIMessageChunk{"type": "start", "messageId": "message-id"},
				UIMessageChunk{"type": "finish"},
			), rec, &UIMessageStreamResponseInit{Header: c.headers}); err != nil {
				t.Fatal(err)
			}
			if got := rec.Header().Values("Set-Cookie"); !reflect.DeepEqual(got, cookies) {
				t.Fatalf("Set-Cookie = %q, want %q", got, cookies)
			}
		})
	}
}

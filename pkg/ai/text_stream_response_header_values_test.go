package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

var textStreamTestCookies = []string{
	"theme=light; Expires=Wed, 21 Oct 2030 07:28:00 GMT; Path=/",
	"locale=en; Path=/",
}

// TS: packages/ai/src/text-stream/pipe-text-stream-to-response.test.ts :: pipeTextStreamToResponse > should preserve multiple Set-Cookie headers with $name
// Go form of both TS inputs (Headers and header pairs): HeaderValues.
func TestPipeTextStreamToResponsePreservesRepeatedHeaderValues(t *testing.T) {
	t.Parallel()
	stream := testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "test-data"}, {Type: provider.ChunkTypeFinish}})
	rec := httptest.NewRecorder()
	init := &TextStreamResponseInit{HeaderValues: http.Header{"set-cookie": textStreamTestCookies}}
	if err := PipeTextStreamToResponseWithInit(context.Background(), &StreamTextResult{stream: stream}, rec, init); err != nil {
		t.Fatal(err)
	}
	got := rec.Result().Header.Values("Set-Cookie")
	if len(got) != 2 || got[0] != textStreamTestCookies[0] || got[1] != textStreamTestCookies[1] {
		t.Fatalf("Set-Cookie = %q, want %q", got, textStreamTestCookies)
	}
	if ct := rec.Result().Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if body := rec.Body.String(); body != "test-data" {
		t.Fatalf("body = %q", body)
	}
}

// createTextStreamResponse uses the same prepareHeaders (TS
// create-text-stream-response.ts); a Content-Type among the values replaces
// the default.
func TestCreateTextStreamResponseHeaderValuesRepeatAndOverrideDefault(t *testing.T) {
	t.Parallel()
	stream := testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeFinish}})
	resp, err := CreateTextStreamResponseFromStream(context.Background(), stream, &TextStreamResponseInit{
		HeaderValues: http.Header{"Set-Cookie": textStreamTestCookies, "content-type": {"text/markdown"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Values("Set-Cookie"); len(got) != 2 || got[1] != textStreamTestCookies[1] {
		t.Fatalf("Set-Cookie = %q", got)
	}
	if got := resp.Header.Values("Content-Type"); len(got) != 1 || got[0] != "text/markdown" {
		t.Fatalf("Content-Type = %q, want only text/markdown", got)
	}
}

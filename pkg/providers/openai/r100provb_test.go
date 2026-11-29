package openai

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r100provbBigEventReader streams one SSE event of about 65 MiB in 1 MiB
// chunks: head, 65 MiB of "A", tail (TS aa7cb79b9c / 80d778a6d5 tests).
type r100provbBigEventReader struct {
	chunks []string
}

func r100provbBigEvent(head, tail string) *r100provbBigEventReader {
	mib := strings.Repeat("A", 1024*1024)
	r := &r100provbBigEventReader{chunks: []string{head}}
	for i := 0; i < 65; i++ {
		r.chunks = append(r.chunks, mib)
	}
	r.chunks = append(r.chunks, tail)
	return r
}

func (r *r100provbBigEventReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if r.chunks[0] == "" {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

// TS openai-responses-language-model.test.ts doStream "should parse a
// response.completed event that is larger than the default maximum event size".
func TestR100provbResponsesAcceptsEventOver64MiB(t *testing.T) {
	r := r100provbBigEvent(
		`data: {"type":"response.completed","response":{"id":"resp_1","created_at":1741269019,"model":"gpt-5.4","service_tier":"default","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":0}},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`,
		"\"}]}}\n\n")
	s := newResponsesStream(io.NopCloser(r), false)
	var finish *provider.StreamChunk
	for {
		c, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
		if c.Type == provider.ChunkTypeError {
			t.Fatalf("error part: %v", c.Err)
		}
		if c.Type == provider.ChunkTypeFinish {
			finish = c
		}
	}
	if finish == nil || finish.Usage == nil || finish.Usage.InputTokens == nil || finish.Usage.OutputTokens == nil {
		t.Fatalf("finish = %+v", finish)
	}
	if got := *finish.Usage.InputTokens; got != 10 {
		t.Errorf("input tokens = %d", got)
	}
	if got := *finish.Usage.OutputTokens; got != 20 {
		t.Errorf("output tokens = %d", got)
	}
}

package xai

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r100provbBigEventReader struct{ chunks []string }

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

// TS xai-responses-language-model.test.ts doStream "should parse a
// response.completed event that is larger than the default maximum event size".
func TestR100provbXAIResponsesAcceptsEventOver64MiB(t *testing.T) {
	mib := strings.Repeat("A", 1024*1024)
	r := &r100provbBigEventReader{chunks: []string{`data: {"type":"response.completed","response":{"id":"resp_1","created_at":1700000000,"model":"grok-4.5","object":"response","status":"completed","usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30},"output":[{"type":"image_generation_call","id":"ig_1","status":"completed","result":"`}}
	for i := 0; i < 65; i++ {
		r.chunks = append(r.chunks, mib)
	}
	r.chunks = append(r.chunks, "\"}]}}\n\n")
	s := newXAIResponsesStream(io.NopCloser(r))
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
	if finish == nil || finish.Usage == nil || finish.Usage.InputTokens == nil || *finish.Usage.InputTokens != 10 || *finish.Usage.OutputTokens != 20 {
		t.Fatalf("finish = %+v", finish)
	}
}

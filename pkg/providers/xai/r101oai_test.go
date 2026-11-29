package xai

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS xai-responses-language-model.test.ts "should parse a response.completed
// event that is larger than the default maximum event size" also asserts the
// finish reason (read only from response.completed): unified "stop".
func TestR101oaiXAIResponsesOver64MiBEventFinishesWithStop(t *testing.T) {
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
			t.Fatal(err)
		}
		if c.Type == provider.ChunkTypeFinish {
			finish = c
		}
	}
	if finish == nil || finish.FinishReason != types.FinishReasonStop {
		t.Fatalf("finish = %+v, want finish reason stop", finish)
	}
}

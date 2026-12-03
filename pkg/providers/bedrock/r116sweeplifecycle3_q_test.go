package bedrock

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/eventstream"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits) over AWS event-stream frames.

func r116sl3qBedrockFrame(payload string) string {
	return string(buildBedrockEventFrame(map[string]string{":message-type": "event", ":event-type": "contentBlockDelta"}, []byte(payload)))
}

func TestR116SL3QBedrockConverseStreamExits(t *testing.T) {
	full := r116sl3qBedrockFrame(`{"contentBlockIndex":0,"delta":{"text":"hi"}}`)
	streamcontract.RunExits(t, "bedrockConverseStream", streamcontract.ExitsConfig{
		Frame:     full,
		Cut:       full[:len(full)/2],
		Malformed: r116sl3qBedrockFrame(`{not json`),
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := &bedrockConverseStream{
			decoder: eventstream.NewDecoder(src), body: src,
			contentBlocks: map[int]*bedrockStreamContentBlock{}, finishReason: types.FinishReasonInterrupted,
		}
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

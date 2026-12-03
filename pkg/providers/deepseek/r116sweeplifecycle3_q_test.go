package deepseek

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits) built like DoStream builds it.

func TestR116SL3QDeepseekResponsesStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "deepseekResponsesStream", streamcontract.ExitsConfig{
		Frame:     `data: {"type":"response.output_text.delta","item_id":"a","delta":"x"}` + "\n\n",
		Cut:       `data: {"type":"response.output_text.del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := &deepseekResponsesStream{
			reader: src, parser: streaming.NewSSEParser(src), finishReason: types.FinishReasonInterrupted,
			openText: map[string]bool{}, openReasoning: map[string]bool{}, functionCalls: map[string]*deepseekResponsesCallState{},
		}
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}, Prime: func() error { _, err := s.Next(); return err }}
	})
}

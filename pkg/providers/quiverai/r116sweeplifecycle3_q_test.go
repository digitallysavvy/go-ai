package quiverai

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the wrapper stream
// (pkg/internal/streamcontract RunExits) over an OpenAI-compatible inner stream.

func TestR116SL3QQuiverAIStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "quiverAIStream", streamcontract.ExitsConfig{
		Frame:     `data: {"choices":[{"index":0,"delta":{"content":"x"}}]}` + "\n\n",
		Cut:       `data: {"choices":[{"index":0,"del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := &quiverAIStream{
			inner:    streaming.NewOpenAICompatStream(src, func(string) types.FinishReason { return types.FinishReasonStop }),
			warnings: []types.Warning{{Type: "other", Message: "w"}},
		}
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

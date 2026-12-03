package perplexity

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits), built by the constructor.

func TestR116SL3QPerplexityAgentStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "perplexityAgentStream", streamcontract.ExitsConfig{
		Frame:     `data: {"type":"response.output_text.delta","delta":"x","output_index":0,"content_index":0}` + "\n\n",
		Cut:       `data: {"type":"response.output_text.del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := newPerplexityAgentStream(src, nil, false, nil)
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

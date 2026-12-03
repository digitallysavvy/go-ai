package huggingface

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits), built by newHFStream.

func TestR116SL3QHFStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "hfStream", streamcontract.ExitsConfig{
		Frame:     `data: {"type":"response.output_text.delta","item_id":"a","delta":"x","output_index":0,"content_index":0}` + "\n\n",
		Cut:       `data: {"type":"response.output_text.del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := newHFStream(src, nil, "huggingface.responses")
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

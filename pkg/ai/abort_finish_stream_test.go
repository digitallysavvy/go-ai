package ai

import (
	"errors"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TestAbortAsFinishStreamPendingPathSequenceAndSyntheticFlag pins what Next
// returns around an abort: the base's own chunks are not synthetic; the end
// of the aborted run (an empty step when none is open, finish-step, finish)
// comes from the pending queue, every part of it synthetic, then io.EOF.
func TestAbortAsFinishStreamPendingPathSequenceAndSyntheticFlag(t *testing.T) {
	type step struct {
		typ       provider.ChunkType
		synthetic bool
	}
	cases := []struct {
		name string
		base []provider.StreamChunk
		want []step
	}{
		{
			name: "abort inside an open step",
			base: []provider.StreamChunk{{Type: provider.ChunkTypeStartStep}, {Type: provider.ChunkTypeAbort}},
			want: []step{
				{provider.ChunkTypeStartStep, false},
				{provider.ChunkTypeFinishStep, true},
				{provider.ChunkTypeFinish, true},
			},
		},
		{
			name: "abort with no step open gets an empty step",
			base: []provider.StreamChunk{{Type: provider.ChunkTypeAbort}},
			want: []step{
				{provider.ChunkTypeStartStep, true},
				{provider.ChunkTypeFinishStep, true},
				{provider.ChunkTypeFinish, true},
			},
		},
		{
			name: "abort after a finished step",
			base: []provider.StreamChunk{{Type: provider.ChunkTypeStartStep}, {Type: provider.ChunkTypeFinishStep}, {Type: provider.ChunkTypeAbort}},
			want: []step{
				{provider.ChunkTypeStartStep, false},
				{provider.ChunkTypeFinishStep, false},
				{provider.ChunkTypeStartStep, true},
				{provider.ChunkTypeFinishStep, true},
				{provider.ChunkTypeFinish, true},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &abortAsFinishStream{base: testutil.NewMockTextStream(c.base)}
			for i, w := range c.want {
				chunk, err := s.Next()
				if err != nil || chunk == nil {
					t.Fatalf("Next %d = (%v, %v)", i, chunk, err)
				}
				if chunk.Type != w.typ || s.synthetic != w.synthetic {
					t.Errorf("Next %d = %s synthetic=%v, want %s synthetic=%v", i, chunk.Type, s.synthetic, w.typ, w.synthetic)
				}
			}
			if chunk, err := s.Next(); chunk != nil || !errors.Is(err, io.EOF) || s.synthetic {
				t.Errorf("after the end: (%v, %v) synthetic=%v, want io.EOF", chunk, err, s.synthetic)
			}
		})
	}
}

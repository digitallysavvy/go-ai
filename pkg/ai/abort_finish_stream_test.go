package ai

import (
	"context"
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

// abortErrStream returns the given chunks, then an abort error with no chunk
// (a cursor that read the abort part already), as the isAbortErr branch of Next
// expects.
type abortErrStream struct {
	chunks []provider.StreamChunk
}

func (s *abortErrStream) Next() (*provider.StreamChunk, error) {
	if len(s.chunks) > 0 {
		c := s.chunks[0]
		s.chunks = s.chunks[1:]
		return &c, nil
	}
	return nil, context.Canceled
}
func (s *abortErrStream) Err() error   { return nil }
func (s *abortErrStream) Close() error { return nil }

// TestAbortAsFinishStreamAbortErrorWithoutPart: the abort ERROR (no abort part)
// ends the run the same way, with the same sequence and synthetic flags.
func TestAbortAsFinishStreamAbortErrorWithoutPart(t *testing.T) {
	type step struct {
		typ       provider.ChunkType
		synthetic bool
	}
	cases := []struct {
		name string
		base []provider.StreamChunk
		want []step
	}{
		{"step open", []provider.StreamChunk{{Type: provider.ChunkTypeStartStep}}, []step{
			{provider.ChunkTypeStartStep, false}, {provider.ChunkTypeFinishStep, true}, {provider.ChunkTypeFinish, true}}},
		{"no step open", nil, []step{
			{provider.ChunkTypeStartStep, true}, {provider.ChunkTypeFinishStep, true}, {provider.ChunkTypeFinish, true}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &abortAsFinishStream{base: &abortErrStream{chunks: c.base}}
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

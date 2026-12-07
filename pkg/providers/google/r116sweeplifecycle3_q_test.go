package google

import (
	"errors"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle3 (Q): the two in-memory replay streams
// (googleBatchInlineResultsStream, sliceTextStream) have no goroutine, no
// source and no waiter; the cells close them at every position and assert the
// terminal state, the failed-start variant included.

func TestR116SL3QGoogleBatchInlineResultsStreamEveryPosition(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		for k := 0; k <= n+1; k++ {
			s := newGoogleBatchInlineResultsStream(&Batch{}, make([]googleBatchInlinedResponseWire, n))
			for i := 0; i < k; i++ {
				_, _ = s.Next()
			}
			for i := 0; i < 3; i++ {
				if err := s.Close(); err != nil {
					t.Fatalf("n=%d k=%d: Close = %v", n, k, err)
				}
			}
			for i := 0; i < 3; i++ {
				if r, err := s.Next(); err != io.EOF || r != nil {
					t.Fatalf("n=%d k=%d: Next after Close = %v, %v", n, k, r, err)
				}
			}
			if err := s.Err(); err != nil {
				t.Fatalf("n=%d k=%d: Err = %v", n, k, err)
			}
		}
		// natural end stays at io.EOF
		s := newGoogleBatchInlineResultsStream(&Batch{}, make([]googleBatchInlinedResponseWire, n))
		for i := 0; i < n; i++ {
			if _, err := s.Next(); err != nil {
				t.Fatalf("n=%d: Next #%d: %v", n, i, err)
			}
		}
		for i := 0; i < 3; i++ {
			if _, err := s.Next(); err != io.EOF {
				t.Fatalf("n=%d: Next after the end = %v", n, err)
			}
		}
	}
}

func TestR116SL3QSliceTextStreamEveryPosition(t *testing.T) {
	mk := func(n int) []*provider.StreamChunk {
		c := make([]*provider.StreamChunk, n)
		for i := range c {
			c[i] = &provider.StreamChunk{}
		}
		return c
	}
	for _, n := range []int{0, 1, 3} {
		for k := 0; k <= n+1; k++ {
			s := &sliceTextStream{chunks: mk(n)}
			for i := 0; i < k; i++ {
				_, _ = s.Next()
			}
			for i := 0; i < 3; i++ {
				_ = s.Close()
			}
			for i := 0; i < 3; i++ {
				if c, err := s.Next(); err != io.EOF || c != nil {
					t.Fatalf("n=%d k=%d: Next after Close = %v, %v", n, k, c, err)
				}
			}
			if err := s.Err(); err != nil {
				t.Fatalf("n=%d k=%d: Err = %v", n, k, err)
			}
		}
		s := &sliceTextStream{chunks: mk(n)}
		for i := 0; i < n; i++ {
			if _, err := s.Next(); err != nil {
				t.Fatalf("n=%d: Next #%d: %v", n, i, err)
			}
		}
		for i := 0; i < 3; i++ {
			if _, err := s.Next(); err != io.EOF {
				t.Fatalf("n=%d: Next after the end = %v", n, err)
			}
		}
		if err := s.Err(); err != nil {
			t.Fatalf("n=%d: Err after the end = %v", n, err)
		}
	}
	// a start that failed (TS start() threw): the error is the first result and stays
	boom := errors.New("boom")
	s := &sliceTextStream{chunks: mk(2), failed: true, err: boom}
	for i := 0; i < 3; i++ {
		if c, err := s.Next(); err != boom || c != nil {
			t.Fatalf("failed start: Next #%d = %v, %v, want the error", i, c, err)
		}
	}
	if s.Err() != boom {
		t.Fatalf("failed start: Err = %v", s.Err())
	}
	_ = s.Close()
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("failed start: Next after Close = %v, want io.EOF", err)
	}
}

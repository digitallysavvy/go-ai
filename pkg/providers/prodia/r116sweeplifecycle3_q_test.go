package prodia

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle3 (Q): prodiaTextStream replays a pre-built slice
// (no goroutine, source or waiter); the cells close it at every position and
// assert the terminal state.

func r116sl3qProdiaChunks(n int) []*provider.StreamChunk {
	c := make([]*provider.StreamChunk, n)
	for i := range c {
		c[i] = &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}
	}
	return c
}

func TestR116SL3QProdiaTextStreamEveryPosition(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		for k := 0; k <= n+1; k++ {
			s := &prodiaTextStream{chunks: r116sl3qProdiaChunks(n)}
			for i := 0; i < k; i++ {
				_, _ = s.Next()
			}
			for i := 0; i < 3; i++ {
				if err := s.Close(); err != nil {
					t.Fatalf("n=%d k=%d: Close = %v", n, k, err)
				}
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
		s := &prodiaTextStream{chunks: r116sl3qProdiaChunks(n)}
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

func TestR116SL3QProdiaTextStreamContract(t *testing.T) {
	streamcontract.Run(t, "prodiaTextStream", func(t *testing.T) streamcontract.Subject {
		s := &prodiaTextStream{chunks: r116sl3qProdiaChunks(50)}
		return streamcontract.Subject{Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err, Finite: true}
	})
}

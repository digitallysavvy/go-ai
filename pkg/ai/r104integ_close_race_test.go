package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestR104integPrefixedStreamCloseWhileNextRuns: the first step's stream
// with initial chunks (resumed approvals, InitialStreamChunks) is closed by
// StreamTextResult.Close on the caller's goroutine while the step goroutine
// may be inside Next. Under -race this failed while Close wrote the index
// that Next reads.
func TestR104integPrefixedStreamCloseWhileNextRuns(t *testing.T) {
	prefix := make([]provider.StreamChunk, 500)
	for i := range prefix {
		prefix[i] = provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}
	}
	s := &prefixedTextStream{prefix: prefix}
	first := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		signalled := false
		for {
			if _, err := s.Next(); err != nil {
				break
			}
			if !signalled {
				signalled = true
				close(first)
			}
		}
		if !signalled {
			close(first)
		}
	}()
	<-first
	_ = s.Close()
	<-done
	if _, err := s.Next(); err == nil {
		t.Fatal("Next after Close returned a chunk, want an error")
	}
}

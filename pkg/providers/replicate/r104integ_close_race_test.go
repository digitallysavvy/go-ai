package replicate

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR104integCloseWhileNextRuns closes the stream from the test goroutine
// while another goroutine is still calling Next (StreamTextResult.Close does
// this on a mid-stream close). Under -race this failed while Close wrote a
// plain bool that Next reads.
func TestR104integCloseWhileNextRuns(t *testing.T) {
	var s provider.TextStream = &replicateStream{result: &types.GenerateResult{Text: strings.Repeat("abcdefghij", 200), FinishReason: types.FinishReasonStop}}
	first := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		signalled := false
		for i := 0; i < 10000; i++ {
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

package bedrock

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/eventstream"
)

// TestR104integCloseWhileNextRuns closes the stream from the test goroutine
// while another goroutine is inside Next, blocked on the response body
// (StreamTextResult.Close does this on a mid-stream close). Under -race this
// failed while Close wrote the plain `done` bool that Next reads.
func TestR104integCloseWhileNextRuns(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := &bedrockConverseStream{
		decoder:       eventstream.NewDecoder(pr),
		body:          pr,
		contentBlocks: map[int]*bedrockStreamContentBlock{},
		finishReason:  types.FinishReasonInterrupted,
	}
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

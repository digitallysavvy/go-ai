package fx

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// A prompt that follows a caller abort waits for the aborted turn to finish
// (the agent settles the abort at once, before the turn clears its state), and
// that wait is bounded by the prompt's own ctx.
func TestLibfxPromptAfterAbortWaitIsBoundedByItsContext(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	ctx := context.Background()
	s, err := h.DoStart(ctx, startOpts(newFakeSandbox(), "abort-bounded"))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32
	m.setRun(func(ctx context.Context, _ runtimeOptions) error {
		if runs.Add(1) > 1 {
			return nil
		}
		close(started)
		<-ctx.Done()
		return nil
	})
	m.mu.Lock()
	m.close = func() error { <-release; return nil }
	m.mu.Unlock()
	reason := errors.New("caller abort")
	turnCtx, cancel := context.WithCancelCause(ctx)
	first := &partLog{}
	control, err := s.DoPromptTurn(turnCtx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("first"), Emit: first.emit})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	cancel(reason)

	waitCtx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	result := make(chan error, 1)
	go func() {
		_, err := s.DoPromptTurn(waitCtx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("second")})
		result <- err
	}()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("second prompt error = %v, want its own deadline", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the second prompt did not return when its ctx ended")
	}
	close(release)
	if err := waitDone(t, control); err != reason {
		t.Fatalf("first turn err = %v, want the abort reason", err)
	}
	if err := doTurn(t, s, harness.PromptTurnOptions{Prompt: harness.TextPrompt("third")}); err != nil {
		t.Fatalf("prompt after the aborted turn settled: %v", err)
	}
}

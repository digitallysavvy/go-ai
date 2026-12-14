package fx

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// The error text of a failed host tool is read before the session lock is
// taken: a tool error whose Error panics leaves the lock free.
type r121errTextPanics struct{}

func (r121errTextPanics) Error() string { panic("error text boom") }

func TestR121harnessC4SessionLockFreeAfterToolErrorPanic(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	sb := newFakeSandbox()
	sb.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		return providerutils.SandboxRunResult{}, r121errTextPanics{}
	}
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		defer func() { _ = recover() }() // the production request goroutine is a guard.Go that recovers
		_, _ = invoke(o, "bash", "call-1", map[string]any{"command": "echo hi"})
		return nil
	})
	s, err := h.DoStart(context.Background(), startOpts(sb, "zv"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
	case <-time.After(10 * time.Second):
		t.Log("turn did not end")
	}
	ls := s.(*libfxSession)
	got := make(chan bool, 1)
	go func() { got <- ls.mu.TryLock() }()
	select {
	case ok := <-got:
		if !ok {
			t.Fatal("session lock still held after the tool error panicked")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hang")
	}
}

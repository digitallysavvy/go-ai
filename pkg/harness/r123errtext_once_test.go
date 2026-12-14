package harness

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

type r123countErr struct{ n *atomic.Int32 }

func (e r123countErr) Error() string { e.n.Add(1); return "counted adapter error" }

func r123runFailing(t *testing.T, cancelFirst bool, err error) time.Duration {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess := &mockSession{id: "r7"}
	sess.doPromptTurn = func(context.Context, PromptTurnOptions) (PromptControl, error) {
		if cancelFirst {
			cancel()
		}
		return nil, err
	}
	h := &mockHarnessAdapter{id: "mock", session: sess}
	start := time.Now()
	out := runPrompt(ctx, runPromptInput{Harness: h, Session: sess, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	stream := out.Result.Stream()
	for {
		if _, e := stream.Next(); e != nil {
			break
		}
	}
	testwait.Recv(t, out.Done)
	return time.Since(start)
}

// An ordinary failing turn does not wait on the 5 s bound.
func TestR123ErrTextOrdinaryErrorCost(t *testing.T) {
	logs := captureTurnLogs(t)
	for _, cancelFirst := range []bool{false, true} {
		var n atomic.Int32
		d := r123runFailing(t, cancelFirst, r123countErr{&n})
		t.Logf("cancelFirst=%v elapsed=%v Error() calls=%d logs=%q", cancelFirst, d, n.Load(), logs())
		if d > time.Second {
			t.Fatalf("an ordinary failing turn took %v", d)
		}
	}
}

// The comment and report say the text is read ONCE and passed on. Count.
func TestR123ErrTextReadOnce(t *testing.T) {
	_ = captureTurnLogs(t)
	var n atomic.Int32
	r123runFailing(t, false, r123countErr{&n})
	if got := n.Load(); got != 1 {
		t.Fatalf("Error() was called %d times on one failing turn (claim: read once and passed on)", got)
	}
}

// Bound per read: errText on a blocking Error with a small bound returns the fallback.
func TestR123ErrTextBlockingBound(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	d := &turnDriver{ownCancelBound: 20 * time.Millisecond}
	start := time.Now()
	got := d.errText(r123blockErr{block})
	el := time.Since(start)
	t.Logf("text=%q elapsed=%v", got, el)
	if got != errTextFallback || el > 2*time.Second {
		t.Fatalf("text=%q elapsed=%v", got, el)
	}
}

type r123blockErr struct{ c chan struct{} }

func (e r123blockErr) Error() string { <-e.c; return "late" }

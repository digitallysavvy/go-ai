package opencode

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

func r116v5Prompt(s *session, ctx context.Context, got *[]harness.StreamPart) (harness.PromptControl, error) {
	return s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("p"), Emit: func(p harness.StreamPart) {
		if got != nil {
			*got = append(*got, p)
		}
	}})
}

// Item 2: an aborted turn whose live bridge never answers. The next prompt
// waits for the drain (TS awaits it without any bound: same). The way out in
// Go: the next prompt's own ctx, and every teardown (Destroy, Stop, Suspend).
func TestR116verify5SilentAbortedBridgeWayOut(t *testing.T) {
	setup := func(t *testing.T) (*session, *bridge.Channel, *r116v4Conn, context.CancelFunc) {
		s, ch, conn := r116v4Session(t)
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := r116v5Prompt(s, ctx, nil); err != nil {
			t.Fatal(err)
		}
		cancel()
		for {
			s.mu.Lock()
			st := s.turns[0].st
			s.mu.Unlock()
			if st == tsAborted {
				break
			}
			runtime.Gosched()
		}
		return s, ch, conn, cancel
	}
	t.Run("own-ctx", func(t *testing.T) {
		s, _, _, _ := setup(t)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := r116v5Prompt(s, ctx, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("want the prompt's own deadline, got %v", err)
		}
	})
	for _, how := range []string{"destroy", "stop", "suspend", "detach"} {
		t.Run(how, func(t *testing.T) {
			stopReplyTimeout = 50 * time.Millisecond
			t.Cleanup(func() { stopReplyTimeout = 5 * time.Second })
			s, _, _, _ := setup(t)
			res := make(chan error, 1)
			go func() { _, err := r116v5Prompt(s, context.Background(), nil); res <- err }()
			time.Sleep(50 * time.Millisecond)
			select {
			case <-res:
				t.Fatal("prompt did not wait for the aborted turn")
			default:
			}
			switch how {
			case "destroy":
				_ = s.DoDestroy(context.Background())
			case "stop":
				_, _ = s.DoStop(context.Background())
			case "suspend":
				_, _ = s.DoSuspendTurn(context.Background())
			case "detach":
				_, _ = s.DoDetach(context.Background())
			}
			select {
			case <-res: // returns (error or a control on a closed channel): not stuck
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not unblock the waiting prompt", how)
			}
		})
	}
}

// Item 3: the ordering in which the previous turn's finish used to be
// delivered to the next turn. error(1) -> caller released -> next prompt
// (skipThrough = 1) -> the bridge's finally-block finish(2) is read after the
// next prompt began. The turn is in the owed state: the next prompt waits for
// that finish, so it is consumed by ITS turn.
func TestR116verify5GhostFinishIsConsumedByItsOwnTurn(t *testing.T) {
	s, _, conn := r116v4Session(t)
	pc, err := r116v5Prompt(s, context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- r116vFrame("error", 1)
	testwait.Recv(t, pc.Done())
	res := make(chan harness.PromptControl, 1)
	var got []harness.StreamPart
	go func() { pc2, _ := r116v5Prompt(s, context.Background(), &got); res <- pc2 }()
	select {
	case <-res:
		t.Fatal("the next prompt was wired before the owed finish arrived")
	case <-time.After(100 * time.Millisecond):
	}
	conn.in <- r116vFrame("finish", 2) // the ghost
	pc2, _ := testwait.Recv(t, res)
	select {
	case <-pc2.Done():
		t.Fatal("the previous turn's finish ended the next turn")
	case <-time.After(100 * time.Millisecond):
	}
	conn.in <- r116vFrame("finish", 3)
	select {
	case <-pc2.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the next turn never finished")
	}
}

// A bridge that ends a failed turn with the error alone must not wedge the
// next prompt for good: the grace releases it.
func TestR116verify5ErrorOnlyBridgeReleasedByGrace(t *testing.T) {
	old := owedFinishGrace
	owedFinishGrace = 50 * time.Millisecond
	t.Cleanup(func() { owedFinishGrace = old })
	s, _, conn := r116v4Session(t)
	pc, err := r116v5Prompt(s, context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- r116vFrame("error", 1)
	testwait.Recv(t, pc.Done())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := r116v5Prompt(s, ctx, nil); err != nil {
		t.Fatalf("the next prompt after an error-only turn: %v", err)
	}
}

// Same class, compaction: it waits for the owed finish, so the ghost cannot
// complete it before the bridge ran it.
func TestR116verify5GhostFinishDoesNotCompleteACompaction(t *testing.T) {
	s, _, conn := r116v4Session(t)
	pc, err := r116v5Prompt(s, context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- r116vFrame("error", 1)
	testwait.Recv(t, pc.Done())
	res := make(chan error, 1)
	go func() { res <- s.DoCompact(context.Background(), "") }()
	time.Sleep(100 * time.Millisecond)
	for _, f := range conn.frames() {
		if contains(f, `"compact"`) {
			t.Fatal("the compaction started before the owed finish arrived")
		}
	}
	conn.in <- r116vFrame("finish", 2) // the errored turn's late finish
	for {
		n := 0
		for _, f := range conn.frames() {
			if contains(f, `"compact"`) {
				n++
			}
		}
		if n > 0 {
			break
		}
		runtime.Gosched()
	}
	select {
	case err := <-res:
		t.Fatalf("the ghost finish completed the compaction (err=%v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	conn.in <- r116vFrame("finish", 3)
	if err := <-res; err != nil {
		t.Fatal(err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Item 3, measured: the bridge emits error and its finally-block finish back to
// back; the caller retries the moment Done closes (a retry loop). How often does
// the retry's turn end on the errored turn's finish?
func TestR116verify5GhostRateBackToBack(t *testing.T) {
	const rounds = 300
	ghost := 0
	for i := 0; i < rounds; i++ {
		s, _, conn := r116v4Session(t)
		pc, err := r116v5Prompt(s, context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		conn.in <- r116vFrame("error", 1)
		conn.in <- r116vFrame("finish", 2)
		testwait.Recv(t, pc.Done())
		pc2, err := r116v5Prompt(s, context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-pc2.Done():
			ghost++
		case <-time.After(5 * time.Millisecond):
		}
		_ = pc2
		_ = s.DoDestroy(context.Background())
	}
	t.Logf("back-to-back error+finish, immediate retry: %d of %d retries ended on the previous turn's finish", ghost, rounds)
	if ghost != 0 {
		t.Errorf("%d retries ended on the errored turn's finish", ghost)
	}
}

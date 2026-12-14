package opencode

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// r116v3AbortGoroutineDecided reports whether the turn's abort goroutine has
// reached its decision point: the turn is claimed and waits for the start
// result (state cancelWired; before the state machine the goroutine parked on
// a channel) or already past it (an abort frame reached the connection).
// Observed, not slept for: it reads the turn state and the wire.
func r116v3AbortGoroutineDecided(s *session, conn *r116vConn) bool {
	for _, f := range conn.frames() {
		if strings.Contains(f, `"type":"abort"`) {
			return true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if t.st == tsCancelWired {
			return true
		}
	}
	return false
}

func r116v3WaitDecided(t *testing.T, s *session, conn *r116vConn) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second) // failure net only
	for !r116v3AbortGoroutineDecided(s, conn) {
		if time.Now().After(deadline) {
			t.Fatal("the abort goroutine never reached its decision point")
		}
		runtime.Gosched()
	}
}

func r116v3FrameOrder(conn *r116vConn) (start, abort int) {
	start, abort = -1, -1
	for i, f := range conn.frames() {
		if strings.Contains(f, `"type":"start"`) && start < 0 {
			start = i
		}
		if strings.Contains(f, `"type":"abort"`) && abort < 0 {
			abort = i
		}
	}
	return
}

// Deterministic order test. The start path is held inside startBase (the model
// transform, which runs after the turn is wired and before the start frame is
// built); the context is cancelled there, and the abort goroutine is observed
// at its decision point before the start path is released. The wire must then
// carry start before abort. (Without the wait the abort frame is already on the
// wire at that point and the start frame follows it.)
func TestR116verify3AbortFrameFollowsStartFrame(t *testing.T) {
	for _, path := range []string{"prompt", "continue"} {
		t.Run(path, func(t *testing.T) {
			s, _, conn := r116vSession(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			inTransform, release := make(chan struct{}), make(chan struct{})
			s.p.transformModel = func(m string) (string, error) {
				close(inTransform)
				testwait.Recv(t, release)
				return m, nil
			}
			s.mu.Lock()
			s.rerunContinue = true // a continue that starts a native turn
			// continue waits for an aborted turn's drain: use a closed one
			closed := make(chan struct{})
			close(closed)
			s.abortedTurnDrain = closed
			s.mu.Unlock()
			type res struct {
				pc  harness.PromptControl
				err error
			}
			out := make(chan res, 1)
			go func() {
				var pc harness.PromptControl
				var err error
				if path == "prompt" {
					pc, err = s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
				} else {
					pc, err = s.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
				}
				out <- res{pc, err}
			}()
			testwait.Recv(t, inTransform)
			cancel()
			r116v3WaitDecided(t, s, conn)
			close(release)
			r, _ := testwait.Recv(t, out)
			if r.err != nil {
				t.Fatal(r.err)
			}
			select {
			case <-r.pc.Done():
			case <-time.After(10 * time.Second): // failure net only
				t.Fatal("the aborted turn never settled")
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				start, abort := r116v3FrameOrder(conn)
				if start >= 0 && abort >= 0 {
					if abort < start {
						t.Fatalf("abort frame (idx %d) before start frame (idx %d): %v", abort, start, conn.frames())
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("frames %v", conn.frames())
				}
				runtime.Gosched()
			}
		})
	}
}

// The turn's start fails while the context is cancelled: the abort goroutine has
// already claimed the turn and waits for the start frame, which never goes out.
// No abort frame may be sent (the bridge has no turn), and the turn must finish:
// the next prompt and a compaction must not wait forever.
func TestR116verify3StartFailsWhileCancelled(t *testing.T) {
	for _, path := range []string{"prompt", "continue"} {
		t.Run(path, func(t *testing.T) {
			s, _, conn := r116vSession(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			inTransform, release := make(chan struct{}), make(chan struct{})
			s.p.transformModel = func(m string) (string, error) {
				select {
				case <-inTransform:
				default:
					close(inTransform)
				}
				testwait.Recv(t, release)
				return "", errors.New("model cannot be mapped")
			}
			s.mu.Lock()
			s.rerunContinue = true
			closed := make(chan struct{})
			close(closed)
			s.abortedTurnDrain = closed
			s.mu.Unlock()
			errc := make(chan error, 1)
			go func() {
				var err error
				if path == "prompt" {
					_, err = s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
				} else {
					_, err = s.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
				}
				errc <- err
			}()
			testwait.Recv(t, inTransform)
			cancel()
			r116v3WaitDecided(t, s, conn)
			close(release)
			if err := <-errc; err == nil {
				t.Fatal("expected the start to fail")
			}
			r116turnIsFinished(t, s)
			for _, f := range conn.frames() {
				if strings.Contains(f, `"type":"abort"`) {
					t.Fatalf("an abort frame went to a bridge that never got a turn: %v", conn.frames())
				}
			}
			// the session is usable again
			s.p.transformModel = nil
			ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel2()
			pc, err := s.DoPromptTurn(ctx2, harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatalf("the next prompt: %v", err)
			}
			_ = pc
		})
	}
}

// A panic out of the start path (the model transform is caller-supplied) must
// finish the turn and release the abort goroutine; the panic still propagates.
func TestR116verify3StartPathPanicFinishesTheTurn(t *testing.T) {
	s, _, conn := r116vSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.p.transformModel = func(string) (string, error) { panic("transform bug") }
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Error("the panic did not propagate")
			}
		}()
		_, _ = s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
	}()
	r116turnIsFinished(t, s)
	cancel()
	for _, f := range conn.frames() {
		if strings.Contains(f, `"type":"abort"`) {
			t.Fatalf("abort frame for a turn that never started: %v", conn.frames())
		}
	}
}

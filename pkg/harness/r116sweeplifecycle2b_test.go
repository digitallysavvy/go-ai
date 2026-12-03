package harness

// Round 116, slice sweep-lifecycle2b: the session's two small state holders
// (steerHandoff and suspendCall) and the window between startTrackedTurn and
// the turn driver: every exit event must settle them.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
)

func r116b2Agent(t *testing.T, sess *mockSession) (*Agent, *AgentSession) {
	t.Helper()
	res := &mockHarnessResult{}
	sess.id = "r116b2"
	res.session = sess
	res.harness = &mockHarnessAdapter{id: "mock", session: sess}
	return newTestAgent(t, res, nil, Callbacks{}, nil)
}

func r116b2Within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func r116b2OKTurn(res *mockHarnessResult) func(context.Context, PromptTurnOptions) (PromptControl, error) {
	return func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
		base := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
		go func() {
			for _, p := range r116finishParts() {
				o.Emit(p)
			}
			close(base.done)
		}()
		return base, nil
	}
}

// An adapter that panics synchronously from DoPromptTurn reaches the caller of
// Generate (which can recover it); the session must not stay "running": the
// next turn works.
func TestR116Sweep2bAdapterPanicInStartLeavesSessionIdle(t *testing.T) {
	for _, mode := range []string{"prompt"} {
		t.Run(mode, func(t *testing.T) {
			res := &mockHarnessResult{}
			first := true
			sess := &mockSession{}
			ok := r116b2OKTurn(res)
			sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				if first {
					first = false
					panic("adapter start panic")
				}
				return ok(ctx, o)
			}
			a, session := r116b2Agent(t, sess)
			r116b2Within(t, 5*time.Second, "first Generate", func() {
				defer func() { _ = recover() }()
				_, _ = a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session})
			})
			if session.HasUnfinishedTurn() {
				t.Fatal("the session is still running a turn that never started")
			}
			r116b2Within(t, 5*time.Second, "next Generate", func() {
				if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session}); err != nil {
					t.Errorf("next turn: %v", err)
				}
			})
		})
	}
}

// ExperimentalSteerTurn waits on the handoff for the turn's control. Every exit
// of the turn before the control exists must wake the waiter with an error.
func TestR116Sweep2bSteerHandoffExits(t *testing.T) {
	for _, exit := range []string{"start-error", "ctx-cancel-of-waiter", "destroy", "suspend", "detach"} {
		t.Run(exit, func(t *testing.T) {
			res := &mockHarnessResult{}
			startGate := make(chan struct{})
			sess := &mockSession{}
			var once sync.Once
			release := func() { once.Do(func() { close(startGate) }) }
			defer release()
			sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				<-startGate // the adapter has not returned the control yet
				if exit == "start-error" {
					return nil, errors.New("start failed")
				}
				return r116b2OKTurn(res)(ctx, o)
			}
			a, session := r116b2Agent(t, sess)
			go func() {
				_, _ = a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session})
			}()
			deadline := time.Now().Add(3 * time.Second)
			for !session.HasUnfinishedTurn() && time.Now().Before(deadline) {
				time.Sleep(2 * time.Millisecond)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			errc := make(chan error, 1)
			go func() { errc <- session.ExperimentalSteerTurn(ctx, "steer") }()
			time.Sleep(30 * time.Millisecond) // the waiter is parked on the handoff
			switch exit {
			case "start-error":
				release()
			case "ctx-cancel-of-waiter":
				cancel()
			case "destroy":
				_ = session.Destroy(context.Background())
			case "suspend":
				go func() { _, _ = session.SuspendTurn(context.Background()) }()
			case "detach":
				go func() { _, _ = session.Detach(context.Background()) }()
			}
			select {
			case err := <-errc:
				if err == nil {
					t.Fatal("steer returned nil although the turn ended before its control existed")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("ExperimentalSteerTurn stayed blocked on the handoff")
			}
			release()
		})
	}
}

// suspendCall: the first SuspendTurn owns the adapter call; a second caller
// waits on it. A panic or an error of the adapter must settle both.
func TestR116Sweep2bSuspendCallSettles(t *testing.T) {
	type cell struct {
		name    string
		suspend func(ctx context.Context) (*ContinueTurnState, error)
	}
	cells := []cell{
		{"error", func(context.Context) (*ContinueTurnState, error) { return nil, errors.New("suspend failed") }},
		{"nil-state", func(context.Context) (*ContinueTurnState, error) { return nil, nil }},
		{"panic", func(context.Context) (*ContinueTurnState, error) { panic("adapter suspend panic") }},
	}
	for _, c := range cells {
		t.Run(c.name, func(t *testing.T) {
			res := &mockHarnessResult{}
			hold := make(chan struct{})
			sess := &mockSession{}
			sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				base := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
				go func() { o.Emit(&StreamStartPart{}); <-hold; close(base.done) }()
				return base, nil
			}
			entered := make(chan struct{})
			sess.doSuspendTurn = func(ctx context.Context) (*ContinueTurnState, error) {
				close(entered)
				<-hold
				return c.suspend(ctx)
			}
			a, session := r116b2Agent(t, sess)
			sr, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session}})
			if err != nil {
				t.Fatal(err)
			}
			go func() { _ = sr.ConsumeStream() }()
			results := make(chan error, 2)
			go func() { _, err := session.SuspendTurn(context.Background()); results <- err }()
			<-entered
			go func() { _, err := session.SuspendTurn(context.Background()); results <- err }() // the waiter
			time.Sleep(30 * time.Millisecond)
			close(hold)
			for i := 0; i < 2; i++ {
				select {
				case err := <-results:
					if err == nil {
						t.Errorf("call %d: nil error for %s", i, c.name)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("a SuspendTurn caller never returned (%s)", c.name)
				}
			}
		})
	}
}

// A waiter on a suspend that never settles is released by its own ctx.
func TestR116Sweep2bSuspendWaiterCtx(t *testing.T) {
	res := &mockHarnessResult{}
	hold := make(chan struct{})
	defer close(hold)
	sess := &mockSession{}
	sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
		base := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
		go func() { o.Emit(&StreamStartPart{}); <-hold; close(base.done) }()
		return base, nil
	}
	entered := make(chan struct{})
	sess.doSuspendTurn = func(ctx context.Context) (*ContinueTurnState, error) {
		close(entered)
		<-hold
		return nil, errors.New("late")
	}
	a, session := r116b2Agent(t, sess)
	sr, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = sr.ConsumeStream() }()
	go func() { _, _ = session.SuspendTurn(context.Background()) }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	r116b2Within(t, 5*time.Second, "waiter", func() {
		if _, err := session.SuspendTurn(ctx); err == nil {
			t.Error("waiter returned nil")
		}
	})
}

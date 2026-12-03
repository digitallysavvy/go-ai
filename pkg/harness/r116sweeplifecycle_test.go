package harness

// Round 116 lifecycle sweep for the harness Agent / AgentSession: each exit
// event of a turn (start error, nil control, turn ending with an error or
// without any part, an adapter that never settles until the caller cancels,
// a consumer that stops reading, Destroy during the turn, a panicking
// callback) must leave the session idle (or ended), every call returning, and
// the next turn either working or failing at once.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
)

func r116finishParts() []StreamPart {
	return []StreamPart{
		&StreamStartPart{},
		&TextStartPart{ID: "t1"},
		&TextDeltaPart{ID: "t1", Delta: "ok"},
		&TextEndPart{ID: "t1"},
		&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
		&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)},
	}
}

func TestR116SweepLifecycleHarnessAgentTurnExits(t *testing.T) {
	type cell struct {
		name string
		// turn builds the session's behaviour for the FIRST turn; later turns
		// always succeed.
		turn func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error)
		// ctxTimeout bounds the first call (0: none).
		ctxTimeout time.Duration
		wantErr    bool
	}
	cells := []cell{
		{name: "start-error", wantErr: true, turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			return nil, errors.New("start failed")
		}},
		{name: "nil-control-nil-error", wantErr: true, turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			return nil, nil
		}},
		{name: "done-with-error-no-parts", wantErr: true, turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			c := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{}), err: errors.New("bridge closed")}
			close(c.done)
			return c, nil
		}},
		{name: "done-no-parts-no-error", wantErr: false, turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			c := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
			close(c.done)
			return c, nil
		}},
		{name: "ctx-cancel-adapter-settles", wantErr: true, ctxTimeout: 80 * time.Millisecond, turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			c := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
			go func() { <-ctx.Done(); c.err = ctx.Err(); close(c.done) }()
			return c, nil
		}},
		{name: "done-right-after-last-part", turn: func(ctx context.Context, o PromptTurnOptions, res *mockHarnessResult) (PromptControl, error) {
			c := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
			go func() {
				for _, p := range r116finishParts() {
					o.Emit(p)
				}
				close(c.done)
			}()
			return c, nil
		}},
	}
	for _, c := range cells {
		t.Run(c.name, func(t *testing.T) {
			res := &mockHarnessResult{}
			var turns int
			sess := &mockSession{id: "r116"}
			sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				turns++
				if turns == 1 {
					return c.turn(ctx, o, res)
				}
				base := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
				go func() {
					for _, p := range r116finishParts() {
						o.Emit(p)
					}
					close(base.done)
				}()
				return base, nil
			}
			res.session = sess
			res.harness = &mockHarnessAdapter{id: "mock", session: sess}
			a, session := newTestAgent(t, res, nil, Callbacks{}, nil)

			ctx := context.Background()
			if c.ctxTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, c.ctxTimeout)
				defer cancel()
			}
			errCh := make(chan error, 1)
			go func() {
				_, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session})
				errCh <- err
			}()
			select {
			case err := <-errCh:
				if c.wantErr && err == nil {
					t.Fatal("first turn returned no error")
				}
				if !c.wantErr && err != nil {
					t.Fatalf("first turn error: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Generate blocked: a hang is a failure")
			}
			if session.HasUnfinishedTurn() {
				t.Fatal("session still marked as having a turn in progress after the first turn ended")
			}
			// next turn works
			next := make(chan error, 1)
			go func() {
				_, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "again", HarnessSession: session})
				next <- err
			}()
			select {
			case err := <-next:
				if err != nil {
					t.Fatalf("next turn after the exit: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("next Generate blocked")
			}
			destroyed := make(chan error, 1)
			go func() { destroyed <- session.Destroy(context.Background()) }()
			select {
			case <-destroyed:
			case <-time.After(5 * time.Second):
				t.Fatal("Destroy blocked")
			}
		})
	}
}

// A turn the adapter never finishes by itself: the caller's way out is its
// context, Close of the stream result, or Destroy of the session.
func TestR116SweepLifecycleHarnessAgentOpenTurnExits(t *testing.T) {
	for _, exit := range []string{"stream-close", "ctx-cancel", "destroy"} {
		t.Run(exit, func(t *testing.T) {
			res := &mockHarnessResult{}
			sess := &mockSession{id: "r116"}
			started := make(chan struct{}, 4)
			var destroyed chan struct{}
			var turns int
			sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
				turns++
				base := &mockPromptControl{toolResults: &res.toolResults, toolApprovals: &res.toolApprovals, done: make(chan struct{})}
				if turns > 1 {
					go func() {
						for _, p := range r116finishParts() {
							o.Emit(p)
						}
						close(base.done)
					}()
					return base, nil
				}
				// first turn: one part, then the adapter ends the turn when the
				// ctx ends or the session is destroyed (a real adapter's
				// DoDestroy closes its channel, which settles the turn).
				destroyed = make(chan struct{})
				go func() {
					o.Emit(&StreamStartPart{})
					started <- struct{}{}
					select {
					case <-ctx.Done():
						base.err = ctx.Err()
					case <-destroyed:
						base.err = errors.New("bridge closed before the turn finished")
					}
					close(base.done)
				}()
				return base, nil
			}
			sess.doDestroy = func(context.Context) error {
				if destroyed != nil {
					close(destroyed)
				}
				return nil
			}
			res.session = sess
			res.harness = &mockHarnessAdapter{id: "mock", session: sess}
			a, session := newTestAgent(t, res, nil, Callbacks{}, nil)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sr, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session}})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("turn never started")
			}
			exited := make(chan struct{})
			go func() {
				defer close(exited)
				switch exit {
				case "stream-close":
					// Closing the result stops the consumer, not the turn (TS has
					// no consumer cancel either): the turn ends with its ctx.
					_ = sr.Close()
					cancel()
				case "ctx-cancel":
					cancel()
					_ = sr.ConsumeStream()
				case "destroy":
					_ = session.Destroy(context.Background())
					_ = sr.ConsumeStream()
					_ = sr.Close()
				}
			}()
			select {
			case <-exited:
			case <-time.After(6 * time.Second):
				t.Fatalf("%s: blocked: a hang is a failure", exit)
			}
			if exit == "destroy" {
				// a destroyed session refuses at once
				ch := make(chan error, 1)
				go func() {
					_, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "again", HarnessSession: session})
					ch <- err
				}()
				select {
				case err := <-ch:
					if err == nil {
						t.Fatal("Generate on a destroyed session succeeded")
					}
				case <-time.After(5 * time.Second):
					t.Fatal("Generate on a destroyed session blocked")
				}
				return
			}
			// the session must be reusable once the turn is over
			deadline := time.Now().Add(3 * time.Second)
			for session.HasUnfinishedTurn() && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if session.HasUnfinishedTurn() {
				t.Fatalf("%s: session still has a turn in progress", exit)
			}
			ch := make(chan error, 1)
			go func() {
				_, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "again", HarnessSession: session})
				ch <- err
			}()
			select {
			case err := <-ch:
				if err != nil {
					t.Fatalf("next turn: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("next Generate blocked")
			}
		})
	}
}

// The deferred sandbox setup runs on the gate's own goroutine: a panicking
// setup must reach every waiter as an error, release the in-flight run (the
// next operation retries) and not end the process.
func TestR116SweepLifecycleSandboxSetupGate(t *testing.T) {
	var calls int
	g := &sandboxSetupGate{setup: func(context.Context) error {
		calls++
		switch calls {
		case 1:
			panic("setup panic")
		case 2:
			return errors.New("setup failed")
		}
		return nil
	}}
	for i, wantErr := range []bool{true, true, false, false} {
		ch := make(chan error, 1)
		go func() { ch <- g.ensure(context.Background()) }()
		select {
		case err := <-ch:
			if (err != nil) != wantErr {
				t.Fatalf("ensure #%d = %v, want error=%v", i+1, err, wantErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("ensure #%d blocked", i+1)
		}
	}
	if calls != 3 {
		t.Fatalf("setup ran %d times, want 3 (two failures retried, then success cached)", calls)
	}
	// concurrent waiters on one failing run all get its result
	var n int
	var mu sync.Mutex
	release := make(chan struct{})
	g2 := &sandboxSetupGate{setup: func(context.Context) error { mu.Lock(); n++; mu.Unlock(); <-release; panic("x") }}
	res := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { res <- g2.ensure(context.Background()) }()
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	for i := 0; i < 4; i++ {
		select {
		case err := <-res:
			if err == nil {
				t.Fatal("waiter got nil from a panicked setup")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("waiter blocked")
		}
	}
}

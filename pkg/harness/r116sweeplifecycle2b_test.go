package harness

// Round 116, slice sweep-lifecycle2b: the session's two small state holders
// (steerHandoff and suspendCall) and the window between startTrackedTurn and
// the turn driver: every exit event must settle them.

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
				testwait.Recv(t, startGate) // the adapter has not returned the control yet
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
				testwait.Recv(t, hold)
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
			testwait.Recv(t, entered)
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
		testwait.Recv(t, hold)
		return nil, errors.New("late")
	}
	a, session := r116b2Agent(t, sess)
	sr, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "p", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = sr.ConsumeStream() }()
	go func() { _, _ = session.SuspendTurn(context.Background()) }()
	testwait.Recv(t, entered)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	r116b2Within(t, 5*time.Second, "waiter", func() {
		if _, err := session.SuspendTurn(ctx); err == nil {
			t.Error("waiter returned nil")
		}
	})
}

// ---- reporters ---------------------------------------------------------------

func TestR116Sweep2bReporterExits(t *testing.T) {
	t.Run("trace-tree/panicking-write-then-next-turn", func(t *testing.T) {
		var lines []string
		var mu sync.Mutex
		calls := 0
		r := NewTraceTreeReporter(TraceTreeReporterOptions{Write: func(s string) {
			mu.Lock()
			calls++
			n := calls
			lines = append(lines, s)
			mu.Unlock()
			if n == 1 {
				panic("write panic")
			}
		}})
		ctx := context.Background()
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "a"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "a"})
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "b"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "b"})
		mu.Lock()
		defer mu.Unlock()
		if len(lines) != 2 {
			t.Fatalf("writes = %d, want 2: a panicking write wedged the reporter", len(lines))
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.turns) != 0 {
			t.Errorf("turns retained: %d", len(r.turns))
		}
	})
	t.Run("trace-tree/every-exit-event-releases-the-turn", func(t *testing.T) {
		r := NewTraceTreeReporter(TraceTreeReporterOptions{Write: func(string) {}})
		ctx := context.Background()
		for i, end := range []func(id string){
			func(id string) { r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: id}) },
			func(id string) { r.OnError(ctx, telemetry.TelemetryErrorEvent{CallID: id}) },
			func(id string) { r.OnAbort(ctx, telemetry.TelemetryAbortEvent{CallID: id}) },
		} {
			id := string(rune('a' + i))
			r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: id})
			r.OnStepStart(ctx, telemetry.TelemetryStepStartEvent{CallID: id})
			r.OnToolExecutionStart(ctx, telemetry.TelemetryToolCallStartEvent{CallID: id, ToolCallID: "t"})
			end(id)
			end(id) // twice, and an unknown id
			end("unknown")
			r.OnToolExecutionEnd(ctx, telemetry.TelemetryToolCallFinishEvent{CallID: id, ToolCallID: "t"}) // late event of an ended turn
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.turns) != 0 {
			t.Errorf("turns retained: %d", len(r.turns))
		}
	})
	t.Run("file/every-exit-event-releases-the-turn-and-close-is-final", func(t *testing.T) {
		r, err := NewFileReporter(FileReporterOptions{Dir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		for i, end := range []func(id string){
			func(id string) { r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: id}) },
			func(id string) { r.OnError(ctx, telemetry.TelemetryErrorEvent{CallID: id}) },
			func(id string) { r.OnAbort(ctx, telemetry.TelemetryAbortEvent{CallID: id}) },
		} {
			id := string(rune('a' + i))
			r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: id})
			end(id)
			end(id)
		}
		r.mu.Lock()
		if len(r.turns) != 0 || r.hasLast {
			t.Errorf("turns retained: %d, hasLast %v", len(r.turns), r.hasLast)
		}
		r.mu.Unlock()
		// a turn that never ends is flushed by Close and then dropped
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "open"})
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		if len(r.turns) != 0 {
			t.Errorf("Close left %d turns", len(r.turns))
		}
		r.mu.Unlock()
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "after-close"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "after-close"})
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.turns) != 0 {
			t.Errorf("an event after Close was retained: %d", len(r.turns))
		}
	})
	t.Run("file/unwritable-dir-never-fails-the-turn", func(t *testing.T) {
		f := t.TempDir() + "/file"
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		r, _ := NewFileReporter(FileReporterOptions{Dir: f + "/sub"}) // a file in the way
		ctx := context.Background()
		r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "a"})
		r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "a"})
		if r.Err() == nil {
			t.Error("write failure not observable through Err")
		}
		_ = r.Close()
	})
	t.Run("both/concurrent", func(t *testing.T) {
		fr, _ := NewFileReporter(FileReporterOptions{Dir: t.TempDir()})
		tr := NewTraceTreeReporter(TraceTreeReporterOptions{Write: func(string) {}})
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				id := string(rune('a' + i))
				ctx := context.Background()
				fr.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: id})
				fr.OnStepStart(ctx, telemetry.TelemetryStepStartEvent{CallID: id})
				fr.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: id})
				tr.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: id})
				tr.OnStepStart(ctx, telemetry.TelemetryStepStartEvent{CallID: id})
				tr.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: id})
			}(i)
		}
		wg.Add(1)
		go func() { defer wg.Done(); _ = fr.Close() }()
		wg.Wait()
	})
}

// Panic routing in the harness: a lifecycle callback panic is logged (the turn
// goes on), a panic in OnLog / a diagnostic consumer goes to stderr.
func TestR116Sweep2bHarnessPanicRouting(t *testing.T) {
	t.Run("lifecycle-callback-is-logged", func(t *testing.T) {
		var mu sync.Mutex
		var lines []string
		turnErrorWrite = func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }
		t.Cleanup(func() { turnErrorWrite = nil })
		if got := r116hcbTurn(Callbacks{OnStart: func(context.Context, ai.OnStartEvent) { panic("boom-start") }}); got != "completed (the turn went on)" {
			t.Fatalf("turn: %s", got)
		}
		mu.Lock()
		defer mu.Unlock()
		found := false
		for _, l := range lines {
			if strings.Contains(l, "boom-start") && strings.Contains(l, "lifecycle callback panicked") {
				found = true
			}
		}
		if !found {
			t.Errorf("the panic left no trace; log = %q", lines)
		}
	})
	t.Run("OnLog-goes-to-stderr-and-the-other-consumers-still-run", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stderr
		os.Stderr = w
		enabled := true
		var second atomic.Int32
		obs := buildObservability(AgentSettings{Debug: &DebugConfig{Enabled: &enabled}, OnLog: func(Diagnostic) { panic("boom-onlog") },
			Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{r116diagConsumer{n: &second}}}})
		obs.Report(Diagnostic{})
		os.Stderr = old
		_ = w.Close()
		out, _ := io.ReadAll(r)
		if !strings.Contains(string(out), "boom-onlog") {
			t.Errorf("stderr = %q: the OnLog panic left no trace", out)
		}
		if second.Load() != 1 {
			t.Errorf("a diagnostic consumer after the panicking OnLog ran %d times, want 1", second.Load())
		}
	})
}

type r116diagConsumer struct {
	telemetry.NoopTelemetryIntegration
	n *atomic.Int32
}

func (c r116diagConsumer) IngestDiagnostic(Diagnostic) { c.n.Add(1) }

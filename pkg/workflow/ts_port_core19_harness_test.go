package workflow

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow-harness/src/run-harness-agent-output.test.ts and
// run-harness-agent-slice.test.ts at cb13b44329 that have no complete
// counterpart in harness_test.go, harness_r5_test.go and harness_r6_test.go.
//
// Go idiom that differs from the TS tests, stated once:
//   - TS fakes HarnessAgentSession and toUIMessageStream() directly. Go's
//     HarnessWorkflowAgent returns a concrete *ai.StreamTextResult and a
//     *harness.AgentSession, so these tests drive a real *harness.Agent over
//     the fake harness of harness_test.go; the UI chunk stream is therefore the
//     real pipeline's (it adds start-step / finish-step and synthesizes
//     text-start), not a canned list.
//   - A TS fake timer (vi.useFakeTimers, a 0.05 s real timer) becomes the
//     harnessAfterFunc seam: the test fires the slice deadline by hand, so no
//     wall time is waited.
//   - `await expect(...).rejects.toThrow(m)` is an error return containing m.

const core19Watchdog = 10 * time.Second

type core19Calls struct {
	mu       sync.Mutex
	created  []harness.CreateSessionOptions
	sessions []*harness.AgentSession
	streams  []agent.AgentStreamOptions
	conts    int
}

func (c *core19Calls) snapshot() (created []harness.CreateSessionOptions, streams []agent.AgentStreamOptions, conts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]harness.CreateSessionOptions(nil), c.created...), append([]agent.AgentStreamOptions(nil), c.streams...), c.conts
}

func (c *core19Calls) session() *harness.AgentSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sessions) == 0 {
		return nil
	}
	return c.sessions[len(c.sessions)-1]
}

// core19Env is a real *harness.Agent over a fresh fakeSession, with the
// workflow-facing agent that records every CreateSession / Stream /
// ContinueStream call and a counter of DoSuspendTurn calls.
type core19Env struct {
	real     *harness.Agent
	fake     *fakeSession
	calls    *core19Calls
	agent    stubHarnessWorkflowAgent
	mu       sync.Mutex
	suspends int
}

func (e *core19Env) suspendCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.suspends
}

// core19SuspendState is the state every fake suspend returns (TS
// continueState('suspended')).
func core19SuspendState(t *testing.T, tag string) *harness.ContinueTurnState {
	t.Helper()
	s, err := harness.NewContinueTurnState("fake", map[string]any{"tag": tag})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func core19NewEnv(t *testing.T, opts fakeHarnessOptions, suspend func() (*harness.ContinueTurnState, error), agentOpts ...func(*harness.AgentSettings)) *core19Env {
	t.Helper()
	e := &core19Env{calls: &core19Calls{}}
	opts.doSuspendTurn = func(context.Context) (*harness.ContinueTurnState, error) {
		e.mu.Lock()
		e.suspends++
		e.mu.Unlock()
		if suspend != nil {
			return suspend()
		}
		return core19SuspendState(t, "suspended"), nil
	}
	e.fake = &fakeSession{opts: opts}
	settings := harness.AgentSettings{Harness: &fakeHarnessAdapter{session: e.fake}, Sandbox: fakeSandboxProvider{}}
	for _, f := range agentOpts {
		f(&settings)
	}
	real, err := harness.NewAgent(settings)
	if err != nil {
		t.Fatal(err)
	}
	e.real = real
	c := e.calls
	e.agent = stubHarnessWorkflowAgent{
		hasOutput: real.HasOutput(),
		createSession: func(ctx context.Context, o harness.CreateSessionOptions) (*harness.AgentSession, error) {
			s, err := real.CreateSession(ctx, o)
			c.mu.Lock()
			c.created = append(c.created, o)
			c.sessions = append(c.sessions, s)
			c.mu.Unlock()
			return s, err
		},
		stream: func(ctx context.Context, o agent.AgentStreamOptions) (*ai.StreamTextResult, error) {
			c.mu.Lock()
			c.streams = append(c.streams, o)
			c.mu.Unlock()
			return real.Stream(ctx, o)
		},
		continueStream: func(ctx context.Context, o agent.AgentStreamOptions, a []types.ToolApprovalResponseContent, r []types.ToolResultContent) (*ai.StreamTextResult, error) {
			c.mu.Lock()
			c.conts++
			c.mu.Unlock()
			return real.ContinueStream(ctx, o, a, r)
		},
	}
	return e
}

// core19StepScript ends its first step with finish reason tool-calls, like the
// TS stream whose finishReason is 'tool-calls' with an unfinished turn.
func core19StepScript() []harness.StreamPart {
	return []harness.StreamPart{
		&harness.StreamStartPart{},
		&harness.TextStartPart{ID: "t1"},
		&harness.TextDeltaPart{ID: "t1", Delta: "working"},
		&harness.TextEndPart{ID: "t1"},
		&harness.FinishStepPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonToolCalls}, Usage: usageParts(1, 1)},
		// Only reached if the driver fails to stop at the step boundary.
		&harness.TextDeltaPart{ID: "t2", Delta: "must not appear"},
	}
}

// core19SameCursor reports whether got is the continue-turn state the fake
// adapter handed out for tag. The session adds its own pending-input
// bookkeeping to the adapter's state, so the adapter's own fields are compared.
func core19SameCursor(t *testing.T, got *harness.ContinueTurnState, tag string) {
	t.Helper()
	want := core19SuspendState(t, tag)
	if got == nil || got.Type != want.Type || got.HarnessID != want.HarnessID || got.SpecificationVersion != want.SpecificationVersion || !reflect.DeepEqual(got.Data, want.Data) {
		t.Fatalf("ContinueFrom = %+v, want the cursor %q the adapter suspended with", got, tag)
	}
}

func core19Output(s *harness.AgentSettings) {
	s.Output = ai.ObjectOutput[scoreOutput](ai.ObjectOutputOptions{Schema: ai.SchemaFor[scoreOutput]()})
}

// core19GateWriter records chunks like collectingWriter, signals `reached`
// when the first chunk of gateType is written, and, when release is set,
// holds that write until release is closed.
type core19GateWriter struct {
	collectingWriter
	gateType string
	reached  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func newCore19GateWriter(gateType string, release chan struct{}) *core19GateWriter {
	return &core19GateWriter{gateType: gateType, reached: make(chan struct{}), release: release}
}

func (w *core19GateWriter) Write(chunk ai.UIMessageChunk) error {
	err := w.collectingWriter.Write(chunk)
	if typ, _ := chunk["type"].(string); w.gateType == "" || typ == w.gateType {
		w.once.Do(func() { close(w.reached) })
		if w.release != nil {
			<-w.release
		}
	}
	return err
}

// core19Clock replaces the time-slice timer: the deadline is fired by hand.
type core19Clock struct{ armed chan func() }

func core19InstallClock(t *testing.T) *core19Clock {
	t.Helper()
	c := &core19Clock{armed: make(chan func(), 1)}
	orig := harnessAfterFunc
	harnessAfterFunc = func(_ time.Duration, f func()) *time.Timer {
		c.armed <- f
		return time.AfterFunc(time.Hour, func() {})
	}
	t.Cleanup(func() { harnessAfterFunc = orig })
	return c
}

func (c *core19Clock) deadline(t *testing.T) func() {
	t.Helper()
	select {
	case f := <-c.armed:
		return f
	case <-time.After(core19Watchdog):
		t.Fatal("the time-slice timer was never armed")
		return nil
	}
}

func core19Wait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(core19Watchdog):
		t.Fatalf("watchdog: %s never happened", what)
	}
}

type core19Result struct {
	state HarnessWorkflowState
	err   error
}

func core19Go(f func() (HarnessWorkflowState, error)) <-chan core19Result {
	ch := make(chan core19Result, 1)
	go func() {
		s, err := f()
		ch <- core19Result{s, err}
	}()
	return ch
}

func core19Take(t *testing.T, ch <-chan core19Result) core19Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(core19Watchdog):
		t.Fatal("watchdog: the run did not return")
		return core19Result{}
	}
}

func core19Counts(t *testing.T, e *core19Env, detach, destroy int) {
	t.Helper()
	if d, x := e.fake.counts(); d != detach || x != destroy {
		t.Fatalf("detachCalls=%d destroyCalls=%d, want %d, %d", d, x, detach, destroy)
	}
}

func core19ResumeWith(t *testing.T, data map[string]any) *harness.ResumeSessionState {
	t.Helper()
	s, err := harness.NewResumeSessionState("fake", data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TS: packages/workflow-harness/src/run-harness-agent-output.test.ts :: runHarnessAgentStep output > surfaces detach failures instead of returning stale resume state
func TestTSPortCore19OutputSurfacesDetachFailure(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: stopFinishScript, detachError: errors.New("could not persist resume state")}, nil)
	stale := core19ResumeWith(t, map[string]any{"cursor": "before-finished-turn"})
	_, err := RunHarnessAgentStep(context.Background(), RunHarnessAgentStepOptions{
		Agent: e.agent, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("Finish this turn."), SessionID: "session-1", ResumeFrom: stale}),
	})
	if err == nil || !strings.Contains(err.Error(), "could not persist resume state") {
		t.Fatalf("err = %v, want it to contain the detach failure", err)
	}
	core19Counts(t, e, 1, 0)
}

// TS: packages/workflow-harness/src/run-harness-agent-output.test.ts :: runHarnessAgentStep output > does not read output while the turn is unfinished
// The TS assertion that the output reader is never called is not made: the Go
// agent result is a concrete type with no reader to spy on; the agent here has
// no output capability, as in the TS case (hasOutput: false).
func TestTSPortCore19OutputNotReadWhileTurnUnfinished(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: core19StepScript}, func() (*harness.ContinueTurnState, error) {
		return core19SuspendState(t, "continue"), nil
	}, withStopWhenStepCount(1))
	next, err := RunHarnessAgentStep(context.Background(), RunHarnessAgentStepOptions{
		Agent: e.agent, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("Score this."), SessionID: "session-1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusReadyForNextStep {
		t.Fatalf("Status = %v, want ready_for_next_step", next.Status)
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-output.test.ts :: runHarnessAgentStep output > detaches the session and preserves the output error before closing the stream
// Go cannot make the output read reject with a chosen error ('output
// validation failed'); the failing output is malformed JSON, so the error
// asserted is the NoObjectGeneratedError text of that failure.
func TestTSPortCore19OutputErrorDetachesAndKeepsStreamOpen(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: outputScript("not json")}, nil, core19Output)
	w := &collectingWriter{}
	next, err := RunHarnessAgentStep(context.Background(), RunHarnessAgentStepOptions{
		Agent: e.agent, Writable: w,
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("Score this."), SessionID: "session-1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusFailed || next.Error != "No object generated: could not parse the response." {
		t.Fatalf("state = %+v, want failed with the no-object error", next)
	}
	if next.ResumeFrom == nil || next.ResumeFrom.Type != harness.LifecycleStateResumeSession {
		t.Fatalf("ResumeFrom = %+v, want a resume-session state", next.ResumeFrom)
	}
	core19Counts(t, e, 1, 0)
	if w.isClosed() {
		t.Fatal("the writable must not be closed")
	}
	if got := w.types(); len(got) > 0 && got[len(got)-1] == "finish" {
		t.Fatalf("last chunk = finish, want none: %v", got)
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > first turn finishes: streams chunks, writes one terminal finish, keeps the session warm
// The chunk list is the real pipeline's (see the file comment); the TS
// assertion that an intermediate finish from the stream is dropped is made as
// "exactly one finish, the last chunk".
func TestTSPortCore19TimeSliceFirstTurnFinishes(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: func() []harness.StreamPart {
		s := stopFinishScript()
		s[2] = &harness.TextDeltaPart{ID: "t1", Delta: "done"}
		s[4] = &harness.FinishStepPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, Usage: usageParts(11, 7)}
		s[5] = &harness.FinishPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, TotalUsage: usageParts(11, 7)}
		return s
	}}, nil)
	w := &collectingWriter{}
	state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
	if state.Status != HarnessWorkflowStatusNotStarted {
		t.Fatalf("initial status = %v, want not_started", state.Status)
	}
	next, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{Agent: e.agent, State: state, Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	created, streams, conts := e.calls.snapshot()
	if len(created) != 1 || created[0].SessionID != "ses_1" || created[0].ResumeFrom != nil || created[0].ContinueFrom != nil || created[0].SandboxSession != nil {
		t.Fatalf("CreateSession options = %+v, want only the session id", created)
	}
	if len(streams) != 1 || conts != 0 {
		t.Fatalf("Stream calls = %d, ContinueStream calls = %d, want 1, 0", len(streams), conts)
	}
	if next.Status != HarnessWorkflowStatusFinished || !w.isClosed() {
		t.Fatalf("status = %v closed = %v, want finished and closed", next.Status, w.isClosed())
	}
	fr := next.FinalResult
	if fr == nil || fr.SessionID != "ses_1" || fr.FinishReason != "stop" || fr.Output != nil ||
		fr.Usage == nil || fr.Usage.InputTokens == nil || *fr.Usage.InputTokens != 11 || fr.Usage.OutputTokens == nil || *fr.Usage.OutputTokens != 7 {
		t.Fatalf("FinalResult = %+v, want {ses_1, stop, usage 11/7}", fr)
	}
	core19Counts(t, e, 1, 0)
	if next.ResumeFrom == nil {
		t.Fatal("ResumeFrom must be the fresh detached state")
	}
	got := w.types()
	finishes := 0
	for _, c := range got {
		if c == "finish" {
			finishes++
		}
	}
	if finishes != 1 || got[len(got)-1] != "finish" || got[0] != "start" {
		t.Fatalf("chunk types = %v, want one terminal finish after start", got)
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > destroyOnFinish destroys the sandbox and drops resume state
func TestTSPortCore19TimeSliceDestroyOnFinish(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: stopFinishScript}, nil)
	next, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
		Agent: e.agent, DestroyOnFinish: true, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusFinished || next.ResumeFrom != nil {
		t.Fatalf("state = %+v, want finished without resume state", next)
	}
	core19Counts(t, e, 0, 1)
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > failed runs surface detach failures instead of returning stale resume state
func TestTSPortCore19TimeSliceFailedRunSurfacesDetachFailure(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{detachError: errors.New("could not save resume state")}, nil)
	failing := e.agent
	failing.stream = func(context.Context, agent.AgentStreamOptions) (*ai.StreamTextResult, error) {
		return nil, errors.New("configuration unavailable")
	}
	_, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
		Agent: failing, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1", ResumeFrom: core19ResumeWith(t, map[string]any{"tag": "stale"})}),
	})
	if err == nil || !strings.Contains(err.Error(), "could not save resume state") {
		t.Fatalf("err = %v, want the detach failure", err)
	}
	core19Counts(t, e, 1, 0)
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > tool approval pause suspends the turn and closes the response stream
func TestTSPortCore19TimeSliceToolApprovalPause(t *testing.T) {
	want := core19SuspendState(t, "suspended")
	want.PendingToolApprovals = []harness.PendingToolApproval{{ApprovalID: "a1", ToolCallID: "c1", ToolName: "weather", Input: "{}", Kind: harness.PendingToolApprovalBuiltin}}
	e := core19NewEnv(t, fakeHarnessOptions{
		script: func() []harness.StreamPart {
			return []harness.StreamPart{
				&harness.StreamStartPart{},
				&harness.ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: "{}"},
				&harness.ToolApprovalRequestPart{ApprovalID: "a1", ToolCallID: "c1"},
			}
		},
	}, func() (*harness.ContinueTurnState, error) {
		return want, nil
	})
	w := &collectingWriter{}
	next, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
		Agent: e.agent, Writable: w,
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusAwaitingToolApproval {
		t.Fatalf("Status = %v, want awaiting_tool_approval", next.Status)
	}
	// Go's session adds the pending approval itself, so the TS toEqual on the
	// whole state becomes: the adapter's cursor plus the one pending approval.
	core19SameCursor(t, next.ContinueFrom, "suspended")
	if pa := next.ContinueFrom.PendingToolApprovals; len(pa) != 1 || pa[0].ApprovalID != "a1" || pa[0].ToolCallID != "c1" || pa[0].ToolName != "weather" {
		t.Fatalf("PendingToolApprovals = %+v, want a1/c1/weather", pa)
	}
	if rf := next.ResumeFrom; rf == nil || rf.Type != harness.LifecycleStateResumeSession || rf.HarnessID != want.HarnessID ||
		rf.SpecificationVersion != want.SpecificationVersion || !reflect.DeepEqual(rf.Data, next.ContinueFrom.Data) || rf.ContinueFrom != next.ContinueFrom {
		t.Fatalf("ResumeFrom = %+v, want a resume-session wrapping the continue state", rf)
	}
	if e.suspendCount() != 1 {
		t.Fatalf("suspendTurn calls = %d, want 1", e.suspendCount())
	}
	core19Counts(t, e, 0, 0)
	if !w.isClosed() {
		t.Fatal("the response stream must be closed")
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > completes the time slice: suspends at the budget and carries the cursor forward
func TestTSPortCore19TimeSliceSuspendsAtBudget(t *testing.T) {
	clock := core19InstallClock(t)
	block := make(chan struct{})
	var once sync.Once
	e := core19NewEnv(t, fakeHarnessOptions{
		script: func() []harness.StreamPart {
			return []harness.StreamPart{&harness.StreamStartPart{}, &harness.TextStartPart{ID: "t"}, &harness.TextDeltaPart{ID: "t", Delta: "a"}}
		},
		promptDone: func() <-chan struct{} { return block },
	}, func() (*harness.ContinueTurnState, error) {
		once.Do(func() { close(block) })
		return core19SuspendState(t, "suspended"), nil
	})
	w := newCore19GateWriter("text-delta", nil)
	done := core19Go(func() (HarnessWorkflowState, error) {
		return RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
			Agent: e.agent, TimeSliceSeconds: 0.05, Writable: w,
			State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
		})
	})
	fire := clock.deadline(t)
	core19Wait(t, w.reached, "the first text delta")
	fire()
	r := core19Take(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.state.Status != HarnessWorkflowStatusReadyForNextStep {
		t.Fatalf("Status = %v, want ready_for_next_step", r.state.Status)
	}
	core19SameCursor(t, r.state.ContinueFrom, "suspended")
	if e.suspendCount() != 1 {
		t.Fatalf("suspendTurn calls = %d, want 1", e.suspendCount())
	}
	core19Counts(t, e, 0, 0)
	if w.isClosed() {
		t.Fatal("a suspended slice must not close the output stream")
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > finishes normally when the turn completes before the time-slice deadline while the stream remains open
// The deadline is fired by hand while the writer holds the last step chunk, so
// the turn is finished and the stream still open when it fires.
func TestTSPortCore19TimeSliceFinishesBeforeDeadlineWhileStreamOpen(t *testing.T) {
	clock := core19InstallClock(t)
	e := core19NewEnv(t, fakeHarnessOptions{script: stopFinishScript}, nil)
	release := make(chan struct{})
	w := newCore19GateWriter("finish-step", release)
	done := core19Go(func() (HarnessWorkflowState, error) {
		return RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
			Agent: e.agent, TimeSliceSeconds: 0.1, Writable: w,
			State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
		})
	})
	fire := clock.deadline(t)
	core19Wait(t, w.reached, "the finish-step chunk")
	// The turn is finished when the session reports no unfinished turn; this
	// waits for that state, it does not wait for time.
	deadline := time.Now().Add(core19Watchdog)
	for e.calls.session().HasUnfinishedTurn() {
		if time.Now().After(deadline) {
			t.Fatal("watchdog: the turn never finished")
		}
		runtime.Gosched()
	}
	fire()
	close(release)
	r := core19Take(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.state.Status != HarnessWorkflowStatusFinished || !w.isClosed() || e.suspendCount() != 0 {
		t.Fatalf("status = %v closed = %v suspends = %d, want finished, closed, 0", r.state.Status, w.isClosed(), e.suspendCount())
	}
	core19Counts(t, e, 1, 0)
}

// The continued-slice cases: a state ready_for_next_step with a cursor goes
// through ContinueStream (never Stream) with the cursor in CreateSession.
func TestTSPortCore19ContinuedSlices(t *testing.T) {
	cases := []struct {
		name string
		run  func(context.Context, HarnessWorkflowAgent, HarnessWorkflowState, HarnessWorkflowWriter) (HarnessWorkflowState, error)
	}{
		// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > mid-turn slice continues (no new prompt) and can finish
		{"time slice", func(ctx context.Context, a HarnessWorkflowAgent, s HarnessWorkflowState, w HarnessWorkflowWriter) (HarnessWorkflowState, error) {
			return RunHarnessAgentTimeSlice(ctx, RunHarnessAgentTimeSliceOptions{Agent: a, State: s, Writable: w})
		}},
		// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentStep > continues a semantic step and finishes the completed turn
		{"step", func(ctx context.Context, a HarnessWorkflowAgent, s HarnessWorkflowState, w HarnessWorkflowWriter) (HarnessWorkflowState, error) {
			return RunHarnessAgentStep(ctx, RunHarnessAgentStepOptions{Agent: a, State: s, Writable: w})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := core19NewEnv(t, fakeHarnessOptions{continueScript: func() []harness.StreamPart {
				return append([]harness.StreamPart{&harness.StreamStartPart{}, &harness.TextDeltaPart{ID: "t", Delta: "more"}}, stopFinishScript()[4:]...)
			}}, nil)
			cursor := core19SuspendState(t, "cursor")
			w := &collectingWriter{}
			next, err := c.run(context.Background(), e.agent, HarnessWorkflowState{
				SessionID: "ses_1", Prompt: harness.TextPrompt("hi"), Status: HarnessWorkflowStatusReadyForNextStep, ContinueFrom: cursor,
			}, w)
			if err != nil {
				t.Fatal(err)
			}
			created, streams, conts := e.calls.snapshot()
			if len(created) != 1 || created[0].SessionID != "ses_1" || created[0].ContinueFrom != cursor || created[0].ResumeFrom != nil {
				t.Fatalf("CreateSession options = %+v, want the session id and the cursor", created)
			}
			if conts != 1 || len(streams) != 0 {
				t.Fatalf("ContinueStream calls = %d, Stream calls = %d, want 1, 0", conts, len(streams))
			}
			if next.Status != HarnessWorkflowStatusFinished {
				t.Fatalf("Status = %v, want finished", next.Status)
			}
			got := w.types()
			// The opening start is dropped on a continued slice; one terminal finish.
			if got[0] == "start" || got[len(got)-1] != "finish" {
				t.Fatalf("chunk types = %v, want no opening start and a terminal finish", got)
			}
			if c.name == "step" {
				if next.ResumeFrom == nil || !w.isClosed() {
					t.Fatalf("ResumeFrom = %+v closed = %v, want the detached state and a closed stream", next.ResumeFrom, w.isClosed())
				}
				core19Counts(t, e, 1, 0)
			}
		})
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentStep > returns ready_for_next_step when a semantic step ends before the turn
func TestTSPortCore19StepReturnsReadyForNextStep(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: core19StepScript}, nil, withStopWhenStepCount(1))
	w := &collectingWriter{}
	next, err := RunHarnessAgentStep(context.Background(), RunHarnessAgentStepOptions{
		Agent: e.agent, Writable: w,
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusReadyForNextStep || next.FinalResult != nil {
		t.Fatalf("state = %+v, want ready_for_next_step and no final result", next)
	}
	core19SameCursor(t, next.ContinueFrom, "suspended")
	if e.suspendCount() != 1 {
		t.Fatalf("suspendTurn calls = %d, want 1", e.suspendCount())
	}
	core19Counts(t, e, 0, 0)
	if w.isClosed() {
		t.Fatal("the stream must stay open")
	}
	want := []string{"start", "start-step", "text-start", "text-delta", "text-end", "finish-step"}
	if strings.Join(w.types(), ",") != strings.Join(want, ",") {
		t.Fatalf("chunk types = %v, want %v", w.types(), want)
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentSlice > supports sliceTimeoutSeconds and maps ready_for_next_step to timed_out
func TestTSPortCore19SliceMapsToTimedOut(t *testing.T) {
	clock := core19InstallClock(t)
	block := make(chan struct{})
	var once sync.Once
	e := core19NewEnv(t, fakeHarnessOptions{
		script:     func() []harness.StreamPart { return []harness.StreamPart{&harness.StreamStartPart{}} },
		promptDone: func() <-chan struct{} { return block },
	}, func() (*harness.ContinueTurnState, error) {
		once.Do(func() { close(block) })
		return core19SuspendState(t, "suspended"), nil
	})
	w := &collectingWriter{}
	done := core19Go(func() (HarnessWorkflowState, error) {
		//nolint:staticcheck // exercising the deprecated wrapper deliberately
		return RunHarnessAgentSlice(context.Background(), RunHarnessAgentSliceOptions{
			Agent: e.agent, SliceTimeoutSeconds: 0.05, Writable: w,
			State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"}),
		})
	})
	// The timer is armed after the turn started, so the turn is unfinished.
	clock.deadline(t)()
	r := core19Take(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.state.Status != HarnessWorkflowStatusTimedOut {
		t.Fatalf("Status = %v, want timed_out", r.state.Status)
	}
	core19SameCursor(t, r.state.ContinueFrom, "suspended")
}

// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > tool input errors clear partial input state
// The tool-input-error comes from the real pipeline: a tool call for a tool the
// agent does not have is reported as tool-input-error (the TS test enqueues the
// chunk directly). The carried partial input of call_1 must be gone from the
// returned stream context, and the slice still ends ready_for_next_step.
func TestTSPortCore19ToolInputErrorClearsPartialInputState(t *testing.T) {
	clock := core19InstallClock(t)
	block := make(chan struct{})
	var once sync.Once
	e := core19NewEnv(t, fakeHarnessOptions{
		continueScript: func() []harness.StreamPart {
			return []harness.StreamPart{&harness.StreamStartPart{}, &harness.ToolCallPart{ToolCallID: "call_1", ToolName: "write", Input: `{"path":`, ProviderExecuted: true}}
		},
		promptDone: func() <-chan struct{} { return block },
	}, func() (*harness.ContinueTurnState, error) {
		once.Do(func() { close(block) })
		return core19SuspendState(t, "suspended"), nil
	})
	w := newCore19GateWriter("tool-input-error", nil)
	done := core19Go(func() (HarnessWorkflowState, error) {
		return RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
			Agent: e.agent, TimeSliceSeconds: 0.05, Writable: w,
			State: HarnessWorkflowState{
				SessionID: "ses_1", Prompt: harness.TextPrompt("hi"), Status: HarnessWorkflowStatusReadyForNextStep,
				ContinueFrom: core19SuspendState(t, "cursor"),
				StreamContext: &HarnessWorkflowStreamContext{ActiveToolInputs: map[string]HarnessWorkflowActiveToolInput{
					"call_1": {Start: ai.UIMessageChunk{"type": "tool-input-start", "toolCallId": "call_1", "toolName": "write"}, Text: `{"path":`},
				}},
			},
		})
	})
	fire := clock.deadline(t)
	core19Wait(t, w.reached, "the tool-input-error chunk")
	fire()
	r := core19Take(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.state.Status != HarnessWorkflowStatusReadyForNextStep {
		t.Fatalf("Status = %v, want ready_for_next_step", r.state.Status)
	}
	if sc := r.state.StreamContext; sc != nil && len(sc.ActiveToolInputs) != 0 {
		t.Fatalf("ActiveToolInputs = %+v, want none", sc.ActiveToolInputs)
	}
}

// TS: packages/workflow-harness/src/run-harness-agent-output.test.ts :: runHarnessAgentStep output > does not read output when the agent has no output capability
// The agent has an output specification but reports no output capability
// (HasOutput false): the run must finish without an output even though the
// text would parse. The TS assertion that the reader function is never called
// is therefore made as "the output is absent" (Go has no reader to spy on).
func TestTSPortCore19OutputNotReadWithoutOutputCapability(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{script: outputScript(`{"score":3}`)}, nil, core19Output)
	noCapability := e.agent
	noCapability.hasOutput = false
	next, err := RunHarnessAgentStep(context.Background(), RunHarnessAgentStepOptions{
		Agent: noCapability, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("Hello."), SessionID: "session-1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusFinished || next.FinalResult == nil || next.FinalResult.Output != nil {
		t.Fatalf("state = %+v, want finished without an output", next)
	}
}

package claudecode_test

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 119 integration: harness bridge.Delivery (an Emit may cancel the turn
// and wait for Done; harness P2-1) meets the guarded host tool step (harness
// T1, guarded.RunCaller around ToModelOutput) in one claudecode turn over the
// bridgetest double. The adapter's Emit (wrapped between the adapter and the
// run_prompt driver) passes the tool-call part on, waits until the host tool
// is in flight, cancels the turn and waits for the control's Done, while the
// tool's ToModelOutput faults (panic / runtime.Goexit) after Execute returns.
// Oracle: no deadlock (Done closes while the Emit waits; the agent stream
// ends), ToModelOutput runs once and Execute once, at most one error is routed
// to the consumer (one error chunk at most, one tool-output-error at most, not
// both a tool output and a tool error), and no goroutine is left.

type r119integState struct {
	toolEntered chan struct{}
	cancelled   chan struct{}
	fired       atomic.Bool
	doneSeen    atomic.Bool
	deadlock    atomic.Bool
	notInFlight atomic.Bool
}

type r119integHarness struct {
	harness.Harness
	st *r119integState
}

func (h r119integHarness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	s, err := h.Harness.DoStart(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &r119integSession{Session: s, st: h.st}, nil
}

type r119integSession struct {
	harness.Session
	st *r119integState
}

func (s *r119integSession) DoPromptTurn(ctx context.Context, o harness.PromptTurnOptions) (harness.PromptControl, error) {
	cctx, ccancel := context.WithCancel(ctx)
	inner := o.Emit
	ctlCh := make(chan harness.PromptControl, 1)
	o.Emit = func(p harness.StreamPart) {
		inner(p)
		if _, ok := p.(*harness.ToolCallPart); !ok || !s.st.fired.CompareAndSwap(false, true) {
			return
		}
		select {
		case <-s.st.toolEntered:
		case <-time.After(30 * time.Second): // failure net only
			s.st.notInFlight.Store(true)
		}
		ccancel()
		close(s.st.cancelled)
		pc := <-ctlCh
		select {
		case <-pc.Done():
			s.st.doneSeen.Store(true)
		case <-time.After(30 * time.Second): // failure net only
			s.st.deadlock.Store(true)
		}
	}
	pc, err := s.Session.DoPromptTurn(cctx, o)
	if err != nil {
		ccancel()
		return nil, err
	}
	ctlCh <- pc
	go func() { <-pc.Done(); ccancel() }()
	return pc, nil
}

func TestR119integEmitCancelsAndWaitsWhileToModelOutputFaults(t *testing.T) {
	for _, kind := range []string{"panic", "goexit"} {
		t.Run(kind, func(t *testing.T) {
			snap := gosnap.Take()
			st := &r119integState{toolEntered: make(chan struct{}), cancelled: make(chan struct{})}
			srv := bridgetest.NewServer(bridgetest.Options{PublicKey: claudecode.R91carryTestKeys.PublicKey, OnStart: func(turn *bridgetest.Turn, _ map[string]any) {
				turn.Emit(map[string]any{"type": "tool-call", "toolCallId": "c1", "toolName": "lookup", "input": `{}`})
			}})
			sandbox := newTestSandbox(srv)
			wireSpawn(sandbox)
			h, err := claudecode.New(claudecode.Settings{StartupTimeout: 2 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			var execs, toModel atomic.Int32
			tool := types.Tool{
				Name:       "lookup",
				Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
				Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					execs.Add(1)
					close(st.toolEntered)
					testwait.Recv(t, st.cancelled)
					return "ok", nil
				},
				ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
					toModel.Add(1)
					if kind == "panic" {
						panic("r119integ toModelOutput")
					}
					runtime.Goexit()
					return nil, nil
				},
			}
			a, err := harness.NewAgent(harness.AgentSettings{Harness: r119integHarness{Harness: h, st: st}, UserTools: map[string]types.Tool{"lookup": tool}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			sess, err := a.CreateSession(ctx, harness.CreateSessionOptions{SessionID: "s1", SandboxSession: sandbox})
			if err != nil {
				t.Fatal(err)
			}
			type outcome struct {
				types []string
				err   error
			}
			got := make(chan outcome, 1)
			go func() {
				res, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: sess}})
				if err != nil {
					got <- outcome{err: err}
					return
				}
				chunks, errs := ai.ToUIMessageStream(ctx, res.Stream())
				var o outcome
				for chunks != nil || errs != nil {
					select {
					case c, ok := <-chunks:
						if !ok {
							chunks = nil
							continue
						}
						typ, _ := c["type"].(string)
						o.types = append(o.types, typ)
					case e, ok := <-errs:
						if !ok {
							errs = nil
							continue
						}
						if e != nil && o.err == nil {
							o.err = e
						}
					}
				}
				got <- o
			}()
			var o outcome
			select {
			case o = <-got:
			case <-time.After(60 * time.Second): // failure net only
				t.Fatal("DEADLOCK: the agent stream never ended")
			}
			// Execute returned and ToModelOutput ran on the host tool step's
			// goroutine: wait for it before the session goes (failure net)
			deadline := time.Now().Add(30 * time.Second)
			for toModel.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			_ = sess.Destroy(context.Background())
			srv.Close()
			snap.Settled(t)
			count := func(typ string) int {
				n := 0
				for _, x := range o.types {
					if x == typ {
						n++
					}
				}
				return n
			}
			desc := fmt.Sprintf("execs=%d toModelOutput=%d chunks=%v err=%v", execs.Load(), toModel.Load(), o.types, o.err)
			if st.notInFlight.Load() {
				t.Fatalf("the host tool never started while the Emit held the tool-call part (cell not reached): %s", desc)
			}
			if st.deadlock.Load() || !st.doneSeen.Load() {
				t.Fatalf("DEADLOCK: Done did not close while the Emit waited for it: %s", desc)
			}
			if execs.Load() != 1 || toModel.Load() != 1 {
				t.Fatalf("Execute and ToModelOutput must run once each: %s", desc)
			}
			if count("error") != 1 || count("tool-output-error") > 1 {
				t.Fatalf("want exactly one routed error (the cancelled turn), none twice: %s", desc)
			}
			if count("tool-output-available") != 0 {
				t.Fatalf("a faulted ToModelOutput produced a tool output: %s", desc)
			}
			t.Logf("%s", desc)
		})
	}
}

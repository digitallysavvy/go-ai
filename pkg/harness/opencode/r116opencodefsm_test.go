package opencode

// Executable spec of the turn state machine (turn_fsm.go), at two levels.
//
// Level 1 (pure): the table is total; every event sequence up to length N from
// each initial state runs through `transition` and a reference interpreter that
// checks the invariants after every step.
//
// Level 2 (real): every ordering of {start result, cancel, finish, error, bridge
// exit, destroy, suspend} at each await point (start pending, started, terminal
// frame being emitted) runs on a real session and channel, in lockstep with the
// same reference interpreter; after each step the session must reach exactly the
// interpreter's state and effects (abort frames on the wire, Done, drain, parts
// delivered). No sleeps: every wait is a poll of an observable condition.
//
// Invariants:
//   I1  a settled control is in state done, or aborted (released caller, bridge not yet stopped);
//       finished and unsettled only while a terminal frame's part is being emitted
//   I2  an abort frame at most once, only after the start frame was written, never after a terminal
//       frame, a finish, or the bridge's exit
//   I3  no frame after the bridge's exit
//   I4  after done a compaction is not refused (and the next prompt proceeds)
//   I5  the drain is closed exactly once, iff the turn is finished; settle exactly once, iff settled
//   I6  no goroutine of the turn outlives it
//   I7  an event of an earlier turn never reaches the next turn

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ---- level 1 ----

var r116fsmStateNames = [tsCount]string{"", "wired", "live", "cancelWired", "aborted", "errTerm", "owed", "term", "done"}
var r116fsmEventNames = [evCount]string{"startOK", "startFail", "cancel", "part", "finishFrame", "errorFrame", "emitted", "exit", "grace"}

func (s tstate) String() string { return r116fsmStateNames[s] }
func (e tevent) String() string { return r116fsmEventNames[e] }

func TestR116opencodefsmTableIsTotal(t *testing.T) {
	for s := tsWired; s < tsCount; s++ {
		for e := tevent(0); e < evCount; e++ {
			c := table[s][e]
			if !c.set {
				t.Errorf("no entry for (%v, %v): decide it", s, e)
			}
			if c.next >= tsCount {
				t.Errorf("(%v, %v): bad next state", s, e)
			}
		}
	}
}

// refModel interprets the table's actions as facts and checks the invariants.
type refModel struct {
	st                                       tstate
	started                                  bool
	aborts, finishes, settles                int
	terminalSeen, exited                     bool
	fwd                                      []string
	abortedAfterTerminal, abortedBeforeStart bool
	abortedAfterExit                         bool
}

func newRef(st tstate) *refModel { return &refModel{st: st, started: st != tsWired} }

func (m *refModel) apply(ev tevent, part string) {
	next, acts := transition(m.st, ev)
	finishedBefore := m.st >= tsTerm
	switch ev {
	case evStartOK:
		if m.st == tsWired || m.st == tsCancelWired {
			m.started = true
		}
	case evFinishFrame, evErrorFrame:
		if m.st == tsWired || m.st == tsLive || m.st == tsCancelWired {
			m.terminalSeen = true
		}
	case evExit:
		if !finishedBefore {
			m.exited = true
		}
	}
	m.st = next
	for _, a := range acts {
		switch a {
		case aAbort:
			m.aborts++
			if !m.started {
				m.abortedBeforeStart = true
			}
			if m.terminalSeen || finishedBefore {
				m.abortedAfterTerminal = true
			}
			if m.exited {
				m.abortedAfterExit = true
			}
		case aFinish:
			m.finishes++
		case aSettle, aSettleCancel:
			m.settles++
		case aForward:
			if part != "" {
				m.fwd = append(m.fwd, part)
			}
		}
	}
}

func (m *refModel) check() error {
	finished := m.st >= tsTerm
	switch {
	case m.aborts > 1:
		return errors.New("I2: more than one abort frame")
	case m.abortedBeforeStart:
		return errors.New("I2: abort before the start frame was written")
	case m.abortedAfterTerminal:
		return errors.New("I2/I3: abort after a terminal frame or after the turn finished")
	case m.abortedAfterExit:
		return errors.New("I3: abort after the bridge's exit")
	case m.settles > 1:
		return errors.New("control settled twice")
	case m.finishes > 1:
		return errors.New("I5: drain closed twice")
	case finished != (m.finishes == 1):
		return fmt.Errorf("I5: finished=%v but finishes=%d", finished, m.finishes)
	case m.settles == 1 && m.st != tsDone && m.st != tsAborted && m.st != tsOwed:
		return fmt.Errorf("I1: caller settled in state %v", m.st)
	case m.st == tsDone && m.settles != 1:
		return errors.New("I1: done without settling the caller")
	case m.st == tsDone && m.finishes != 1:
		return errors.New("I1: done without finishing the turn")
	case (m.st == tsAborted || m.st == tsOwed) && (m.settles != 1 || m.finishes != 0):
		return errors.New("aborted / owed must be settled and unfinished")
	case m.st == tsErrTerm && (m.settles != 0 || m.finishes != 0):
		return errors.New("errTerm must be unsettled and unfinished")
	case m.st == tsTerm && m.settles != 0:
		return errors.New("terminal state settled early")
	}
	return nil
}

func (m *refModel) clone() *refModel {
	c := *m
	c.fwd = append([]string(nil), m.fwd...)
	return &c
}

func r116fsmN() int {
	if v, err := strconv.Atoi(os.Getenv("R116FSM_N")); err == nil {
		return v
	}
	if testing.Short() {
		return 4
	}
	return 6
}

// Every sequence of events (repeats allowed) up to length N from each initial
// state, I1 to I5 checked after every step; from every reached state the
// bridge saying the rest (start, finish) reaches done (liveness).
func TestR116opencodefsmEverySequence(t *testing.T) {
	n := r116fsmN()
	evs := []tevent{evStartOK, evStartFail, evCancel, evPart, evFinishFrame, evErrorFrame, evEmitted, evExit, evGrace}
	var count, bad int
	var rec func(m *refModel, trail []tevent)
	rec = func(m *refModel, trail []tevent) {
		count++
		if err := m.check(); err != nil && bad < 5 {
			bad++
			t.Errorf("after %v: %v", trail, err)
			return
		}
		// liveness: whichever way the bridge's story ends (it finishes, or it exits), the turn ends
		for _, rest := range [][]tevent{{evStartOK, evFinishFrame, evEmitted}, {evExit, evEmitted}} {
			q := m.clone()
			for _, e := range rest {
				q.apply(e, "")
			}
			if q.st != tsDone || q.check() != nil {
				if bad < 5 {
					bad++
					t.Errorf("after %v then %v: the turn does not end (state %v, %v)", trail, rest, q.st, q.check())
				}
				return
			}
		}
		if m.st == tsOwed || m.st == tsErrTerm { // a bridge that never sends the owed finish: the grace ends the turn
			q := m.clone()
			q.apply(evGrace, "")
			if q.st == tsTerm {
				q.apply(evEmitted, "")
			}
			if q.st != tsDone || q.check() != nil {
				bad++
				t.Errorf("after %v: the grace does not end an owed turn (%v, %v)", trail, q.st, q.check())
				return
			}
		}
		if len(trail) == n {
			return
		}
		for _, e := range evs {
			c := m.clone()
			c.apply(e, "p")
			rec(c, append(trail[:len(trail):len(trail)], e))
		}
	}
	for _, init := range []tstate{tsWired, tsLive} {
		rec(newRef(init), nil)
	}
	t.Logf("%d sequences (N=%d, two initial states), %d violations", count, n, bad)
}

// I7 at the listener: an event the channel had read before a prompt turn began
// is not that turn's.
func TestR116opencodefsmStaleGuard(t *testing.T) {
	for _, c := range []struct {
		skip, seq float64
		hasSeq    bool
		stale     bool
	}{
		{0, 1, true, false}, {5, 5, true, true}, {5, 4, true, true}, {5, 6, true, false}, {5, 0, false, false}, {0, 0, true, false},
	} {
		if got := staleEvent(c.skip, c.hasSeq, c.seq); got != c.stale {
			t.Errorf("skip=%v seq=%v hasSeq=%v: stale=%v want %v", c.skip, c.seq, c.hasSeq, got, c.stale)
		}
	}
}

// ---- level 2 ----

type r116fsmRig struct {
	t      *testing.T
	s      *session
	ch     *bridge.Channel
	conn   *r116v4Conn
	ctx    context.Context
	cancel context.CancelFunc
	c      *promptControl
	tn     *turn
	m      *refModel
	seq    int
	marked chan struct{}

	mu     sync.Mutex
	emits  []string
	inEmit chan struct{}
	block  chan struct{} // non-nil: the next terminal part blocks in Emit until closed
	once   sync.Once

	closed     bool
	wireAtExit int
}

func r116fsmPartName(p harness.StreamPart) string {
	switch p.(type) {
	case *harness.FinishPart:
		return "finish"
	case *harness.ErrorPart:
		return "error"
	case *harness.TextDeltaPart:
		return "p"
	}
	return fmt.Sprintf("%T", p)
}

func r116fsmNew(t *testing.T, initial tstate, blockOn string) *r116fsmRig {
	s, ch, conn := r116v4Session(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g := &r116fsmRig{t: t, s: s, ch: ch, conn: conn, ctx: ctx, cancel: cancel, marked: make(chan struct{}, 64), inEmit: make(chan struct{})}
	emit := func(p harness.StreamPart) {
		name := r116fsmPartName(p)
		g.mu.Lock()
		g.emits = append(g.emits, name)
		blk := g.block
		g.mu.Unlock()
		if blk != nil && name == blockOn {
			g.once.Do(func() { close(g.inEmit) })
			testwait.Recv(t, blk)
		}
	}
	if blockOn != "" {
		g.block = make(chan struct{})
	}
	g.c = s.wireTurn(ctx, emit, wireOpt{waitStart: initial == tsWired})
	g.tn = g.c.t
	ch.On(harness.PartTypeTextDelta, func(bridge.Event) { g.marked <- struct{}{} }) // registered after the turn's listeners
	g.m = newRef(initial)
	if initial != tsWired {
		if err := ch.Send(StartMessage{Operation: OperationPrompt}); err != nil { // a started turn: its start frame is on the wire
			t.Fatal(err)
		}
	}
	return g
}

func (g *r116fsmRig) state() tstate {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.tn.st
}

func (g *r116fsmRig) count(kind string) int {
	n := 0
	for _, f := range g.conn.frames() {
		if strings.Contains(f, `"type":"`+kind+`"`) {
			n++
		}
	}
	return n
}

func (g *r116fsmRig) emitted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.emits...)
}

// The spec's two columns, written down here and not read from the table's
// action lists: finished = listeners gone, drain closed, activeTurn cleared;
// settled = Done closed.
func r116fsmFinished(st tstate) bool { return st == tsTerm || st == tsDone }
func r116fsmSettled(st tstate) bool {
	return st == tsDone || st == tsAborted || st == tsOwed
}

func (g *r116fsmRig) activeTurn() bool {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.s.activeTurn
}

func closedChan(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// converge waits until the session shows what the interpreter says.
func (g *r116fsmRig) converge(step string) {
	g.t.Helper()
	deadline := time.Now().Add(20 * time.Second) // failure net only
	for {
		fwd := g.emitted()
		ok := g.state() == g.m.st &&
			g.count("abort") == g.m.aborts &&
			closedChan(g.c.done) == r116fsmSettled(g.m.st) &&
			closedChan(g.tn.drain) == r116fsmFinished(g.m.st) &&
			g.activeTurn() == !r116fsmFinished(g.m.st) &&
			strings.Join(fwd, ",") == strings.Join(g.m.fwd, ",")
		if ok {
			return
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("after %q: session state=%v aborts=%d done=%v drain=%v parts=%v; model state=%v aborts=%d settled=%d finishes=%d parts=%v; wire=%v",
				step, g.state(), g.count("abort"), closedChan(g.c.done), closedChan(g.tn.drain), fwd,
				g.m.st, g.m.aborts, g.m.settles, g.m.finishes, g.m.fwd, g.conn.frames())
		}
		runtime.Gosched()
	}
}

func (g *r116fsmRig) invariants(step string) {
	g.t.Helper()
	if err := g.m.check(); err != nil {
		g.t.Fatalf("after %q: %v", step, err)
	}
	if n := g.count("start"); g.m.aborts > 0 {
		// I2 on the wire: the abort frame is after a start frame
		first := -1
		for i, f := range g.conn.frames() {
			if strings.Contains(f, `"type":"start"`) && first < 0 {
				first = i
			}
			if strings.Contains(f, `"type":"abort"`) && (first < 0 || n == 0) {
				g.t.Fatalf("after %q: abort frame before any start frame: %v", step, g.conn.frames())
			}
		}
	}
	if g.closed && len(g.conn.frames()) != g.wireAtExit {
		g.t.Fatalf("after %q: a frame went out after the bridge's exit: %v", step, g.conn.frames()[g.wireAtExit:])
	}
}

// frame sends one bridge frame and waits until every listener has seen it.
func (g *r116fsmRig) frame(kind string) {
	g.seq++
	g.conn.in <- r116vFrame(kind, g.seq)
}

func (g *r116fsmRig) barrier() {
	g.t.Helper()
	g.frame("text")
	select {
	case <-g.marked:
	case <-g.ch.Done():
	case <-time.After(20 * time.Second): // failure net only
		g.t.Fatal("frame never dispatched")
	}
}

// step performs one event on the real session and applies it, in the same
// order the session sees it, to the interpreter.
func (g *r116fsmRig) step(name string, queuedBehindEmit bool) {
	g.t.Helper()
	switch name {
	case "start": // the start path writes the start frame (and reports the result like the Do* paths do)
		if err := g.ch.Send(StartMessage{Operation: OperationPrompt}); err != nil {
			g.c.fail(err)
			g.m.apply(evStartFail, "")
		} else {
			g.c.markStarted()
			g.m.apply(evStartOK, "")
		}
	case "startFail":
		g.c.fail(errors.New("start failed"))
		g.m.apply(evStartFail, "")
	case "startPanic":
		func() {
			defer func() { _ = recover() }()
			defer g.c.failOnPanic()
			panic("transform bug")
		}()
		g.m.apply(evStartFail, "")
	case "cancel":
		g.cancel()
		g.m.apply(evCancel, "")
	case "finish", "error":
		if g.closed {
			return // the channel delivers nothing once closed
		}
		g.frame(name)
		if queuedBehindEmit {
			return
		}
		if name == "finish" {
			g.m.apply(evFinishFrame, "finish")
			g.m.apply(evEmitted, "")
		} else {
			g.m.apply(evErrorFrame, "error")
			g.m.apply(evEmitted, "")
		}
		g.barrier()
		g.m.apply(evPart, "p")
	case "exit", "destroy", "suspend":
		if g.closed {
			return
		}
		switch name {
		case "exit":
			g.ch.Close()
		case "destroy":
			_ = g.s.DoDestroy(context.Background())
		case "suspend":
			g.ch.Suspend()
		}
		deadline := time.Now().Add(20 * time.Second)
		for !g.ch.IsClosed() && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		g.closed = true
		g.m.apply(evExit, "")
		g.wireAtExit = -1
	}
	g.converge(name)
	if g.closed && g.wireAtExit < 0 {
		g.wireAtExit = len(g.conn.frames())
	}
	g.invariants(name)
}

func r116fsmSeqs(alphabet []string, max int) [][]string {
	out := [][]string{{}}
	var rec func(prefix []string)
	rec = func(prefix []string) {
		if len(prefix) == max {
			return
		}
	next:
		for _, a := range alphabet {
			for _, p := range prefix {
				if p == a {
					continue next
				}
			}
			cur := append(append([]string(nil), prefix...), a)
			out = append(out, cur)
			rec(cur)
		}
	}
	rec(nil)
	return out
}

func (g *r116fsmRig) finishAndCheck(name string) {
	t := g.t
	t.Helper()
	// The bridge says the rest of what it will say.
	g.step("start", false)
	g.step("finish", false)
	if g.m.st != tsDone {
		t.Fatalf("%s: model not done after the suffix: %v", name, g.m.st)
	}
	g.converge("suffix")
	g.s.mu.Lock()
	active, nturns := g.s.activeTurn, len(g.s.turns)
	g.s.mu.Unlock()
	if active || nturns != 0 {
		t.Fatalf("%s: session still active after done (activeTurn=%v turns=%d)", name, active, nturns)
	}
	// the next prompt proceeds (or fails at once when the session is closed)
	pctx, pcancel := context.WithTimeout(context.Background(), 20*time.Second) // failure net only
	defer pcancel()
	before := g.count("start")
	pc, err := g.s.DoPromptTurn(pctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("next"), Emit: func(harness.StreamPart) {}})
	switch {
	case g.closed && err == nil:
		// the channel refused the start: only an error is acceptable, a control that settled is not enough
		t.Fatalf("%s: a prompt on a closed session succeeded", name)
	case g.closed:
		if pctx.Err() != nil {
			t.Fatalf("%s: a prompt on a closed session hangs", name)
		}
	case err != nil:
		t.Fatalf("%s: next prompt: %v", name, err)
	default:
		if g.count("start") != before+1 {
			t.Fatalf("%s: next prompt wrote no start frame", name)
		}
		g.frame("finish")
		select {
		case <-pc.Done():
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the next turn never finished (a late frame of the old turn was delivered to it, or the drain is stuck)", name)
		}
	}
	g.ch.Close()
	g.cancel()
	deadline := time.Now().Add(20 * time.Second)
	for r116v4AbortGoroutineAlive() && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if r116v4AbortGoroutineAlive() {
		t.Fatalf("%s: I6: a goroutine of the turn outlived it", name)
	}
}

func TestR116opencodefsmRealMatchesTable(t *testing.T) {
	type point struct {
		name    string
		initial tstate
		blockOn string
		alpha   []string
		max     int
	}
	points := []point{
		{"startPending", tsWired, "", []string{"start", "startFail", "startPanic", "cancel", "finish", "error", "exit", "suspend", "destroy"}, 3},
		{"started", tsLive, "", []string{"cancel", "finish", "error", "exit", "suspend", "destroy"}, 4},
		{"finishEmitting", tsLive, "finish", []string{"cancel", "finish", "error", "exit", "destroy"}, 3},
		{"errorEmitting", tsLive, "error", []string{"cancel", "finish", "error", "exit", "destroy"}, 3},
	}
	total := 0
	for _, p := range points {
		for _, steps := range r116fsmSeqs(p.alpha, p.max) {
			name := p.name + "/" + strings.Join(steps, ",")
			total++
			g := r116fsmNew(t, p.initial, p.blockOn)
			if p.blockOn != "" {
				// the terminal frame is being emitted: the turn is finished, the caller not settled
				g.frame(p.blockOn)
				select {
				case <-g.inEmit:
				case <-time.After(20 * time.Second):
					t.Fatalf("%s: terminal frame never emitted", name)
				}
				if p.blockOn == "finish" {
					g.m.apply(evFinishFrame, "finish")
				} else {
					g.m.apply(evErrorFrame, "error")
				}
				g.converge("terminal frame emitting")
				var queued []string
				for _, st := range steps {
					if st == "cancel" {
						g.step(st, false)
						continue
					}
					queued = append(queued, st)
				}
				g.mu.Lock()
				blk := g.block
				g.block = nil
				g.mu.Unlock()
				close(blk)
				g.m.apply(evEmitted, "")
				g.converge("emit released")
				for _, st := range queued {
					g.step(st, false)
				}
			} else {
				for _, st := range steps {
					g.step(st, false)
				}
			}
			g.t.Helper()
			g.finishAndCheck(name)
		}
	}
	t.Logf("%d orderings on a real session", total)
}

// ---- the other items of this slice ----

// I7: an error frame finishes the turn at once; the bridge's finish from its
// finally block is read by the channel before the next prompt begins and is set
// aside. It must not end the next turn.
func TestR116opencodefsmGhostFinishAfterErrorIsNotTheNextTurns(t *testing.T) {
	s, ch, conn := r116vSession(t)
	pc, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- r116vFrame("error", 1)
	testwait.Recv(t, pc.Done())
	conn.in <- r116vFrame("finish", 2) // the ghost
	for deadline := time.Now().Add(20 * time.Second); ch.LastSeenEventID() < 2; runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("the ghost frame was never read")
		}
	}
	pc2, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	// a barrier through the channel: a frame of the new turn, after the ghost. The
	// listener is registered BEFORE the frame is sent (a frame the channel handled
	// first would never reach a later listener) and the wait is bounded.
	marked := make(chan struct{}, 1)
	ch.On(harness.PartTypeTextDelta, func(bridge.Event) {
		select {
		case marked <- struct{}{}:
		default:
		}
	})
	conn.in <- r116vFrame("text", 3)
	select {
	case <-marked:
	case <-time.After(20 * time.Second):
		t.Fatal("the barrier frame never reached the listener")
	}
	select {
	case <-pc2.Done():
		t.Fatal("the late finish of the errored turn ended the next turn")
	default:
	}
	conn.in <- r116vFrame("finish", 4)
	select {
	case <-pc2.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the next turn never finished")
	}
}

// A prompt started from inside the Emit callback of the terminal frame must
// not wait for the drain of the turn whose callback it is in.
func TestR116opencodefsmPromptFromInsideTheTerminalEmit(t *testing.T) {
	for _, kind := range []string{"finish", "error"} {
		t.Run(kind, func(t *testing.T) {
			s, _, conn := r116vSession(t)
			started := make(chan error, 1)
			var once sync.Once
			emit := func(p harness.StreamPart) {
				if r116fsmPartName(p) != kind {
					return
				}
				once.Do(func() {
					_, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("from the callback"), Emit: func(harness.StreamPart) {}})
					started <- err
				})
			}
			if _, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: emit}); err != nil {
				t.Fatal(err)
			}
			conn.in <- r116vFrame(kind, 1)
			select {
			case err := <-started:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second): // failure net only
				t.Fatal("the prompt started from the terminal callback never returned (deadlock on the drain)")
			}
		})
	}
}

// A panicking Emit (a caller callback) on any part must not stop the turn.
func TestR116opencodefsmEmitPanicOnEveryPart(t *testing.T) {
	for _, kind := range []string{"text", "finish", "error"} {
		t.Run(kind, func(t *testing.T) {
			s, _, conn := r116vSession(t)
			pc, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) { panic("emit bug") }})
			if err != nil {
				t.Fatal(err)
			}
			if kind == "text" {
				conn.in <- r116vFrame("text", 1)
				conn.in <- r116vFrame("finish", 2)
			} else {
				conn.in <- r116vFrame(kind, 1)
			}
			select {
			case <-pc.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("the turn never settled after a panicking Emit")
			}
			r116turnIsFinished(t, s)
		})
	}
}

// The model transform is a caller-supplied callback: a panic or an error fails
// the turn and the session stays usable (also covered by verify3).
func TestR116opencodefsmTransformModelPanicAndError(t *testing.T) {
	for _, mode := range []string{"panic", "error"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := r116vSession(t)
			s.p.transformModel = func(string) (string, error) {
				if mode == "panic" {
					panic("transform bug")
				}
				return "", errors.New("no such model")
			}
			func() {
				defer func() { _ = recover() }()
				_, _ = s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
			}()
			r116turnIsFinished(t, s)
			s.mu.Lock()
			active := s.activeTurn
			s.mu.Unlock()
			if active {
				t.Fatal("compaction refused after a failed start")
			}
		})
	}
}

// The deprecated MintBridgeToken setting is a func-typed option that is never
// called (a panicking one cannot hurt).
func TestR116opencodefsmMintBridgeTokenIsNeverCalled(t *testing.T) {
	if _, err := CreateOpenCode(Settings{MintBridgeToken: func(string) string { panic("never called") }}); err != nil {
		t.Fatal(err)
	}
}

type r116fsmProc struct {
	mu     sync.Mutex
	killed bool
	exit   chan struct{}
}

func (p *r116fsmProc) PID() int          { return 1 }
func (p *r116fsmProc) Stdout() io.Reader { return strings.NewReader("") }
func (p *r116fsmProc) Stderr() io.Reader { return strings.NewReader("") }
func (p *r116fsmProc) Wait() (providerutils.SandboxProcessResult, error) {
	<-p.exit
	return providerutils.SandboxProcessResult{}, nil
}
func (p *r116fsmProc) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.killed {
		p.killed = true
		close(p.exit)
	}
	return nil
}
func (p *r116fsmProc) ExitCode() (int, bool) { return 0, false }

// DoStop that fails (the bridge never replies) must not leave the bridge
// process running and the channel open: DoDestroy afterwards tears nothing down.
func TestR116opencodefsmStopTimeoutAbandonsTheBridge(t *testing.T) {
	old := stopReplyTimeout
	stopReplyTimeout = 50 * time.Millisecond
	defer func() { stopReplyTimeout = old }()
	s, ch, _ := r116vSession(t)
	proc := &r116fsmProc{exit: make(chan struct{})}
	s.p.proc = proc
	if _, err := s.DoStop(context.Background()); err == nil {
		t.Fatal("expected the stop to time out")
	}
	for deadline := time.Now().Add(20 * time.Second); !ch.IsClosed() && time.Now().Before(deadline); {
		runtime.Gosched()
	}
	if !ch.IsClosed() {
		t.Error("the channel is still open after a failed stop")
	}
	proc.mu.Lock()
	killed := proc.killed
	proc.mu.Unlock()
	if !killed {
		t.Error("the bridge process is still running after a failed stop")
	}
}

// A suspend settles an unfinished turn with success, any other exit with the
// bridge-closed error (both are the table's exit event).
func TestR116opencodefsmSuspendIsSuccessExitIsError(t *testing.T) {
	for _, how := range []string{"suspend", "close"} {
		s, ch, _ := r116vSession(t)
		pc := s.wireTurn(context.Background(), func(harness.StreamPart) {})
		if how == "suspend" {
			ch.Suspend()
		} else {
			ch.Close()
		}
		select {
		case <-pc.Done():
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: turn never settled", how)
		}
		if (pc.Err() == nil) != (how == "suspend") {
			t.Errorf("%s: err = %v", how, pc.Err())
		}
	}
}

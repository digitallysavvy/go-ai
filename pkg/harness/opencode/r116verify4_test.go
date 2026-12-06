package opencode

// Turn state machine (written down for the generated interleaving test).
//
// Per turn, state lives in wireTurn's closure under turnMu:
//   isSettled           the caller-visible turn is settled (by a frame, a close, a failed start or an abort)
//   isFinished          teardown ran (unsubscribe, activeTurn=false, drain closed); idempotent
//   drainingAfterAbort  the abort goroutine claimed the turn; later finish / error / close frames only drain
//   terminalSeen        a finish or error frame was received before any claim (its emit may still be running)
// and in promptControl: startSent (closed by markStarted / fail), startFailed.
//
// Events and who may transition:
//   finish frame   (bridge reader goroutine): not draining -> terminalSeen, forward, settleSuccess (finishTurn + done)
//                  draining -> finishTurn only
//   error frame    (bridge reader): not draining -> terminalSeen, forward, settleError; draining -> ignored (finish follows)
//   bridge exit    (OnClose, reader): draining -> finishTurn; suspended -> settleSuccess; else settleError
//   ctx cancel     (abort goroutine): turn done / isSettled / terminalSeen -> nothing; else claim (isSettled, draining),
//                  wait startSent, startFailed -> finishTurn + settleError (no abort frame) else abort frame + settleError
//   start ok       (Do* goroutine): markStarted
//   start fail / panic (Do* goroutine): fail = startFailed, settleError (no-op if claimed), markStarted
//   Close / destroy (caller): the channel closes; OnClose as above.
// Required at rest: activeTurn false, drain closed, <=1 abort frame, never an abort without an earlier start frame,
// no abort after the bridge's terminal frame was received, next prompt and compaction proceed,
// no abort goroutine left.

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// r116v4Conn is r116vConn that refuses a send once it is closed, as a socket does.
type r116v4Conn struct{ r116vConn }

func (c *r116v4Conn) Send(b []byte) error {
	select {
	case <-c.closed:
		return errors.New("socket closed")
	default:
	}
	return c.r116vConn.Send(b)
}

func r116v4Session(t *testing.T) (*session, *bridge.Channel, *r116v4Conn) {
	t.Helper()
	conn := &r116v4Conn{r116vConn{in: make(chan []byte, 64), closed: make(chan struct{})}}
	var calls int
	ch := bridge.NewChannel(bridge.ChannelOptions{
		Connect: func(context.Context) (bridge.Conn, error) {
			calls++
			if calls > 1 {
				return nil, errors.New("bridge process is gone")
			}
			return conn, nil
		},
		Reconnect: bridge.ReconnectOptions{MaxElapsed: 80 * time.Millisecond, InitialDelay: 5 * time.Millisecond, MaxDelay: 10 * time.Millisecond},
	})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	return newSession(sessionParams{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/x", sandbox: &fakeSandbox{files: map[string]string{}}}), ch, conn
}

type r116v4Rig struct {
	t      *testing.T
	s      *session
	ch     *bridge.Channel
	conn   *r116v4Conn
	ctx    context.Context
	cancel context.CancelFunc
	seq    int
	marked chan struct{}
	gone   bool // channel closed or destroyed
	dead   bool // destroyed: no frame may follow
}

func r116v4NewRig(t *testing.T) *r116v4Rig {
	s, ch, conn := r116v4Session(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g := &r116v4Rig{t: t, s: s, ch: ch, conn: conn, ctx: ctx, cancel: cancel, marked: make(chan struct{}, 64)}
	ch.On(harness.PartTypeTextDelta, func(bridge.Event) { g.marked <- struct{}{} })
	return g
}

func (g *r116v4Rig) frame(kind string) {
	g.seq++
	g.conn.in <- r116vFrame(kind, g.seq)
}

// barrier returns once every frame sent so far has been dispatched to all
// listeners (the channel dispatches in order).
func (g *r116v4Rig) barrier() {
	g.t.Helper()
	g.frame("text")
	select {
	case <-g.marked:
	case <-g.ch.Done():
	case <-time.After(20 * time.Second): // failure net only
		g.t.Fatal("frame never dispatched")
	}
}

// abortGoroutineParkedOrGone: no goroutine of a turn is in the select of the
// abort goroutine any more (it left the select: gone, or parked waiting for the
// start frame, or past the abort send).
func r116v4AbortGoroutineInSelect() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, gr := range strings.Split(string(buf), "\n\n") {
		// A goroutine parked in a guard.Worker hand-off (the dispatch goroutine
		// waiting for its Emit, now a select of the Worker where the hand-written
		// worker waited in a channel receive) is not the abort goroutine.
		if strings.Contains(gr, "(*session).wireTurn.func") && strings.Contains(gr, "[select") && !strings.Contains(gr, "guard.(*Worker).Do") {
			return true
		}
	}
	return false
}

func r116v4AbortGoroutineAlive() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, gr := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(gr, "(*session).wireTurn.func") && !strings.Contains(gr, "bridge.") {
			return true
		}
	}
	return false
}

func (g *r116v4Rig) poll(what string, cond func() bool) {
	g.t.Helper()
	deadline := time.Now().Add(20 * time.Second) // failure net only
	for !cond() {
		if time.Now().After(deadline) {
			g.t.Fatalf("timed out waiting for %s", what)
		}
		runtime.Gosched()
	}
}

func (g *r116v4Rig) event(step string) {
	g.t.Helper()
	switch step {
	case "cancel":
		g.cancel()
		g.poll("abort goroutine to decide", func() bool { return !r116v4AbortGoroutineInSelect() })
	case "finish", "error":
		if !g.gone {
			g.frame(step)
			g.barrier()
		}
	case "close":
		_ = g.conn.Close()
		g.poll("channel closed", func() bool { return g.ch.IsClosed() })
		g.gone = true
	case "chclose":
		g.ch.Close()
		g.gone = true
	case "destroy":
		_ = g.s.DoDestroy(context.Background())
		g.gone, g.dead = true, true
	}
}

func r116v4Seqs(alphabet []string, max int) [][]string {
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

func (g *r116v4Rig) settleAndCheck(name string, terminalBeforeCancel bool) {
	t := g.t
	t.Helper()
	// The bridge says the rest of what it will say: a turn it started ends with finish.
	g.poll("turn to end", func() bool {
		g.s.mu.Lock()
		active := g.s.activeTurn
		g.s.mu.Unlock()
		if active && !g.gone {
			g.frame("finish")
			g.barrier()
			g.s.mu.Lock()
			active = g.s.activeTurn
			g.s.mu.Unlock()
		}
		return !active
	})
	g.s.mu.Lock()
	drain := g.s.pendingTurnDrain
	aborted := g.s.abortedTurnDrain
	g.s.mu.Unlock()
	// finishTurn flips activeTurn off and then closes the drain: wait for it.
	g.poll(name+": drain closed", func() bool {
		select {
		case <-drain:
			return true
		default:
			return false
		}
	})
	if aborted != nil {
		g.poll(name+": aborted drain closed", func() bool {
			select {
			case <-aborted:
				return true
			default:
				return false
			}
		})
	}
	frames := g.conn.frames()
	starts, aborts, firstStart, firstAbort := 0, 0, -1, -1
	for i, f := range frames {
		switch {
		case strings.Contains(f, `"type":"start"`):
			starts++
			if firstStart < 0 {
				firstStart = i
			}
		case strings.Contains(f, `"type":"abort"`):
			aborts++
			if firstAbort < 0 {
				firstAbort = i
			}
		}
	}
	if aborts > 1 {
		t.Fatalf("%s: %d abort frames: %v", name, aborts, frames)
	}
	if aborts == 1 && (firstStart < 0 || firstAbort < firstStart) {
		t.Fatalf("%s: abort frame without an earlier start frame: %v", name, frames)
	}
	if terminalBeforeCancel && aborts > 0 {
		t.Fatalf("%s: abort frame sent after the bridge's terminal frame was received: %v", name, frames)
	}
	// the next compaction is not refused as "active turn"
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if err := g.s.DoCompact(cctx, ""); err != nil && strings.Contains(err.Error(), "active turn") {
		t.Fatalf("%s: compaction refused: %v", name, err)
	}
	// the next prompt proceeds
	if !g.gone {
		before := len(g.conn.frames())
		pc, err := g.s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("next"), Emit: func(harness.StreamPart) {}})
		if err != nil {
			t.Fatalf("%s: next prompt: %v", name, err)
		}
		if len(g.conn.frames()) <= before {
			t.Fatalf("%s: next prompt sent no start frame", name)
		}
		g.frame("finish")
		select {
		case <-pc.Done():
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: next turn never finished", name)
		}
	}
	g.ch.Close()
	g.cancel()
	g.poll(name+": no abort goroutine left", func() bool { return !r116v4AbortGoroutineAlive() })
}

// Point C: the turn started and the bridge is idle; every ordered subset (up to
// three) of the events lands one after the other.
func TestR116verify4StartedTurnEveryOrdering(t *testing.T) {
	for _, steps := range r116v4Seqs([]string{"cancel", "finish", "error", "close", "destroy"}, 3) {
		steps := steps
		name := "C/" + strings.Join(steps, ",")
		t.Run(name, func(t *testing.T) {
			g := r116v4NewRig(t)
			if _, err := g.s.DoPromptTurn(g.ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}}); err != nil {
				t.Fatal(err)
			}
			for _, st := range steps {
				g.event(st)
			}
			g.settleAndCheck(name, false)
		})
	}
}

// Point A: the start path is held (model transform) after the turn is wired;
// events land, then the start path continues.
func TestR116verify4HeldStartEveryOrdering(t *testing.T) {
	for _, path := range []string{"prompt", "continue"} {
		for _, steps := range r116v4Seqs([]string{"cancel", "close", "destroy", "chclose"}, 3) {
			path, steps := path, steps
			name := "A/" + path + "/" + strings.Join(steps, ",")
			t.Run(name, func(t *testing.T) {
				g := r116v4NewRig(t)
				inTransform, release := make(chan struct{}), make(chan struct{})
				g.s.p.transformModel = func(m string) (string, error) {
					close(inTransform)
					testwait.Recv(t, release)
					return m, nil
				}
				closed := make(chan struct{})
				close(closed)
				g.s.mu.Lock()
				g.s.rerunContinue = true
				g.s.abortedTurnDrain = closed
				g.s.mu.Unlock()
				out := make(chan error, 1)
				go func() {
					var err error
					if path == "prompt" {
						_, err = g.s.DoPromptTurn(g.ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
					} else {
						_, err = g.s.DoContinueTurn(g.ctx, harness.ContinueTurnOptions{Emit: func(harness.StreamPart) {}})
					}
					out <- err
				}()
				testwait.Recv(t, inTransform)
				for _, st := range steps {
					g.event(st)
				}
				close(release)
				_, _ = testwait.Recv(t, out)
				g.s.p.transformModel = nil
				g.settleAndCheck(name, false)
			})
		}
	}
}

// Point B: the bridge's terminal frame is being emitted (blocked in Emit, a slow
// consumer) when events land. The bridge's turn is over: no abort frame.
func TestR116verify4TerminalFrameEmittingEveryOrdering(t *testing.T) {
	for _, terminal := range []string{"finish", "error"} {
		for _, steps := range r116v4Seqs([]string{"cancel", "close", "destroy", "chclose"}, 3) {
			terminal, steps := terminal, steps
			name := "B/" + terminal + "/" + strings.Join(steps, ",")
			t.Run(name, func(t *testing.T) {
				g := r116v4NewRig(t)
				inEmit, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				blockOn := "*harness.FinishPart"
				if terminal == "error" {
					blockOn = "*harness.ErrorPart"
				}
				emit := func(p harness.StreamPart) {
					if fmt.Sprintf("%T", p) == blockOn {
						once.Do(func() { close(inEmit); <-release })
					}
				}
				if _, err := g.s.DoPromptTurn(g.ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: emit}); err != nil {
					t.Fatal(err)
				}
				g.frame(terminal)
				testwait.Recv(t, inEmit)
				// The channel's dispatch goroutine is blocked in Emit: a cancel is
				// the only event that can land now (the others queue behind the
				// frame and land when it is released, in the given order).
				var after []string
				for _, st := range steps {
					if st == "cancel" && len(after) == 0 {
						g.cancel()
						g.poll("abort goroutine to decide", func() bool { return !r116v4AbortGoroutineInSelect() })
						continue
					}
					after = append(after, st)
				}
				close(release)
				for _, st := range after {
					g.event(st)
				}
				// the emit is blocked inside the dispatch: wait for it through the turn
				g.settleAndCheck(name, true)
			})
		}
	}
}

var _ = errors.New

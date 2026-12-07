package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
)

func r7wait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// r7conn wraps the owner's scripted conn with write failures.
type r7conn struct {
	*r123conn
	failStartLeg  int // Send of the start on this leg fails (not received)
	failResumeLeg int // Send of the resume on this leg fails
}

func (c *r7conn) Send(data []byte) error {
	var msg struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &msg)
	if (msg.Type == "start" && c.leg == c.failStartLeg) || (msg.Type == "resume" && c.leg == c.failResumeLeg) {
		c.drop()
		return errors.New("write failed")
	}
	return c.r123conn.Send(data)
}

type r7env struct {
	sim    *r123sim
	ch     *bridge.Channel
	pc     *promptControl
	cancel context.CancelFunc
	gate   map[int]chan struct{} // connect of leg N waits on gate[N]
	conned map[int]chan struct{} // closed when connect of leg N returns
}

func r7setup(t *testing.T, sim *r123sim, failStartLeg, failResumeLeg int, gated ...int) *r7env {
	t.Helper()
	sim.accepted = map[string]bool{}
	e := &r7env{sim: sim, gate: map[int]chan struct{}{}, conned: map[int]chan struct{}{}}
	for i := 1; i <= 6; i++ {
		e.conned[i] = make(chan struct{})
	}
	for _, g := range gated {
		e.gate[g] = make(chan struct{})
	}
	var legs atomic.Int32
	connect := func(ctx context.Context) (bridge.Conn, error) {
		leg := int(legs.Add(1))
		if g, ok := e.gate[leg]; ok {
			select {
			case <-g:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		c, err := sim.connect(ctx)
		if leg <= 6 {
			defer close(e.conned[leg])
		}
		return &r7conn{r123conn: c.(*r123conn), failStartLeg: failStartLeg, failResumeLeg: failResumeLeg}, err
	}
	ch := bridge.NewChannel(bridge.ChannelOptions{
		Connect:   connect,
		Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 5 * time.Second},
		KeepAlive: -1,
	})
	t.Cleanup(ch.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := ch.Open(ctx, false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionOptions{sessionID: "s1", channel: ch, turnStartTimeout: 500 * time.Millisecond, bridgeHello: sim.hello.Load})
	e.pc = s.wireTurn(ctx, func(harness.StreamPart) {}, "")
	e.ch, e.cancel = ch, cancel
	return e
}

func r123hooksCleanup(t *testing.T) {
	t.Cleanup(func() {
		chanseam.StartRecord.Clear()
		chanseam.RetryExit.Clear()
		chanseam.RetryDone.Clear()
		chanseam.RetryBeforeSend.Clear()
		chanseam.StartRead.Clear()
	})
}

// Item 2: the record is made before the reconnect can publish the next
// connection. The sender is parked INSIDE OnWritten (send lock held) after the
// bridge dropped leg 1 and after leg 2's connect returned: the generation must
// still be 1; once released, the start is resent exactly once.
func TestR123windowRecordPrecedesPublication(t *testing.T) {
	r123hooksCleanup(t)
	sim := &r123sim{idempotent: true, onStart: func(leg int) string {
		if leg == 1 {
			return "drop"
		}
		return "accept"
	}}
	e := r7setup(t, sim, 0, 0)
	var genWhileParked atomic.Uint64
	var once sync.Once
	chanseam.StartRecord.Set(func(w chanseam.WriteInfo) {
		if w.Queued || w.Generation != 1 {
			return
		}
		once.Do(func() {
			r7wait(t, e.conned[2], "leg 2 connect")
			genWhileParked.Store(chanseam.ConnectionGeneration(e.ch))
		})
	})
	if err := e.pc.sendStart(&StartFrame{}); err != nil {
		t.Fatal(err)
	}
	r7wait(t, e.pc.Done(), "turn end")
	n, ids := sim.starts()
	if g := genWhileParked.Load(); g != 1 {
		t.Fatalf("generation while OnWritten was parked = %d, want 1", g)
	}
	if e.pc.Err() != nil || n != 2 || len(ids) != 1 || sim.acceptedTurns() != 1 {
		t.Fatalf("err=%v starts=%d ids=%d accepted=%d frames=%+v", e.pc.Err(), n, len(ids), sim.acceptedTurns(), r7frames(sim))
	}
}

// Item 2: a start queued while disconnected whose flush on leg 2 FAILS (write
// error): it stays queued (no OnWritten), leg 3 flushes it, no handler resend.
func TestR123windowQueuedStartFlushFailsThenNextLeg(t *testing.T) {
	r123hooksCleanup(t)
	for _, idem := range []bool{true, false} {
		sim := &r123sim{idempotent: idem, onStart: func(int) string { return "accept" }}
		e := r7setup(t, sim, 2, 0, 2)
		reasons := make(chan string, 8)
		chanseam.RetryExit.Set(func(r string) { reasons <- r })
		sim.mu.Lock()
		first := sim.cur
		sim.mu.Unlock()
		first.drop()
		// disconnected; leg 2's connect is gated: the start is queued
		if err := e.pc.sendStart(&StartFrame{}); err != nil {
			t.Fatal(err)
		}
		close(e.gate[2])
		r7wait(t, e.pc.Done(), "turn end")
		n, _ := sim.starts()
		close(reasons)
		var rs []string
		for r := range reasons {
			rs = append(rs, r)
		}
		t.Logf("idem=%v retry exits=%q frames=%+v", idem, rs, r7frames(sim))
		if e.pc.Err() != nil || n != 1 || sim.acceptedTurns() != 1 {
			t.Fatalf("idem=%v err=%v starts=%d accepted=%d", idem, e.pc.Err(), n, sim.acceptedTurns())
		}
		chanseam.RetryExit.Clear()
	}
}

// Item 2: a queued start flushed on leg 2 that drops right after the write
// (written to gen 2): the leg-2 handler skips (current gen), the leg-3 handler
// resends once (idempotent) / the turn fails (non-idempotent, waiting).
func TestR123windowQueuedStartFlushedThenLegDrops(t *testing.T) {
	r123hooksCleanup(t)
	for _, idem := range []bool{true, false} {
		sim := &r123sim{idempotent: idem, onStart: func(leg int) string {
			if leg == 2 {
				return "drop"
			}
			return "accept"
		}}
		e := r7setup(t, sim, 0, 0, 2)
		sim.mu.Lock()
		first := sim.cur
		sim.mu.Unlock()
		first.drop()
		if err := e.pc.sendStart(&StartFrame{}); err != nil {
			t.Fatal(err)
		}
		close(e.gate[2])
		r7wait(t, e.pc.Done(), "turn end")
		n, _ := sim.starts()
		sim.mu.Lock()
		fr := append([]r123frame(nil), sim.frames...)
		sim.mu.Unlock()
		t.Logf("idem=%v err=%v frames=%+v", idem, e.pc.Err(), fr)
		if idem && (e.pc.Err() != nil || n != 2 || sim.acceptedTurns() != 1) {
			t.Fatalf("idem: err=%v starts=%d accepted=%d", e.pc.Err(), n, sim.acceptedTurns())
		}
		if !idem && (e.pc.Err() == nil || n != 1) {
			t.Fatalf("non-idem: err=%v starts=%d", e.pc.Err(), n)
		}
	}
}

// Item 2: two reconnects before any handler runs: start lost with leg 1, leg 2's
// resume write fails (no handlers for that attempt), leg 3 reconnects: one resend.
func TestR123windowTwoReconnectsBeforeHandler(t *testing.T) {
	r123hooksCleanup(t)
	sim := &r123sim{idempotent: true, onStart: func(leg int) string {
		if leg == 1 {
			return "drop"
		}
		return "accept"
	}}
	e := r7setup(t, sim, 0, 2)
	if err := e.pc.sendStart(&StartFrame{}); err != nil {
		t.Fatal(err)
	}
	r7wait(t, e.pc.Done(), "turn end")
	n, _ := sim.starts()
	t.Logf("frames=%+v", r7frames(sim))
	if e.pc.Err() != nil || n != 2 || sim.acceptedTurns() != 1 {
		t.Fatalf("err=%v starts=%d accepted=%d", e.pc.Err(), n, sim.acceptedTurns())
	}
}

// Item 2, caller cancel: the caller cancels after sendStart read the pending
// start and before its write (the start's goroutine waits for the send lock).
// WatchAbort writes abort and settles the turn; then the start is written. The
// bridge receives abort, then start: it starts a turn the caller cancelled.
func TestR123windowStartWrittenAfterAbortOnCancel(t *testing.T) {
	r123hooksCleanup(t)
	sim := &r123sim{idempotent: true, onStart: func(int) string { return "accept" }}
	e := r7setup(t, sim, 0, 0)
	var once sync.Once
	chanseam.StartRead.Set(func() {
		once.Do(func() {
			e.cancel()
			r7wait(t, e.pc.Done(), "settle after cancel")
		})
	})
	err := e.pc.sendStart(&StartFrame{})
	sim.mu.Lock()
	frames := append([]r123frame(nil), sim.frames...)
	acc := sim.acceptedN
	sim.mu.Unlock()
	t.Logf("sendStart err=%v turn err=%v frames=%+v accepted=%d", err, e.pc.Err(), frames, acc)
	sawAbort := false
	for _, f := range frames {
		if f.Type == "abort" {
			sawAbort = true
		}
		if f.Type == "start" && sawAbort {
			t.Fatalf("ORPHAN TURN: the start was written after the abort of a cancelled turn (accepted=%d): %+v", acc, frames)
		}
	}
}

// Same window on the reconnect handler's resend path.
func TestR123windowResendWrittenAfterAbortOnCancel(t *testing.T) {
	r123hooksCleanup(t)
	sim := &r123sim{idempotent: true, onStart: func(leg int) string {
		if leg == 1 {
			return "drop"
		}
		return "accept"
	}}
	e := r7setup(t, sim, 0, 0)
	var inRetry atomic.Bool
	var once sync.Once
	chanseam.RetryBeforeSend.Set(func() { inRetry.Store(true) })
	exited := make(chan struct{})
	var exitOnce sync.Once
	// RetryDone: the handler has RETURNED, so its resend (if any) was made;
	// RetryExit fires before the handler acts and would let the test read the
	// frames too early.
	chanseam.RetryDone.Set(func(r string) {
		if r == "resent" {
			exitOnce.Do(func() { close(exited) })
		}
	})
	chanseam.StartRead.Set(func() {
		if !inRetry.Load() {
			return
		}
		once.Do(func() {
			e.cancel()
			r7wait(t, e.pc.Done(), "settle after cancel")
		})
	})
	if err := e.pc.sendStart(&StartFrame{}); err != nil {
		t.Fatal(err)
	}
	r7wait(t, e.pc.Done(), "turn end")
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconnect handler never finished")
	}
	sim.mu.Lock()
	frames := append([]r123frame(nil), sim.frames...)
	sim.mu.Unlock()
	t.Logf("frames=%+v accepted=%d", frames, sim.acceptedTurns())
	sawAbort := false
	for _, f := range frames {
		if f.Type == "abort" {
			sawAbort = true
		}
		if f.Type == "start" && sawAbort {
			t.Fatalf("ORPHAN TURN (resend path): start written after abort: %+v", frames)
		}
	}
}

// Item 3 (kills M2 "ignore Queued"): the start's sender writes it after the
// reconnect published leg 2 but leg 2 is already dead (write fails: queued)
// before the turn's handler runs. The handler must leave the queued start to
// the next flush: one start, no spurious failure of a non-idempotent bridge.
func TestR123windowQueuedAtHandlerTime(t *testing.T) {
	for _, idem := range []bool{true, false} {
		sim := &r123sim{idempotent: idem, onStart: func(int) string { return "accept" }}
		sim.accepted = map[string]bool{}
		ch := bridge.NewChannel(bridge.ChannelOptions{
			Connect:   sim.connect,
			Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 5 * time.Second},
			KeepAlive: -1,
		})
		t.Cleanup(ch.Close)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		if err := ch.Open(ctx, false); err != nil {
			t.Fatal(err)
		}
		var pc *promptControl
		sent := make(chan error, 1)
		var once sync.Once
		ch.OnReconnect(func() { // runs before the turn's handler
			once.Do(func() {
				sim.mu.Lock()
				cur := sim.cur
				sim.mu.Unlock()
				cur.drop() // leg 2 dies right after it was published
				sent <- pc.sendStart(&StartFrame{})
			})
		})
		s := newSession(sessionOptions{sessionID: "s1", channel: ch, turnStartTimeout: 500 * time.Millisecond, bridgeHello: sim.hello.Load})
		pc = s.wireTurn(ctx, func(harness.StreamPart) {}, "")
		sim.mu.Lock()
		first := sim.cur
		sim.mu.Unlock()
		first.drop()
		select {
		case err := <-sent:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no reconnect")
		}
		r7wait(t, pc.Done(), "turn end")
		n, _ := sim.starts()
		t.Logf("idem=%v err=%v frames=%+v", idem, pc.Err(), r7frames(sim))
		if pc.Err() != nil || n != 1 || sim.acceptedTurns() != 1 {
			t.Fatalf("idem=%v err=%v starts=%d accepted=%d", idem, pc.Err(), n, sim.acceptedTurns())
		}
	}
}

func r7frames(s *r123sim) []r123frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]r123frame(nil), s.frames...)
}

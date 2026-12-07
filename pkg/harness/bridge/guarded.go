package bridge

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Caller-supplied code the channel runs on goroutines of its own (a Conn's
// Receive / Send / Close / CloseWithReason / Ping / BytesRead, the Connect and
// Decode functions, listeners, close handlers, OnDebug, OnDiagnostic,
// OnBridgeError) must not end the process or a channel goroutine: a panic or
// runtime.Goexit (t.Fatal in a test callback) is a routed fault, exactly once
// (round 118; a panic in a Conn ended the process since f3963bdd7). Round 120:
// every one of these runs under pkg/internal/guard (Go for a goroutine of the
// channel, a Worker pool for the per-frame calls, CallIsolated for the rare
// ones); this file only keeps the pool and the error texts.

// faultErr is the error of a caller function whose guarded run ended in the
// fault f. what names the caller code (the site's wording: the guard's own
// text differs). Callers test f != nil first (a nil *Fault is not a nil error).
func faultErr(what string, f *guard.Fault) error {
	switch f.Kind {
	case guard.Goexit:
		return fmt.Errorf("SandboxChannel: %s ended its goroutine (runtime.Goexit)", what)
	case guard.Panic:
		return fmt.Errorf("SandboxChannel: %s panicked: %s", what, f.Text)
	}
	return fmt.Errorf("SandboxChannel: %s: stopped", what) // a Canceled fault: the Worker was stopped (the channel ended)
}

// guard runs fn, a call the channel makes per frame (the decoder, the ordered
// queue's work, every listener, Conn writes), on a guard.Worker of the
// channel's small pool: the Worker's goroutine is reused across calls (round
// 119: a goroutine, a channel and two closures per call cost 14 more
// allocations per inbound frame than a774400df). A panic comes back as an error
// and the Worker lives on; a runtime.Goexit is survived the same way (the Worker
// replaces its goroutine). A call made from inside a call takes another Worker,
// so a callback that re-enters the channel cannot wait for itself. Two calls may
// run at once on two Workers; order is per Worker, as it was per runner.
func (c *Channel) guard(what string, fn func()) error {
	s := c.runners.take()
	if s == nil { // the channel is gone: no pool (cleanup after Close runs isolated)
		return isolatedCall(what, fn)
	}
	s.what, s.fn = what, fn
	f := s.w.Do(s.call)
	s.fn = nil
	c.runners.put(s)
	if f == nil {
		return nil
	}
	if f.Kind == guard.Canceled && f.Err == guard.ErrStopped { // fn did not run: the Worker was closed under us
		return isolatedCall(what, fn)
	}
	return faultErr(what, f)
}

// isolatedCall runs fn on its own goroutine and waits for it (the pool is
// gone: the channel ended). ctx never ends, so nothing is abandoned.
func isolatedCall(what string, fn func()) error {
	if f := guard.CallIsolated(context.Background(), what, fn, nil); f != nil {
		return faultErr(what, f)
	}
	return nil
}

const maxIdleRunners = 4

// guardSlot is one pooled Worker with the per-call data it runs (stored in
// fields and run through a method value made once, so a call allocates
// nothing for the hand-off).
type guardSlot struct {
	w    *guard.Worker
	call func() // s.run, made once
	what string
	fn   func()
}

func (s *guardSlot) run() { s.fn() }

type runnerPool struct {
	mu     sync.Mutex
	idle   []*guardSlot
	closed bool
}

func (p *runnerPool) take() *guardSlot {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	if n := len(p.idle); n > 0 {
		s := p.idle[n-1]
		p.idle[n-1] = nil
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return s
	}
	p.mu.Unlock()
	s := &guardSlot{w: guard.NewWorker("Channel.guard", nil)}
	s.call = s.run
	return s
}

func (p *runnerPool) put(s *guardSlot) {
	p.mu.Lock()
	if p.closed || len(p.idle) >= maxIdleRunners {
		p.mu.Unlock()
		s.w.Close() // nothing runs on it: the call that used it has returned
		return
	}
	p.idle = append(p.idle, s)
	p.mu.Unlock()
}

// stop ends the idle Workers; Workers that come back later end at once. Close
// is taken under the lock (it never waits); the wait for a Worker that is still
// unwinding its last call happens after the lock is released (no caller code
// runs under it).
func (p *runnerPool) stop() {
	p.mu.Lock()
	p.closed = true
	idle := p.idle
	p.idle = nil
	for _, s := range idle {
		s.w.Close()
	}
	p.mu.Unlock()
	for _, s := range idle {
		_ = s.w.CloseWait(context.Background())
	}
}

// reportFault routes a fault of caller code: as an error part to OnBridgeError,
// else as a DebugCallbackPanic event to OnDebug. A fault of the reporting
// callback itself is the only one dropped (the error-callback rule).
func (c *Channel) reportFault(err error) {
	if err == nil {
		return
	}
	// Error route only, never per frame; ctx never ends, nothing to abandon.
	_ = guard.CallIsolated(context.Background(), "the error callback", func() {
		switch {
		case c.onBridgeErr != nil:
			c.onBridgeErr(&harness.ErrorPart{Error: err})
		case c.onDebug != nil:
			c.onDebug(ChannelDebugEvent{Event: DebugCallbackPanic, LastSeenEventID: c.LastSeenEventID(), Cause: err})
		}
	}, nil)
}

// onceConn is the channel's view of a caller's Conn: Close reaches the caller's
// Conn exactly ONCE per connection, however many of the sender's late close, the
// reader's drop, Suspend and Channel.Close ask for it, and concurrently (the
// Conn contract does not require Close to be idempotent or safe against a
// concurrent Close). A caller that finds the close already started returns at
// once, it does not wait for it. The optional interfaces of the caller's Conn
// (heartbeat, open state, close with reason) are asked of the Conn itself
// (underlyingConn).
type onceConn struct {
	Conn
	closing atomic.Bool
}

func (o *onceConn) Close() error {
	if !o.closing.CompareAndSwap(false, true) {
		return nil
	}
	return o.Conn.Close()
}

// underlyingConn is the caller's own Conn behind the channel's wrapper.
func underlyingConn(conn Conn) Conn {
	if o, ok := conn.(*onceConn); ok {
		return o.Conn
	}
	return conn
}

// closeConn closes a caller's Conn; a fault is reported and the close counts as
// done (its error was always dropped). conn is a *onceConn (connectOnce wraps
// every connection), so the caller's Close runs once per connection.
func (c *Channel) closeConn(conn Conn) {
	if conn == nil {
		return
	}
	// ctx never ends.
	if f := guard.CallIsolated(context.Background(), "Conn.Close", func() { _ = conn.Close() }, nil); f != nil {
		c.reportFault(faultErr("Conn.Close", f))
	}
}

// closeConnWithReason closes conn with a close code and reason (rc is its
// reasonCloser): the caller's close, once per connection like closeConn.
func (c *Channel) closeConnWithReason(conn Conn, rc reasonCloser, code int, reason string) {
	if o, ok := conn.(*onceConn); ok && !o.closing.CompareAndSwap(false, true) {
		return
	}
	// ctx never ends.
	if f := guard.CallIsolated(context.Background(), "Conn.CloseWithReason", func() { _ = rc.CloseWithReason(code, reason) }, nil); f != nil {
		c.reportFault(faultErr("Conn.CloseWithReason", f))
	}
}

// sendConn writes one frame with c.sendMu held; a fault is the send's error and
// is reported after the lock is released (flushFaults).
func (c *Channel) sendConn(conn Conn, data []byte) error {
	var err error
	if gerr := c.guard("Conn.Send", func() { err = conn.Send(data) }); gerr != nil {
		c.deferFault(gerr)
		return gerr
	}
	return err
}

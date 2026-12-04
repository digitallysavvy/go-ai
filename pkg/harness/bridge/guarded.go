package bridge

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Caller-supplied code the channel runs on goroutines of its own (a Conn's
// Receive / Send / Close / CloseWithReason / Ping / BytesRead, the Connect and
// Decode functions, listeners, close handlers, OnDebug, OnDiagnostic,
// OnBridgeError) must not end the process or a channel goroutine: a panic or
// runtime.Goexit (t.Fatal in a test callback) is a routed fault, exactly once
// (round 118; a panic in a Conn ended the process since f3963bdd7).

// faultError is the error of a caller function that panicked with r (recover's
// value) or, when r is nil, ended its goroutine (runtime.Goexit; a panic(nil)
// is a *runtime.PanicNilError, not nil).
func faultError(what string, r interface{}) error {
	if r == nil {
		return fmt.Errorf("SandboxChannel: %s ended its goroutine (runtime.Goexit)", what)
	}
	return fmt.Errorf("SandboxChannel: %s panicked: %s", what, cycleguard.PanicText(r))
}

// callGuarded runs fn on its own goroutine and waits for it: a panic or a
// Goexit comes back as an error. A goroutine of the channel that must go on
// after fn (the ordered queue, the reconnect loop, close paths) cannot survive
// a Goexit run on it, hence the extra goroutine; calls made this way are rare
// or per-event, not per-byte.
func callGuarded(what string, fn func()) error {
	ch := make(chan error, 1)
	go func() {
		finished := false
		defer func() {
			if finished {
				return
			}
			ch <- faultError(what, recover())
		}()
		fn()
		finished = true
		ch <- nil
	}()
	return <-ch
}

// guard is callGuarded for the calls a channel makes per frame (the decoder,
// the ordered queue's work, every listener, Conn writes): the function runs on a
// runner goroutine that is reused across calls (round 119: a goroutine, a
// channel and two closures per call cost 14 more allocations per inbound frame
// than a774400df). A panic comes back as an error and the runner lives on; a
// runtime.Goexit ends the runner (the error is the same as callGuarded's) and
// the next call gets another. A call made from inside a call takes another
// runner, so a callback that re-enters the channel cannot wait for itself.
func (c *Channel) guard(what string, fn func()) error {
	r := c.runners.take()
	if r == nil { // the channel is gone: no pool
		return callGuarded(what, fn)
	}
	r.req <- guardReq{what, fn}
	err := <-r.res
	c.runners.put(r)
	return err
}

const maxIdleRunners = 4

type guardReq struct {
	what string
	fn   func()
}

type guardRunner struct {
	req    chan guardReq
	res    chan error
	exited atomic.Bool // the runner's goroutine ended (Goexit)
}

type runnerPool struct {
	mu     sync.Mutex
	idle   []*guardRunner
	closed bool
}

func (p *runnerPool) take() *guardRunner {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	if n := len(p.idle); n > 0 {
		r := p.idle[n-1]
		p.idle[n-1] = nil
		p.idle = p.idle[:n-1]
		return r
	}
	r := &guardRunner{req: make(chan guardReq), res: make(chan error, 1)}
	go r.loop()
	return r
}

func (p *runnerPool) put(r *guardRunner) {
	if r.exited.Load() {
		return
	}
	p.mu.Lock()
	if p.closed || len(p.idle) >= maxIdleRunners {
		p.mu.Unlock()
		close(r.req)
		return
	}
	p.idle = append(p.idle, r)
	p.mu.Unlock()
}

// stop ends the idle runners; runners that come back later end at once.
func (p *runnerPool) stop() {
	p.mu.Lock()
	p.closed = true
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, r := range idle {
		close(r.req)
	}
}

func (r *guardRunner) loop() {
	for q := range r.req {
		r.one(q)
	}
}

func (r *guardRunner) one(q guardReq) {
	finished := false
	defer func() {
		if finished {
			r.res <- nil
			return
		}
		p := recover()
		if p == nil { // runtime.Goexit: this goroutine is ending
			r.exited.Store(true)
		}
		r.res <- faultError(q.what, p)
	}()
	q.fn()
	finished = true
}

// reportFault routes a fault of caller code: as an error part to OnBridgeError,
// else as a DebugCallbackPanic event to OnDebug. A fault of the reporting
// callback itself is the only one dropped (the error-callback rule).
func (c *Channel) reportFault(err error) {
	if err == nil {
		return
	}
	_ = callGuarded("the error callback", func() {
		switch {
		case c.onBridgeErr != nil:
			c.onBridgeErr(&harness.ErrorPart{Error: err})
		case c.onDebug != nil:
			c.onDebug(ChannelDebugEvent{Event: DebugCallbackPanic, LastSeenEventID: c.LastSeenEventID(), Cause: err})
		}
	})
}

// closeConn closes a caller's Conn; a fault is reported and the close counts as
// done (Close is idempotent and its error was always dropped).
func (c *Channel) closeConn(conn Conn) {
	if conn == nil {
		return
	}
	c.reportFault(c.guard("Conn.Close", func() { _ = conn.Close() }))
}

func (c *Channel) closeConnWithReason(rc reasonCloser, code int, reason string) {
	c.reportFault(c.guard("Conn.CloseWithReason", func() { _ = rc.CloseWithReason(code, reason) }))
}

// sendConn writes one frame; a fault is the send's error (and is reported).
func (c *Channel) sendConn(conn Conn, data []byte) error {
	var err error
	if gerr := c.guard("Conn.Send", func() { err = conn.Send(data) }); gerr != nil {
		c.reportFault(gerr)
		return gerr
	}
	return err
}

// ForwardEmit hands one part to the caller's Emit on behalf of an adapter's
// turn. A panic or runtime.Goexit of Emit must not stop the turn or end the
// process: it is reported through the channel's error route (OnBridgeError,
// else the OnDebug event of a callback fault) and the turn goes on (round 118:
// five adapters dropped it silently).
func (c *Channel) ForwardEmit(emit harness.EmitFunc, part harness.StreamPart) {
	if emit == nil {
		return
	}
	c.reportFault(callGuarded("the Emit callback", func() { emit(part) }))
}

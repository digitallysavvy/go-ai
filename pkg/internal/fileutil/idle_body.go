package fileutil

import (
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// DefaultBodyIdleTimeout is Node's fetch (undici) bodyTimeout: a response
// body read fails once no byte has arrived for 300 s.
const DefaultBodyIdleTimeout = 300 * time.Second

// BodyIdleTimeoutError is the read error of a response body that received no
// byte for Idle while the caller was reading it (undici BodyTimeoutError,
// code UND_ERR_BODY_TIMEOUT). It is a net.Error whose Timeout is true. It
// does not match context.Canceled or context.DeadlineExceeded: it is never
// the caller's cancel or deadline. Like TS, the SDK treats it as a network
// failure, retryable where a reset connection is.
type BodyIdleTimeoutError struct {
	Idle time.Duration
}

func (e *BodyIdleTimeoutError) Error() string {
	return "Body Timeout Error: no response body data received for " + e.Idle.String()
}

// Timeout reports true (net.Error).
func (e *BodyIdleTimeoutError) Timeout() bool { return true }

// Is reports whether target is providererrors.ErrBodyIdleTimeout, the
// exported way to recognise this error (errors.Is).
func (e *BodyIdleTimeoutError) Is(target error) bool {
	return target == providererrors.ErrBodyIdleTimeout
}

// Temporary reports true (net.Error): a new request may succeed.
func (e *BodyIdleTimeoutError) Temporary() bool { return true }

// IdleBodyTransport bounds the idle time of every response body Base
// returns: a Read that receives no byte for Idle fails with
// *BodyIdleTimeoutError and the body is closed. Each byte restarts the bound,
// so a long, active stream is not cut off. Like undici, the bound runs only
// while a Read is waiting: a body the caller is not reading is not timed out.
// No goroutine runs per response; one timer per body is created on its first
// Read and stopped at EOF, at a read error and on Close. Idle <= 0 disables
// the bound. Use it only around the SDK's own transports; a caller's client
// or transport is never wrapped.
type IdleBodyTransport struct {
	Base  http.RoundTripper
	Idle  time.Duration
	clock idleClock // nil: the real clock
}

// NewIdleBodyTransport wraps base with an idle body bound of idle.
func NewIdleBodyTransport(base http.RoundTripper, idle time.Duration) *IdleBodyTransport {
	return &IdleBodyTransport{Base: base, Idle: idle}
}

// RoundTrip sends req through Base and wraps the response body.
func (t *IdleBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.Base.RoundTrip(req)
	if err != nil || resp == nil || t.Idle <= 0 || resp.Body == nil || resp.Body == http.NoBody ||
		resp.StatusCode == http.StatusSwitchingProtocols {
		// A 101 body is the upgraded connection (an io.ReadWriteCloser); it is
		// not a response body and keeps its type.
		return resp, err
	}
	clock := t.clock
	if clock == nil {
		clock = realIdleClock{}
	}
	resp.Body = &idleBody{rc: resp.Body, idle: t.Idle, clock: clock}
	return resp, nil
}

// CloseIdleConnections forwards to Base (http.Client.CloseIdleConnections).
func (t *IdleBodyTransport) CloseIdleConnections() {
	if c, ok := t.Base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// idleClock is the time source of the bound: a monotonic reading in
// nanoseconds (never 0) and a one-shot timer.
type idleClock interface {
	now() int64
	afterFunc(d time.Duration, f func()) idleTimer
}

type idleTimer interface {
	Reset(d time.Duration) bool
	Stop() bool
}

var idleClockBase = time.Now()

type realIdleClock struct{}

func (realIdleClock) now() int64 { return int64(time.Since(idleClockBase)) + 1 }

func (realIdleClock) afterFunc(d time.Duration, f func()) idleTimer { return time.AfterFunc(d, f) }

// idleBody is a response body with an idle read bound. The Read path costs a
// clock reading and three atomic operations; the timer is checked lazily:
// when it fires it compares the start of the Read in progress with the
// clock and either fails the body, re-arms for the remaining time, or (no
// Read in progress) disarms until the next Read.
type idleBody struct {
	rc    io.ReadCloser
	idle  time.Duration
	clock idleClock

	waiting atomic.Int64 // clock reading at the start of the Read in progress; 0: none
	armed   atomic.Bool  // a timer is scheduled (or its callback is running)
	fired   atomic.Bool  // the bound expired; rc was closed
	done    atomic.Bool  // EOF, a read error, Close or the bound: no more timer

	mu        sync.Mutex // guards timer
	timer     idleTimer
	closeOnce sync.Once
	closeErr  error
}

func (b *idleBody) Read(p []byte) (int, error) {
	if b.fired.Load() {
		return 0, &BodyIdleTimeoutError{Idle: b.idle}
	}
	b.waiting.Store(b.clock.now())
	if !b.armed.Load() && b.armed.CompareAndSwap(false, true) {
		b.arm(b.idle)
	}
	n, err := b.rc.Read(p)
	b.waiting.Store(0)
	if b.fired.Load() {
		return n, &BodyIdleTimeoutError{Idle: b.idle}
	}
	if err != nil {
		b.stop()
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.stop()
	b.closeRC()
	return b.closeErr
}

func (b *idleBody) closeRC() {
	b.closeOnce.Do(func() { b.closeErr = b.rc.Close() })
}

// arm schedules the check after d, unless the body is done.
func (b *idleBody) arm(d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done.Load() {
		return
	}
	if b.timer == nil {
		b.timer = b.clock.afterFunc(d, b.check)
		return
	}
	b.timer.Reset(d)
}

// stop ends the bound: the timer is stopped and never armed again.
func (b *idleBody) stop() {
	if b.done.Swap(true) {
		return
	}
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
}

// check is the timer callback.
func (b *idleBody) check() {
	if b.done.Load() {
		return
	}
	start := b.waiting.Load()
	if start == 0 {
		// The caller is not reading. Disarm; the next Read arms again. A Read
		// that started meanwhile saw armed still true, so re-check.
		b.armed.Store(false)
		start = b.waiting.Load()
		if start == 0 || !b.armed.CompareAndSwap(false, true) {
			return
		}
	}
	elapsed := time.Duration(b.clock.now() - start)
	if elapsed < b.idle {
		b.arm(b.idle - elapsed)
		return
	}
	b.fired.Store(true)
	b.done.Store(true)
	// Closing the body ends the Read that is waiting on the connection.
	b.closeRC()
}

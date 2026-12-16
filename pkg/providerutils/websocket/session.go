package websocket

import (
	"context"
	"io"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"golang.org/x/net/websocket"
)

// Session is the shared state and plumbing every WebSocket-backed provider
// stream (streaming transcription, streaming speech translation) needs,
// parameterized over its stream part type T (provider.TranscriptionStreamPart
// or provider.SpeechTranslationStreamPart). Before this type existed, every
// provider's stream (openai, google, googlevertex, xai, cartesia,
// elevenlabs, gateway) hand-rolled an identical copy of this plumbing —
// the channel of emitted parts, the terminal error, and the connection
// Close() tears down — around its own protocol-specific run()/pumpAudio().
//
// A provider stream type embeds *Session[T] anonymously so Next/Err/Close
// are promoted for free (satisfying provider.TranscriptionStream /
// provider.SpeechTranslationStream, both of which are just
// Next()/Err()/Close()), and drives its own run() goroutine using the
// exported Emit/SetErr/SetConn/CloseParts/CancelContext/Context methods
// below. The protocol-specific parts — message framing, finish logic, finish
// grace timers, clean-close rules, and header/URL construction — stay in
// each provider package; only the plumbing that was byte-for-byte identical
// moved here.
type Session[T any] struct {
	ctx    context.Context
	cancel context.CancelFunc
	parts  chan T

	mu  sync.Mutex
	err error

	closeOnce sync.Once
	closed    bool // Close was called (guarded by mu)
	connMu    sync.Mutex
	conn      *websocket.Conn

	// the first goroutine started with Go is the run goroutine: the guard's
	// done closes the parts channel, after the run's fault is recorded
	// (guarded by mu)
	runnerStarted bool
	runnerDone    bool
	partsOnce     sync.Once
	cleanups      []func(cause error) // AtEnd, run by the run goroutine's done (guarded by mu)
	cleanupsDone  bool                // the cleanups ran: a later AtEnd runs its fn at once (guarded by mu)
	endCause      error               // the cause the cleanups ran with (guarded by mu)

	// abandon is closed by the consumer's own Close (round 119). A Next blocked because the run goroutine
	// has not finished (a caller source Cancel that never returns) is
	// released by it, never with a clean EOF.
	abandon     chan struct{}
	abandonOnce sync.Once
}

func (s *Session[T]) abandonNow() { s.abandonOnce.Do(func() { close(s.abandon) }) }

// NewSession creates a Session whose context is derived from parentCtx.
// Callers start their run goroutine with Go (the first Go of a session is the
// run goroutine): the guard closes the parts channel and cancels the context
// when it ends, after a fault of it is recorded. A stream that does not start
// its run with Go calls CloseParts itself.
func NewSession[T any](parentCtx context.Context) *Session[T] {
	ctx, cancel := context.WithCancel(parentCtx)
	s := &Session[T]{ctx: ctx, cancel: cancel, parts: make(chan T), abandon: make(chan struct{})}
	return s
}

// Context returns the session's context, cancelled by Close or CancelContext.
func (s *Session[T]) Context() context.Context { return s.ctx }

// Next implements provider.TranscriptionStream / provider.SpeechTranslationStream.
func (s *Session[T]) Next() (*T, error) {
	// After the consumer's own Close, Next never returns an element: an emitter
	// still blocked in Emit has both its send and ctx.Done ready once a reader
	// arrives, and select picks one at random, so without this check a part
	// could be delivered after Close (the stream contract says an error).
	s.mu.Lock()
	closed, err := s.closed, s.err
	s.mu.Unlock()
	if closed {
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	var part T
	var ok bool
	select {
	case part, ok = <-s.parts:
	case <-s.abandon:
		select {
		case part, ok = <-s.parts: // the run finished meanwhile: its outcome stands
			if ok {
				return nil, s.abandonErr()
			}
		default:
			return nil, s.abandonErr()
		}
	}
	if !ok {
		s.mu.Lock()
		err := s.err
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	return &part, nil
}

// abandonErr is the result of a Next released by the consumer's own Close
// while the run had not finished: the stream's recorded error, else io.EOF
// (the stream contract: a pending Next returns io.EOF after Close and Err is
// nil). A cancelled caller context alone does not release it: the run
// goroutine ends on it and the order "the source was cancelled, then Next
// returns the error" is kept.
func (s *Session[T]) abandonErr() error {
	s.mu.Lock()
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return io.EOF
}

// Err implements provider.TranscriptionStream / provider.SpeechTranslationStream.
func (s *Session[T]) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close implements provider.TranscriptionStream / provider.SpeechTranslationStream.
func (s *Session[T]) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.abandonNow()
		s.cancel()
		s.connMu.Lock()
		if s.conn != nil {
			_ = CloseConn(s.conn)
		}
		s.connMu.Unlock()
	})
	return nil
}

// SetErr records err as the stream's terminal error, keeping the first one
// set (later calls are no-ops), mirroring every provider's former setErr.
func (s *Session[T]) SetErr(err error) {
	// err is often the caller's own: the error of its audio source, or the
	// cause of its context. Its text and its Is / Unwrap methods are read here,
	// before the lock is taken (a panic with the lock held would leave it held:
	// the guard's done records the fault through SetErr again). A fault of them
	// is the stream's error instead.
	if err == nil {
		return // nothing to record (s.err stays as it is)
	}
	// ctx Background: the session has no ctx at that point; keep-earlier-value:
	// a fault of the read is the stream's error.
	canceled, f := guard.Inspect(context.Background(), "stream error", err, func(e error) bool {
		_ = e.Error()
		return errwalk.Is(e, context.Canceled)
	})
	if f != nil {
		err = f
	}
	s.mu.Lock()
	// The consumer's own Close cancels the session context: that cancel is
	// not a failure of the stream (stream contract: Err is nil after a clean
	// consumer Close). A caller's ctx cancel before Close stays an error.
	if s.err == nil && (!s.closed || !canceled) {
		s.err = err
	}
	s.mu.Unlock()
}

// Emit sends part on the session's output channel, returning false when the
// session's context is done (so a blocked send unblocks instead of leaking
// when Close cancels ctx).
func (s *Session[T]) Emit(part T) bool {
	select {
	case s.parts <- part:
		return true
	case <-s.ctx.Done():
		// TS connectToWebSocket: an abort fails the stream with
		// abortSignal.reason (controller.error), even while a part is still
		// waiting for the consumer; a part pending when the caller closed
		// the stream is simply dropped.
		s.mu.Lock()
		if !s.closed && s.err == nil {
			s.err = context.Cause(s.ctx)
		}
		s.mu.Unlock()
		return false
	}
}

// CloseParts closes the output channel so a consumer draining Next() observes
// EOF/the terminal error.
//
// While the run goroutine (the first one started with Go) has not finished
// the call does nothing: the guard's done closes the parts once the run has
// ended and its fault, if any, is recorded (a close before that would show the
// consumer a clean io.EOF for a run that faulted; round 119). A run started
// with Go does not call it.
func (s *Session[T]) CloseParts() {
	s.mu.Lock()
	pending := s.runnerStarted && !s.runnerDone
	s.mu.Unlock()
	if pending {
		return
	}
	s.partsOnce.Do(func() { close(s.parts) })
}

// runnerFinished is the run goroutine's done step, after its fault (if any) is
// recorded: the parts close now.
func (s *Session[T]) runnerFinished() {
	s.mu.Lock()
	s.runnerDone = true
	s.mu.Unlock()
	s.partsOnce.Do(func() { close(s.parts) })
}

// CancelContext cancels the session's context directly, releasing its
// resources as soon as run() returns for any reason instead of only on an
// explicit Close() call, which a consumer that only drains Next() to io.EOF
// may never make. Safe to call again later (e.g. from a subsequent Close()):
// cancelling twice is a no-op.
func (s *Session[T]) CancelContext() { s.cancel() }

// SetConn records the active WebSocket connection so Close can close it.
//
// When the session was already closed (Close ran before the dial finished and
// found no connection to tear down), conn is closed immediately instead of
// being leaked with a read loop that nothing can interrupt.
func (s *Session[T]) SetConn(conn *websocket.Conn) {
	s.connMu.Lock()
	s.conn = conn
	closed := s.ctx.Err() != nil
	s.connMu.Unlock()
	if closed && conn != nil {
		_ = CloseConn(conn)
	}
}

// Go starts fn on a goroutine of the session. A fault in it that no recover
// of the stream's own sees (a panic of the caller's audio or text source or of
// anything else on the goroutine, and a runtime.Goexit, which ends the
// goroutine without a word) is the stream's error: SetErr, and the session's
// context is cancelled, so the run loop and the consumer do not wait for what
// the dead goroutine would have delivered (round 118). The fault is reported
// once and the goroutine is gone either way.
//
// When the run goroutine ends the guard's done, in this order: reads the cause
// of the session's context (as it was when the run ended), records the fault,
// cancels the context, runs the AtEnd cleanups (last registered first) and
// closes the parts. The body
// publishes nothing in its defers.
func (s *Session[T]) Go(what string, fn func()) {
	s.mu.Lock()
	runner := !s.runnerStarted
	s.runnerStarted = true
	s.mu.Unlock()
	// the body is a literal that calls fn: the provider's run is checked where
	// it is written (it must not publish the stream's end in a defer: the done
	// below does, after a fault is recorded)
	guard.Go(what, func() { fn() }, func(f *guard.Fault) {
		// the cause the context had when the run ended, before this done cancels it
		cause := context.Cause(s.ctx)
		if f != nil {
			s.SetErr(f)
			s.cancel()
		}
		if runner {
			s.cancel()
			s.runCleanups(cause)
			s.runnerFinished()
		}
	})
}

// AtEnd registers fn to run when the run goroutine (the first goroutine started
// with Go) ends, from the guard's done: after the fault of the run, if any, is
// recorded and the session's context is cancelled, before the parts close. It
// is for caller code the run must call on every way out (a source's Cancel): a
// deferred call of it in the run would unwind before the guard has seen the
// fault. cause is context.Cause of the session's context as it was when the run
// ended (nil while the context was alive). Each fn runs isolated, in the
// reverse order of registration like defers, so a panic or runtime.Goexit in it
// neither ends the goroutine nor skips the close of the parts; a fault of it is
// the stream's error unless one is recorded. Call it from the run, before the
// first thing that can end it.
func (s *Session[T]) AtEnd(fn func(cause error)) {
	s.mu.Lock()
	if s.cleanupsDone {
		// registered after the end (or by a cleanup): run it now, isolated
		cause := s.endCause
		s.mu.Unlock()
		s.runCleanupList([]func(error){fn}, cause)
		return
	}
	s.cleanups = append(s.cleanups, fn)
	s.mu.Unlock()
}

// runCleanups runs the AtEnd cleanups once, last registered first. A cleanup
// registered by a cleanup runs before the parts close, too.
func (s *Session[T]) runCleanups(cause error) {
	for {
		s.mu.Lock()
		list := s.cleanups
		s.cleanups = nil
		if len(list) == 0 {
			s.cleanupsDone, s.endCause = true, cause
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.runCleanupList(list, cause)
	}
}

// runCleanupList runs list last first, each isolated; a fault is the stream's
// error unless one is recorded.
func (s *Session[T]) runCleanupList(list []func(cause error), cause error) {
	for i := len(list) - 1; i >= 0; i-- {
		fn := list[i]
		if f := guard.CallIsolated(context.Background(), "stream cleanup", func() { fn(cause) }, nil); f != nil {
			s.SetErr(f)
		}
	}
}

// ReportError delivers err on errCh, falling back to ctx.Done() so a send
// that no longer has a reader (the receiving run() loop already returned via
// a different path) cannot block the sender forever. Every WS stream's
// pumpAudio uses this to report a failed audio read or socket write,
// mirroring TS's `void sendAudio(socket).catch(finishWithError)`.
func ReportError(ctx context.Context, errCh chan<- error, err error) {
	select {
	case errCh <- err:
	case <-ctx.Done():
	}
}

// PumpAudio drives the send-loop common to every WS stream's sendAudio: read
// chunks from audio until EOF, forwarding each to onChunk; at EOF call onEnd
// once (if non-nil). Any error from audio.Next, onChunk, or onEnd — other
// than one caused by ctx's own cancellation — is reported on errCh via
// ReportError, mirroring TS's `void sendAudio(socket).catch(finishWithError)`
// (a rejected `audioReader.read()` fails the stream exactly like a failed
// `socket.send`). onChunk/onEnd should return a nil error for a condition
// that should merely skip a chunk (e.g. a JSON marshal failure) rather than
// end the pump, mirroring the providers whose sendAudio does `continue`
// rather than fail when a single chunk can't be encoded.
//
// Only providers whose sendAudio fits this exact shape (encode-and-send per
// chunk, one send at EOF) use it; providers with materially different pump
// semantics (turn-detection branching, binary frame splitting, a
// previous_text-on-first-chunk special case) keep their own pumpAudio.
func PumpAudio(ctx context.Context, audio provider.AudioStream, onChunk func([]byte) error, onEnd func() error, errCh chan<- error) {
	for {
		chunk, err := audio.Next(ctx)
		if err != nil {
			if err == io.EOF {
				if onEnd != nil {
					if sendErr := onEnd(); sendErr != nil && ctx.Err() == nil {
						ReportError(ctx, errCh, sendErr)
					}
				}
			} else if ctx.Err() == nil {
				ReportError(ctx, errCh, err)
			}
			return
		}
		if err := onChunk(chunk); err != nil {
			if ctx.Err() == nil {
				ReportError(ctx, errCh, err)
			}
			return
		}
	}
}

// PumpAudioAfterReady is PumpAudio gated on a readiness signal: it blocks
// until ready is closed, or returns immediately (without pumping or
// reporting an error) if ctx is done first. It mirrors the Live API
// streams' sendAudio, which waits for the server's setupComplete
// acknowledgement before sending realtime input.
func PumpAudioAfterReady(ctx context.Context, ready <-chan struct{}, audio provider.AudioStream, onChunk func([]byte) error, onEnd func() error, errCh chan<- error) {
	select {
	case <-ready:
	case <-ctx.Done():
		return
	}
	PumpAudio(ctx, audio, onChunk, onEnd, errCh)
}

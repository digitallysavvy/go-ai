// Package chanseam is the plumbing between pkg/harness/bridge and the harness
// adapters that need more of a Channel than its public API gives (and the tests
// that need a hook in it). It is internal: nothing outside pkg/harness can import
// it, so none of this is API users can reach.
//
// The bridge registers the functions in init; an adapter calls them with its
// *bridge.Channel (an any here, to keep this package free of the import cycle).
package chanseam

import "sync/atomic"

// WriteInfo says where one frame went (see SendWithWriteInfo).
type WriteInfo struct {
	// Generation numbers the connection the frame was written to: it grows by
	// one with every connection the channel publishes (Open, each reconnect).
	// Zero when Queued.
	Generation uint64
	// Queued is true when the frame is waiting for the next flush.
	Queued bool
}

// SendWithWriteInfo sends cmd (a bridge.InboundCommand) on ch (a *bridge.Channel)
// like Channel.Send and tells onWritten, synchronously while the channel's send
// lock is held, where the frame went: written to a connection (its generation),
// queued for a flush, and again when a queued frame is flushed. onWritten must be
// short, must not block and must not call the channel. Set by package bridge.
var SendWithWriteInfo func(ch any, cmd any, onWritten func(WriteInfo)) error

// ConnectionGeneration is the number of connections ch (a *bridge.Channel) has
// published: the generation SendWithWriteInfo reports. Set by package bridge.
var ConnectionGeneration func(ch any) uint64

// Hook is a test seam: nil (unset) in production, set and cleared by tests, read
// by goroutines of the SDK, so it is atomic.
type Hook[F any] struct{ p atomic.Pointer[F] }

// Set installs f.
func (h *Hook[F]) Set(f F) { h.p.Store(&f) }

// Clear removes the hook.
func (h *Hook[F]) Clear() { h.p.Store(nil) }

// Get returns the hook, or the zero F (nil for a func) when unset.
func (h *Hook[F]) Get() F {
	var zero F
	if f := h.p.Load(); f != nil {
		return *f
	}
	return zero
}

var (
	// AfterWrite is called by Channel.SendWithOptions after a frame was written
	// and the send lock released, before OnSent.
	AfterWrite Hook[func()]
	// StartRead is called by the claude-code sendPendingStart after it read the
	// pending start and before the start is written (under the start gate).
	StartRead Hook[func()]
	// StartRecord is called by the start's write record, under the channel's send
	// lock, before it stores the result.
	StartRecord Hook[func(WriteInfo)]
	// RetryExit is called when the reconnect handler has decided, before it acts
	// (resend, fail the turn, or nothing), with how it decided.
	RetryExit Hook[func(reason string)]
	// StartPending is called by the codex and deepagents sessions with the start
	// built, right before it is handed to the start gate.
	StartPending Hook[func()]
	// BeforeStartWrite is called by the codex and deepagents sessions inside the
	// start gate, after the "still wanted" check and right before the start is
	// written.
	BeforeStartWrite Hook[func()]
	// RetryDone is called when the reconnect handler has acted and returns, with
	// the reason RetryExit got (empty if it never decided).
	RetryDone Hook[func(reason string)]
	// RetryBeforeSend is called by the reconnect handler right before it resends.
	RetryBeforeSend Hook[func()]
)

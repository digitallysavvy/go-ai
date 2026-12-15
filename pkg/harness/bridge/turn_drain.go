package bridge

import (
	"context"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TurnDrain is the turn boundary for a session whose frames carry no turn id
// (codex, deepagents). A turn the caller cancelled is released at once, but the
// bridge still owes that turn's terminal frame (finish or error): every frame
// of the turn precedes it on the wire. If the next turn started before it was
// read, the terminal would be taken for the new turn's own and end it empty.
// The cancelled turn therefore Owes a terminal, and the next prompt Waits until
// it was read (or the bridge went away, or the grace ran out) before it starts.
// It is the same rule acp's `waitForAbortedTurn` follows; a turn with a start
// id (claude-code) does not need it.
//
// The zero value is ready. Safe for concurrent use.
type TurnDrain struct {
	mu   sync.Mutex
	ch   chan struct{} // non-nil while a terminal is owed
	stop func()        // removes the listeners of the owed terminal
}

// Owe records that the bridge still owes the terminal frame of a turn that was
// just cancelled. Call it before the turn's own listeners are removed, so the
// terminal cannot fall between the two. A second Owe while one is pending is
// ignored (the first terminal settles the older turn, and the wait covers it);
// it reports whether this call recorded the debt.
func (d *TurnDrain) Owe(channel *Channel) bool {
	d.mu.Lock()
	if d.ch != nil {
		d.mu.Unlock()
		return false
	}
	owed := make(chan struct{})
	d.ch = owed
	d.mu.Unlock()

	// Registering replays a terminal the channel buffered: clear may therefore
	// run before the unsubscribes are known.
	settle := func() { d.clearIf(owed) }
	unsubs := []func(){
		channel.On(harness.PartTypeFinish, func(Event) { settle() }),
		channel.On(harness.PartTypeError, func(Event) { settle() }),
		channel.OnClose(func(int, string) { settle() }),
	}
	stop := func() {
		for _, u := range unsubs {
			u()
		}
	}
	d.mu.Lock()
	if d.ch == owed {
		d.stop = stop
		d.mu.Unlock()
		return true
	}
	d.mu.Unlock()
	stop()
	return true
}

// Cancel forgets an owed terminal that turned out not to be owed (the turn was
// settled by its own terminal after all).
func (d *TurnDrain) Cancel() {
	d.mu.Lock()
	owed := d.ch
	d.mu.Unlock()
	if owed != nil {
		d.clearIf(owed)
	}
}

// Pending reports whether a terminal is still owed.
func (d *TurnDrain) Pending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ch != nil
}

func (d *TurnDrain) clearIf(owed chan struct{}) {
	d.mu.Lock()
	if d.ch != owed {
		d.mu.Unlock()
		return
	}
	stop := d.stop
	d.ch, d.stop = nil, nil
	d.mu.Unlock()
	close(owed)
	if stop != nil {
		stop()
	}
}

// Wait blocks until no terminal is owed, the channel is done, grace passed (the
// owed terminal is then given up: a bridge that is alive but never answers an
// abort must not wedge the session), or ctx ends (its cause is returned).
func (d *TurnDrain) Wait(ctx context.Context, channel *Channel, grace time.Duration) error {
	d.mu.Lock()
	owed := d.ch
	d.mu.Unlock()
	if owed == nil {
		return nil
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-owed:
	case <-channel.Done():
	case <-timer.C:
		d.clearIf(owed)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	return nil
}

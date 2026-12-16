package bridge

import (
	"context"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// DefaultTurnDrainGrace is how long a prompt waits for an owed terminal frame
// before giving the debt up (TS waits without a bound; a bridge that is alive
// but never answers the abort would wedge the session). Sessions keep it in a
// variable so their tests can shorten it.
const DefaultTurnDrainGrace = 10 * time.Second

// TurnDrain is the turn boundary for a session whose frames carry no turn id
// (codex, deepagents). A turn the caller cancelled is released at once, but the
// bridge still owes that turn's terminal frame (finish or error): every frame
// of the turn precedes it on the wire. If the next turn started before it was
// read, the terminal would be taken for the new turn's own and end it empty.
// The cancelled turn therefore Owes a terminal, and the next prompt Waits until
// it was read (or the bridge went away, or the grace ran out) before it starts.
// acp uses it too (its in-flight flag stays the source of truth and cancels the
// debt when it clears); a turn with a start id (claude-code) does not need it.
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
	_, owed := d.OweTurn(channel)
	return owed
}

// OweTurn is Owe that also returns pay, which settles exactly the debt this
// call recorded (nothing when it was already settled or given up, or when this
// call recorded none). The cancelled turn's own terminal listeners call it: the
// channel pins a frame's listeners when it reads the frame, so a terminal read
// while the turn was live is delivered to the turn's listeners even after the
// abort settled the turn, and never to the listeners Owe registers.
func (d *TurnDrain) OweTurn(channel *Channel) (pay func(), recorded bool) {
	d.mu.Lock()
	if d.ch != nil {
		d.mu.Unlock()
		return func() {}, false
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
		return settle, true
	}
	d.mu.Unlock()
	stop()
	return settle, true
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

// clearIf settles the debt owed, if it is still the pending one, and reports
// whether this call did.
func (d *TurnDrain) clearIf(owed chan struct{}) bool {
	d.mu.Lock()
	if d.ch != owed {
		d.mu.Unlock()
		return false
	}
	stop := d.stop
	d.ch, d.stop = nil, nil
	d.mu.Unlock()
	close(owed)
	if stop != nil {
		stop()
	}
	return true
}

// DrainOutcome says how a wait for an owed terminal ended.
type DrainOutcome int

const (
	// DrainSettled: nothing is owed (or the terminal was read) and the
	// channel is open.
	DrainSettled DrainOutcome = iota
	// DrainChannelDone: the channel is closed when the wait ends, whether it
	// closed while the terminal was owed or before the wait began (its close
	// settles the debt): no next turn can start on it.
	DrainChannelDone
	// DrainGraceExpired: the grace ran out and this wait gave the debt up.
	DrainGraceExpired
)

// Wait blocks until no terminal is owed, the channel is done, grace passed (the
// owed terminal is then given up: a bridge that is alive but never answers an
// abort must not wedge the session), or ctx ends (its cause is returned).
func (d *TurnDrain) Wait(ctx context.Context, channel *Channel, grace time.Duration) error {
	_, err := d.WaitFor(ctx, channel, grace)
	return err
}

// WaitFor is Wait that also says how the wait ended. DrainGraceExpired is
// reported only to the wait whose timer gave the debt up (a terminal that was
// read at the same moment settles it first). Otherwise the outcome is decided
// by the channel's state when the wait ends, never by which ready case the
// select happened to pick: the channel closes Done before its OnClose handlers
// settle the debt, so a wait that starts after the close may find both ready,
// or find nothing owed at all.
func (d *TurnDrain) WaitFor(ctx context.Context, channel *Channel, grace time.Duration) (DrainOutcome, error) {
	d.mu.Lock()
	owed := d.ch
	d.mu.Unlock()
	if owed != nil {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-owed:
		case <-channel.Done():
		case <-timer.C:
			if d.clearIf(owed) {
				return DrainGraceExpired, nil
			}
		case <-ctx.Done():
			return DrainSettled, context.Cause(ctx)
		}
	}
	select {
	case <-channel.Done():
		return DrainChannelDone, nil
	default:
		return DrainSettled, nil
	}
}

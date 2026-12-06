// Package startgate makes "is this turn still wanted?" and "write its start" one
// step with respect to the turn's abort. A caller cancel runs the abort in its
// own goroutine; without the gate a start that was checked before the cancel can
// be written after the abort (the bridge then runs a turn the caller cancelled).
// TS does both in one synchronous step, so it cannot happen there.
//
// Lock order: Gate.mu, then the channel's send lock, then the turn's own lock.
// Nothing that holds the turn's lock may take the gate.
package startgate

import "sync"

// Gate is one turn's start/abort exclusion. The zero value is ready.
type Gate struct {
	mu      sync.Mutex
	aborted bool
}

// Start runs send (which writes the start frame) unless the turn was aborted
// (its Abort ran). It reports whether send ran. After Abort returned, no start
// is ever written through the gate; a start whose send began first completes
// before Abort's write.
func (g *Gate) Start(send func() error) (ran bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.aborted {
		return false, nil
	}
	return true, send()
}

// Abort marks the turn aborted and runs send (which writes the abort frame),
// both under the gate: a Start that already began finishes first, a later Start
// does not run.
func (g *Gate) Abort(send func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.aborted = true
	send()
}

package opencode

import (
	"context"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
)

// One turn is one state machine. Its state is a single value, guarded by the
// session mutex; every event goes through (*turn).fire, which looks the pair
// (state, event) up in `table`, moves to the next state under the lock, and then
// runs the table's actions in order with the lock released. Nothing else
// writes the state, clears the session's active flag, closes the turn's drain,
// settles the control or decides to send an abort frame. A new state or event
// without an entry for every pair fails TestR116opencodefsmTableIsTotal.
//
// A turn has two things that end separately: the bridge's turn (the turn is
// "finished": listeners removed, drain closed, activeTurn cleared) and the
// caller's wait (the control is "settled": Done closes). Finishing comes first
// ("release the state, then wake the waiters"), so a caller woken by Done may
// compact or prompt at once. A compaction is refused while a turn is unfinished.
//
//	state       finished  settled  meaning
//	wired       no        no       start frame not yet written (a Do* start path is running)
//	live        no        no       start written (or a continue attached): the bridge's turn runs
//	cancelWired no        no       ctx cancelled before the start result is known; the abort decision waits for it
//	aborted     no        yes      cancelled and the caller released; waiting for the bridge's finish / exit (TS #21683)
//	term        yes       no       a terminal frame (finish or error) was received; its part is being emitted
//	done        yes       yes
//
// aborted is the only state in which the caller has returned and the turn is
// unfinished: the drain exists so that the aborted turn's late events never
// reach the next turn. Its exits are the bridge's finish frame and the bridge's
// exit, both in the table.

type tstate uint8

const (
	tsWired tstate = iota + 1
	tsLive
	tsCancelWired
	tsAborted
	tsTerm // from here on the turn is finished
	tsDone
	tsCount
)

type tevent uint8

const (
	evStartOK     tevent = iota // the start frame is written (or a continue attaches)
	evStartFail                 // the start path failed or panicked
	evCancel                    // the turn's context is done
	evPart                      // a non-terminal stream frame
	evFinishFrame               // the bridge's finish frame arrived
	evErrorFrame                // the bridge's error frame arrived (well formed or not)
	evEmitted                   // the terminal frame's part was handed to the caller's Emit (err: the turn's outcome)
	evExit                      // the bridge channel closed (err nil: it suspended)
	evCount
)

type act uint8

const (
	aAbort        act = iota + 1 // send the abort frame
	aFinish                      // remove the listeners, close the drain (activeTurn is cleared under the lock)
	aForward                     // hand the event's part to Emit
	aSettle                      // settle the control with the event's error (nil: success)
	aSettleCancel                // settle the control with the context's cancellation
)

type trans struct {
	next tstate // 0: stay in the current state
	acts [2]act
	set  bool
}

func to(next tstate, acts ...act) trans {
	t := trans{next: next, set: true}
	copy(t.acts[:], acts)
	return t
}

// keep is a cell that does nothing; the comment beside it says why that is right.
func keep() trans { return trans{set: true} }

var errBridgeClosed = errors.New("OpenCode bridge closed before the turn finished.") //nolint:staticcheck // matches TS SDK's exact error text

// table is total: every (state, event) pair has an entry.
var table = [tsCount][evCount]trans{
	tsWired: {
		evStartOK:     to(tsLive),
		evStartFail:   to(tsDone, aFinish, aSettle),
		evCancel:      to(tsCancelWired), // an abort before the start frame would hit a bridge with no turn
		evPart:        to(tsWired, aForward),
		evFinishFrame: to(tsTerm, aFinish, aForward),
		evErrorFrame:  to(tsTerm, aFinish, aForward),
		evEmitted:     keep(), // only follows a terminal frame that moved the turn to term
		evExit:        to(tsDone, aFinish, aSettle),
	},
	tsLive: {
		evStartOK:     keep(), // already started (a turn wired without a start path, or a fast bridge)
		evStartFail:   to(tsDone, aFinish, aSettle),
		evCancel:      to(tsAborted, aAbort, aSettleCancel),
		evPart:        to(tsLive, aForward),
		evFinishFrame: to(tsTerm, aFinish, aForward),
		evErrorFrame:  to(tsTerm, aFinish, aForward),
		evEmitted:     keep(), // only follows a terminal frame that moved the turn to term
		evExit:        to(tsDone, aFinish, aSettle),
	},
	tsCancelWired: {
		evStartOK:     to(tsAborted, aAbort, aSettleCancel), // the start frame is out: now the abort may follow it
		evStartFail:   to(tsDone, aFinish, aSettleCancel),   // no start frame, no bridge turn: no abort
		evCancel:      keep(),                               // the context fires once
		evPart:        keep(),                               // the caller is claimed: parts are dropped
		evFinishFrame: to(tsDone, aFinish, aSettleCancel),   // the bridge's turn is over: nothing to abort
		evErrorFrame:  to(tsDone, aFinish, aSettleCancel),   // over as well; its finish frame finds no turn
		evEmitted:     keep(),                               // only follows a terminal frame that moved the turn to term
		evExit:        to(tsDone, aFinish, aSettleCancel),
	},
	tsAborted: {
		evStartOK:     keep(),              // the start result was already used by the abort
		evStartFail:   keep(),              // the abort was only sent after a successful start
		evCancel:      keep(),              // the context fires once
		evPart:        keep(),              // the caller is released: parts are dropped
		evFinishFrame: to(tsDone, aFinish), // the bridge stopped: the drain may close
		evErrorFrame:  keep(),              // the bridge emits finish from its finally block after an error: that frame finishes the turn
		evEmitted:     keep(),              // the terminal frame was handled in this state: nothing is being emitted
		evExit:        to(tsDone, aFinish), // nothing more can arrive
	},
	tsTerm: {
		evStartOK:     keep(),                    // the terminal frame won
		evStartFail:   keep(),                    // the terminal frame won
		evCancel:      to(tsDone, aSettleCancel), // the bridge's turn is over: the caller gets the cancellation, no abort frame
		evPart:        keep(),                    // after the terminal frame
		evFinishFrame: keep(),                    // duplicate terminal frame, or the bridge's finish after its error: the turn is already finished
		evErrorFrame:  keep(),                    // duplicate terminal frame
		evEmitted:     to(tsDone, aSettle),       // the emit returned: the caller gets the frame's outcome
		evExit:        keep(),                    // the terminal frame was received: the emit's completion settles
	},
	tsDone: {
		evStartOK:     keep(), // settled
		evStartFail:   keep(), // settled
		evCancel:      keep(), // settled: a late abort frame would hit the bridge's next turn
		evPart:        keep(), // settled
		evFinishFrame: keep(), // settled
		evErrorFrame:  keep(), // settled
		evEmitted:     keep(), // settled
		evExit:        keep(), // settled
	},
}

// transition is the pure step: the next state and the actions, in order.
func transition(st tstate, ev tevent) (tstate, [2]act) {
	tr := table[st][ev]
	if tr.next == 0 {
		return st, tr.acts
	}
	return tr.next, tr.acts
}

// turn is one wired turn.
type turn struct {
	s     *session
	ctx   context.Context
	c     *promptControl
	emit  harness.EmitFunc
	drain chan struct{}
	unsub harnessutil.Subscriptions
	st    tstate // guarded by s.mu; written only by fire
}

// fire applies one event: one lookup, the state change (and the session's view
// of it) under the lock, then the table's actions in order. err is the outcome
// an aSettle action settles with.
func (t *turn) fire(ev tevent, err error, part harness.StreamPart) {
	s := t.s
	s.mu.Lock()
	var acts [2]act
	t.st, acts = transition(t.st, ev)
	if t.st == tsCancelWired || t.st == tsAborted {
		s.abortedTurnDrain = t.drain // a continue waits on it
	}
	if t.st >= tsTerm {
		for i, o := range s.turns {
			if o == t {
				s.turns = append(s.turns[:i:i], s.turns[i+1:]...)
				break
			}
		}
		s.activeTurn = len(s.turns) > 0
	}
	s.mu.Unlock()
	for _, a := range acts {
		switch a {
		case aAbort:
			_ = s.p.channel.Send(bridge.AbortCommand{})
		case aFinish:
			t.unsub.UnsubscribeAll()
			close(t.drain)
		case aForward:
			if part != nil {
				func() {
					defer func() { _ = recover() }() // a caller's Emit that panics must not stop the turn
					t.emit(part)
				}()
			}
		case aSettle:
			t.c.settle(err)
		case aSettleCancel:
			t.c.settle(context.Cause(t.ctx))
		}
	}
}

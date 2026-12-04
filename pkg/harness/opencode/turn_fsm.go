package opencode

import (
	"context"
	"errors"
	"time"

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
//	errTerm     no        no       the bridge's error frame is being emitted; its finish frame is owed
//	owed        no        yes      the caller got the error; waiting for the bridge's finish / exit / grace
//	term        yes       no       a terminal frame (finish or error) was received; its part is being emitted
//	done        yes       yes
//
// aborted and owed are the states in which the caller has returned and the turn
// is unfinished: the drain exists so that the turn's late events never reach
// the next turn. Their exits are the bridge's finish frame and the bridge's
// exit, both in the table.
//
// owed (round 116 verify5): the bridge emits finish from its finally block right
// after an error frame. If the drain closed at the error frame, a caller that
// retries at once wired the next prompt before that finish was read (the read
// loop is still inside the error's listeners), and the finish ended the retry
// empty (measured: over half of immediate retries). So the error does not
// finish the turn: the caller is settled with the error, the drain stays open
// until the finish, the bridge's exit, or owedFinishGrace (a bridge that ends a
// failed turn with the error alone must not wedge the next prompt for good;
// after an abort the wait has no bound, as in TS).

type tstate uint8

const (
	tsWired tstate = iota + 1
	tsLive
	tsCancelWired
	tsAborted
	tsErrTerm // the bridge's error frame is being emitted; its finish is still owed
	tsOwed    // the caller got the error; the bridge's finish (from its finally block) is still owed
	tsTerm    // from here on the turn is finished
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
	evGrace                     // owedFinishGrace passed with the owed finish still missing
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
		evErrorFrame:  to(tsErrTerm, aForward),
		evEmitted:     keep(), // only follows a terminal frame that moved the turn to term
		evExit:        to(tsDone, aFinish, aSettle),
		evGrace:       keep(), // only owed
	},
	tsLive: {
		evStartOK:     keep(), // already started (a turn wired without a start path, or a fast bridge)
		evStartFail:   to(tsDone, aFinish, aSettle),
		evCancel:      to(tsAborted, aAbort, aSettleCancel),
		evPart:        to(tsLive, aForward),
		evFinishFrame: to(tsTerm, aFinish, aForward),
		evErrorFrame:  to(tsErrTerm, aForward),
		evEmitted:     keep(), // only follows a terminal frame that moved the turn to term
		evExit:        to(tsDone, aFinish, aSettle),
		evGrace:       keep(), // only owed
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
		evGrace:       keep(), // only owed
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
		evGrace:       keep(),              // aborted waits for the bridge, as TS does
	},
	tsErrTerm: {
		evStartOK:     keep(),                    // the terminal frame won
		evStartFail:   keep(),                    // the terminal frame won
		evCancel:      to(tsOwed, aSettleCancel), // the caller gets the cancellation; the finish is still owed
		evPart:        keep(),                    // after the terminal frame
		evFinishFrame: to(tsTerm, aFinish),       // the owed finish came before the emit returned: finished, the emit's completion settles
		evErrorFrame:  keep(),                    // duplicate terminal frame
		evEmitted:     to(tsOwed, aSettle),       // the emit returned: the caller gets the error; the finish is still owed
		evExit:        to(tsTerm, aFinish),       // nothing more can arrive; the emit's completion settles
		evGrace:       to(tsTerm, aFinish),       // the grace ran out inside the Emit callback (a start from it waits on the drain): finish; the emit completion settles
	},
	tsOwed: {
		evStartOK:     keep(),              // the terminal frame won
		evStartFail:   keep(),              // the terminal frame won
		evCancel:      keep(),              // the caller is settled
		evPart:        keep(),              // after the terminal frame
		evFinishFrame: to(tsDone, aFinish), // the owed finish: the drain may close
		evErrorFrame:  keep(),              // duplicate terminal frame
		evEmitted:     keep(),              // the emit's completion was handled
		evExit:        to(tsDone, aFinish), // nothing more can arrive
		evGrace:       to(tsDone, aFinish), // the bridge did not send the finish: do not wedge the next prompt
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
		evGrace:       keep(),                    // only owed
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
		evGrace:       keep(), // settled
	},
}

// DefaultOwedFinishGrace bounds the wait for the finish frame that follows an
// error frame (see the owed state): after an error frame the next prompt or
// compaction may wait up to this long. Residual: a finish that arrives later
// than the grace, or a bridge that keeps streaming the old turn after its
// error, can still reach the next turn, because the bridge protocol has no
// turn id.
const DefaultOwedFinishGrace = time.Second

// owedFinishGrace is the grace in use (a variable so tests can shorten it).
var owedFinishGrace = DefaultOwedFinishGrace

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
	st    tstate      // guarded by s.mu; written only by fire
	timer *time.Timer // the grace timer of the owed state; guarded by s.mu
}

// fire applies one event: one lookup, the state change (and the session's view
// of it) under the lock, then the table's actions in order. err is the outcome
// an aSettle action settles with.
func (t *turn) fire(ev tevent, err error, part harness.StreamPart) {
	s := t.s
	s.mu.Lock()
	var acts [2]act
	prev := t.st
	t.st, acts = transition(t.st, ev)
	if t.st == tsErrTerm && prev != tsErrTerm { // the grace runs from the error frame: a start from inside its Emit callback blocks the read loop
		t.timer = time.AfterFunc(owedFinishGrace, func() { t.fire(evGrace, nil, nil) })
	}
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
			s.mu.Lock()
			if t.timer != nil {
				t.timer.Stop()
			}
			s.mu.Unlock()
			t.unsub.UnsubscribeAll()
			close(t.drain)
		case aForward:
			if part != nil {
				// A caller's Emit that panics or ends its goroutine must not stop
				// the turn: it is reported through the channel's error route.
				s.p.channel.ForwardEmit(t.emit, part)
			}
		case aSettle:
			t.c.settle(err)
		case aSettleCancel:
			t.c.settle(context.Cause(t.ctx))
		}
	}
}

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
// compact or prompt at once.
//
//	state       finished  settled  meaning
//	wired       no        no       start frame not yet written (a Do* start path is running)
//	live        no        no       start written (or a continue attached): the bridge's turn runs
//	cancelWired no        no       ctx cancelled before the start result is known; the abort decision waits for it
//	aborted     no        yes      cancelled and the caller released; waiting for the bridge's finish / exit (TS #21683)
//	termOK      yes       no       finish frame received, its part is being emitted
//	termErr     yes       no       error frame received, its part is being emitted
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
	// finished states (tsTermOK on)
	tsTermOK
	tsTermErr
	tsDone
	tsCount
)

var stateNames = [tsCount]string{"", "wired", "live", "cancelWired", "aborted", "termOK", "termErr", "done"}

func (s tstate) String() string { return stateNames[s] }

type tevent uint8

const (
	evStartOK       tevent = iota // the start frame is written (or a continue attaches)
	evStartFail                   // the start path failed or panicked
	evCancel                      // the turn's context is done
	evPart                        // a non-terminal stream frame
	evFinishFrame                 // the bridge's finish frame arrived
	evFinishEmitted               // ... and its part was handed to the caller's Emit
	evErrorFrame                  // the bridge's error frame arrived (well formed or not)
	evErrorEmitted                // ... and its part was handed to Emit
	evExit                        // the bridge channel closed (Close, Destroy, Stop, peer exit, reconnect failed)
	evSuspend                     // the bridge channel closed because the session suspended
	evCompactReq                  // a compaction asks whether a turn is active
	evCount
)

var eventNames = [evCount]string{"startOK", "startFail", "cancel", "part", "finishFrame", "finishEmitted", "errorFrame", "errorEmitted", "exit", "suspend", "compactReq"}

func (e tevent) String() string { return eventNames[e] }

type act uint8

const (
	aMarkAborted  act = iota + 1 // under the lock: abortedTurnDrain = this turn's drain (a continue waits on it)
	aAbort                       // send the abort frame
	aFinish                      // remove the listeners, close the drain (activeTurn is cleared under the lock)
	aForward                     // hand the event's part to Emit
	aSettleOK                    // settle the control with success
	aSettleErr                   // settle the control with the event's error
	aSettleCancel                // settle the control with the context's cancellation
	aRefuse                      // compaction: refused, a turn is active
)

var actNames = [...]string{"", "markAborted", "abort", "finish", "forward", "settleOK", "settleErr", "settleCancel", "refuse"}

func (a act) String() string { return actNames[a] }

type trans struct {
	next tstate // 0: stay in the current state
	acts [3]act
	why  string // for a cell that does nothing: why that is right
	set  bool
}

func to(next tstate, acts ...act) trans {
	t := trans{next: next, set: true}
	copy(t.acts[:], acts)
	return t
}

func keep(why string) trans { return trans{why: why, set: true} }

var errBridgeClosed = errors.New("OpenCode bridge closed before the turn finished.") //nolint:staticcheck // matches TS SDK's exact error text

// table is total: every (state, event) pair has an entry.
var table = [tsCount][evCount]trans{
	tsWired: {
		evStartOK:       to(tsLive),
		evStartFail:     to(tsDone, aFinish, aSettleErr),
		evCancel:        to(tsCancelWired, aMarkAborted), // an abort before the start frame would hit a bridge with no turn
		evPart:          to(tsWired, aForward),
		evFinishFrame:   to(tsTermOK, aFinish, aForward),
		evFinishEmitted: keep("only follows a finish frame that moved the turn to termOK"),
		evErrorFrame:    to(tsTermErr, aFinish, aForward),
		evErrorEmitted:  keep("only follows an error frame that moved the turn to termErr"),
		evExit:          to(tsDone, aFinish, aSettleErr),
		evSuspend:       to(tsDone, aFinish, aSettleOK),
		evCompactReq:    to(tsWired, aRefuse),
	},
	tsLive: {
		evStartOK:       keep("already started (a turn wired without a start path, or a fast bridge)"),
		evStartFail:     to(tsDone, aFinish, aSettleErr),
		evCancel:        to(tsAborted, aMarkAborted, aAbort, aSettleCancel),
		evPart:          to(tsLive, aForward),
		evFinishFrame:   to(tsTermOK, aFinish, aForward),
		evFinishEmitted: keep("only follows a finish frame that moved the turn to termOK"),
		evErrorFrame:    to(tsTermErr, aFinish, aForward),
		evErrorEmitted:  keep("only follows an error frame that moved the turn to termErr"),
		evExit:          to(tsDone, aFinish, aSettleErr),
		evSuspend:       to(tsDone, aFinish, aSettleOK),
		evCompactReq:    to(tsLive, aRefuse),
	},
	tsCancelWired: {
		evStartOK:       to(tsAborted, aAbort, aSettleCancel), // the start frame is out: now the abort may follow it
		evStartFail:     to(tsDone, aFinish, aSettleCancel),   // no start frame, no bridge turn: no abort
		evCancel:        keep("the context fires once"),
		evPart:          keep("the caller is claimed: parts are dropped"),
		evFinishFrame:   to(tsDone, aFinish, aSettleCancel), // the bridge's turn is over: nothing to abort
		evFinishEmitted: keep("only follows a finish frame that moved the turn to termOK"),
		evErrorFrame:    to(tsDone, aFinish, aSettleCancel), // over as well; its finish frame follows and finds no turn
		evErrorEmitted:  keep("only follows an error frame that moved the turn to termErr"),
		evExit:          to(tsDone, aFinish, aSettleCancel),
		evSuspend:       to(tsDone, aFinish, aSettleCancel),
		evCompactReq:    to(tsCancelWired, aRefuse),
	},
	tsAborted: {
		evStartOK:       keep("the start result was already used by the abort"),
		evStartFail:     keep("the abort was only sent after a successful start"),
		evCancel:        keep("the context fires once"),
		evPart:          keep("the caller is released: parts are dropped"),
		evFinishFrame:   to(tsDone, aFinish), // the bridge stopped: the drain may close
		evFinishEmitted: keep("the finish frame was handled in this state: nothing is being emitted"),
		evErrorFrame:    keep("the bridge emits finish from its finally block after an error: that frame finishes the turn"),
		evErrorEmitted:  keep("nothing is being emitted"),
		evExit:          to(tsDone, aFinish), // nothing more can arrive
		evSuspend:       to(tsDone, aFinish),
		evCompactReq:    to(tsAborted, aRefuse),
	},
	tsTermOK: {
		evStartOK:       keep("the terminal frame won"),
		evStartFail:     keep("the terminal frame won"),
		evCancel:        to(tsDone, aSettleCancel), // the bridge's turn is over: the caller gets the cancellation, no abort frame
		evPart:          keep("after the terminal frame"),
		evFinishFrame:   keep("duplicate terminal frame"),
		evFinishEmitted: to(tsDone, aSettleOK),
		evErrorFrame:    keep("duplicate terminal frame"),
		evErrorEmitted:  keep("not this turn's terminal frame"),
		evExit:          keep("the terminal frame was received: the emit's completion settles"),
		evSuspend:       keep("the terminal frame was received: the emit's completion settles"),
		evCompactReq:    to(tsTermOK),
	},
	tsTermErr: {
		evStartOK:       keep("the terminal frame won"),
		evStartFail:     keep("the terminal frame won"),
		evCancel:        to(tsDone, aSettleCancel),
		evPart:          keep("after the terminal frame"),
		evFinishFrame:   keep("the bridge's finish after its error: the turn is already finished"),
		evFinishEmitted: keep("not this turn's terminal frame"),
		evErrorFrame:    keep("duplicate terminal frame"),
		evErrorEmitted:  to(tsDone, aSettleErr),
		evExit:          keep("the terminal frame was received: the emit's completion settles"),
		evSuspend:       keep("the terminal frame was received: the emit's completion settles"),
		evCompactReq:    to(tsTermErr),
	},
	tsDone: {
		evStartOK:       keep("settled"),
		evStartFail:     keep("settled"),
		evCancel:        keep("settled: a late abort frame would hit the bridge's next turn"),
		evPart:          keep("settled"),
		evFinishFrame:   keep("settled"),
		evFinishEmitted: keep("settled"),
		evErrorFrame:    keep("settled"),
		evErrorEmitted:  keep("settled"),
		evExit:          keep("settled"),
		evSuspend:       keep("settled"),
		evCompactReq:    to(tsDone),
	},
}

// transition is the pure step: the next state and the actions, in order.
func transition(st tstate, ev tevent) (tstate, [3]act) {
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
// of it) under the lock, then the table's actions in order. It reports whether
// a compaction was refused.
func (t *turn) fire(ev tevent, err error, part harness.StreamPart) (refused bool) {
	s := t.s
	s.mu.Lock()
	var acts [3]act
	t.st, acts = transition(t.st, ev)
	if t.st >= tsTermOK {
		for i, o := range s.turns {
			if o == t {
				s.turns = append(s.turns[:i:i], s.turns[i+1:]...)
				break
			}
		}
		s.activeTurn = len(s.turns) > 0
	}
	if acts[0] == aMarkAborted {
		s.abortedTurnDrain = t.drain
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
		case aSettleOK:
			t.c.settle(nil)
		case aSettleErr:
			t.c.settle(err)
		case aSettleCancel:
			t.c.settle(context.Cause(t.ctx))
		case aRefuse:
			refused = true
		}
	}
	return refused
}

// compactionRefused reports whether a compaction must wait: some wired turn is
// in a state whose evCompactReq cell says refuse.
func (s *session) compactionRefused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if table[t.st][evCompactReq].acts[0] == aRefuse {
			return true
		}
	}
	return false
}

package codex

import (
	"context"
	"testing"
)

// A malformed frame of the LIVE turn is that turn's protocol error: the turn
// forwards exactly one error part and settles with it (TS does the same). The
// session is not poisoned: the next turn runs normally and delivers its own
// frames only. (A malformed frame that is the late tail of a CANCELLED turn is
// not the live turn's: see TestStaleMalformedFrameAfterAbortTurnContinues.)
func TestStaleMalformedFrameAfterAbortFailsLiveTurnOnlyAndSessionSurvives(t *testing.T) {
	h := newTFHarness(t)
	h.cancelled()
	h.read(h.frame("finish")) // the cancelled turn's terminal
	second, started := h.startAsync(context.Background(), "Answer.")
	h.awaitStart(started, "turn 2")
	h.frame("malformed")
	h.assertTurn(second, "error", "invalid finish frame")

	third, started3 := h.startAsync(context.Background(), "Again.")
	h.awaitStart(started3, "turn 3")
	h.frame("text-start")
	h.frame("text-delta")
	h.frame("text-end")
	h.frame("finish")
	h.assertTurn(third, "text-start,text-delta,text-end,finish", "")
}

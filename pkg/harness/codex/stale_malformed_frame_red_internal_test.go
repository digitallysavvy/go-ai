package codex

import (
	"context"
	"testing"
)

// Owner's property (2026-12-15, Go stricter than TS): an undecodable frame that
// is the late tail of a cancelled turn is never attributed to the live turn. It
// is dropped; the live turn then continues normally and sees only its own
// frames. (This was a red test under the tsportred tag while the late frame
// reached the live turn as an error part, as in TS; the session now waits for
// the cancelled turn's terminal before the next turn starts, and a frame read
// before the turn began is never replayed into it.)
func TestStaleMalformedFrameAfterAbortTurnContinues(t *testing.T) {
	h := newTFHarness(t)
	h.cancelled()
	second, started := h.startAsync(context.Background(), "Answer.")
	h.frame("malformed") // seq 2: the cancelled turn's terminal, undecodable
	h.awaitStart(started, "turn 2")
	h.frame("text-delta")
	h.frame("finish")
	h.assertTurn(second, "text-delta,finish", "")
}

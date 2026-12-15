package claudecode

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Owner's property (2026-12-15, Go stricter than TS): undecodable frames that
// name a cancelled turn's startId are never attributed to the live turn. They
// are dropped (and counted); the live turn is not settled by them and then
// continues normally with exactly its own frames. (This was a red test under
// the tsportred tag while the decode error lost the startId and reached the live
// turn, as in TS; the channel now keeps the startId of a frame that fails to
// decode.) The two frames are the TS aborted-tail frames: a compaction without
// trigger/summary and a finish-step with empty usage.
func TestStaleMalformedFrameAfterAbortTurnContinues(t *testing.T) {
	h := newTFHarness(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := h.s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := h.conn().lastStart(t)["startId"].(string)
	cancel(errors.New("cancelled"))
	r88carryWait(t, first.Done(), "the aborted turn")

	second := h.startTurn("Answer.")
	ids := map[string]string{"1": firstID, "2": second.id}
	conn := h.conn().r88carryConn
	r88carryDispatch(conn, map[string]interface{}{"type": "compaction", "phase": "start"}, firstID)
	r88carryDispatch(conn, map[string]interface{}{"type": "finish-step", "finishReason": map[string]interface{}{"unified": "stop"}, "usage": map[string]interface{}{}}, firstID)
	h.send([]tfStep{{"stream-start", "2"}, {"text-start", "2"}, {"text-delta", "2"}, {"text-end", "2"}, {"finish", "2"}}, ids)
	r88carryWait(t, second.control.Done(), "the live turn")
	if err := second.control.Err(); err != nil {
		t.Fatalf("live turn err = %v", err)
	}
	if got := second.joined(); got != "stream-start,text-start,text-delta,text-end,finish" {
		t.Fatalf("parts = %q, want exactly the live turn's frames", got)
	}
	if got := h.ch.StaleFrames(); got != 2 {
		t.Fatalf("stale frames counted = %d, want 2", got)
	}
}

package claudecode

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// A malformed frame that names no turn cannot be tied to another one: it is the
// live turn's protocol error. The turn forwards exactly one error part and
// settles with it (TS does the same). The session is not poisoned: the next
// turn runs normally and delivers its own frames only. (A malformed frame that
// names the cancelled turn's startId is not the live turn's: see
// TestStaleMalformedFrameAfterAbortTurnContinues.)
func TestStaleMalformedFrameAfterAbortFailsLiveTurnOnlyAndSessionSurvives(t *testing.T) {
	h := newTFHarness(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := h.s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	cancel(errors.New("cancelled"))
	r88carryWait(t, first.Done(), "the aborted turn")

	second := h.startTurn("Answer.")
	ids := map[string]string{"2": second.id, "": ""}
	h.send([]tfStep{{"malformed", ""}}, ids)
	r88carryWait(t, second.control.Done(), "the live turn")
	if err := second.control.Err(); err == nil || err.Error() == "" {
		t.Fatalf("live turn err = %v", err)
	}
	if got := second.joined(); got != "error" {
		t.Fatalf("parts = %q, want exactly one error", got)
	}

	third := h.startTurn("Again.")
	ids["3"] = third.id
	h.send([]tfStep{{"stream-start", "3"}, {"text-start", "3"}, {"text-delta", "3"}, {"text-end", "3"}, {"finish", "3"}}, ids)
	r88carryWait(t, third.control.Done(), "the next turn")
	if third.control.Err() != nil || third.joined() != "stream-start,text-start,text-delta,text-end,finish" {
		t.Fatalf("next turn parts = %q err = %v", third.joined(), third.control.Err())
	}
}

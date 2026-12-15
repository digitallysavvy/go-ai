//go:build tsportred

package claudecode

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// A malformed frame of an aborted turn (the TS mock frames of "ignores an
// aborted turn tail ...": a compaction with only `phase`, a finish-step with
// `usage: {}`) must not surface as an error part on the next live turn.
// Go decodes the wire schema in the channel before the startId check, so the
// decode error (which carries no startId) belongs to the live turn. TS's real
// channel validates first as well (sandbox-channel handleIncoming); the TS test
// avoids this only because its mocked channel skips validation. Owner's
// stricter property; RED by design (finding, not fixed).
func TestTSPortRedStaleMalformedFrameDoesNotReachLiveTurn(t *testing.T) {
	s, conn := r88carrySession(t, 0)
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := conn.lastStart(t)["startId"].(string)
	cancel(errors.New("cancelled"))
	r88carryWait(t, first.Done(), "the aborted turn")

	var parts chan string = make(chan string, 16)
	second, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Answer."), Emit: func(p harness.StreamPart) { parts <- p.PartType() }})
	if err != nil {
		t.Fatal(err)
	}
	r88carryDispatch(conn, map[string]interface{}{"type": "compaction", "phase": "start"}, firstID)
	r88carryDispatch(conn, map[string]interface{}{"type": "finish-step", "finishReason": map[string]interface{}{"unified": "stop"}, "usage": map[string]interface{}{}}, firstID)
	time.Sleep(100 * time.Millisecond)
	select {
	case typ := <-parts:
		t.Fatalf("stale malformed frame reached the live turn as %q (expected nothing)", typ)
	default:
	}
	select {
	case <-second.Done():
		t.Fatalf("live turn settled by a stale frame: %v", second.Err())
	default:
	}
}

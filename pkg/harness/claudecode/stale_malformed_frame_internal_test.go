package claudecode

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Known limitation, same as TS production (both validate the wire schema
// before the startId check): an undecodable frame carries no startId, so it
// belongs to the live turn even when it was sent for an aborted one. The live
// turn forwards exactly one error part and settles with that error; the
// session is not poisoned: the next turn runs normally and delivers its own
// frames. (A second malformed frame from the same aborted tail would fail the
// next turn in turn; see the tsportred test.)
func TestStaleMalformedFrameAfterAbortFailsLiveTurnOnlyAndSessionSurvives(t *testing.T) {
	s, conn := r88carrySession(t, 0)
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := conn.lastStart(t)["startId"].(string)
	cancel(errors.New("cancelled"))
	r88carryWait(t, first.Done(), "the aborted turn")

	var mu sync.Mutex
	var events []string
	second, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Answer."), Emit: func(p harness.StreamPart) {
		mu.Lock()
		events = append(events, p.PartType())
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	r88carryDispatch(conn, map[string]interface{}{"type": "compaction", "phase": "start"}, firstID)
	r88carryWait(t, second.Done(), "the live turn")
	time.Sleep(100 * time.Millisecond)
	if second.Err() == nil || !strings.Contains(second.Err().Error(), "invalid compaction frame") {
		t.Fatalf("live turn err = %v", second.Err())
	}
	mu.Lock()
	got := strings.Join(events, ",")
	mu.Unlock()
	if got != "error" {
		t.Fatalf("parts = %q, want exactly one error", got)
	}

	var mu3 sync.Mutex
	var events3 []string
	third, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Again."), Emit: func(p harness.StreamPart) {
		mu3.Lock()
		events3 = append(events3, p.PartType())
		mu3.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	thirdID, _ := conn.lastStart(t)["startId"].(string)
	for _, ev := range []map[string]interface{}{
		{"type": "stream-start"},
		{"type": "text-start", "id": "new"},
		{"type": "text-delta", "id": "new", "delta": "ok"},
		{"type": "text-end", "id": "new"},
		{"type": "finish", "finishReason": map[string]interface{}{"unified": "stop"}, "totalUsage": map[string]interface{}{"inputTokens": map[string]interface{}{}, "outputTokens": map[string]interface{}{}}},
	} {
		r88carryDispatch(conn, ev, thirdID)
	}
	r88carryWait(t, third.Done(), "the next turn")
	if third.Err() != nil {
		t.Fatalf("next turn err = %v", third.Err())
	}
	mu3.Lock()
	defer mu3.Unlock()
	if strings.Join(events3, ",") != "stream-start,text-start,text-delta,text-end,finish" {
		t.Fatalf("next turn parts = %v", events3)
	}
}

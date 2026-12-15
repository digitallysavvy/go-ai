//go:build tsportred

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

// Owner's property: an undecodable frame arriving after an abort surfaces as
// exactly one error part on the live turn, and the turn then continues
// normally (later valid frames delivered). RED by design (finding, not fixed):
// the decode error is an error part without startId, the live turn forwards it
// and settles with that error (TS does the same: channel.on('error') forwards
// and calls settleError), so the turn does not continue. Build tag tsportred.
func TestTSPortRedStaleMalformedFrameAfterAbortTurnContinues(t *testing.T) {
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
	secondID, _ := conn.lastStart(t)["startId"].(string)

	// The TS mock frames of the aborted-tail case: schema-invalid.
	r88carryDispatch(conn, map[string]interface{}{"type": "compaction", "phase": "start"}, firstID)
	r88carryDispatch(conn, map[string]interface{}{"type": "finish-step", "finishReason": map[string]interface{}{"unified": "stop"}, "usage": map[string]interface{}{}}, firstID)

	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(events)
		mu.Unlock()
		if n >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	got := strings.Join(events, ",")
	mu.Unlock()
	t.Logf("parts after two malformed frames: %q", got)
	select {
	case <-second.Done():
		t.Fatalf("live turn settled by the malformed frames (err=%v, parts=%q)", second.Err(), got)
	default:
	}

	for _, ev := range []map[string]interface{}{
		{"type": "stream-start"},
		{"type": "text-start", "id": "new"},
		{"type": "text-delta", "id": "new", "delta": "ok"},
		{"type": "text-end", "id": "new"},
		{"type": "finish", "finishReason": map[string]interface{}{"unified": "stop"}, "totalUsage": map[string]interface{}{"inputTokens": map[string]interface{}{}, "outputTokens": map[string]interface{}{}}},
	} {
		r88carryDispatch(conn, ev, secondID)
	}
	r88carryWait(t, second.Done(), "the live turn")
	if second.Err() != nil {
		t.Fatalf("live turn err = %v", second.Err())
	}
	mu.Lock()
	defer mu.Unlock()
	all := strings.Join(events, ",")
	// Exactly one error part in total, then the live turn's own frames.
	if strings.Count(all, "error") != 1 || !strings.HasSuffix(all, "stream-start,text-start,text-delta,text-end,finish") {
		t.Fatalf("parts = %q, want exactly one error then the live turn's frames", all)
	}
}

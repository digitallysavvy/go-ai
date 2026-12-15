package claudecode

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// A caller cancel decides the turn's outcome. The abort frame is written first
// (the next turn's start must not overtake it), and the bridge may answer it
// with the turn's own terminal frame before the turn is settled: that frame is
// the answer to the cancel, not a completion the caller still wants. In TS the
// reject runs in the same step as the abort send, so nothing can come between.
// Seen as a flake of TestTSCCStartIsolatesAbortedTurnEvents/buffered: the turn
// ended with a nil error instead of the cancel cause.
func TestCancelWinsOverTheBridgeAnswerToTheAbort(t *testing.T) {
	h := newTFHarness(t)
	var mu sync.Mutex
	var parts []string
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := h.s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(p harness.StreamPart) {
		mu.Lock()
		parts = append(parts, p.PartType())
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	id1, _ := h.conn().lastStart(t)["startId"].(string)

	// The marker frame follows the finish on the wire: once the channel has
	// dispatched it, the finish was dispatched to the turn's listeners.
	dispatched := make(chan struct{})
	var once sync.Once
	unsub := h.ch.On(harness.PartTypeRaw, func(bridge.Event) { once.Do(func() { close(dispatched) }) })
	defer unsub()
	conn := h.conn().r88carryConn
	var hookErr error // written by the hook goroutine, read after first.Done()
	testHookAbortSent = func() {
		r88carryDispatch(conn, tfEvent("finish"), id1)
		r88carryDispatch(conn, map[string]interface{}{"type": "raw", "rawValue": "marker"}, id1)
		select {
		case <-dispatched:
		case <-time.After(3 * time.Second): // watchdog
			hookErr = errors.New("the bridge's answer to the abort was not dispatched")
		}
	}
	t.Cleanup(func() { testHookAbortSent = nil })

	cancel(errors.New("cancelled"))
	r88carryWait(t, first.Done(), "the cancelled turn")
	if hookErr != nil {
		t.Fatal(hookErr)
	}
	if err := first.Err(); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("cancelled turn error = %v, want the cancel cause", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range parts {
		if p == "finish" {
			t.Fatalf("parts after the cancel = %v: the turn forwarded the bridge's finish", parts)
		}
	}
}

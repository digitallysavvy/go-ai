package codex

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// scmEvents collects part types delivered to one turn.
type scmEvents struct {
	mu sync.Mutex
	ev []string
}

func (e *scmEvents) emit(p harness.StreamPart) {
	e.mu.Lock()
	e.ev = append(e.ev, p.PartType())
	e.mu.Unlock()
}

func (e *scmEvents) joined() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.ev, ",")
}

func scmWait(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s did not settle", what)
	}
}

// scmSetup runs a first turn, reads one frame for it (seq 1), aborts it and
// starts the live turn. Frames with a seq at or below the last seen one are
// the aborted turn's and are dropped by seq.
func scmSetup(t *testing.T) (s *session, conn *r87toolsConn, second harness.PromptControl, live *scmEvents) {
	t.Helper()
	conn = &r87toolsConn{in: make(chan []byte, 16), closed: make(chan struct{})}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	s = newSession(sessionOptions{sessionID: "s1", channel: ch, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	ctx, cancel := context.WithCancelCause(context.Background())
	first, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- []byte(`{"type":"text-delta","seq":1,"id":"old","delta":"two"}`)
	for deadline := time.Now().Add(2 * time.Second); ch.LastSeenEventID() < 1; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("first frame not read")
		}
	}
	cancel(errors.New("cancelled"))
	scmWait(t, first.Done(), "the aborted turn")
	live = &scmEvents{}
	second, err = s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Answer."), Emit: live.emit})
	if err != nil {
		t.Fatal(err)
	}
	return s, conn, second, live
}

// Known limitation, same as TS (codex has no startId; TS has no seq filter at
// all): an undecodable frame of an aborted turn carries no seq, so the seq
// filter cannot drop it. The live turn forwards exactly one error part and
// settles with that error; the session is not poisoned: the next turn runs
// normally and delivers its own frames.
func TestStaleMalformedFrameAfterAbortFailsLiveTurnOnlyAndSessionSurvives(t *testing.T) {
	s, conn, second, live := scmSetup(t)
	conn.in <- []byte(`{"type":"finish","seq":2,"finishReason":{"unified":"stop"},"totalUsage":{}}`)
	scmWait(t, second.Done(), "the live turn")
	time.Sleep(100 * time.Millisecond)
	if second.Err() == nil || !strings.Contains(second.Err().Error(), "invalid finish frame") {
		t.Fatalf("live turn err = %v", second.Err())
	}
	if got := live.joined(); got != "error" {
		t.Fatalf("parts = %q, want exactly one error", got)
	}

	next := &scmEvents{}
	third, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("Again."), Emit: next.emit})
	if err != nil {
		t.Fatal(err)
	}
	conn.in <- []byte(`{"type":"text-start","seq":3,"id":"new"}`)
	conn.in <- []byte(`{"type":"text-delta","seq":4,"id":"new","delta":"ok"}`)
	conn.in <- []byte(`{"type":"text-end","seq":5,"id":"new"}`)
	conn.in <- []byte(`{"type":"finish","seq":6,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`)
	scmWait(t, third.Done(), "the next turn")
	if third.Err() != nil {
		t.Fatalf("next turn err = %v", third.Err())
	}
	if got := next.joined(); got != "text-start,text-delta,text-end,finish" {
		t.Fatalf("next turn parts = %q", got)
	}
}

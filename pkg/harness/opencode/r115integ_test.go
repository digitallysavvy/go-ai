package opencode

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// Round 115 integrator (CI flake of TestR88toolsOpenCodeReadableSkillRoots):
// a turn is finished (not active) before its Done channel closes, so a caller
// woken by Done may compact at once. The test holds the session lock while
// the bridge delivers the finish: finishTurn needs that lock, so Done must
// stay open until the lock is released (before the fix Done closed first and
// the turn was still active). The bridge's listener runs on its reader
// goroutine and the event is not marked seen until the listener returns.
func TestR115integTurnFinishedBeforeDoneCloses(t *testing.T) {
	for _, finish := range []string{
		`{"type":"finish","seq":1,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`,
		`{"type":"error","seq":1,"error":"boom"}`,
	} {
		conn := &r87toolsConn{in: make(chan []byte, 4), closed: make(chan struct{})}
		ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		s := newSession(sessionParams{sessionID: "s1", channel: ch})
		pc := s.wireTurn(context.Background(), func(harness.StreamPart) {})

		s.mu.Lock()
		conn.in <- []byte(finish)
		// Wait until the reader goroutine is blocked on the session lock
		// inside wireTurn (that is finishTurn: it is the only lock the
		// turn's listeners take). Only then is the question "is Done
		// already closed" decided: in the old order the turn settled before
		// finishTurn, so Done is closed by now; in the fixed order it cannot
		// be. The wait ends on this condition, never on a count of
		// scheduler rounds, so a starved scheduler fails with a timeout
		// instead of passing.
		reached := false
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && !reached; {
			reached = r115integReaderBlockedInFinishTurn()
			if !reached {
				runtime.Gosched()
			}
		}
		if !reached {
			s.mu.Unlock()
			t.Fatalf("%s: the reader goroutine never blocked on the session lock in finishTurn", finish[:20])
		}
		closedEarly := false
		select {
		case <-pc.Done():
			closedEarly = true
		default:
		}
		active := s.activeTurn
		s.mu.Unlock()
		if closedEarly {
			t.Errorf("%s: Done closed while the turn was still active (activeTurn=%v)", finish[:20], active)
		}
		select {
		case <-pc.Done():
		case <-time.After(10 * time.Second): // hang net only
			t.Fatal("the turn did not settle")
		}
		s.mu.Lock()
		active = s.activeTurn
		s.mu.Unlock()
		if strings.Contains(finish, `"type":"error"`) {
			// round 116 verify5: an error frame settles the caller but the turn
			// stays unfinished (owed) until the bridge's finish frame.
			if !active {
				t.Errorf("%s: an errored turn must stay active until its finish frame is read", finish[:20])
			}
			conn.in <- []byte(`{"type":"finish","seq":2,"finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}}}`)
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
				s.mu.Lock()
				active = s.activeTurn
				s.mu.Unlock()
				if !active {
					break
				}
				runtime.Gosched()
			}
		}
		if active {
			t.Errorf("%s: turn still active after Done", finish[:20])
		}
		ch.Close()
	}
}

// r115integReaderBlockedInFinishTurn reports whether a goroutine is blocked
// on a mutex inside (*session).wireTurn's closures.
func r115integReaderBlockedInFinishTurn() bool {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	for _, g := range strings.Split(string(buf[:n]), "\n\n") {
		if strings.Contains(g, "[sync.Mutex.Lock") && strings.Contains(g, "(*session).wireTurn.func") {
			return true
		}
	}
	return false
}

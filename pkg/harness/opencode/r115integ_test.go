package opencode

import (
	"context"
	"runtime"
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
		closedEarly := false
		// The reader goroutine delivers the finish (its listener settles
		// the turn) while the lock is held. The window only bounds how long
		// the old order had to show itself: the fixed order never closes
		// Done here, so this cannot fail falsely.
		for i := 0; i < 2000000 && !closedEarly; i++ {
			select {
			case <-pc.Done():
				closedEarly = true
			default:
				runtime.Gosched()
			}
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
		if active {
			t.Errorf("%s: turn still active after Done", finish[:20])
		}
		ch.Close()
	}
}

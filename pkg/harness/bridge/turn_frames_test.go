package bridge_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

type tfConn struct {
	in     chan []byte
	closed chan struct{}
}

func (c *tfConn) Receive() ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.closed:
		return nil, &bridge.CloseError{Code: 1000}
	}
}
func (c *tfConn) Send([]byte) error { return nil }
func (c *tfConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

func tfChannel(t *testing.T) (*bridge.Channel, *tfConn) {
	t.Helper()
	conn := &tfConn{in: make(chan []byte, 16), closed: make(chan struct{})}
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: func(context.Context) (bridge.Conn, error) { return conn, nil }})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ch.Close)
	return ch, conn
}

// A frame that fails to decode keeps what its envelope says about its turn (its
// startId and seq), so a session can drop it like any frame of that turn.
func TestUndecodableFrameKeepsItsEnvelope(t *testing.T) {
	cases := []struct {
		name        string
		frame       string
		wantStartID string
		wantSeq     float64
		wantHasSeq  bool
	}{
		{"invalid body with startId and seq", `{"type":"compaction","phase":"start","startId":"turn-1","seq":7}`, "turn-1", 7, true},
		{"invalid body with seq only", `{"type":"finish","finishReason":{"unified":"stop"},"totalUsage":{},"seq":3}`, "", 3, true},
		{"invalid body with startId only", `{"type":"compaction","phase":"start","startId":"turn-1"}`, "turn-1", 0, false},
		{"non-string startId is no startId", `{"type":"compaction","phase":"start","startId":7}`, "", 0, false},
		{"not an object", `[1,2]`, "", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch, conn := tfChannel(t)
			got := make(chan bridge.Event, 1)
			ch.On(harness.PartTypeError, func(e bridge.Event) { got <- e })
			conn.in <- []byte(tc.frame)
			select {
			case e := <-got:
				f, ok := e.Message.(bridge.StreamPartFrame)
				if !ok {
					t.Fatalf("message = %T", e.Message)
				}
				if f.StartID != tc.wantStartID || e.HasSeq != tc.wantHasSeq || (tc.wantHasSeq && e.Seq != tc.wantSeq) {
					t.Fatalf("startId=%q hasSeq=%v seq=%v, want %q %v %v", f.StartID, e.HasSeq, e.Seq, tc.wantStartID, tc.wantHasSeq, tc.wantSeq)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no error event")
			}
		})
	}
}

func TestTurnDrain(t *testing.T) {
	finish := []byte(`{"type":"finish","finishReason":{"unified":"stop","raw":"stop"},"totalUsage":{"inputTokens":{},"outputTokens":{}},"seq":1}`)
	waitDone := func(t *testing.T, fn func() error) error {
		t.Helper()
		res := make(chan error, 1)
		go func() { res <- fn() }()
		select {
		case err := <-res:
			return err
		case <-time.After(3 * time.Second):
			t.Fatal("Wait did not return")
			return nil
		}
	}
	t.Run("nothing owed: no wait", func(t *testing.T) {
		ch, _ := tfChannel(t)
		if err := ch.TurnDrain().Wait(context.Background(), ch, time.Minute); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a terminal frame settles the debt", func(t *testing.T) {
		ch, conn := tfChannel(t)
		d := ch.TurnDrain()
		if !d.Owe(ch) || d.Owe(ch) {
			t.Fatal("the first Owe records the debt, the second does not")
		}
		conn.in <- finish
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, time.Minute) }); err != nil {
			t.Fatal(err)
		}
		if d.Pending() {
			t.Fatal("still pending after the terminal")
		}
	})
	t.Run("an undecodable frame is a terminal too", func(t *testing.T) {
		ch, conn := tfChannel(t)
		d := ch.TurnDrain()
		d.Owe(ch)
		conn.in <- []byte(`{"type":"finish","totalUsage":{}}`)
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, time.Minute) }); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a terminal already buffered settles the debt", func(t *testing.T) {
		ch, conn := tfChannel(t)
		conn.in <- finish
		for deadline := time.Now().Add(3 * time.Second); ch.LastSeenEventID() < 1; runtime.Gosched() {
			if time.Now().After(deadline) {
				t.Fatal("finish not read")
			}
		}
		d := ch.TurnDrain()
		d.Owe(ch)
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, time.Minute) }); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the grace gives the debt up", func(t *testing.T) {
		ch, _ := tfChannel(t)
		d := ch.TurnDrain()
		d.Owe(ch)
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, 10*time.Millisecond) }); err != nil {
			t.Fatal(err)
		}
		if d.Pending() {
			t.Fatal("still pending after the grace")
		}
	})
	t.Run("the channel closing ends the wait", func(t *testing.T) {
		ch, _ := tfChannel(t)
		d := ch.TurnDrain()
		d.Owe(ch)
		ch.Close()
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, time.Minute) }); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the context ends the wait with its cause", func(t *testing.T) {
		ch, _ := tfChannel(t)
		d := ch.TurnDrain()
		d.Owe(ch)
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(errors.New("gave up"))
		err := waitDone(t, func() error { return d.Wait(ctx, ch, time.Minute) })
		if err == nil || err.Error() != "gave up" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("Cancel forgets a debt that was not owed", func(t *testing.T) {
		ch, _ := tfChannel(t)
		d := ch.TurnDrain()
		d.Owe(ch)
		d.Cancel()
		if d.Pending() {
			t.Fatal("still pending after Cancel")
		}
		if err := waitDone(t, func() error { return d.Wait(context.Background(), ch, time.Minute) }); err != nil {
			t.Fatal(err)
		}
	})
	// WaitFor says how the wait ended; acp keys its cleanup on the grace.
	t.Run("WaitFor reports how the wait ended", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			do   func(ch *bridge.Channel, conn *tfConn)
			want bridge.DrainOutcome
		}{
			{"nothing owed", nil, bridge.DrainSettled},
			{"terminal read", func(ch *bridge.Channel, conn *tfConn) { ch.TurnDrain().Owe(ch); conn.in <- finish }, bridge.DrainSettled},
			{"channel closed", func(ch *bridge.Channel, conn *tfConn) { ch.TurnDrain().Owe(ch); ch.Close() }, bridge.DrainChannelDone},
			{"grace ran out", func(ch *bridge.Channel, conn *tfConn) { ch.TurnDrain().Owe(ch) }, bridge.DrainGraceExpired},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ch, conn := tfChannel(t)
				if tc.do != nil {
					tc.do(ch, conn)
				}
				grace := 10 * time.Millisecond
				if tc.want == bridge.DrainSettled && tc.do != nil {
					grace = time.Minute
				}
				var got bridge.DrainOutcome
				if err := waitDone(t, func() error {
					var err error
					got, err = ch.TurnDrain().WaitFor(context.Background(), ch, grace)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Fatalf("outcome = %v, want %v", got, tc.want)
				}
			})
		}
	})
}

// The outcome of WaitFor depends on the state it sees, not on when it looked.
// Channel.Close closes Done and then runs the OnClose handlers, one of which
// settles the owed terminal. A wait that starts after that handler ran used to
// find nothing owed and report DrainSettled; one that started between the two
// saw Done and reported DrainChannelDone; one that started before both picked
// either at random. The listener below is registered after Owe's, so when it
// fires the drain's own close handler has run: the wait starts in exactly the
// state the CI failure hit.
func TestTurnDrainWaitForAfterTheCloseSettledTheDebt(t *testing.T) {
	ch, _ := tfChannel(t)
	d := ch.TurnDrain()
	if !d.Owe(ch) {
		t.Fatal("Owe recorded nothing")
	}
	closed := make(chan struct{})
	ch.OnClose(func(int, string) { close(closed) })
	ch.Close()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("OnClose did not run")
	}
	if d.Pending() {
		t.Fatal("the close did not settle the debt")
	}
	got, err := d.WaitFor(context.Background(), ch, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got != bridge.DrainChannelDone {
		t.Fatalf("outcome = %v, want DrainChannelDone (the channel is done: no next turn can start)", got)
	}
}

// The production grace of every owed-terminal wait (codex, deepagents, acp) is
// ten seconds: tests that shorten it restore it, and this pins the value.
func TestTurnDrainProductionGraceIsTenSeconds(t *testing.T) {
	if bridge.DefaultTurnDrainGrace != 10*time.Second {
		t.Fatalf("DefaultTurnDrainGrace = %v, want 10s", bridge.DefaultTurnDrainGrace)
	}
}

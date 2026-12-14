package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// An in-process scripted bridge over fake connections: the channel, the session
// and the reconnect handler are the real ones; every event of the scenario
// (the start is written, the bridge accepts or loses it, the leg drops, the
// channel reconnects, the hello arrives, the handlers run, the caller cancels)
// happens at a point the test fixes, so each interleaving is deterministic.

type r123frame struct {
	Leg     int
	Type    string
	StartID string
}

type r123sim struct {
	idempotent bool
	// onStart decides what the bridge does with a start it receives on a leg:
	// accept it (and finish the turn), lose it, drop the leg before accepting,
	// or accept it and then drop the leg.
	onStart func(leg int) string

	mu        sync.Mutex
	frames    []r123frame
	accepted  map[string]bool
	acceptedN int
	legs      int
	hello     atomic.Pointer[bridge.Hello]
	cur       *r123conn
	abortSeen chan struct{} // closed when an abort frame arrives
	abortOnce sync.Once
}

type r123conn struct {
	sim    *r123sim
	leg    int
	in     chan []byte
	closed chan struct{}
	once   sync.Once
}

func (c *r123conn) Receive() ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.closed:
		return nil, &bridge.CloseError{Code: 1006, Reason: "dropped"}
	}
}

func (c *r123conn) Close() error { c.drop(); return nil }

func (c *r123conn) drop() { c.once.Do(func() { close(c.closed) }) }

func (c *r123conn) push(v map[string]any) {
	data, _ := json.Marshal(v)
	select {
	case c.in <- data:
	case <-c.closed:
	}
}

func (c *r123conn) finish() {
	c.push(map[string]any{"type": "finish", "seq": 1, "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}}})
}

func (c *r123conn) Send(data []byte) error {
	select {
	case <-c.closed:
		return fmt.Errorf("closed")
	default:
	}
	var msg struct {
		Type    string `json:"type"`
		StartID string `json:"startId"`
	}
	_ = json.Unmarshal(data, &msg)
	s := c.sim
	s.mu.Lock()
	s.frames = append(s.frames, r123frame{c.leg, msg.Type, msg.StartID})
	anyAccepted := s.acceptedN > 0
	s.mu.Unlock()
	switch msg.Type {
	case "abort":
		s.abortOnce.Do(func() {
			if s.abortSeen != nil {
				close(s.abortSeen)
			}
		})
	case "resume":
		if anyAccepted {
			c.finish()
		}
	case "start":
		action := s.onStart(c.leg)
		accept := action == "accept" || action == "accept-drop"
		s.mu.Lock()
		if accept && s.idempotent && s.accepted[msg.StartID] {
			accept = false // an idempotent bridge drops a repeated start id
		}
		if accept {
			s.acceptedN++
			s.accepted[msg.StartID] = true
		}
		s.mu.Unlock()
		if action == "accept" && accept {
			c.finish()
		}
		if action == "drop" || action == "accept-drop" {
			c.drop()
		}
	}
	return nil
}

func (s *r123sim) connect(context.Context) (bridge.Conn, error) {
	s.mu.Lock()
	s.legs++
	c := &r123conn{sim: s, leg: s.legs, in: make(chan []byte, 16), closed: make(chan struct{})}
	s.cur = c
	accepted := s.acceptedN > 0
	s.mu.Unlock()
	state, lastSeq := "waiting", 0.0
	if accepted {
		state = "running"
	}
	idem := s.idempotent
	s.hello.Store(&bridge.Hello{State: state, LastSeq: &lastSeq, Capabilities: &bridge.HelloCapabilities{IdempotentStart: &idem}})
	return c, nil
}

func (s *r123sim) starts() (n int, ids map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids = map[string]bool{}
	for _, f := range s.frames {
		if f.Type == "start" {
			n++
			ids[f.StartID] = true
		}
	}
	return n, ids
}

func (s *r123sim) acceptedTurns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptedN
}

// r123turn builds the channel, the session and one wired turn on the scripted
// bridge. before runs after wireTurn and before the start is sent.
type r123turn struct {
	sim    *r123sim
	ch     *bridge.Channel
	pc     *promptControl
	cancel context.CancelFunc
}

func r123start(t *testing.T, sim *r123sim) *r123turn {
	t.Helper()
	sim.accepted = map[string]bool{}
	ch := bridge.NewChannel(bridge.ChannelOptions{
		Connect:   sim.connect,
		Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 5 * time.Second},
		KeepAlive: -1,
	})
	t.Cleanup(ch.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := ch.Open(ctx, false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionOptions{sessionID: "s1", channel: ch, turnStartTimeout: 200 * time.Millisecond, bridgeHello: sim.hello.Load})
	pc := s.wireTurn(ctx, func(harness.StreamPart) {}, "")
	return &r123turn{sim: sim, ch: ch, pc: pc, cancel: cancel}
}

func (tn *r123turn) wait(t *testing.T) {
	t.Helper()
	testwait.Recv(t, tn.pc.Done())
}

// A start written to leg 1 that the bridge loses (the leg drops before it
// accepts it): after the reconnect it is sent again, once, and the turn runs.
func TestR123StartLostWithTheLegIsResent(t *testing.T) {
	sim := &r123sim{idempotent: true, onStart: func(leg int) string {
		if leg == 1 {
			return "drop"
		}
		return "accept"
	}}
	tn := r123start(t, sim)
	if err := tn.pc.sendStart(&StartFrame{}); err != nil {
		t.Fatal(err)
	}
	tn.wait(t)
	n, ids := sim.starts()
	if tn.pc.Err() != nil || n != 2 || len(ids) != 1 || sim.acceptedTurns() != 1 {
		t.Fatalf("err = %v, starts = %d (ids %d), accepted = %d: want the start sent again once", tn.pc.Err(), n, len(ids), sim.acceptedTurns())
	}
}

// The CI shape: the bridge accepted the start, then the leg dropped; the resent
// start is dropped by the idempotent bridge (one accepted turn, two frames).
func TestR123StartAcceptedThenLegDropsIsResentToAnIdempotentBridge(t *testing.T) {
	sim := &r123sim{idempotent: true, onStart: func(leg int) string {
		if leg == 1 {
			return "accept-drop"
		}
		return "accept"
	}}
	tn := r123start(t, sim)
	if err := tn.pc.sendStart(&StartFrame{}); err != nil {
		t.Fatal(err)
	}
	tn.wait(t)
	n, _ := sim.starts()
	if tn.pc.Err() != nil || n != 2 || sim.acceptedTurns() != 1 {
		t.Fatalf("err = %v, starts = %d, accepted = %d", tn.pc.Err(), n, sim.acceptedTurns())
	}
}

// F2: a reconnect completes while the start is pending but not yet sent: the
// handler leaves it to its sender (nothing is resent, a non-idempotent bridge
// does not fail the turn), and the start goes out once, on the new leg.
func TestR123ReconnectBeforeTheStartIsSent(t *testing.T) {
	for _, idem := range []bool{true, false} {
		t.Run(fmt.Sprintf("idempotent=%v", idem), func(t *testing.T) {
			sim := &r123sim{idempotent: idem, onStart: func(int) string { return "accept" }}
			tn := r123start(t, sim)
			handled := make(chan struct{})
			tn.ch.OnReconnect(func() { close(handled) }) // after the session's handler
			testHookStartPending = func() {
				sim.mu.Lock()
				first := sim.cur
				sim.mu.Unlock()
				first.drop()
				testwait.Wait(t, handled)
			}
			t.Cleanup(func() { testHookStartPending = nil })
			if err := tn.pc.sendStart(&StartFrame{}); err != nil {
				t.Fatal(err)
			}
			tn.wait(t)
			n, _ := sim.starts()
			if tn.pc.Err() != nil || n != 1 || sim.acceptedTurns() != 1 {
				t.Fatalf("err = %v, starts = %d, accepted = %d: want one start, no spurious failure", tn.pc.Err(), n, sim.acceptedTurns())
			}
		})
	}
}

// F2 variant: the start is written to the NEW connection before the reconnect
// handlers run (a handler registered first sends it): the session's handler
// does not send it again.
func TestR123StartWrittenToTheNewLegBeforeTheHandlers(t *testing.T) {
	for _, idem := range []bool{true, false} {
		t.Run(fmt.Sprintf("idempotent=%v", idem), func(t *testing.T) {
			sim := &r123sim{idempotent: idem, onStart: func(int) string { return "accept" }}
			sim.accepted = map[string]bool{}
			ch := bridge.NewChannel(bridge.ChannelOptions{
				Connect:   sim.connect,
				Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: 5 * time.Second},
				KeepAlive: -1,
			})
			t.Cleanup(ch.Close)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if err := ch.Open(ctx, false); err != nil {
				t.Fatal(err)
			}
			var pc *promptControl
			sentFirst := make(chan error, 1)
			ch.OnReconnect(func() { // registered before the turn's handler: runs first
				if pc != nil {
					sentFirst <- pc.sendStart(&StartFrame{})
				}
			})
			s := newSession(sessionOptions{sessionID: "s1", channel: ch, turnStartTimeout: 200 * time.Millisecond, bridgeHello: sim.hello.Load})
			pc = s.wireTurn(ctx, func(harness.StreamPart) {}, "")
			sim.mu.Lock()
			first := sim.cur
			sim.mu.Unlock()
			first.drop() // an idle drop: the channel reconnects, the first handler sends the start
			if err, _ := testwait.Recv(t, sentFirst); err != nil {
				t.Fatal(err)
			}
			testwait.Recv(t, pc.Done())
			n, _ := sim.starts()
			if pc.Err() != nil || n != 1 || sim.acceptedTurns() != 1 {
				t.Fatalf("err = %v, starts = %d, accepted = %d", pc.Err(), n, sim.acceptedTurns())
			}
		})
	}
}

// Generated interleavings of the start and the legs: what the bridge does with
// the start on each of the first two legs, whether the bridge can tell a resent
// start (idempotent), and when the caller cancels. Always: the turn ends, no
// accepted turn is duplicated, an idempotent bridge never loses the start, a
// non-idempotent bridge is sent at most one start.
func TestR123StartInterleavings(t *testing.T) {
	actions := []string{"accept", "drop", "accept-drop", "lose"}
	cancels := []string{"none", "after-write", "after-reconnect", "at-write"}
	for _, idem := range []bool{true, false} {
		for _, a1 := range actions {
			for _, a2 := range actions {
				for _, cn := range cancels {
					idem, a1, a2, cn := idem, a1, a2, cn
					t.Run(fmt.Sprintf("idem=%v/leg1=%s/leg2=%s/cancel=%s", idem, a1, a2, cn), func(t *testing.T) {
						sim := &r123sim{idempotent: idem, onStart: func(leg int) string {
							switch leg {
							case 1:
								return a1
							case 2:
								return a2
							}
							return "accept"
						}}
						sim.abortSeen = make(chan struct{})
						tn := r123start(t, sim)
						handled := make(chan struct{}, 4)
						tn.ch.OnReconnect(func() { handled <- struct{}{} })
						if cn == "at-write" {
							// the caller cancels between the start's read and its write: the
							// abort is written first, so no start may follow it
							chanseam.StartRead.Set(func() {
								tn.cancel()
								testwait.Wait(t, sim.abortSeen)
							})
							t.Cleanup(func() { chanseam.StartRead.Clear() })
						}
						err := tn.pc.sendStart(&StartFrame{})
						if err != nil {
							t.Fatalf("send: %v", err)
						}
						switch cn {
						case "after-write":
							tn.cancel()
						case "after-reconnect":
							if a1 == "drop" || a1 == "accept-drop" {
								testwait.Recv(t, handled)
							}
							tn.cancel()
						}
						// a bridge that loses the start and never drops: the turn
						// ends by its first-event deadline
						tn.wait(t)
						n, ids := sim.starts()
						acc := sim.acceptedTurns()
						sim.mu.Lock()
						sawAbort := false
						for _, f := range sim.frames {
							if f.Type == "abort" {
								sawAbort = true
							}
							if f.Type == "start" && sawAbort {
								sim.mu.Unlock()
								t.Fatalf("a start was written after the turn's abort: %+v", sim.frames)
							}
						}
						sim.mu.Unlock()
						if acc > 1 {
							t.Fatalf("an accepted turn was duplicated: accepted = %d, frames = %+v", acc, sim.frames)
						}
						if !idem && n > 1 {
							t.Fatalf("a non-idempotent bridge was sent %d starts", n)
						}
						if len(ids) > 1 {
							t.Fatalf("a resend changed the start id: %v", ids)
						}
						lostOnLeg1 := a1 == "drop"
						if cn == "none" && idem && lostOnLeg1 && a2 != "lose" && acc != 1 {
							t.Fatalf("the start was lost for good: starts = %d, accepted = %d, err = %v", n, acc, tn.pc.Err())
						}
						if cn == "none" && !idem && lostOnLeg1 && tn.pc.Err() == nil {
							t.Fatalf("a non-idempotent bridge lost the start but the turn did not fail")
						}
					})
				}
			}
		}
	}
}

// Lock order (start gate, then the channel's send lock, then the turn's lock):
// a start, a caller cancel, a leg drop with its reconnect handlers and the abort
// write run against each other without a cycle. Every iteration must end; the
// bound is testwait's failure net.
func TestR123StartGateLockOrderStress(t *testing.T) {
	for i := 0; i < 100; i++ {
		sim := &r123sim{idempotent: i%2 == 0, onStart: func(leg int) string {
			if leg == 1 {
				return "drop"
			}
			return "accept"
		}}
		tn := r123start(t, sim)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); _ = tn.pc.sendStart(&StartFrame{}) }()
		go func() { defer wg.Done(); tn.cancel() }()
		go func() {
			defer wg.Done()
			sim.mu.Lock()
			first := sim.cur
			sim.mu.Unlock()
			first.drop()
		}()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		testwait.Wait(t, done)
		tn.wait(t)
		tn.ch.Close()
	}
}

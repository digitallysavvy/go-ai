package deepagents

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
)

type r124conn struct {
	mu        sync.Mutex
	frames    []string
	stall     bool
	inStart   chan struct{}
	inOnce    sync.Once
	release   chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func newR124conn(stall bool) *r124conn {
	return &r124conn{stall: stall, inStart: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
}
func (c *r124conn) Receive() ([]byte, error) {
	<-c.closed
	return nil, &bridge.CloseError{Code: 1000, Reason: "closed"}
}
func (c *r124conn) Close() error { c.closeOnce.Do(func() { close(c.closed) }); return nil }
func (c *r124conn) Send(data []byte) error {
	var m struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &m)
	if m.Type == "start" && c.stall {
		c.inOnce.Do(func() { close(c.inStart) })
		<-c.release
	}
	c.mu.Lock()
	c.frames = append(c.frames, m.Type)
	c.mu.Unlock()
	return nil
}
func (c *r124conn) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.frames...)
}

func r124channel(t *testing.T, conn *r124conn) *bridge.Channel {
	ch := bridge.NewChannel(bridge.ChannelOptions{
		Connect:   func(context.Context) (bridge.Conn, error) { return conn, nil },
		Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: time.Second},
		KeepAlive: -1,
	})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	return ch
}

func r124check(fr []string) (orphan bool, aborts, starts int) {
	saw := false
	for _, f := range fr {
		switch f {
		case "abort":
			saw = true
			aborts++
		case "start":
			starts++
			if saw {
				orphan = true
			}
		}
	}
	return
}

func r124prompt(ctx context.Context, s *session) (harness.PromptControl, error) {
	return s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
}

func r124session(t *testing.T, conn *r124conn) (*session, *bridge.Channel) {
	t.Helper()
	ch := r124channel(t, conn)
	t.Cleanup(func() { ch.Close() })
	chanseamCleanup(t)
	return newSession(sessionParams{sessionID: "s1", channel: ch, homeDir: "/home/user", sandbox: bridgetest.NewSandbox()}), ch
}

func chanseamCleanup(t *testing.T) {
	t.Cleanup(func() {
		chanseam.StartPending.Clear()
		chanseam.BeforeStartWrite.Clear()
	})
}

// waitFrame waits up to d for a frame of type typ; it reports whether it came.
func (c *r124conn) waitFrame(typ string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, f := range c.got() {
			if f == typ {
				return true
			}
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

func r124done(t *testing.T, pc harness.PromptControl) {
	t.Helper()
	select {
	case <-pc.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("turn never ended")
	}
}

// The turn is cancelled after the start was found still wanted and before it is
// written. The abort must wait for the start (the gate) and follow it: frames
// [start abort], never [abort start]. Without the gate the abort overtakes the
// start while the hook waits for it.
func TestR124gateCancelBetweenCheckAndWrite(t *testing.T) {
	conn := newR124conn(false)
	s, _ := r124session(t, conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fired atomic.Int32
	chanseam.BeforeStartWrite.Set(func() {
		fired.Add(1)
		cancel()
		// with the gate the abort is held back: nothing arrives within the bound
		conn.waitFrame("abort", 50*time.Millisecond)
	})
	pc, err := r124prompt(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	r124done(t, pc)
	if fired.Load() != 1 {
		t.Fatalf("the seam fired %d times, want 1", fired.Load())
	}
	fr := conn.got()
	orphan, aborts, starts := r124check(fr)
	if orphan || aborts != 1 || starts != 1 || fr[0] != "start" {
		t.Fatalf("frames %v: want [start abort]", fr)
	}
}

// The start is written first, the cancel comes after.
func TestR124gateStartThenAbort(t *testing.T) {
	conn := newR124conn(false)
	s, _ := r124session(t, conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pc, err := r124prompt(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	r124done(t, pc)
	fr := conn.got()
	orphan, aborts, starts := r124check(fr)
	if orphan || aborts != 1 || starts != 1 || fr[0] != "start" {
		t.Fatalf("frames %v: want [start abort]", fr)
	}
}

// The abort is written before the start reaches the gate: no start is written
// after it.
func TestR124gateAbortFirstWritesNoStart(t *testing.T) {
	conn := newR124conn(false)
	s, _ := r124session(t, conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fired atomic.Int32
	chanseam.StartPending.Set(func() {
		fired.Add(1)
		cancel()
		if !conn.waitFrame("abort", 5*time.Second) {
			t.Error("the abort was never written")
		}
	})
	pc, err := r124prompt(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	r124done(t, pc)
	if fired.Load() != 1 {
		t.Fatalf("the seam fired %d times, want 1", fired.Load())
	}
	fr := conn.got()
	orphan, aborts, starts := r124check(fr)
	if orphan || aborts != 1 || starts != 0 {
		t.Fatalf("frames %v: want [abort]", fr)
	}
}

// Cancel from another goroutine at varying points while the prompt runs: never a
// start after the abort, exactly one abort. A SMOKE test: at 300 iterations it
// does not fail reliably on the code without the gate (it passed at -count=100
// on the old session.go); the deterministic tests above are the proof.
func TestR124gateConcurrentCancelStress(t *testing.T) {
	for i := 0; i < 300; i++ {
		conn := newR124conn(false)
		s, _ := r124session(t, conn)
		ctx, cancel := context.WithCancel(context.Background())
		spins := i % 64
		go func() {
			for j := 0; j < spins; j++ {
				runtime.Gosched()
			}
			cancel()
		}()
		pc, err := r124prompt(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		r124done(t, pc)
		fr := conn.got()
		orphan, aborts, _ := r124check(fr)
		if orphan || aborts != 1 {
			t.Fatalf("iteration %d frames %v: orphan=%v aborts=%d", i, fr, orphan, aborts)
		}
	}
}

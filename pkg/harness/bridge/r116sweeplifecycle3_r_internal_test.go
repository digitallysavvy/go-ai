package bridge

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116 sweep-lifecycle3: cancelHandle (activeConnect / reconnectAbort) and
// CheckpointRecorder.

// Open racing Close / Suspend: whichever wins, the socket a successful connect
// produced must be closed (never wired onto a channel that already ended) and
// the channel must end.
func TestR116SweepLifecycle3OpenRacingExit(t *testing.T) {
	for _, exit := range []string{"close", "suspend", "begin-close-then-close"} {
		exit := exit
		t.Run(exit, func(t *testing.T) {
			for i := 0; i < 300; i++ {
				c := newConnector()
				ch := NewChannel(ChannelOptions{Connect: c.connect, Decode: decodeFake, Reconnect: testReconnect()})
				var wg sync.WaitGroup
				var openErr atomic.Value
				var suspended <-chan float64
				wg.Add(2)
				go func() {
					defer wg.Done()
					if err := ch.Open(context.Background(), false); err != nil {
						openErr.Store(err)
					}
				}()
				go func() {
					defer wg.Done()
					switch exit {
					case "close":
						ch.Close()
					case "suspend":
						suspended = ch.Suspend()
					default:
						ch.BeginClose()
						ch.Close()
					}
				}()
				done := make(chan struct{})
				go func() { wg.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatalf("iteration %d: Open / %s blocked", i, exit)
				}
				if suspended != nil {
					select {
					case <-suspended:
					case <-time.After(3 * time.Second):
						t.Fatalf("iteration %d: Suspend never delivered its cursor (openErr=%v)", i, openErr.Load())
					}
				}
				ch.Close()
				select {
				case <-ch.Done():
				case <-time.After(3 * time.Second):
					t.Fatalf("iteration %d: channel never ended", i)
				}
				c.mu.Lock()
				conns := append([]*fakeConn(nil), c.conns...)
				c.mu.Unlock()
				for _, fc := range conns {
					select {
					case <-fc.closed:
					case <-time.After(3 * time.Second):
						t.Fatalf("iteration %d (%s): a socket stayed open after the channel ended (openErr=%v)", i, exit, openErr.Load())
					}
				}
			}
		})
	}
}

// A connect that ignores its ctx and returns later: Close during Open returns
// at once, Open fails, and the late socket is closed.
func TestR116SweepLifecycle3OpenCloseDuringHungConnect(t *testing.T) {
	release := make(chan struct{})
	var late *fakeConn
	var mu sync.Mutex
	entered := make(chan struct{})
	ch := NewChannel(ChannelOptions{
		Connect: func(context.Context) (Conn, error) {
			close(entered)
			testwait.Recv(t, release)
			mu.Lock()
			late = newFakeConn()
			mu.Unlock()
			return late, nil
		},
		Decode: decodeFake, Reconnect: testReconnect(),
	})
	res := make(chan error, 1)
	go func() { res <- ch.Open(context.Background(), false) }()
	testwait.Recv(t, entered)
	ch.Close()
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("Open succeeded although Close ran during it")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Open ignored Close")
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		l := late
		mu.Unlock()
		if l != nil {
			select {
			case <-l.closed:
				return
			default:
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the late socket was never closed")
		}
		time.Sleep(time.Millisecond)
	}
}

// CheckpointRecorder: Pin before Record falls back to the live cursor, Record
// without a seq is a no-op, a second Pin supersedes the first and the first
// release does not clear the newer pin, Pin after the channel ended neither
// panics nor blocks, and Record / Pin / release race freely.
func TestR116SweepLifecycle3CheckpointRecorder(t *testing.T) {
	c := newConnector()
	ch := newTestChannel(t, c, nil)
	mustOpen(t, ch)
	rec := NewCheckpointRecorder(ch)

	rec.Record(Event{}) // no seq: ignored
	rel0 := rec.Pin()   // never recorded: pins the live cursor
	rel0()

	rec.Record(Event{HasSeq: true, Seq: 7})
	relA := rec.Pin()
	rec.Record(Event{HasSeq: true, Seq: 9})
	relB := rec.Pin()
	pinned := func() float64 {
		ch.mu.Lock()
		defer ch.mu.Unlock()
		if ch.pinned == nil {
			return -1
		}
		return ch.pinned.eventID
	}
	if pinned() != 9 {
		t.Fatalf("pinned = %v, want 9 (last pin wins)", pinned())
	}
	relA()
	relA()
	if pinned() != 9 {
		t.Fatalf("an older pin's release cleared the newer pin: %v", pinned())
	}
	relB()
	relB()
	if pinned() != -1 {
		t.Fatalf("pin not cleared by its own release: %v", pinned())
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				rec.Record(Event{HasSeq: true, Seq: float64(i*1000 + j)})
				rec.Pin()()
			}
		}(i)
	}
	wg.Wait()

	ch.Close()
	testwait.Recv(t, ch.Done())
	done := make(chan struct{})
	go func() { defer close(done); rec.Record(Event{HasSeq: true, Seq: 1}); rec.Pin()() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Pin after the channel ended blocked")
	}
}

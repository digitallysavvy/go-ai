package bridge

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// A Seal or Retire on another goroutine can stop the idle Emit worker between
// callEmit taking it and handing the part over: the guard.Worker then answers
// "stopped" without running the part. The part is delivered once on a fresh
// worker (the hand-written worker panicked sending on a closed channel; a bare
// substitution would have lost the part).
func TestR120mharnessDeliveryRetriesAPartOfAStoppedWorker(t *testing.T) {
	snap := gosnap.Take()
	ch := NewChannel(ChannelOptions{})
	d := NewDelivery(ch)
	var mu sync.Mutex
	var got []string
	emit := func(p harness.StreamPart) {
		mu.Lock()
		got = append(got, p.(*harness.TextDeltaPart).Delta)
		mu.Unlock()
	}
	d.callEmit(emit, &harness.TextDeltaPart{ID: "t", Delta: "a"})
	d.mu.Lock()
	old := d.w
	d.mu.Unlock()
	old.Close() // stopped under the delivery: d.w still points at it
	d.callEmit(emit, &harness.TextDeltaPart{ID: "t", Delta: "b"})
	d.mu.Lock()
	renewed := d.w != old
	d.stopWorkerLocked()
	d.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("delivered %v, want [a b] once each", got)
	}
	if !renewed {
		t.Fatal("the stopped worker was not replaced")
	}
	snap.Settled(t)
}

// The channel's ordered queue goroutine is rooted in the guard: a fault of the
// SDK's own bookkeeping in it is reported, and the work queued behind it still
// runs (queueDone starts the queue again), exactly once.
func TestR120mharnessQueueDoneRestartsTheQueue(t *testing.T) {
	snap := gosnap.Take()
	var reports atomic.Int64
	ch := NewChannel(ChannelOptions{OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) }})
	ran := make(chan int, 4)
	ch.qmu.Lock()
	ch.qRunning = true // a run just ended in a fault with these items still queued
	ch.queue = append(ch.queue, func() { ran <- 1 }, func() { ran <- 2 })
	ch.qmu.Unlock()
	ch.queueDone(&guard.Fault{What: "the channel queue", Kind: guard.Goexit})
	if a, b := <-ran, <-ran; a != 1 || b != 2 {
		t.Fatalf("queued work ran as %d, %d, want 1, 2", a, b)
	}
	for { // the restarted run ends and clears qRunning
		ch.qmu.Lock()
		running := ch.qRunning
		ch.qmu.Unlock()
		if !running {
			break
		}
		runtime.Gosched()
	}
	if reports.Load() != 1 {
		t.Fatalf("%d fault reports, want 1", reports.Load())
	}
	ch.queueDone(nil) // a normal end changes nothing
	snap.Settled(t)
}

type r120Conn struct{ closed atomic.Int32 }

func (c *r120Conn) Receive() ([]byte, error) { select {} }
func (c *r120Conn) Send([]byte) error        { return nil }
func (c *r120Conn) Close() error             { c.closed.Add(1); return nil }

// connectOnce (round 120: the connect goroutine became guard.CallIsolated): a
// generated matrix of what Connect does x when the open's context ends. Contract:
//   - Connect returns before ctx ends: its conn / error is the result; a fault
//     is the error (text pinned), reported nowhere else; nothing is closed;
//   - ctx ends while Connect runs: connectOnce returns the cause at once, never
//     waits for Connect; a conn Connect returns later is closed exactly once;
//     a fault of Connect after that is reported exactly once to OnBridgeError;
//   - ctx already done: Connect is not called.
func TestR120mharnessConnectOnceMatrix(t *testing.T) {
	kinds := []string{"conn", "error", "nothing", "panic", "goexit"}
	timings := []string{"returns-first", "ctx-ends-first", "ctx-done-on-entry"}
	cells := 0
	for _, kind := range kinds {
		for _, timing := range timings {
			cells++
			t.Run(kind+"/"+timing, func(t *testing.T) {
				snap := gosnap.Take()
				var reports atomic.Int64
				conn := &r120Conn{}
				var calls atomic.Int32
				entered := make(chan struct{})
				release := make(chan struct{})
				connectErr := errors.New("r120 connect error")
				fn := func(ctx context.Context) (Conn, error) {
					calls.Add(1)
					if timing == "ctx-ends-first" {
						close(entered)
						testwait.Recv(t, release)
					}
					switch kind {
					case "conn":
						return conn, nil
					case "error":
						return nil, connectErr
					case "nothing":
						return nil, nil
					case "panic":
						panic("r120 connect boom")
					}
					runtime.Goexit()
					return nil, nil
				}
				c := NewChannel(ChannelOptions{Connect: fn, OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) }})
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				cause := errors.New("r120 cause")
				if timing == "ctx-done-on-entry" {
					cancel(cause)
				}
				var got Conn
				var gotErr error
				done := make(chan struct{})
				go func() { defer close(done); got, gotErr = c.connectOnce(ctx) }()
				if timing == "ctx-ends-first" {
					testwait.Recv(t, entered)
					cancel(cause)
					testwait.Recv(t, done) // returns at once, without waiting for Connect
					close(release)
				} else {
					testwait.Recv(t, done)
				}
				switch timing {
				case "ctx-done-on-entry", "ctx-ends-first":
					if got != nil || !errors.Is(gotErr, cause) {
						t.Fatalf("got (%v, %v), want the cause", got, gotErr)
					}
					if timing == "ctx-done-on-entry" && calls.Load() != 0 {
						t.Fatal("Connect was called with a done context")
					}
				default:
					switch kind {
					case "conn":
						if got != Conn(conn) || gotErr != nil {
							t.Fatalf("got (%v, %v), want the conn", got, gotErr)
						}
					case "error":
						if got != nil || !errors.Is(gotErr, connectErr) {
							t.Fatalf("got (%v, %v), want Connect's error", got, gotErr)
						}
					case "nothing":
						if got != nil || gotErr == nil || !strings.Contains(gotErr.Error(), "no connection") {
							t.Fatalf("got (%v, %v), want the no-connection error", got, gotErr)
						}
					case "panic":
						if got != nil || gotErr == nil || !strings.Contains(gotErr.Error(), "connect panicked: r120 connect boom") {
							t.Fatalf("got (%v, %v), want the panic error", got, gotErr)
						}
					case "goexit":
						if got != nil || gotErr == nil || !strings.Contains(gotErr.Error(), "connect ended its goroutine (runtime.Goexit)") {
							t.Fatalf("got (%v, %v), want the Goexit error", got, gotErr)
						}
					}
				}
				// settle: the late effects of the abandoned call
				c.runners.stop()
				snap.Settled(t)
				wantClosed := int32(0)
				if kind == "conn" && timing == "ctx-ends-first" {
					wantClosed = 1
				}
				if n := conn.closed.Load(); n != wantClosed {
					t.Fatalf("conn closed %d times, want %d", n, wantClosed)
				}
				wantReports := int64(0)
				if timing == "ctx-ends-first" && (kind == "panic" || kind == "goexit") {
					wantReports = 1
				}
				if n := reports.Load(); n != wantReports {
					t.Fatalf("%d fault reports, want %d", n, wantReports)
				}
			})
		}
	}
	t.Logf("r120mharness connectOnce: %d cells", cells)
}

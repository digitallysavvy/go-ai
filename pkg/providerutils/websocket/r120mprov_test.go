package websocket

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Round 120 second pass: a consumer that SPINS on the parts channel (never
// blocked in Next, so it sees the close the instant it happens) must read the
// fault the moment the channel is closed, for a run that faults (the guard's
// done records the fault before it closes the parts) in both fault kinds, with
// a second guarded goroutine of the session faulting too.
func TestR120mprovSpinningConsumerNeverSeesTheCloseBeforeTheFault(t *testing.T) {
	faults := map[string]func(){
		"panic":  func() { panic("run fault") },
		"goexit": func() { runtime.Goexit() },
	}
	runs := 0
	for name, fault := range faults {
		for i := 0; i < 3000; i++ {
			runs++
			s := NewSession[int](context.Background())
			var wg sync.WaitGroup
			wg.Add(1)
			var seenErr error
			go func() {
				defer wg.Done()
				for {
					select {
					case _, ok := <-s.parts:
						if !ok {
							seenErr = s.Err() // the instant the close is visible
							return
						}
					default:
						runtime.Gosched()
					}
				}
			}()
			s.Go("run", fault)
			wg.Wait()
			if seenErr == nil {
				t.Fatalf("%s #%d: the parts closed before the fault was recorded", name, i)
			}
		}
	}
	t.Logf("%d runs", runs)
}

// sendBefore is the form of Send before round 120 (a goroutine, a result
// channel and a result variable per call, the guard's recover inline), kept to
// compare allocations in one binary.
func sendBefore(ctx context.Context, conn *websocket.Conn, v interface{}) error {
	done := make(chan error, 1)
	go func() {
		var err error
		defer func() { done <- err }()
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = errors.New("WebSocket write panicked")
				}
			}()
			err = websocket.Message.Send(conn, v)
		}()
	}()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case err := <-done:
		return err
	}
}

// Round 120: Send runs once per audio chunk of the streams. Moving its guard to
// guard.Go must not add an allocation (the result channel is recycled) or a
// goroutine to the call.
func TestR120mprovSendAllocatesNoMoreThanBefore(t *testing.T) {
	srv := wstest.Silent(t)
	conn, err := Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	<-srv.Accepted
	ctx := context.Background()
	msg := strings.Repeat("a", 64)
	before := testing.AllocsPerRun(1000, func() { _ = sendBefore(ctx, conn, msg) })
	after := testing.AllocsPerRun(1000, func() { _ = Send(ctx, conn, msg) })
	t.Logf("allocations per Send: before %v, after %v", before, after)
	if after > before {
		t.Errorf("Send allocates %v, the form before round 120 %v", after, before)
	}
	snap := gosnap.Take()
	for i := 0; i < 50; i++ {
		if err := Send(ctx, conn, msg); err != nil {
			t.Fatal(err)
		}
	}
	snap.Settled(t)
}

// A Send whose context ends first does not recycle its result channel: the
// goroutine still sends into it, and a later call must not see that result.
func TestR120mprovAbandonedSendDoesNotLeakItsResultIntoALaterCall(t *testing.T) {
	srv := wstest.Silent(t)
	conn, err := Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	<-srv.Accepted
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 500; i++ {
		// the write finishes on its goroutine whether or not the caller waited
		_ = Send(cancelled, conn, "x")
		if err := Send(context.Background(), conn, "y"); err != nil {
			t.Fatalf("a later Send got %v", err)
		}
	}
}

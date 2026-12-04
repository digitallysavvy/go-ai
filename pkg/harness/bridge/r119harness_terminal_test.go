package bridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Class "a faulted run publishes a clean end" (round 119): a fault of the
// caller's Conn in the reader or heartbeat goroutine, after the last real
// event, ends the channel with a failure reason (never "closed", the reason of
// a host-initiated close) once the reconnect budget is gone, for a consumer
// that was already waiting on OnClose.
func TestR119harnessBridgeReaderFaultIsNeverACleanClose(t *testing.T) {
	for _, target := range []string{"Receive", "Ping", "BytesRead"} {
		for _, f := range r118Faults {
			t.Run(target+"/"+f.name, func(t *testing.T) {
				var fired atomic.Int32
				conns := newConnector()
				var n atomic.Int32
				connect := func(context.Context) (Conn, error) {
					if n.Add(1) > 1 {
						return nil, errors.New("gone")
					}
					c, _ := conns.connect(context.Background())
					return &r118FaultConn{fakeConn: c.(*fakeConn), target: target, fault: f.do, fired: &fired}, nil
				}
				tick := make(chan time.Time)
				opts := ChannelOptions{Connect: connect, Decode: decodeFake, Reconnect: testReconnect(), KeepAlive: -1}
				if target != "Receive" {
					opts.KeepAlive = time.Hour
				}
				ch := NewChannel(opts)
				if target != "Receive" {
					ch.newTicker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
				}
				reason := make(chan string, 1)
				var once sync.Once
				ch.OnClose(func(_ int, r string) { once.Do(func() { reason <- r }) })
				if err := ch.Open(context.Background(), false); err != nil {
					t.Fatal(err)
				}
				if target != "Receive" {
					go func() {
						for i := 0; i < 8; i++ {
							select {
							case tick <- time.Now():
							case <-time.After(5 * time.Second):
								return
							}
						}
					}()
				}
				select {
				case r := <-reason:
					if r == CloseReasonClosed {
						t.Fatalf("a faulted connection closed as a clean close (%q)", r)
					}
				case <-time.After(30 * time.Second): // failure net only
					t.Fatal("HANG: the channel never ended")
				}
				ch.Close()
			})
		}
	}
}

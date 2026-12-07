package websocket

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A plain x/net Close writes its close frame under the write lock a blocked
// data write holds, and closes the socket only after that: CloseConn and
// Session.Close return within CloseTimeout (+ slack) instead of never.
func TestR111wscloseCloseConnBehindBlockedWrite(t *testing.T) {
	for _, name := range []string{"CloseConn", "Session.Close"} {
		t.Run(name, func(t *testing.T) {
			conn, watched := r111port2DeafWatched(t)
			go func() { _ = Send(context.Background(), conn, strings.Repeat("a", 16<<20)) }()
			for deadline := time.Now().Add(30 * time.Second); !watched.inWrite.Load(); { // the write is in the kernel
				if time.Now().After(deadline) {
					t.Fatal("the write never started")
				}
				time.Sleep(10 * time.Millisecond)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if name == "CloseConn" {
					_ = CloseConn(conn)
					return
				}
				s := NewSession[int](context.Background())
				s.SetConn(conn)
				_ = s.Close()
			}()
			select {
			case <-done:
			case <-time.After(CloseTimeout + 8*time.Second):
				t.Fatal("close blocked behind the pending write")
			}
		})
	}
}

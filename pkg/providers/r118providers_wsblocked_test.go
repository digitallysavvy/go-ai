package providers_test

// Round 118: how the "server stops reading" cells of TestConformanceWS know the
// client's write is blocked. Until round 117 the cell inferred it from the
// source going quiet for a window of time; on a loaded host a client that is
// merely not scheduled looks quiet too, and a slow client looked vacuous. The
// cell now needs the positive observation: a goroutine of this process parked
// in the network poller inside a socket write (state "IO wait" in the write
// path), which a descheduled goroutine never shows (it is "runnable").

import (
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

// confWSWriteBlocked reports whether a client goroutine is parked in the
// netpoller inside a socket write. Goroutines of the canned server (which
// never blocks in a write) are ignored.
func confWSWriteBlocked() bool {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	return confWSWriteBlockedIn(string(buf))
}

func confWSWriteBlockedIn(dump string) bool {
	for _, g := range strings.Split(dump, "\n\n") {
		head, _, _ := strings.Cut(g, "\n")
		if !strings.Contains(head, "[IO wait") {
			continue
		}
		if !strings.Contains(g, "internal/poll.(*FD).Write(") && !strings.Contains(g, "internal/poll.(*FD).Writev(") {
			continue
		}
		if strings.Contains(g, "conformance_ws_servers_test.go") {
			continue
		}
		return true
	}
	return false
}

func TestR118providersWSWriteBlockedObservation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		peer <- c // accepted and never read
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	pc := <-peer
	defer pc.Close()
	if confWSWriteBlocked() {
		t.Fatal("a write was reported blocked before any write")
	}
	// descheduled / waiting goroutines are not "blocked in a write"
	idle := make(chan struct{})
	go func() { <-idle }()
	if confWSWriteBlocked() {
		t.Fatal("a goroutine waiting on a channel was reported blocked in a write")
	}
	close(idle)
	done := make(chan struct{})
	go func() {
		defer close(done)
		chunk := make([]byte, 1<<20)
		for {
			if _, err := c.Write(chunk); err != nil {
				return
			}
		}
	}()
	// work-bounded: poll until the observation holds (the writer must block
	// once the peer's buffers are full); a hang net, not an assertion on time
	deadline := time.Now().Add(60 * time.Second)
	for !confWSWriteBlocked() {
		if time.Now().After(deadline) {
			t.Fatal("no goroutine was ever observed blocked in a socket write")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = c.Close()
	<-done
}

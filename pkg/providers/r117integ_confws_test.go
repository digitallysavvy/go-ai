package providers_test

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestR117integConfWSWriterBlockedIsWorkBounded: the "server stops reading"
// cells of TestConformanceWS wait for the client's write to block. Round 117
// saw them report VACUOUS for deepgram / elevenlabs / gateway speech on a
// loaded host: the speech-text source fills the buffers in about 1,200 pulls
// of 513 bytes, which took longer than the old 4 s wall-clock deadline. The
// wait is now bounded by bytes taken, not by time:
//   - a client that pulls slowly (here 1,500 small pulls spread over more than
//     the old deadline) and then blocks is judged blocked, never vacuous;
//   - a client that keeps taking text without blocking is reported as
//     buffering once it passed confWSFillBound bytes.
func TestR117integConfWSWriterBlockedIsWorkBounded(t *testing.T) {
	run := func(text bool, pulls int, pause time.Duration) (bool, string, int64) {
		a := newConfWSAudio("endless")
		r := &confWSRun{call: &confWSCall{audio: a}}
		next := func(ctx context.Context) error { _, err := a.Next(ctx); return err }
		if text {
			src := &confWSText{a: a}
			next = func(ctx context.Context) error { _, err := src.Next(ctx); return err }
		}
		ctx, cancel := context.WithCancel(context.Background())
		// A client that stops pulling because its write is blocked behind a
		// peer that never reads: after its pulls it writes into an unread
		// socket (round 118: the verdict needs the blocked write itself).
		var conn net.Conn
		var peer net.Conn
		if pulls >= 0 {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			acc := make(chan net.Conn, 1)
			go func() { c, _ := ln.Accept(); acc <- c }()
			if conn, err = net.Dial("tcp", ln.Addr().String()); err != nil {
				t.Fatal(err)
			}
			peer = <-acc
			defer func() { _ = peer.Close() }()
		}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; pulls < 0 || i < pulls; i++ {
				if err := next(ctx); err != nil {
					return
				}
				if pause > 0 {
					time.Sleep(pause)
				}
			}
			if conn != nil {
				_, _ = conn.Write(make([]byte, 256<<20)) // blocks: the peer never reads
			}
		}()
		if conn != nil {
			defer func() { _ = conn.Close() }()
		}
		ok, why := r.waitWriterBlocked()
		cancel()
		a.Cancel(nil)
		if conn != nil {
			_ = conn.Close() // ends the blocked write
		}
		wg.Wait()
		return ok, why, a.n.Load()
	}

	// slow but finite: 1,500 pulls 3 ms apart (at least 4.5 s, more than the
	// old 4 s deadline). A host that starves the puller for the stability
	// window ends the wait earlier, which is "blocked" as well: never vacuous.
	if ok, why, n := run(true, 1500, 3*time.Millisecond); !ok {
		t.Errorf("a slow client that blocks after %d pulls was judged vacuous: %s", n, why)
	}

	// never blocks: reported as buffering after the byte bound, not hung
	// (audio chunks of 512 KiB: 33 pulls; the text form of the same check
	// would allocate 32,000 audio-sized buffers)
	ok, why, n := run(false, -1, 0)
	if ok {
		t.Fatalf("a client that never blocks (%d pulls) was judged blocked", n)
	}
	if !strings.Contains(why, "keeps buffering") {
		t.Errorf("unbounded client: %q, want the buffering verdict", why)
	}
}

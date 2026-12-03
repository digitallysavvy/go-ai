//go:build !windows

package mcp

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

const r116sl3Wait = 4 * time.Second

func r116sl3ScanGoroutines() int {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for _, blk := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(blk, "(*StdioTransport).scanMessage") || strings.Contains(blk, "(*StdioTransport).Receive") {
			n++
		}
	}
	return n
}

func r116sl3NoScanGoroutines(t *testing.T, what string) {
	t.Helper()
	deadline := time.Now().Add(r116sl3Wait)
	for r116sl3ScanGoroutines() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%s: scan / receive goroutines left: %d", what, r116sl3ScanGoroutines())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The scan field is the single in-flight read of the child's stdout. Cells:
// a Receive abandoned by ctx, then Receive again (it must take the SAME read,
// not start a second one), then Close; a second concurrent Receive; a
// reconnect after Close must not see the old read.
func TestR116SweepLifecycle3StdioScan(t *testing.T) {
	newCat := func(t *testing.T) *StdioTransport {
		tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/cat"})
		if err := tr.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		return tr
	}
	inflight := func(tr *StdioTransport) bool {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return tr.scan != nil
	}
	t.Run("abandoned-twice-then-close", func(t *testing.T) {
		tr := newCat(t)
		var first *stdioRead
		for i := 0; i < 3; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			_, err := tr.Receive(ctx)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Receive #%d = %v", i, err)
			}
			tr.mu.Lock()
			ch := tr.scan
			tr.mu.Unlock()
			if ch == nil {
				t.Fatal("no read in flight after an abandoned Receive")
			}
			if first == nil {
				first = ch
			} else if ch != first {
				t.Fatal("a second read was started while the first was in flight")
			}
		}
		done := make(chan error, 1)
		go func() { _, err := tr.Receive(context.Background()); done <- err }()
		if err := tr.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Receive in flight at Close returned no error")
			}
		case <-time.After(r116sl3Wait):
			t.Fatal("Receive in flight at Close never returned")
		}
		if _, err := tr.Receive(context.Background()); err == nil {
			t.Fatal("Receive after Close succeeded")
		}
		_ = tr.Close()
		r116sl3NoScanGoroutines(t, "close")
	})
	t.Run("two-concurrent-receivers-close", func(t *testing.T) {
		tr := newCat(t)
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { _, err := tr.Receive(context.Background()); errs <- err }()
		}
		for deadline := time.Now().Add(r116sl3Wait); r116sl3ScanGoroutines() < 3 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		_ = tr.Close()
		for i := 0; i < 2; i++ {
			select {
			case <-errs:
			case <-time.After(r116sl3Wait):
				t.Fatalf("receiver %d never returned after Close", i)
			}
		}
		r116sl3NoScanGoroutines(t, "two receivers")
	})
	t.Run("message-after-abandon-consumed-once-scan-cleared", func(t *testing.T) {
		tr := newCat(t)
		defer func() { _ = tr.Close() }()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := tr.Receive(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		msg, _ := CreateNotification("ping", nil)
		if err := tr.Send(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		m, err := tr.Receive(context.Background())
		if err != nil || m.Method != "ping" {
			t.Fatalf("%+v %v", m, err)
		}
		if inflight(tr) {
			t.Fatal("scan still set after its result was consumed")
		}
	})
	t.Run("reconnect-after-close-does-not-reuse-old-read", func(t *testing.T) {
		tr := newCat(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = tr.Receive(ctx)
		_ = tr.Close()
		if err := tr.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tr.Close() }()
		if inflight(tr) {
			t.Fatal("Connect kept the old read")
		}
		msg, _ := CreateNotification("pong", nil)
		if err := tr.Send(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		m, err := tr.Receive(context.Background())
		if err != nil || m.Method != "pong" {
			t.Fatalf("%+v %v", m, err)
		}
	})
	t.Run("peer-exit-wakes-both-receivers", func(t *testing.T) {
		tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/sh", Args: []string{"-c", "read x"}})
		if err := tr.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tr.Close() }()
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { _, err := tr.Receive(context.Background()); errs <- err }()
		}
		for deadline := time.Now().Add(r116sl3Wait); r116sl3ScanGoroutines() < 3 && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		msg, _ := CreateNotification("go", nil)
		_ = tr.Send(context.Background(), msg)
		for i := 0; i < 2; i++ {
			select {
			case <-errs:
			case <-time.After(r116sl3Wait):
				t.Fatalf("receiver %d never returned after the peer exited", i)
			}
		}
	})
}

// A session callback that panics on a background goroutine (the inbound GET
// stream) must not end the process: it is reported through OnError.
func TestR116SweepLifecycle3HTTPSessionCallbackBackground(t *testing.T) {
	got := make(chan error, 4)
	tr := NewHTTPTransport(HTTPTransportConfig{
		URL:               "http://127.0.0.1:1/",
		OnSessionIDChange: func(string) { panic("id change") },
		OnSessionExpired:  func(string) { panic("expired") },
		OnError:           func(err error) { got <- err },
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr.setSessionIDVia("a", tr.bg.callback)
		tr.expireSessionIDVia("a", tr.bg.callback)
	}()
	select {
	case <-done:
	case <-time.After(r116sl3Wait):
		t.Fatal("callback goroutine blocked")
	}
	if len(got) != 3 { // id change, id cleared, expired
		t.Fatalf("OnError reports = %d, want 3", len(got))
	}
	if e := <-got; !strings.Contains(e.Error(), "panicked") {
		t.Fatalf("report = %v", e)
	}
}

// runtime.Goexit in OnError ends the scan goroutine: the waiting Receive must
// still return (an error), not block on a read that never completes.
func TestR116SweepLifecycle3StdioOnErrorGoexit(t *testing.T) {
	tr := NewStdioTransport(StdioTransportConfig{
		Command: "/bin/sh", Args: []string{"-c", `echo notjson; read l`},
		OnError: func(error) { runtime.Goexit() },
	})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	res := make(chan error, 1)
	go func() { _, err := tr.Receive(context.Background()); res <- err }()
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("Receive returned no error")
		}
	case <-time.After(r116sl3Wait):
		t.Fatal("Receive blocked after OnError called runtime.Goexit")
	}
}

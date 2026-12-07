//go:build !windows

package mcp

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

// Round 116 lifecycle sweep for StdioTransport: peer exit (with and without a
// final frame), Close during each state, blocked writes, cancelled sends.

func r116stdio(t *testing.T, script string) *StdioTransport {
	t.Helper()
	tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/sh", Args: []string{"-c", script}})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return tr
}

func r116recv(t *testing.T, tr *StdioTransport, what string) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() { _, err := tr.Receive(context.Background()); ch <- err }()
	select {
	case err := <-ch:
		return err
	case <-time.After(4 * time.Second):
		t.Fatalf("%s: Receive blocked", what)
		return nil
	}
}

func r116closeTwice(t *testing.T, tr *StdioTransport, what string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		ch := make(chan struct{})
		go func() { _ = tr.Close(); close(ch) }()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: Close #%d blocked", what, i+1)
		}
	}
	if tr.IsConnected() {
		t.Fatalf("%s: still connected after Close", what)
	}
}

// r116reaped reports that the child was waited for (no zombie, no running child).
func r116reaped(t *testing.T, tr *StdioTransport, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tr.mu.Lock()
		cmd := tr.cmd
		tr.mu.Unlock()
		if cmd != nil && cmd.ProcessState != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: child process not reaped", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestR116SweepLifecycleStdio(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"exit-without-frame", func(t *testing.T) {
			tr := r116stdio(t, "exit 0")
			if err := r116recv(t, tr, "exit"); err != io.EOF {
				t.Fatalf("Receive after child exit = %v, want io.EOF", err)
			}
			// a send after the exit fails at once (not blocked, not nil)
			deadline := time.Now().Add(3 * time.Second)
			for tr.IsConnected() && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			msg, _ := CreateRequest(uint64(1), "ping", nil)
			if err := tr.Send(ctx, msg); err == nil {
				t.Fatal("Send to an exited child succeeded")
			}
			r116closeTwice(t, tr, "exit")
			r116reaped(t, tr, "exit")
		}},
		{"exit-after-partial-frame", func(t *testing.T) {
			tr := r116stdio(t, `printf '{"jsonrpc":"2.0","id":1'; exit 0`)
			if err := r116recv(t, tr, "partial"); err != io.EOF {
				t.Fatalf("Receive after a partial frame and exit = %v, want io.EOF", err)
			}
			r116closeTwice(t, tr, "partial")
			r116reaped(t, tr, "partial")
		}},
		{"exit-after-final-frame", func(t *testing.T) {
			tr := r116stdio(t, `printf '{"jsonrpc":"2.0","id":1,"result":{}}\n'; exit 0`)
			ch := make(chan error, 1)
			go func() {
				m, err := tr.Receive(context.Background())
				if err == nil && m == nil {
					err = io.ErrUnexpectedEOF
				}
				ch <- err
			}()
			select {
			case err := <-ch:
				if err != nil {
					t.Fatalf("final frame lost: %v", err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("blocked")
			}
			if err := r116recv(t, tr, "after final"); err != io.EOF {
				t.Fatalf("second Receive = %v, want io.EOF", err)
			}
			r116closeTwice(t, tr, "final")
		}},
		{"close-during-receive", func(t *testing.T) {
			tr := r116stdio(t, "exec sleep 30")
			ch := make(chan error, 1)
			go func() { _, err := tr.Receive(context.Background()); ch <- err }()
			time.Sleep(30 * time.Millisecond)
			r116closeTwice(t, tr, "close-during-receive")
			select {
			case err := <-ch:
				if err == nil {
					t.Fatal("Receive returned nil after Close")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("Receive still blocked after Close")
			}
			r116reaped(t, tr, "close-during-receive")
		}},
		{"close-child-ignores-term", func(t *testing.T) {
			tr := r116stdio(t, "trap '' TERM HUP INT; while :; do sleep 1; done")
			r116closeTwice(t, tr, "ignores-term")
			r116reaped(t, tr, "ignores-term")
		}},
		{"send-blocked-then-ctx-cancel", func(t *testing.T) {
			tr := r116stdio(t, "exec sleep 30") // never reads stdin
			big := strings.Repeat("x", 4<<20)
			msg, _ := CreateRequest(uint64(1), "ping", map[string]interface{}{"p": big})
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel()
			ch := make(chan error, 1)
			go func() { ch <- tr.Send(ctx, msg) }()
			select {
			case err := <-ch:
				if err == nil {
					t.Fatal("blocked send returned nil")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("Send ignored its context")
			}
			// the next send fails at once instead of interleaving or hanging
			ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel2()
			small, _ := CreateRequest(uint64(2), "ping", nil)
			ch2 := make(chan error, 1)
			go func() { ch2 <- tr.Send(ctx2, small) }()
			select {
			case <-ch2:
			case <-time.After(4 * time.Second):
				t.Fatal("next Send after a cancelled one blocked")
			}
			r116closeTwice(t, tr, "send-cancel")
			r116reaped(t, tr, "send-cancel")
		}},
		{"close-during-blocked-send", func(t *testing.T) {
			tr := r116stdio(t, "exec sleep 30")
			big := strings.Repeat("x", 4<<20)
			msg, _ := CreateRequest(uint64(1), "ping", map[string]interface{}{"p": big})
			ch := make(chan error, 1)
			go func() { ch <- tr.Send(context.Background(), msg) }()
			time.Sleep(50 * time.Millisecond)
			r116closeTwice(t, tr, "close-during-send")
			select {
			case err := <-ch:
				if err == nil {
					t.Fatal("Send returned nil after Close")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("Send still blocked after Close")
			}
			r116reaped(t, tr, "close-during-send")
		}},
		{"connect-missing-binary", func(t *testing.T) {
			tr := NewStdioTransport(StdioTransportConfig{Command: "/nonexistent/binary-r116"})
			for i := 0; i < 2; i++ {
				if err := tr.Connect(context.Background()); err == nil {
					t.Fatal("Connect to a missing binary succeeded")
				}
			}
			r116closeTwice(t, tr, "missing")
		}},
		{"reconnect-after-close", func(t *testing.T) {
			tr := r116stdio(t, "exec sleep 30")
			r116closeTwice(t, tr, "first")
			if err := tr.Connect(context.Background()); err != nil {
				t.Fatalf("Connect after Close: %v", err)
			}
			r116closeTwice(t, tr, "second")
			r116reaped(t, tr, "second")
		}},
		{"garbage-then-frame", func(t *testing.T) {
			tr := r116stdio(t, `printf 'log line\n\n{"jsonrpc":"2.0","id":1,"result":{}}\n'; exec sleep 30`)
			ch := make(chan error, 1)
			go func() {
				m, err := tr.Receive(context.Background())
				if err == nil && m == nil {
					err = io.ErrUnexpectedEOF
				}
				ch <- err
			}()
			select {
			case err := <-ch:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("blocked")
			}
			r116closeTwice(t, tr, "garbage")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := r116mcpGoroutines()
			c.run(t)
			r116mcpWaitNoNew(t, before, c.name)
		})
	}
}

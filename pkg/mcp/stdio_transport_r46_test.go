package mcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TS StdioMCPTransport.send throws MCPClientError("StdioClientTransport not
// connected") before start(). Go keeps *TransportError reachable for callers
// that match it with errors.As.
// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > send > should throw error if transport is not connected
func TestStdioTransportSendNotConnectedUsesTSError(t *testing.T) {
	transport := NewStdioTransport(StdioTransportConfig{Command: "unused"})
	err := transport.Send(context.Background(), &MCPMessage{JSONRpc: "2.0", Method: "ping"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if got, want := err.Error(), "StdioClientTransport not connected"; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
	var clientErr *MCPClientError
	if !errors.As(err, &clientErr) {
		t.Fatalf("expected *MCPClientError, got %T", err)
	}
	var transportErr *TransportError
	if !errors.As(err, &transportErr) {
		t.Fatalf("expected *TransportError to stay reachable, got %T", err)
	}
}

// TS close() aborts the child and returns without waiting for it. Go waits
// for the child, but a grandchild that keeps the stderr pipe open must not
// hold Close (and the transport lock) until it exits.
func TestStdioTransportCloseDoesNotWaitForGrandchildStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	var stderr bytes.Buffer
	started := make(chan struct{})
	var startedOnce sync.Once
	transport := NewStdioTransport(StdioTransportConfig{
		Command: "/bin/sh",
		Args:    []string{"-c", "sleep 6 & echo started; exec cat"},
		Stderr:  &lockedWriter{w: &stderr},
		OnError: func(error) { startedOnce.Do(func() { close(started) }) },
	})
	if err := transport.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Wait until the shell has started the grandchild: its "started" line
	// is not JSON-RPC and reaches OnError.
	go func() { _, _ = transport.Receive(context.Background()) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("child never started")
	}
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- transport.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Close blocked on the grandchild's stderr")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Close took %s", elapsed)
	}
}

// The bounded Close must not trade the block for a leak: when it returns, the
// child has been reaped and os/exec's stderr copy goroutine has stopped, even
// though a grandchild still holds the stderr pipe.
func TestStdioTransportCloseReapsChildAndStopsStderrCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	var stderr bytes.Buffer
	started := make(chan struct{})
	var startedOnce sync.Once
	// The copy goroutines are told apart by identity: other tests of this
	// binary may have left os/exec copy goroutines of their own (a lifecycle
	// test's grandchild that holds a pipe), and the full dump can be larger
	// than any fixed buffer, so it is read whole (r46AllStacks).
	before := r46ExecCopyGoroutines()
	transport := NewStdioTransport(StdioTransportConfig{
		Command: "/bin/sh",
		Args:    []string{"-c", "sleep 6 & echo started; exec cat"},
		Stderr:  &lockedWriter{w: &stderr},
		OnError: func(error) { startedOnce.Do(func() { close(started) }) },
	})
	if err := transport.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = transport.Receive(context.Background()) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("child never started")
	}
	cmd := transport.cmd
	// os/exec starts the copy goroutine in cmd.Start, but it has no
	// writerDescriptor frame until it has been scheduled: wait, bounded, for
	// one that is new since the snapshot instead of reading one dump.
	mine := map[int]bool{}
	if !waitFor(10*time.Second, func() bool {
		for id := range r46ExecCopyGoroutines() {
			if _, old := before[id]; !old {
				mine[id] = true
			}
		}
		return len(mine) > 0
	}) {
		t.Fatal("precondition: no os/exec stderr copy goroutine of this transport appeared within 10s")
	}
	if err := transport.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if cmd.ProcessState == nil {
		t.Fatal("Close returned before the child was reaped")
	}
	for id, text := range r46ExecCopyGoroutines() {
		if mine[id] {
			t.Fatalf("stderr copy goroutine still running after Close:\n%s", text)
		}
	}
}

// r46CopyFrame is the frame of os/exec's goroutine that copies a child's
// output into a non-file writer.
const r46CopyFrame = "os/exec.(*Cmd).writerDescriptor"

// r46ExecCopyGoroutines returns the os/exec copy goroutines by id, with their
// stacks.
func r46ExecCopyGoroutines() map[int]string {
	out := map[int]string{}
	for _, blk := range strings.Split(r46AllStacks(), "\n\n") {
		if !strings.HasPrefix(blk, "goroutine ") || !strings.Contains(blk, r46CopyFrame) {
			continue
		}
		rest := strings.TrimPrefix(blk, "goroutine ")
		if i := strings.IndexByte(rest, ' '); i > 0 {
			if id, err := strconv.Atoi(rest[:i]); err == nil {
				out[id] = blk
			}
		}
	}
	return out
}

// r46AllStacks is the whole goroutine dump, never cut at a buffer size.
func r46AllStacks() string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return string(buf[:n])
		}
		buf = make([]byte, 2*len(buf))
	}
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

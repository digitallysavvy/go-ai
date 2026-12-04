//go:build unix

package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// L2 (round 116): StdioTransport.Close ended the direct child only; a
// grandchild (npx -> node) kept running. The test binary re-executes itself:
// with R116_GRANDCHILD=parent it starts a grandchild (R116_GRANDCHILD=leaf,
// which sleeps) and prints both pids; no shell shim.
func TestMain(m *testing.M) {
	r117ChildMain()
	switch os.Getenv("R116_GRANDCHILD") {
	case "leaf":
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "parent":
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "R116_GRANDCHILD=leaf")
		if err := c.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Printf("%d %d\n", os.Getpid(), c.Process.Pid)
		// The parent speaks no MCP: it waits to be killed.
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func r116alive(pid int) bool {
	// A zombie still answers signal 0: read the state instead.
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func r116waitGone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r116alive(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("%s (pid %d) still running after Close", what, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func r116startTree(t *testing.T) (*StdioTransport, int, int) {
	t.Helper()
	tr := NewStdioTransport(StdioTransportConfig{Command: os.Args[0], Env: []string{"R116_GRANDCHILD=parent"}})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	out := tr.stdout
	tr.mu.Unlock()
	buf := make([]byte, 64)
	n, err := out.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	var parent, leaf int
	if _, err := fmt.Sscanf(string(buf[:n]), "%d %d", &parent, &leaf); err != nil {
		t.Fatalf("pids %q: %v", buf[:n], err)
	}
	t.Cleanup(func() { _ = syscall.Kill(leaf, syscall.SIGKILL); _ = syscall.Kill(parent, syscall.SIGKILL) })
	return tr, parent, leaf
}

func TestR116SweepLifecycle2aStdioGrandchild(t *testing.T) {
	t.Run("close", func(t *testing.T) {
		tr, parent, leaf := r116startTree(t)
		_ = tr.Close()
		r116waitGone(t, "child", parent)
		r116waitGone(t, "grandchild", leaf)
	})
	t.Run("close-after-cancelled-receive-and-send", func(t *testing.T) {
		tr, parent, leaf := r116startTree(t)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); _, _ = tr.Receive(ctx) }()
		cancel()
		<-done
		if err := tr.Send(ctx, &MCPMessage{}); err == nil {
			t.Log("send on a cancelled ctx succeeded")
		}
		_ = tr.Close()
		r116waitGone(t, "child", parent)
		r116waitGone(t, "grandchild", leaf)
	})
	t.Run("close-concurrent-with-receive", func(t *testing.T) {
		tr, parent, leaf := r116startTree(t)
		done := make(chan struct{})
		go func() { defer close(done); _, _ = tr.Receive(context.Background()) }()
		_ = tr.Close()
		<-done
		r116waitGone(t, "child", parent)
		r116waitGone(t, "grandchild", leaf)
	})
	t.Run("close-twice", func(t *testing.T) {
		tr, parent, leaf := r116startTree(t)
		_ = tr.Close()
		_ = tr.Close()
		r116waitGone(t, "child", parent)
		r116waitGone(t, "grandchild", leaf)
	})
}

// A Receive whose ctx is cancelled returns at once (it used to wait for the
// child's next line, or for Close); the read stays in flight and the next
// Receive takes its message: nothing is lost, no two reads overlap.
func TestR116SweepLifecycle2aStdioReceiveCtx(t *testing.T) {
	tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/cat"})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		done := make(chan error, 1)
		go func() { _, err := tr.Receive(ctx); done <- err }()
		select {
		case err := <-done:
			if err != context.Canceled {
				t.Fatalf("Receive on a cancelled ctx = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Receive ignores a cancelled ctx")
		}
	}
	msg, err := CreateNotification("ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	got := make(chan *MCPMessage, 1)
	go func() { m, _ := tr.Receive(context.Background()); got <- m }()
	select {
	case m := <-got:
		if m == nil || m.Method != "ping" {
			t.Fatalf("message after cancelled receives = %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the message sent after cancelled receives was lost")
	}
}

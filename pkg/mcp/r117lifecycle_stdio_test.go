//go:build unix

package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Round 117, slice lifecycle: the stdio process-group kill as a generated
// matrix, child shape x end-of-life action. Contract: after Close (in any
// state the transport reached) neither the child nor any member of its process
// group is running, Close returns within a bound, no goroutine of the
// transport is left, and a transport whose child already exited still ends the
// rest of the group on Close.
//
// The test binary re-executes itself (TestMain calls r117ChildMain first).

// r117ChildMain runs the child shapes. R117_SHAPE=leaf|child.
//
//	R117_IGN   comma list of signals to ignore: term,hup,int,pipe
//	R117_GC    "inherit" | "detached": start a grandchild whose stdout/stderr is the
//	           child's own or /dev/null
//	R117_END   "stay" | "exit" | "closestdout" | "slow": what the child does after
//	           printing the pids ("slow": on TERM wait 3 s, then exit)
func r117ChildMain() {
	shape := os.Getenv("R117_SHAPE")
	if shape == "" {
		return
	}
	for _, s := range strings.Split(os.Getenv("R117_IGN"), ",") {
		switch s {
		case "term":
			signal.Ignore(syscall.SIGTERM)
		case "hup":
			signal.Ignore(syscall.SIGHUP)
		case "int":
			signal.Ignore(syscall.SIGINT)
		case "pipe":
			signal.Ignore(syscall.SIGPIPE)
		}
	}
	if shape == "leaf" {
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	gc := 0
	if mode := os.Getenv("R117_GC"); mode != "" {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "R117_SHAPE=leaf")
		if mode == "inherit" {
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
		}
		if err := c.Start(); err != nil {
			os.Exit(3)
		}
		gc = c.Process.Pid
	}
	fmt.Printf("R117PIDS %d %d\n", os.Getpid(), gc)
	switch os.Getenv("R117_END") {
	case "exit":
		os.Exit(0)
	case "closestdout":
		_ = os.Stdout.Close()
		_ = syscall.Close(1)
	case "slow":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		<-ch
		time.Sleep(3 * time.Second)
		os.Exit(0)
	}
	time.Sleep(10 * time.Minute)
	os.Exit(0)
}

type r117Shape struct {
	name string
	env  []string
	// exits: the child ends by itself after printing its pids.
	exits bool
	// stdoutOpen: a member of the group still holds the transport's stdout, so
	// the transport sees no EOF while the group lives.
	stdoutOpen bool
}

func r117Shapes() []r117Shape {
	return []r117Shape{
		{name: "plain", env: []string{"R117_END=stay"}, stdoutOpen: true},
		{name: "grandchild-inherits-stdout", env: []string{"R117_GC=inherit", "R117_END=stay"}, stdoutOpen: true},
		{name: "grandchild-detached-stdout", env: []string{"R117_GC=detached", "R117_END=stay"}, stdoutOpen: true},
		{name: "ignores-term-hup-int-pipe", env: []string{"R117_GC=inherit", "R117_END=stay", "R117_IGN=term,hup,int,pipe"}, stdoutOpen: true},
		{name: "slow-exit-on-term", env: []string{"R117_GC=inherit", "R117_END=slow", "R117_IGN=hup"}, stdoutOpen: true},
		{name: "closed-stdout", env: []string{"R117_GC=detached", "R117_END=closestdout"}},
		{name: "child-exits-grandchild-detached", env: []string{"R117_GC=detached", "R117_END=exit"}, exits: true},
		{name: "child-exits-grandchild-inherits", env: []string{"R117_GC=inherit", "R117_END=exit"}, exits: true, stdoutOpen: true},
	}
}

func r117Start(t *testing.T, sh r117Shape) (tr *StdioTransport, child, gc int) {
	t.Helper()
	env := append([]string{"R117_SHAPE=child"}, sh.env...)
	tr = NewStdioTransport(StdioTransportConfig{Command: os.Args[0], Env: env})
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	out := tr.stdout
	tr.mu.Unlock()
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := out.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				break
			}
			line = append(line, b[0])
		}
		if err != nil {
			t.Fatalf("pids %q: %v", line, err)
		}
	}
	if _, err := fmt.Sscanf(string(line), "R117PIDS %d %d", &child, &gc); err != nil {
		t.Fatalf("pids %q: %v", line, err)
	}
	t.Cleanup(func() {
		if gc > 0 {
			_ = syscall.Kill(gc, syscall.SIGKILL)
		}
		_ = syscall.Kill(-child, syscall.SIGKILL)
		_ = syscall.Kill(child, syscall.SIGKILL)
	})
	return
}

func r117Alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func r117Gone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for r117Alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) still running after the transport ended", what, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestR117LifecycleStdioProcessGroupMatrix(t *testing.T) {
	actions := []struct {
		name string
		run  func(t *testing.T, tr *StdioTransport, sh r117Shape)
	}{
		{"close", func(t *testing.T, tr *StdioTransport, _ r117Shape) { _ = tr.Close() }},
		{"close-twice", func(t *testing.T, tr *StdioTransport, _ r117Shape) { _ = tr.Close(); _ = tr.Close() }},
		{"close-during-receive", func(t *testing.T, tr *StdioTransport, _ r117Shape) {
			done := make(chan struct{})
			go func() { defer close(done); _, _ = tr.Receive(context.Background()) }()
			time.Sleep(20 * time.Millisecond)
			_ = tr.Close()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Receive still blocked after Close")
			}
		}},
		{"cancelled-receive-then-close", func(t *testing.T, tr *StdioTransport, _ r117Shape) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _, _ = tr.Receive(ctx) }()
			time.Sleep(20 * time.Millisecond)
			cancel()
			<-done
			_ = tr.Close()
		}},
		{"close-concurrent-x4", func(t *testing.T, tr *StdioTransport, _ r117Shape) {
			done := make(chan struct{}, 4)
			for i := 0; i < 4; i++ {
				go func() { _ = tr.Close(); done <- struct{}{} }()
			}
			for i := 0; i < 4; i++ {
				<-done
			}
		}},
		// the exit watcher marked the transport disconnected: Close must still
		// end what the child left behind.
		{"receive-to-eof-then-close", func(t *testing.T, tr *StdioTransport, sh r117Shape) {
			if sh.stdoutOpen {
				t.Skip("a group member holds stdout: no EOF to see")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := tr.Receive(ctx); err == nil {
				t.Fatal("Receive returned a message")
			}
			deadline := time.Now().Add(5 * time.Second)
			for tr.IsConnected() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			_ = tr.Close()
		}},
	}
	for _, sh := range r117Shapes() {
		for _, ac := range actions {
			t.Run(sh.name+"/"+ac.name, func(t *testing.T) {
				snap := gosnap.Take()
				tr, child, gc := r117Start(t, sh)
				start := time.Now()
				ac.run(t, tr, sh)
				if d := time.Since(start); d > 6*time.Second {
					t.Fatalf("the action took %v", d)
				}
				r117Gone(t, "child", child)
				if gc > 0 {
					r117Gone(t, "grandchild", gc)
				}
				// the transport can start a new child after Close
				snap.Settled(t)
			})
		}
	}
}

// A kill is never issued once the child is reaped: its pid (and group id) may
// belong to another process by then. The "victim" below stands for that process:
// a group leader whose pid the reaped stdioProcess still records.
func TestR117StdioNoKillAfterReap(t *testing.T) {
	victim := exec.Command("sleep", "30")
	victim.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-victim.Process.Pid, syscall.SIGKILL); _ = victim.Wait() })
	p := &stdioProcess{cmd: &exec.Cmd{Process: victim.Process}, reaped: true}
	p.killTree()
	time.Sleep(50 * time.Millisecond)
	if !r117Alive(victim.Process.Pid) {
		t.Fatal("killTree signalled a process after the child was reaped")
	}
	p.reaped = false
	p.killTree()
	deadline := time.Now().Add(5 * time.Second)
	for r117Alive(victim.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r117Alive(victim.Process.Pid) {
		t.Fatal("killTree did not kill an unreaped child")
	}
}

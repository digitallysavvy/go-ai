//go:build unix

package mcp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type r118transportKills struct {
	raw, handle    atomic.Int32
	rawAfterMark   atomic.Int32
	rawAfterReaped atomic.Int32
}

// force the fallback branch of stdioProcess.wait and observe the kills.
func r118transportForceFallback(t *testing.T, p **stdioProcess) *r118transportKills {
	t.Helper()
	k := &r118transportKills{}
	oldW, oldR, oldH := stdioWaitUnreaped, stdioRawKillTree, stdioHandleKill
	stdioWaitUnreaped = func(int) bool { return false }
	stdioRawKillTree = func(cmd *exec.Cmd) {
		// called with p.mu held by killTree
		k.raw.Add(1)
		if (*p).noRawKill {
			k.rawAfterMark.Add(1)
		}
		// the pid is gone: the child was really reaped (the window of the old code)
		if (*p).reaped || syscall.Kill(cmd.Process.Pid, 0) == syscall.ESRCH {
			k.rawAfterReaped.Add(1)
		}
		oldR(cmd)
	}
	stdioHandleKill = func(cmd *exec.Cmd) { k.handle.Add(1); oldH(cmd) }
	t.Cleanup(func() { stdioWaitUnreaped, stdioRawKillTree, stdioHandleKill = oldW, oldR, oldH })
	return k
}

func r118transportStartChild(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	setStdioProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	return cmd
}

// Contract: in the fallback branch, once the waiter has marked noRawKill
// (before cmd.Wait), a Close only uses the os.Process handle; the live child is
// still ended.
func TestR118transportFallbackNoRawKillAfterMark(t *testing.T) {
	var p *stdioProcess
	k := r118transportForceFallback(t, &p)
	cmd := r118transportStartChild(t, "sleep 30")
	p = &stdioProcess{cmd: cmd}
	done := make(chan struct{})
	go func() { p.wait(); close(done) }()
	for dl := time.Now().Add(10 * time.Second); ; { // wait for the mark
		if time.Now().After(dl) {
			t.Fatal("the waiter never marked noRawKill")
		}
		p.mu.Lock()
		m := p.noRawKill
		p.mu.Unlock()
		if m {
			break
		}
		time.Sleep(time.Millisecond)
	}
	p.killTree()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the child was not ended by the handle kill")
	}
	if k.raw.Load() != 0 || k.handle.Load() != 1 {
		t.Fatalf("raw=%d handle=%d, want 0 / 1", k.raw.Load(), k.handle.Load())
	}
	p.killTree() // after the reap: nothing
	if k.raw.Load() != 0 || k.handle.Load() != 1 {
		t.Fatalf("kill after reap: raw=%d handle=%d", k.raw.Load(), k.handle.Load())
	}
}

// Before the waiter starts, Close still ends the whole group (raw kill).
func TestR118transportFallbackCloseBeforeWaiterKillsGroup(t *testing.T) {
	var p *stdioProcess
	k := r118transportForceFallback(t, &p)
	cmd := r118transportStartChild(t, "sleep 30 & sleep 30 & wait")
	p = &stdioProcess{cmd: cmd}
	time.Sleep(100 * time.Millisecond)
	p.killTree()
	p.wait()
	if k.raw.Load() != 1 || k.rawAfterMark.Load() != 0 {
		t.Fatalf("raw=%d afterMark=%d", k.raw.Load(), k.rawAfterMark.Load())
	}
}

// Generated: Close (killTree + wait) racing the fallback waiter, with the child
// exiting by itself at a random moment: no raw kill ever happens after the mark
// or after the reap.
func TestR118transportFallbackCloseRacesWaiter(t *testing.T) {
	var p *stdioProcess
	k := r118transportForceFallback(t, &p)
	rng := rand.New(rand.NewSource(1181))
	n := 150
	if testing.Short() {
		n = 30
	}
	for i := 0; i < n; i++ {
		cmd := r118transportStartChild(t, "sleep 0.0"+string(rune('0'+rng.Intn(4))))
		p = &stdioProcess{cmd: cmd}
		var wg sync.WaitGroup
		wg.Add(2)
		d1 := time.Duration(rng.Intn(3000)) * time.Microsecond
		d2 := time.Duration(rng.Intn(3000)) * time.Microsecond
		go func() { defer wg.Done(); time.Sleep(d1); p.wait() }()
		go func() { defer wg.Done(); time.Sleep(d2); p.killTree(); p.wait() }()
		wg.Wait()
	}
	if k.rawAfterMark.Load() != 0 || k.rawAfterReaped.Load() != 0 {
		t.Fatalf("raw kill after the mark: %d, after the reap: %d (raw total %d)", k.rawAfterMark.Load(), k.rawAfterReaped.Load(), k.raw.Load())
	}
}

// The three hooks are assigned only by tests: no production file in package mcp
// assigns them (the declaration is the only mention on a left-hand side).
func TestR118transportHooksAssignedOnlyByTests(t *testing.T) {
	hooks := map[string]bool{"stdioWaitUnreaped": true, "stdioRawKillTree": true, "stdioHandleKill": true}
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		af, err := parser.ParseFile(fset, f, b, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok {
				for _, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok && hooks[id.Name] {
						t.Errorf("%s: production code assigns the test hook %s", fset.Position(as.Pos()), id.Name)
					}
				}
			}
			if vs, ok := n.(*ast.ValueSpec); ok {
				for _, id := range vs.Names {
					if hooks[id.Name] {
						seen++
					}
				}
			}
			return true
		})
	}
	if seen != 3 {
		t.Fatalf("saw %d hook declarations, want 3", seen)
	}
}

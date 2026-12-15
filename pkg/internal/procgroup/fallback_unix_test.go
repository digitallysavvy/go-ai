//go:build unix

package procgroup

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type pgKills struct {
	raw, handle    atomic.Int32
	rawAfterMark   atomic.Int32
	rawAfterReaped atomic.Int32
}

// force the fallback branch of Proc.Reap and observe the kills.
func pgForceFallback(t *testing.T, p **Proc) *pgKills {
	t.Helper()
	k := &pgKills{}
	oldW, oldR, oldH := waitUnreaped, rawKillTree, handleKill
	waitUnreaped = func(int) bool { return false }
	rawKillTree = func(cmd *exec.Cmd) {
		// called with p.mu held by killTree
		k.raw.Add(1)
		marked := (*p).noRawKill
		if marked {
			k.rawAfterMark.Add(1)
		}
		// the pid is gone: the child was really reaped (the window of the old code)
		reaped := (*p).reaped || syscall.Kill(cmd.Process.Pid, 0) == syscall.ESRCH
		if reaped {
			k.rawAfterReaped.Add(1)
		}
		if marked || reaped {
			// recorded only: after the mark the waiter may reap at any time,
			// so the kill is never forwarded to a pid that may be reused
			// (kill-audit-2 L-5)
			return
		}
		oldR(cmd)
	}
	handleKill = func(cmd *exec.Cmd) { k.handle.Add(1); oldH(cmd) }
	t.Cleanup(func() { waitUnreaped, rawKillTree, handleKill = oldW, oldR, oldH })
	return k
}

// pgStartChild starts script in a group of its own and returns its Proc. The
// end-of-test net stops it through the Proc (procgroup's own ordering: no
// signal once it was reaped), never by a raw group id (kill-audit-2 Q4).
func pgStartChild(t *testing.T, script string) *Proc {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	Setup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := New(cmd)
	t.Cleanup(func() { p.Kill(); _ = p.Reap(true) })
	return p
}

// Contract: in the fallback branch, once the waiter has marked noRawKill
// (before cmd.Wait), a Close only uses the os.Process handle; the live child is
// still ended.
func TestPGFallbackNoRawKillAfterMark(t *testing.T) {
	var p *Proc
	k := pgForceFallback(t, &p)
	p = pgStartChild(t, "sleep 30")
	done := make(chan struct{})
	go func() { _ = p.Reap(true); close(done) }()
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
	p.Kill()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the child was not ended by the handle kill")
	}
	if k.raw.Load() != 0 || k.handle.Load() != 1 {
		t.Fatalf("raw=%d handle=%d, want 0 / 1", k.raw.Load(), k.handle.Load())
	}
	p.Kill() // after the reap: nothing
	if k.raw.Load() != 0 || k.handle.Load() != 1 {
		t.Fatalf("kill after reap: raw=%d handle=%d", k.raw.Load(), k.handle.Load())
	}
}

// Before the waiter starts, Close still ends the whole group (raw kill).
func TestPGFallbackCloseBeforeWaiterKillsGroup(t *testing.T) {
	var p *Proc
	k := pgForceFallback(t, &p)
	p = pgStartChild(t, "sleep 30 & sleep 30 & wait")
	time.Sleep(100 * time.Millisecond)
	p.Kill()
	_ = p.Reap(true)
	if k.raw.Load() != 1 || k.rawAfterMark.Load() != 0 {
		t.Fatalf("raw=%d afterMark=%d", k.raw.Load(), k.rawAfterMark.Load())
	}
}

// Generated: Close (killTree + wait) racing the fallback waiter, with the child
// exiting by itself at a random moment: no raw kill ever happens after the mark
// or after the reap.
func TestPGFallbackCloseRacesWaiter(t *testing.T) {
	var p *Proc
	k := pgForceFallback(t, &p)
	rng := rand.New(rand.NewSource(1181))
	n := 150
	if testing.Short() {
		n = 30
	}
	for i := 0; i < n; i++ {
		p = pgStartChild(t, "sleep 0.0"+string(rune('0'+rng.Intn(4))))
		var wg sync.WaitGroup
		wg.Add(2)
		d1 := time.Duration(rng.Intn(3000)) * time.Microsecond
		d2 := time.Duration(rng.Intn(3000)) * time.Microsecond
		go func() { defer wg.Done(); time.Sleep(d1); _ = p.Reap(true) }()
		go func() { defer wg.Done(); time.Sleep(d2); p.Kill(); _ = p.Reap(true) }()
		wg.Wait()
	}
	if k.rawAfterMark.Load() != 0 || k.rawAfterReaped.Load() != 0 {
		t.Fatalf("raw kill after the mark: %d, after the reap: %d (raw total %d)", k.rawAfterMark.Load(), k.rawAfterReaped.Load(), k.raw.Load())
	}
}

// The hooks are assigned only by tests: no production file in package procgroup
// assigns them (the declaration is the only mention on a left-hand side).
// Assignments are checked in every production file, for every GOOS; the
// declarations are counted only in the files of this build (the glob lists
// exit_poll_darwin.go on every system, and procStat is declared only there).
func TestPGHooksAssignedOnlyByTests(t *testing.T) {
	hooks := map[string]bool{"waitUnreaped": true, "rawKillTree": true, "rawKillLeftovers": true, "handleKill": true, "sigchldIgnored": true, "procStat": true}
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	seen := 0
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		inBuild, err := build.Default.MatchFile(".", f)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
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
			if vs, ok := n.(*ast.ValueSpec); ok && inBuild {
				for _, id := range vs.Names {
					if hooks[id.Name] {
						seen++
					}
				}
			}
			return true
		})
	}
	// procgroup.go, the proc_* and exit_* files: a glob that found almost
	// nothing would pass the assignment check vacuously.
	if scanned < 8 {
		t.Fatalf("scanned %d production files, want at least 8", scanned)
	}
	want := 5
	if runtime.GOOS == "darwin" {
		want++ // procStat
	}
	if seen != want {
		t.Fatalf("saw %d hook declarations, want %d", seen, want)
	}
}

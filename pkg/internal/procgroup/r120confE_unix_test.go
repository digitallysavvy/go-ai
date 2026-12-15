//go:build unix

package procgroup

import (
	"context"
	"errors"
	"io/fs"
	"math/rand"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
)

// confE schedule test (pid / pgid reuse): N goroutines run a random mix of
// Reap, ReapAfter(gate), Kill, KillOnDone-cancel in random order, with random
// yields (no sleeps). The raw group kill hook runs under p.mu; it must never
// run once the leader was reaped (cmd.ProcessState set / reaped flag), which
// is the only moment the pgid could belong to another group.
func TestConfEScheduleNoRawKillAfterReap(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		name := "native"
		if fallback {
			name = "fallback"
		}
		t.Run(name, func(t *testing.T) { confESchedule(t, fallback) })
	}
}

func confESchedule(t *testing.T, fallback bool) {
	if fallback {
		// no non-reaping wait: the waiter marks noRawKill before it reaps, and
		// from then on no raw group kill may run at all
		old := waitUnreaped
		waitUnreaped = func(int) bool { return false }
		t.Cleanup(func() { waitUnreaped = old })
	}
	var cur atomic.Pointer[Proc]
	var rawCalls, afterReap atomic.Int64
	oldR := rawKillTree
	rawKillTree = func(cmd *exec.Cmd) {
		rawCalls.Add(1)
		p := cur.Load()
		if p.reaped || (fallback && p.noRawKill) || cmd.ProcessState != nil || syscall.Kill(cmd.Process.Pid, 0) == syscall.ESRCH {
			afterReap.Add(1)
			return // recorded; never forwarded to a pid that may be reused (kill-audit-2 L-5)
		}
		oldR(cmd)
	}
	t.Cleanup(func() { rawKillTree = oldR })

	scripts := []string{"exit 0", "sleep 30", "sleep 30 & wait"}
	if fallback {
		// the handle kill reaches only the leader: no grandchild may be left
		scripts = scripts[:2]
	}
	n := 400
	if testing.Short() {
		n = 60
	}
	rng := rand.New(rand.NewSource(120))
	for i := 0; i < n; i++ {
		cmd := exec.Command("sh", "-c", scripts[rng.Intn(len(scripts))])
		Setup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		p := New(cmd)
		cur.Store(p)
		ctx, cancel := context.WithCancel(context.Background())
		if rng.Intn(2) == 0 {
			p.KillOnDone(ctx)
		}
		gate := make(chan struct{})
		var gateOnce sync.Once
		openGate := func() { gateOnce.Do(func() { close(gate) }) }
		start := make(chan struct{})
		var wg sync.WaitGroup
		ops := []func(){
			func() { _ = p.Reap(rng0(i, 1)) },
			func() { _ = p.ReapAfter(false, gate) },
			func() { p.Kill() },
			func() { p.Kill() },
			func() { cancel() },
			func() { openGate() },
		}
		order := rng.Perm(len(ops))
		for k, o := range order {
			op := ops[o]
			yields := rng.Intn(4)
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for y := 0; y < yields+k; y++ {
					runtimeGosched()
				}
				op()
			}()
		}
		close(start)
		wg.Wait()
		// whatever was not reached: finish
		openGate()
		p.Kill()
		_ = p.Reap(true)
		cancel()
		if !p.Reaped() {
			t.Fatal("not reaped")
		}
	}
	if afterReap.Load() != 0 {
		t.Fatalf("%d of %d raw group kills ran after the leader was reaped", afterReap.Load(), rawCalls.Load())
	}
	t.Logf("%d runs, %d raw kills, none after the reap", n, rawCalls.Load())
}

func rng0(i, m int) bool { return i%2 == 0 }
func runtimeGosched()    { runtime.Gosched() }

// confE: a missing working directory is reported like os/exec reports it
// ("chdir <dir>: no such file or directory"), not as a failure of the program
// ("fork/exec /bin/sh: ..."), which is what os.StartProcess says once
// SysProcAttr is set (Setup sets it).
func TestConfEStartMissingDirNamesTheDir(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	cmd.Dir = t.TempDir() + "/nope"
	_, err := Start(cmd)
	if err == nil {
		t.Fatal("no error")
	}
	var pe *fs.PathError
	if !errors.As(err, &pe) || pe.Op != "chdir" || pe.Path != cmd.Dir {
		t.Fatalf("error %q (%T): want a chdir error naming the directory", err, err)
	}
	ref := exec.Command("sh", "-c", "true")
	ref.Dir = cmd.Dir
	if want := ref.Run(); want == nil || want.Error() != err.Error() {
		t.Fatalf("plain os/exec says %v, Start says %v", want, err)
	}
}

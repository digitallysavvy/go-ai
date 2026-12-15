//go:build unix

package toolbash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r121proc wraps a sandbox process: a chosen Wait error, an optional open
// stdout pipe (the readers do not end until the drain grace), and optionally a
// Wait that returns while the process keeps running.
type r121proc struct {
	providerutils.SandboxProcess
	err   error
	pipe  *io.PipeReader
	early bool
	// ready is a file the command writes once its child runs: an early Wait
	// returns only after it exists.
	ready string
	kills *atomic.Int32
}

func (p r121proc) Stdout() io.Reader {
	if p.pipe != nil {
		return p.pipe
	}
	return p.SandboxProcess.Stdout()
}

func (p r121proc) Wait() (providerutils.SandboxProcessResult, error) {
	if p.early {
		// returns while the process runs on: only the tool's Kill can stop it
		for deadline := time.Now().Add(10 * time.Second); p.ready != "" && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(p.ready); err == nil {
				break
			}
		}
		return providerutils.SandboxProcessResult{}, p.err
	}
	res, _ := p.SandboxProcess.Wait()
	return res, p.err
}

func (p r121proc) Kill() error {
	if p.kills != nil {
		p.kills.Add(1)
	}
	return p.SandboxProcess.Kill()
}

type r121sb struct {
	providerutils.SandboxSession
	err   error
	pipe  bool
	early bool
	ready string
	kills *atomic.Int32
}

func (s r121sb) Spawn(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	p, err := s.SandboxSession.Spawn(ctx, o)
	if err != nil {
		return nil, err
	}
	rp := r121proc{SandboxProcess: p, err: s.err, early: s.early, ready: s.ready, kills: s.kills}
	if s.pipe {
		rp.pipe, _ = io.Pipe()
	}
	return rp, nil
}

func r121exec(t *testing.T, sb providerutils.SandboxSession, opts Options, ctx context.Context, cmd string) (Output, error) {
	t.Helper()
	tool, err := CreateBashTool(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	v, xerr := tool.Execute(ctx, map[string]interface{}{"command": cmd}, types.ToolExecutionOptions{ToolCallID: "c", ExperimentalSandbox: sb})
	out, _ := v.(Output)
	return out, xerr
}

// The outcome of a command is what it was before the Wait error was read in an
// isolated call: normal exit, non-zero exit, timeout, and a Wait error (plain,
// wrapping a context end) all give the same Output or error.
func TestR121harnessL1OutcomesUnchanged(t *testing.T) {
	base, _ := newSandbox(t)
	if out, err := r121exec(t, base, Options{}, context.Background(), "echo hi"); err != nil || out.ExitCode != 0 || !strings.Contains(out.Stdout, "hi") {
		t.Fatalf("normal: %+v %v", out, err)
	}
	if out, err := r121exec(t, base, Options{}, context.Background(), "echo e >&2; exit 3"); err != nil || out.ExitCode != 3 || !strings.Contains(out.Stderr, "e") {
		t.Fatalf("non-zero: %+v %v", out, err)
	}
	ms := 300
	if out, err := r121exec(t, base, Options{TimeoutMs: &ms}, context.Background(), "echo a; sleep 5"); err != nil || out.ExitCode != TimeoutExitCode {
		t.Fatalf("timeout: %+v %v", out, err)
	}
	plain := errors.New("boom")
	if _, err := r121exec(t, r121sb{SandboxSession: base, err: plain}, Options{}, context.Background(), "echo x"); !errors.Is(err, plain) {
		t.Fatalf("plain Wait error: %v", err)
	}
	for _, werr := range []error{fmt.Errorf("w: %w", context.Canceled), context.DeadlineExceeded} {
		if out, err := r121exec(t, r121sb{SandboxSession: base, err: werr}, Options{}, context.Background(), "echo x"); err != nil || !strings.Contains(out.Stdout, "x") {
			t.Fatalf("Wait error %v: %+v %v", werr, out, err)
		}
	}
	// cancel before the call
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r121exec(t, base, Options{}, ctx, "echo a"); err == nil {
		t.Fatal("cancelled before: no error")
	}
	// cancel while the command runs
	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel2)
	if _, err := r121exec(t, base, Options{}, ctx2, "sleep 5"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled during: %v", err)
	}
}

// The call is cancelled while the tool waits for the readers of a process that
// already exited with a Wait error: the error is read before that wait, so an
// ordinary error stays itself and a Wait error wrapping Canceled stays a clean
// Output (it was "could not be inspected" when the read came after the wait).
func TestR121harnessL1CancelDuringDrain(t *testing.T) {
	for name, werr := range map[string]error{"plain": errors.New("boom"), "wraps-canceled": context.Canceled} {
		werr := werr
		t.Run(name, func(t *testing.T) {
			base, _ := newSandbox(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			time.AfterFunc(500*time.Millisecond, cancel)
			_, err := r121exec(t, r121sb{SandboxSession: base, err: werr, pipe: true}, Options{}, ctx, "true")
			if errors.Is(err, errWaitErrorUnreadable) {
				t.Fatalf("an ordinary Wait error read as unreadable: %v", err)
			}
			if name == "plain" && !errors.Is(err, werr) {
				t.Fatalf("err = %v, want the Wait error", err)
			}
			if name != "plain" && err != nil {
				t.Fatalf("err = %v, want a clean output", err)
			}
		})
	}
}

// A Wait error that cannot be read stops the process (its group): without the
// Kill a background child outlives the command.
//
// The background child is a proctest waiter that names wd in its argv: the
// test observes that it is gone and never signals it; a survivor is reported
// and ends at the release (kill-audit-2 Q4).
func TestR121harnessL1UnreadableWaitErrorStopsTheProcessGroup(t *testing.T) {
	var kills atomic.Int32
	base, wd := newSandbox(t)
	proctest.Cleanup(t, wd)
	sb := r121sb{SandboxSession: base, err: &r121waitErr{method: "Is", fire: func() { panic("Is boom") }}, early: true, ready: filepath.Join(wd, "gc.pid"), kills: &kills}
	_, err := r121exec(t, sb, Options{}, context.Background(), proctest.Waiter(wd)+" & echo $! > gc.pid; wait")
	if !errors.Is(err, errWaitErrorUnreadable) {
		t.Fatalf("err = %v", err)
	}
	if kills.Load() == 0 {
		t.Fatal("the process was not killed")
	}
	pid := proctest.ReadPIDNow(wd, "gc.pid")
	if pid <= 0 {
		t.Fatal("the command did not write its child's pid")
	}
	deadline := time.Now().Add(10 * time.Second)
	for proctest.RunningIn(pid, wd) {
		if time.Now().After(deadline) {
			t.Errorf("the process group was not stopped: %d still runs (left to the release, not killed)", pid)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

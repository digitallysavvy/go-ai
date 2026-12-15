package bridge

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports stop-previous-bridge.test.ts. tsSPBSandbox is the Go form of its
// makeSandbox(): a process table holding the recorded bridge (pid 42) and the
// `others`; `onSignal` decides what a kill does to the table.
//
// TS sandboxes are remote, so tsSPBSandbox reports its processes isolated
// from the host (the Go kill path runs only then). Go guards every signal
// with an identity re-check (pidguard): the sandbox answers the identify
// command without recording it, and records each guarded signal command in
// its TS form `kill -<SIG> <pids>`; a signal command that is not guarded
// fails the test. rawRuns keeps every command as sent.

const (
	tsSPBStateDir   = "/home/user/.ai-sdk-harness/.agent-runs/s1/bridge"
	tsSPBCommand    = "node /home/user/.ai-sdk-harness/bootstrap/bridge.mjs --workdir /work --bridge-state-dir " + tsSPBStateDir + " "
	tsSPBRecorded   = `{"type":"claude-code","port":4000,"state":"running","pid":42}`
	tsSPBProbeMark  = "/proc/42/cmdline"
	tsSPBListPrefix = "if [ -r /proc/self/stat ]"
)

type tsSPBProc struct {
	parent  int
	start   string
	command string
	state   string
}

type tsSPBSandbox struct {
	providerutils.SandboxSession
	mu       sync.Mutex
	meta     *string
	procs    map[int]*tsSPBProc
	runs     []string
	rawRuns  []string
	onSignal func(pid int, signal string, procs map[int]*tsSPBProc)
	badRun   error
}

func (*tsSPBSandbox) ProcessesIsolatedFromHost(context.Context) bool { return true }

// lookup is the identity the sandbox reports for a running pid; the caller
// holds s.mu.
func (s *tsSPBSandbox) lookup(pid int) (pidguard.FakeProcess, bool) {
	p := s.procs[pid]
	if p == nil || strings.HasPrefix(p.state, "Z") {
		return pidguard.FakeProcess{}, false
	}
	return pidguard.FakeProcess{Start: p.start, CommandLine: p.command}, true
}

func newTSSPBSandbox(meta *string, commandLine string, others map[int]tsSPBProc) *tsSPBSandbox {
	s := &tsSPBSandbox{
		meta:  meta,
		procs: map[int]*tsSPBProc{42: {parent: 1, start: "1042", command: commandLine}},
		onSignal: func(pid int, _ string, procs map[int]*tsSPBProc) {
			delete(procs, pid)
		},
	}
	for pid, o := range others {
		s.procs[pid] = &tsSPBProc{parent: o.parent, start: "1" + strconv.Itoa(pid), state: o.state}
	}
	return s
}

func (s *tsSPBSandbox) ReadTextFile(_ context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	if o.Path == tsSPBStateDir+"/bridge-meta.json" {
		return s.meta, nil
	}
	return nil, nil
}

func (s *tsSPBSandbox) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	signal := ""
	var pids []int
	s.rawRuns = append(s.rawRuns, o.Command)
	if out, ok := pidguard.AnswerIdentify(o.Command, s.lookup); ok {
		s.mu.Unlock()
		return providerutils.SandboxRunResult{Stdout: out}, nil
	}
	stdout := ""
	if pidguard.IsSignal(o.Command) || strings.Contains(o.Command, "kill") {
		canonical, err := pidguard.ApplySignal(o.Command, s.lookup, func(pid int, sig string) {
			signal = sig
			pids = append(pids, pid)
		})
		if err != nil {
			s.badRun = err
			canonical = o.Command
		}
		s.runs = append(s.runs, canonical)
	} else if s.runs = append(s.runs, o.Command); strings.Contains(o.Command, tsSPBProbeMark) {
		if p := s.procs[42]; p != nil {
			stdout = p.command
		}
	} else {
		var b strings.Builder
		for _, pid := range sortedPids(s.procs) {
			p := s.procs[pid]
			state := p.state
			if state == "" {
				state = "S"
			}
			fmt.Fprintf(&b, "%d %d %s %s\n", pid, p.parent, state, p.start)
		}
		stdout = b.String()
	}
	s.mu.Unlock()
	// onSignal runs without the lock: the TS callbacks may schedule later table changes.
	for _, pid := range pids {
		s.onSignal(pid, signal, s.procs)
	}
	return providerutils.SandboxRunResult{Stdout: stdout}, nil
}

func sortedPids(m map[int]*tsSPBProc) []int {
	out := make([]int, 0, len(m))
	for pid := range m {
		out = append(out, pid)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func (s *tsSPBSandbox) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.runs...)
}

// checkGuarded fails the test when a signal command was not guarded.
func (s *tsSPBSandbox) checkGuarded(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.badRun != nil {
		t.Fatalf("unguarded signal command: %v", s.badRun)
	}
}

func tsSPBRun(t *testing.T, ctx context.Context, s *tsSPBSandbox, grace time.Duration) error {
	t.Helper()
	t.Cleanup(func() { s.checkGuarded(t) })
	return StopPreviousBridge(ctx, StopPreviousBridgeOptions{Sandbox: s, BridgeStateDir: tsSPBStateDir, BridgeType: "claude-code", GracePeriod: grace})
}

// expectRuns asserts the command sequence: "probe" and "list" stand for the
// two TS matchers (stringContaining('/proc/42/cmdline'), stringMatching(/^if \[ -r \/proc\/self\/stat \]/)).
func tsSPBExpectRuns(t *testing.T, got []string, want ...string) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(want); i++ {
		switch want[i] {
		case "probe":
			ok = strings.Contains(got[i], tsSPBProbeMark)
		case "list":
			ok = strings.HasPrefix(got[i], tsSPBListPrefix)
		default:
			ok = got[i] == want[i]
		}
	}
	if !ok {
		t.Fatalf("runs = %q, want %q", got, want)
	}
}

func tsStrPtr(s string) *string { return &s }

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > signals nothing for %s
func TestTSStopPreviousBridgeSignalsNothingForUnusableRecord(t *testing.T) {
	for name, meta := range map[string]*string{
		"no record":              nil,
		"a record without a pid": tsStrPtr(`{"type":"claude-code","state":"starting"}`),
		"another bridge type":    tsStrPtr(`{"type":"codex","pid":42}`),
		"a process group id":     tsStrPtr(`{"type":"claude-code","pid":-1}`),
		"an unreadable record":   tsStrPtr("not json"),
	} {
		s := newTSSPBSandbox(meta, tsSPBCommand, nil)
		if err := tsSPBRun(t, context.Background(), s, 0); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if runs := s.snapshot(); len(runs) != 0 {
			t.Errorf("%s: runs = %q, want none", name, runs)
		}
	}
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > signals nothing when the recorded process %s
func TestTSStopPreviousBridgeSignalsNothingWhenProcessGoneOrOther(t *testing.T) {
	for name, commandLine := range map[string]string{"has exited": "", "runs another command": "sleep 300 "} {
		s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), commandLine, nil)
		if err := tsSPBRun(t, context.Background(), s, 0); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tsSPBExpectRuns(t, s.snapshot(), "probe")
	}
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > stops a running bridge with SIGTERM
func TestTSStopPreviousBridgeStopsWithSIGTERM(t *testing.T) {
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, nil)
	if err := tsSPBRun(t, context.Background(), s, 0); err != nil {
		t.Fatal(err)
	}
	tsSPBExpectRuns(t, s.snapshot(), "probe", "list", "kill -TERM 42", "list")
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > stops every process the bridge started, and nothing else
func TestTSStopPreviousBridgeStopsDescendantsOnly(t *testing.T) {
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, map[int]tsSPBProc{43: {parent: 42}, 44: {parent: 43}, 50: {parent: 1}})
	if err := tsSPBRun(t, context.Background(), s, 0); err != nil {
		t.Fatal(err)
	}
	tsSPBExpectRuns(t, s.snapshot(), "probe", "list", "kill -TERM 42 43 44", "list")
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > ignores processes that have already exited
func TestTSStopPreviousBridgeIgnoresExitedProcesses(t *testing.T) {
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, map[int]tsSPBProc{43: {parent: 42, state: "Z"}})
	if err := tsSPBRun(t, context.Background(), s, 0); err != nil {
		t.Fatal(err)
	}
	tsSPBExpectRuns(t, s.snapshot(), "probe", "list", "kill -TERM 42", "list")
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > waits for the bridge to exit within the grace period
func TestTSStopPreviousBridgeWaitsWithinGracePeriod(t *testing.T) {
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, nil)
	s.onSignal = func(pid int, _ string, procs map[int]*tsSPBProc) {
		time.AfterFunc(150*time.Millisecond, func() {
			s.mu.Lock()
			delete(procs, pid)
			s.mu.Unlock()
		})
	}
	if err := tsSPBRun(t, context.Background(), s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	runs := s.snapshot()
	for _, r := range runs {
		if r == "kill -KILL 42" {
			t.Fatalf("runs contain kill -KILL 42: %q", runs)
		}
	}
	tsSPBExpectRuns(t, runs[:3], "probe", "list", "kill -TERM 42")
	if len(runs) <= 4 {
		t.Fatalf("len(runs) = %d, want > 4 (polling)", len(runs))
	}
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > kills the processes that outlive the grace period
func TestTSStopPreviousBridgeKillsSurvivors(t *testing.T) {
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, map[int]tsSPBProc{43: {parent: 42}})
	s.onSignal = func(pid int, signal string, procs map[int]*tsSPBProc) {
		if pid == 42 || signal == "KILL" {
			delete(procs, pid)
		}
	}
	// TS gracePeriodMs: 0 is a negative GracePeriod in Go (zero means the default).
	if err := tsSPBRun(t, context.Background(), s, -1); err != nil {
		t.Fatal(err)
	}
	tsSPBExpectRuns(t, s.snapshot(), "probe", "list", "kill -TERM 42 43", "list", "kill -KILL 43", "list")
}

// TS: packages/harness/src/utils/stop-previous-bridge.test.ts :: stopPreviousBridge > stops waiting when aborted
func TestTSStopPreviousBridgeStopsWaitingWhenAborted(t *testing.T) {
	reason := errors.New("start aborted")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	s := newTSSPBSandbox(tsStrPtr(tsSPBRecorded), tsSPBCommand, nil)
	s.onSignal = func(int, string, map[int]*tsSPBProc) {
		time.AfterFunc(50*time.Millisecond, func() { cancel(reason) })
	}
	err := tsSPBRun(t, ctx, s, time.Minute)
	if !errors.Is(err, reason) {
		t.Fatalf("err = %v, want the abort reason", err)
	}
	tsSPBExpectRuns(t, s.snapshot(), "probe", "list", "kill -TERM 42", "list")
}

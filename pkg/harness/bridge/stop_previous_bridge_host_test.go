package bridge

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Decision tests for StopPreviousBridge (kill-audit-2 H-1). Every sandbox
// here is a fake that records each command and runs nothing.
//
// Host: a sandbox that does not report isolated processes. No command it
// receives may contain `kill`, for any branch.
// Isolated: every signal command must be a pidguard command, each `kill` on
// the line of its own identity check.

const spbHostStateDir = "/home/user/.ai-sdk-harness/.agent-runs/s1/bridge"

var spbKillWord = regexp.MustCompile(`(^|[^A-Za-z0-9_])kill([^A-Za-z0-9_]|$)`)

type spbHostSandbox struct {
	providerutils.SandboxSession
	mu   sync.Mutex
	meta *string
	// alive is the command line the probe reports for pid 4242 ("" = gone).
	alive string
	cmds  []string
}

func (s *spbHostSandbox) ReadTextFile(_ context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	if o.Path == spbHostStateDir+"/bridge-meta.json" {
		return s.meta, nil
	}
	return nil, nil
}

func (s *spbHostSandbox) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmds = append(s.cmds, o.Command)
	if strings.Contains(o.Command, "/proc/4242/cmdline") {
		return providerutils.SandboxRunResult{Stdout: s.alive}, nil
	}
	// Answer a listing like a busy machine would, so a kill path that ran
	// would find something to signal.
	if strings.HasPrefix(o.Command, "if [ -r /proc/self/stat ]") {
		return providerutils.SandboxRunResult{Stdout: "4242 1 S t1\n4243 4242 S t2\n"}, nil
	}
	return providerutils.SandboxRunResult{}, nil
}

func (s *spbHostSandbox) setAlive(cmdline string) {
	s.mu.Lock()
	s.alive = cmdline
	s.mu.Unlock()
}

func (s *spbHostSandbox) commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

// spbHostStopper is a host sandbox that holds handles to processes it
// spawned (harness.SpawnedProcessStopper).
type spbHostStopper struct {
	*spbHostSandbox
	calls   []string
	stopped int
	// onStop runs when a stop through the handle happens.
	onStop func()
}

func (s *spbHostStopper) StopSpawnedProcesses(_ context.Context, marker string) int {
	s.calls = append(s.calls, marker)
	if s.onStop != nil {
		s.onStop()
	}
	return s.stopped
}

// spbIsolatedHostReporter reports false explicitly (like the local sandbox).
type spbIsolatedHostReporter struct{ *spbHostSandbox }

func (spbIsolatedHostReporter) ProcessesIsolatedFromHost(context.Context) bool { return false }

func spbBridgeCmdline() string {
	return "node /x/bridge.mjs --workdir /w --bridge-state-dir " + spbHostStateDir + " "
}

func spbMeta(s string) *string { return &s }

func spbAssertNoSignal(t *testing.T, cmds []string) {
	t.Helper()
	for _, c := range cmds {
		if spbKillWord.MatchString(c) || pidguard.IsSignal(c) || pidguard.IsIdentify(c) {
			t.Fatalf("host sandbox received a signal-path command: %q (all: %q)", c, cmds)
		}
	}
}

func TestStopPreviousBridgeHostNeverSignals(t *testing.T) {
	recorded := `{"type":"claude-code","port":4000,"state":"running","pid":4242}`
	type result int
	const (
		returnsNil result = iota
		returnsRunning
		returnsAbort
	)
	cases := []struct {
		name      string
		meta      *string
		alive     string
		host      func(*spbHostSandbox) providerutils.SandboxSession
		request   func(*spbHostSandbox) func(context.Context) error
		cancelCtx bool
		want      result
		// wantProbeOnly: nothing but the command-line probe ran.
		wantProbes bool
	}{
		{name: "meta absent", meta: nil, want: returnsNil},
		{name: "meta corrupt", meta: spbMeta("{not json"), want: returnsNil},
		{name: "meta without pid", meta: spbMeta(`{"type":"claude-code","state":"waiting"}`), want: returnsNil},
		{name: "meta negative pid", meta: spbMeta(`{"type":"claude-code","pid":-4242}`), want: returnsNil},
		{name: "meta pid zero", meta: spbMeta(`{"type":"claude-code","pid":0}`), want: returnsNil},
		{name: "pid dead", meta: &recorded, alive: "", want: returnsNil, wantProbes: true},
		{name: "pid reused by another program", meta: &recorded, alive: "/usr/bin/vim notes.txt", want: returnsNil, wantProbes: true},
		{name: "alive, nothing can ask it to stop", meta: &recorded, alive: spbBridgeCmdline(), want: returnsRunning, wantProbes: true},
		{name: "alive, explicit host reporter, nothing can ask", meta: &recorded, alive: spbBridgeCmdline(),
			host: func(s *spbHostSandbox) providerutils.SandboxSession { return spbIsolatedHostReporter{s} },
			want: returnsRunning, wantProbes: true},
		{name: "alive, stopped through the held handle", meta: &recorded, alive: spbBridgeCmdline(),
			host: func(s *spbHostSandbox) providerutils.SandboxSession {
				return &spbHostStopper{spbHostSandbox: s, stopped: 1, onStop: func() { s.setAlive("") }}
			},
			want: returnsNil, wantProbes: true},
		{name: "alive, handle stops it but it stays", meta: &recorded, alive: spbBridgeCmdline(),
			host: func(s *spbHostSandbox) providerutils.SandboxSession {
				return &spbHostStopper{spbHostSandbox: s, stopped: 1}
			},
			want: returnsRunning, wantProbes: true},
		{name: "alive, no handle, cooperative stop succeeds", meta: &recorded, alive: spbBridgeCmdline(),
			host: func(s *spbHostSandbox) providerutils.SandboxSession { return &spbHostStopper{spbHostSandbox: s} },
			request: func(s *spbHostSandbox) func(context.Context) error {
				return func(context.Context) error {
					time.AfterFunc(120*time.Millisecond, func() { s.setAlive("") })
					return nil
				}
			},
			want: returnsNil, wantProbes: true},
		{name: "alive, cooperative stop times out", meta: &recorded, alive: spbBridgeCmdline(),
			request: func(*spbHostSandbox) func(context.Context) error {
				return func(context.Context) error { return errors.New("dial: connection refused") }
			},
			want: returnsRunning, wantProbes: true},
		{name: "alive, aborted while waiting", meta: &recorded, alive: spbBridgeCmdline(), cancelCtx: true,
			request: func(*spbHostSandbox) func(context.Context) error {
				return func(context.Context) error { return nil }
			},
			want: returnsAbort, wantProbes: true},
		{name: "pid reused by a process that names the dir is still only probed", meta: &recorded,
			alive: "tail -f " + spbHostStateDir + "/event-log.ndjson", want: returnsRunning, wantProbes: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &spbHostSandbox{meta: tc.meta, alive: tc.alive}
			var sandbox providerutils.SandboxSession = s
			if tc.host != nil {
				sandbox = tc.host(s)
			}
			if harness.SandboxProcessesIsolatedFromHost(context.Background(), sandbox) {
				t.Fatal("test sandbox must count as the host")
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			opts := StopPreviousBridgeOptions{Sandbox: sandbox, BridgeStateDir: spbHostStateDir, BridgeType: "claude-code", GracePeriod: 150 * time.Millisecond}
			if tc.request != nil {
				opts.RequestStop = tc.request(s)
			}
			if tc.cancelCtx {
				time.AfterFunc(80*time.Millisecond, func() { cancel(errors.New("start aborted")) })
			}
			err := StopPreviousBridge(ctx, opts)
			switch tc.want {
			case returnsNil:
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			case returnsRunning:
				var running *PreviousBridgeRunningError
				if !errors.Is(err, ErrPreviousBridgeRunning) || !errors.As(err, &running) || running.PID != 4242 || running.BridgeStateDir != spbHostStateDir {
					t.Fatalf("err = %v, want a PreviousBridgeRunningError for pid 4242", err)
				}
				if !strings.Contains(err.Error(), "was not killed") || !strings.Contains(err.Error(), spbHostStateDir) {
					t.Fatalf("error text does not tell the user what happened: %v", err)
				}
			case returnsAbort:
				if err == nil || errors.Is(err, ErrPreviousBridgeRunning) {
					t.Fatalf("err = %v, want the abort", err)
				}
			}
			cmds := s.commands()
			spbAssertNoSignal(t, cmds)
			for _, c := range cmds {
				if tc.wantProbes && !strings.Contains(c, "/proc/4242/cmdline") {
					t.Fatalf("host ran %q; only the command-line probe may run", c)
				}
			}
			if !tc.wantProbes && len(cmds) != 0 {
				t.Fatalf("commands = %q, want none", cmds)
			}
		})
	}
}

// The handle stopper is asked with the state directory as its marker, and
// asking the bridge is skipped when the handle stopped it.
func TestStopPreviousBridgeHostPrefersTheHeldHandle(t *testing.T) {
	s := &spbHostSandbox{meta: spbMeta(`{"type":"claude-code","pid":4242}`), alive: spbBridgeCmdline()}
	stopper := &spbHostStopper{spbHostSandbox: s, stopped: 1, onStop: func() { s.setAlive("") }}
	asked := false
	err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{
		Sandbox: stopper, BridgeStateDir: spbHostStateDir, BridgeType: "claude-code", GracePeriod: 100 * time.Millisecond,
		RequestStop: func(context.Context) error { asked = true; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(stopper.calls) != 1 || stopper.calls[0] != spbHostStateDir {
		t.Fatalf("StopSpawnedProcesses calls = %q, want one with the state dir", stopper.calls)
	}
	if asked {
		t.Fatal("RequestStop ran although the held handle stopped the bridge")
	}
	spbAssertNoSignal(t, s.commands())
}

// spbIsolated is an isolated sandbox with a process table: pid -> start,
// command line, parent. Signals are applied by pidguard.ApplySignal (only to
// pids whose identity still matches). afterIdentify can change the table
// between the identify command and the signal command.
type spbIsolated struct {
	mu            sync.Mutex
	procs         map[int]*spbProc
	cmds          []string
	delivered     []string
	afterIdentify func(procs map[int]*spbProc)
	meta          string
	providerutils.SandboxSession
}

var spbProbePID = regexp.MustCompile(`^\{ tr .*/proc/([0-9]+)/cmdline`)

type spbProc struct {
	parent  int
	start   string
	cmdline string
}

func (*spbIsolated) ProcessesIsolatedFromHost(context.Context) bool { return true }

func (s *spbIsolated) ReadTextFile(context.Context, providerutils.SandboxReadTextFileOptions) (*string, error) {
	if s.meta != "" {
		return spbMeta(s.meta), nil
	}
	return spbMeta(`{"type":"claude-code","pid":42}`), nil
}

func (s *spbIsolated) lookup(pid int) (pidguard.FakeProcess, bool) {
	p := s.procs[pid]
	if p == nil {
		return pidguard.FakeProcess{}, false
	}
	return pidguard.FakeProcess{Start: p.start, CommandLine: p.cmdline}, true
}

func (s *spbIsolated) Run(_ context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmds = append(s.cmds, o.Command)
	if out, ok := pidguard.AnswerIdentify(o.Command, s.lookup); ok {
		if s.afterIdentify != nil {
			s.afterIdentify(s.procs)
		}
		return providerutils.SandboxRunResult{Stdout: out}, nil
	}
	if strings.Contains(o.Command, "kill") {
		if _, err := pidguard.ApplySignal(o.Command, s.lookup, func(pid int, sig string) {
			s.delivered = append(s.delivered, sig+" "+itoa(pid))
			delete(s.procs, pid)
		}); err != nil {
			s.delivered = append(s.delivered, "BAD "+err.Error())
		}
		return providerutils.SandboxRunResult{}, nil
	}
	if m := spbProbePID.FindStringSubmatch(o.Command); m != nil {
		if p := s.procs[atoiTest(m[1])]; p != nil {
			return providerutils.SandboxRunResult{Stdout: p.cmdline}, nil
		}
		return providerutils.SandboxRunResult{}, nil
	}
	var b strings.Builder
	for _, pid := range []int{1, 42, 43, 44, 50} {
		if p := s.procs[pid]; p != nil {
			b.WriteString(itoa(pid) + " " + itoa(p.parent) + " S " + p.start + "\n")
		}
	}
	return providerutils.SandboxRunResult{Stdout: b.String()}, nil
}

func newSPBIsolated() *spbIsolated {
	return &spbIsolated{procs: map[int]*spbProc{
		1:  {parent: 0, start: "1", cmdline: "/sbin/init"},
		42: {parent: 1, start: "1042", cmdline: "node bridge.mjs --bridge-state-dir " + spbHostStateDir},
		43: {parent: 42, start: "1043", cmdline: "claude --print"},
		44: {parent: 43, start: "1044", cmdline: "bash -c make"},
		50: {parent: 1, start: "1050", cmdline: "sshd"},
	}}
}

// Every `kill` an isolated sandbox receives is on the line of the identity
// check of the same pid, in the same command, after an identify command.
func TestStopPreviousBridgeIsolatedGuardsEveryKill(t *testing.T) {
	s := newSPBIsolated()
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{Sandbox: s, BridgeStateDir: spbHostStateDir, BridgeType: "claude-code", GracePeriod: -1}); err != nil {
		t.Fatal(err)
	}
	identified := false
	signals := 0
	for _, c := range s.cmds {
		if pidguard.IsIdentify(c) {
			identified = true
			continue
		}
		if !spbKillWord.MatchString(c) {
			continue
		}
		signals++
		if !identified {
			t.Fatalf("signal command before any identify command: %q", c)
		}
		sig, targets, err := pidguard.ParseSignal(c)
		if err != nil {
			t.Fatalf("signal command is not guarded: %v\n%s", err, c)
		}
		for _, tg := range targets {
			if tg.PID <= 1 {
				t.Fatalf("%s to pid %d", sig, tg.PID)
			}
			line := "spb_is " + itoa(tg.PID) + " '" + tg.Identity + "' && kill -" + sig + " " + itoa(tg.PID)
			if !strings.Contains(c, "\n"+line+"\n") {
				t.Fatalf("kill of pid %d is not on the line of its own check:\n%s", tg.PID, c)
			}
		}
	}
	if signals != 1 {
		t.Fatalf("signal commands = %d, want 1 (TERM; every process exits)", signals)
	}
	if got := strings.Join(s.delivered, ","); got != "TERM 42,TERM 43,TERM 44" {
		t.Fatalf("delivered = %s", got)
	}
}

// A pid that another process takes between the identify command and the
// signal command is not signalled: the re-check in the signal command fails.
func TestStopPreviousBridgeIsolatedSkipsAPidReusedAfterIdentify(t *testing.T) {
	s := newSPBIsolated()
	s.afterIdentify = func(procs map[int]*spbProc) {
		procs[44] = &spbProc{parent: 1, start: "1044", cmdline: "postgres: writer"} // same start text, other program
	}
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{Sandbox: s, BridgeStateDir: spbHostStateDir, BridgeType: "claude-code", GracePeriod: -1}); err != nil {
		t.Fatal(err)
	}
	for _, d := range s.delivered {
		if strings.HasSuffix(d, " 44") || strings.HasPrefix(d, "BAD") {
			t.Fatalf("delivered %q", s.delivered)
		}
	}
	if s.procs[44] == nil || s.procs[50] == nil || s.procs[1] == nil {
		t.Fatal("an unrelated process was signalled")
	}
}

// pid 1 is never signalled, even when its command line names the state dir.
func TestStopPreviousBridgeIsolatedNeverSignalsPidOne(t *testing.T) {
	s := newSPBIsolated()
	s.procs[1].cmdline = "node bridge.mjs --bridge-state-dir " + spbHostStateDir
	s.procs[42].parent = 1
	s.meta = `{"type":"claude-code","pid":1}`
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{Sandbox: s, BridgeStateDir: spbHostStateDir, BridgeType: "claude-code", GracePeriod: -1}); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.cmds {
		if !spbKillWord.MatchString(c) {
			continue
		}
		_, targets, err := pidguard.ParseSignal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, tg := range targets {
			if tg.PID <= 1 {
				t.Fatalf("signalled pid %d", tg.PID)
			}
		}
	}
	if s.procs[1] == nil {
		t.Fatal("pid 1 was signalled")
	}
}

func atoiTest(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

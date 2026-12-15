package bridge

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"strings"
	"testing"
	"time"
)

// r101harnSandbox lets a test change the scripted process table right after a
// signal is delivered.
type r101harnSandbox struct {
	*portcarryharSandbox
	afterSignal func(command string, s *portcarryharSandbox)
}

func (s *r101harnSandbox) Run(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	res, err := s.portcarryharSandbox.Run(ctx, o)
	if canonical := pidguard.Canonical(o.Command); canonical != "" && s.afterSignal != nil {
		s.mu.Lock()
		s.afterSignal(canonical, s.portcarryharSandbox)
		s.mu.Unlock()
	}
	return res, err
}

// TS 'does not kill a pid that another process reused': a descendant whose pid
// is taken by another process (a new start time) while the bridge exits is
// dropped, so SIGKILL never goes to the unrelated process.
func TestR101harnStopPreviousBridgeDoesNotKillAReusedPid(t *testing.T) {
	inner := newPortcarryharSandbox()
	inner.procs[102].survivesTerm = true
	s := &r101harnSandbox{portcarryharSandbox: inner, afterSignal: func(cmd string, p *portcarryharSandbox) {
		if strings.HasPrefix(cmd, "kill -TERM") {
			p.procs[102].start = "t9999" // another process now owns pid 102
			p.procs[102].ppid = 1
		}
	}}
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{
		Sandbox: s, BridgeStateDir: portcarryharStateDir, BridgeType: "claude-code", GracePeriod: -1,
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range inner.killed() {
		if strings.HasPrefix(c, "kill -KILL") {
			t.Fatalf("signalled the reused pid: %q", inner.killed())
		}
	}
	if inner.procs[102].dead {
		t.Fatal("the process that reused the pid was killed")
	}
}

// TS `gracePeriodMs: 0` waits for nothing after a signal: one check, then the
// next signal. A negative GracePeriod is that value (zero keeps the default).
func TestR101harnStopPreviousBridgeNegativeGraceDoesNotWait(t *testing.T) {
	s := newPortcarryharSandbox()
	s.procs[102].survivesTerm = true
	start := time.Now()
	if err := portcarryharStop(s, -1); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("StopPreviousBridge took %v with no grace period", d)
	}
	got := s.killed()
	if len(got) != 2 || got[0] != "kill -TERM 100 101 102" || got[1] != "kill -KILL 102" {
		t.Fatalf("kill commands = %q", got)
	}
}

// TS 'returns when the bridge survives SIGKILL': after KILL and its wait the
// call returns without error.
func TestR101harnStopPreviousBridgeReturnsWhenKillIsIgnored(t *testing.T) {
	inner := newPortcarryharSandbox()
	s := &r101harnSandbox{portcarryharSandbox: inner, afterSignal: func(cmd string, p *portcarryharSandbox) {
		p.procs[100].dead = false // survives even SIGKILL
	}}
	if err := StopPreviousBridge(context.Background(), StopPreviousBridgeOptions{
		Sandbox: s, BridgeStateDir: portcarryharStateDir, BridgeType: "claude-code", GracePeriod: -1,
	}); err != nil {
		t.Fatal(err)
	}
	got := inner.killed()
	if len(got) < 2 || !strings.HasPrefix(got[len(got)-1], "kill -KILL 100") {
		t.Fatalf("kill commands = %q", got)
	}
}

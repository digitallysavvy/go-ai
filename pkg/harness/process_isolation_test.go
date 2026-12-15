package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// isoSandbox is a sandbox that reports isolation and counts handle stops.
type isoSandbox struct {
	*mockSandbox
	isolated bool
	markers  []string
}

func (s *isoSandbox) ProcessesIsolatedFromHost(context.Context) bool { return s.isolated }
func (s *isoSandbox) StopSpawnedProcesses(_ context.Context, marker string) int {
	s.markers = append(s.markers, marker)
	return 1
}

// A session that does not report isolation counts as the host; wrappers
// forward both capabilities, and a gated session that cannot be set up
// counts as the host and stops nothing.
func TestSandboxProcessIsolationCapability(t *testing.T) {
	ctx := context.Background()
	if SandboxProcessesIsolatedFromHost(ctx, newMockSandbox()) {
		t.Fatal("a sandbox without the capability counts as isolated")
	}
	for _, isolated := range []bool{true, false} {
		target := &isoSandbox{mockSandbox: newMockSandbox(), isolated: isolated}
		if got := SandboxProcessesIsolatedFromHost(ctx, target); got != isolated {
			t.Fatalf("direct: %v, want %v", got, isolated)
		}
		gated := deferSandboxSetup(target, func(context.Context) error { return nil })
		if got := SandboxProcessesIsolatedFromHost(ctx, gated); got != isolated {
			t.Fatalf("gated: %v, want %v", got, isolated)
		}
		if n := gated.(SpawnedProcessStopper).StopSpawnedProcesses(ctx, "/state"); n != 1 || len(target.markers) != 1 || target.markers[0] != "/state" {
			t.Fatalf("gated stop: %d %q", n, target.markers)
		}
	}
	failing := deferSandboxSetup(&isoSandbox{mockSandbox: newMockSandbox(), isolated: true}, func(context.Context) error { return errors.New("setup failed") })
	if SandboxProcessesIsolatedFromHost(ctx, failing) {
		t.Fatal("a session that cannot be set up counts as isolated")
	}
	if n := failing.(SpawnedProcessStopper).StopSpawnedProcesses(ctx, "/state"); n != 0 {
		t.Fatalf("a session that cannot be set up stopped %d", n)
	}
	var plain providerutils.SandboxSession = gateSandboxSession(newMockSandbox(), &sandboxSetupGate{setup: func(context.Context) error { return nil }})
	if n := plain.(SpawnedProcessStopper).StopSpawnedProcesses(ctx, "/state"); n != 0 {
		t.Fatalf("a target without handles stopped %d", n)
	}
}

package local

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// The local sandbox runs on the host and says so; StopSpawnedProcesses stops
// only the held processes whose command carries the marker, through the
// procgroup handle. The processes here are builtin-only shells (`read` on a
// held stdin pipe), direct children of this test, unreaped until the handle
// kill: nothing else is in their session.
func TestStopSpawnedProcessesStopsOnlyMarkedHeldProcesses(t *testing.T) {
	ctx := context.Background()
	s, err := newTestProvider(t).CreateSession(ctx, harness.CreateSandboxSessionOptions{SessionID: "stop"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Destroy(ctx) //nolint:errcheck
	sess := s.(*Session)
	for _, v := range []providerutils.SandboxSession{sess, sess.Restricted()} {
		if harness.SandboxProcessesIsolatedFromHost(ctx, v) {
			t.Fatalf("%T reports isolation from the host", v)
		}
		if _, ok := v.(harness.SpawnedProcessStopper); !ok {
			t.Fatalf("%T is not a SpawnedProcessStopper", v)
		}
	}

	spawn := func(marker string) providerutils.WritableSandboxProcess {
		p, err := sess.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "read line # " + marker, Stdin: true})
		if err != nil {
			t.Fatal(err)
		}
		return p.(providerutils.WritableSandboxProcess)
	}
	marked := spawn("--bridge-state-dir /state/s1/bridge")
	other := spawn("--bridge-state-dir /state/s2/bridge")

	if n := sess.StopSpawnedProcesses(ctx, ""); n != 0 {
		t.Fatalf("empty marker stopped %d", n)
	}
	if n := sess.Restricted().(harness.SpawnedProcessStopper).StopSpawnedProcesses(ctx, "/state/s1/bridge"); n != 1 {
		t.Fatalf("stopped %d, want 1", n)
	}
	waited := make(chan struct{})
	go func() { _, _ = marked.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("the marked process did not end")
	}
	if code, exited := other.(interface{ ExitCode() (int, bool) }).ExitCode(); exited {
		t.Fatalf("the unmarked process ended (code %d)", code)
	}
	// An exited process is not counted again.
	if n := sess.StopSpawnedProcesses(ctx, "/state/s1/bridge"); n != 0 {
		t.Fatalf("stopped %d after the exit, want 0", n)
	}
	// The other one ends on EOF, without a signal.
	_ = other.Stdin().Close()
	if res, err := other.Wait(); err != nil || res.ExitCode != 1 && res.ExitCode != 0 {
		t.Fatalf("other: %+v %v", res, err)
	}
}

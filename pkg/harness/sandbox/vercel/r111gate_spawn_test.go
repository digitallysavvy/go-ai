package vercel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// CI run 46727797717 (round-111 gate), -race: a cancellation that lands after
// the remote command started but before Spawn stored the kill-on-cancel
// hook's stop function made context.AfterFunc run Kill at once, and Kill read
// stopKillOnCancel while Spawn wrote it (data race). The seam cancels the
// context in exactly that window; the command must still be killed once and
// Wait must return the cancellation cause.
func TestR111gateSpawnCancelledBeforeKillHookIsStored(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	f.CommandFn = func(_, _ string, _ []string, _ string, _ map[string]string) CommandScript {
		return CommandScript{Stdout: "x"}
	}
	sbx := newTestSandbox(t, f, "sbx_spawn_cancel_window")
	reason := errors.New("cancelled in the spawn window")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	kills := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.kills
	}
	spawnSeam = func(stage string) {
		switch stage {
		case "started":
			cancel(reason)
		case "registered":
			// Let the hook's Kill finish before Spawn stores the stop
			// function, the order a starved CI runner produced.
			deadline := time.Now().Add(30 * time.Second) // hang net only
			for kills() == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		}
	}
	defer func() { spawnSeam = nil }()

	proc, err := NewSession(sbx).Spawn(ctx, providerutils.SandboxProcessOptions{Command: "command"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := proc.Wait(); !errors.Is(err, reason) {
		t.Fatalf("Wait err = %v, want the cancellation cause", err)
	}
	deadline := time.Now().Add(30 * time.Second) // hang net only
	for {
		n := kills()
		if n == 1 {
			return
		}
		if n > 1 || time.Now().After(deadline) {
			t.Fatalf("kills = %d, want exactly 1", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

package vercel

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Sandbox.Stop is the one writer of the stopped status and the new snapshot id
// that does not come through a resume. Its fields are read by other
// goroutines (a call that resumes, CurrentSnapshotID).

// TestVercelSandboxStopOutcome: a refused stop returns the error and leaves
// the handle running (the next command goes to the same session, no resume);
// a stop that worked records the status, so the next command resumes, and
// reports the snapshot the stop produced.
func TestVercelSandboxStopOutcome(t *testing.T) {
	f, sbx, sessions := resumeFixture(t, "running")
	f.snapshotOnStop = true
	run := func() {
		t.Helper()
		if _, err := NewSession(sbx).Run(context.Background(), providerutils.SandboxProcessOptions{Command: "echo"}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}

	f.failStop = true
	if _, err := sbx.Stop(context.Background()); err == nil {
		t.Fatal("a refused stop returned no error")
	}
	run()
	f.failStop = false
	if got := (*sessions)[0]; got == resumeNewSession {
		t.Fatalf("after a refused stop the command went to session %q: the handle resumed", got)
	}

	snap, err := sbx.Stop(context.Background())
	if err != nil || snap == "" {
		t.Fatalf("Stop = %q, %v, want the snapshot id of the stop", snap, err)
	}
	if got := sbx.CurrentSnapshotID(); got != snap {
		t.Fatalf("CurrentSnapshotID = %q, want %q", got, snap)
	}
	run()
	if got := (*sessions)[len(*sessions)-1]; got != resumeNewSession {
		t.Fatalf("after a stop the command went to session %q, want the resumed %q", got, resumeNewSession)
	}
}

// TestVercelSandboxStopRacesReaders runs Stop against a reader of the snapshot
// id (the fake server takes one request at a time); under -race an unsynchronised write fails it.
func TestVercelSandboxStopRacesReaders(t *testing.T) {
	f, sbx, _ := resumeFixture(t, "racing")
	f.snapshotOnStop = true
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
	defer cancel()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = sbx.CurrentSnapshotID()
				_ = sbx.Persistent()
			}
		}
	}()
	for i := 0; i < 20 && ctx.Err() == nil; i++ {
		if _, err := sbx.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	if ctx.Err() != nil {
		t.Fatal("watchdog: the racing calls did not finish")
	}
}

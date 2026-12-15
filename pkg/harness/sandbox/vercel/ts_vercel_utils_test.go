package vercel

// Ports of packages/sandbox-vercel/src/utils.test.ts (template snapshots)
// against the fake API server. The TS cases use vitest fake timers; Go has no
// fake clock, so the poll interval is shortened (the package variable that
// holds the 500 ms TS SNAPSHOT_POLL_INTERVAL_MS) and the elapsed-time
// conditions are expressed as the number of list calls instead.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// existingTemplateBuilder makes getOrCreate resolve to an existing sandbox
// (the TS mock returns a sandbox without calling onCreate), so the snapshot has
// to be found by polling.
func existingTemplateBuilder(t *testing.T, f *fakeServer) {
	t.Helper()
	newTestSandbox(t, f, "prepared-template")
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > ignores automatic snapshots while waiting for a prepared template
func TestTSVercelUtilsIgnoresAutomaticSnapshotsWhileWaiting(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	existingTemplateBuilder(t, f)
	f.snapshots = []fakeSnapshot{{ID: "snap_automatic", Name: "prepared-template", Status: "created", CreationMethod: "automatic"}}
	f.onListSnapshots = func(call int) {
		if call == 2 { // the second listing has only the manual snapshot
			f.mu.Lock()
			f.snapshots = []fakeSnapshot{{ID: "snap_manual", Name: "prepared-template", Status: "created", CreationMethod: "manual"}}
			f.mu.Unlock()
		}
	}
	id, err := ensureTemplateSnapshot(context.Background(), NewAPIClient(f.URL(), testCreds()),
		CreateParams{Runtime: "node24", TimeoutMs: 60_000}, "prepared-template", nil, nil)
	if err != nil || id != "snap_manual" {
		t.Fatalf("id=%q err=%v, want snap_manual", id, err)
	}
	if f.listSnapshots != 2 {
		t.Fatalf("list calls = %d, want 2", f.listSnapshots)
	}
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > times out when no manual snapshot is published
func TestTSVercelUtilsTimesOutWhenNoManualSnapshotIsPublished(t *testing.T) {
	// TS advances 60_000 ms of fake time against a 500 ms interval: those are
	// the defaults the shortened run below stands in for.
	if snapshotPollInterval != 500*time.Millisecond || templateSnapshotWaitTimeout != 60*time.Second {
		t.Fatalf("defaults = %v / %v, want 500ms / 60s", snapshotPollInterval, templateSnapshotWaitTimeout)
	}
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	existingTemplateBuilder(t, f)
	_, err := ensureTemplateSnapshot(context.Background(), NewAPIClient(f.URL(), testCreds()),
		CreateParams{Runtime: "node24", TimeoutMs: 60_000}, "prepared-template", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Timed out waiting for snapshot") {
		t.Fatalf("err = %v, want Timed out waiting for snapshot", err)
	}
	if f.listSnapshots < 2 {
		t.Fatalf("list calls = %d: the wait must poll more than once", f.listSnapshots)
	}
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > waits for a manual snapshot published after 30 seconds
func TestTSVercelUtilsWaitsForManualSnapshotPublishedAfter30Seconds(t *testing.T) {
	// A snapshot available at 30.5 s shows at the poll made at 31 s, the 62nd
	// listing at the 500 ms interval (the first is made at 0 s). The interval is
	// shortened to 1 ms, the 60 s wait timeout stays the default.
	old := snapshotPollInterval
	snapshotPollInterval = time.Millisecond
	t.Cleanup(func() { snapshotPollInterval = old })
	if templateSnapshotWaitTimeout != 60*time.Second {
		t.Fatalf("wait timeout = %v, want 60s", templateSnapshotWaitTimeout)
	}
	f := newFakeServer()
	defer f.Close()
	existingTemplateBuilder(t, f)
	f.onListSnapshots = func(call int) {
		if call == 62 {
			f.mu.Lock()
			f.snapshots = append(f.snapshots, fakeSnapshot{ID: "snap_manual", Name: "prepared-template", Status: "created", CreationMethod: "manual"})
			f.mu.Unlock()
		}
	}
	id, err := ensureTemplateSnapshot(context.Background(), NewAPIClient(f.URL(), testCreds()),
		CreateParams{Runtime: "node24", TimeoutMs: 60_000}, "prepared-template", nil, nil)
	if err != nil || id != "snap_manual" {
		t.Fatalf("id=%q err=%v, want snap_manual", id, err)
	}
	if f.listSnapshots != 62 {
		t.Fatalf("list calls = %d, want 62", f.listSnapshots)
	}
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > keeps persistent: false on the live sandbox so stopping it writes no snapshot
func TestTSVercelUtilsKeepsPersistentFalseOnLiveSandbox(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	persistent := false
	if _, err := createLiveSandboxFromSnapshot(context.Background(), NewAPIClient(f.URL(), testCreds()),
		CreateParams{Runtime: "node24", TimeoutMs: 60_000, Persistent: &persistent}, "snap_derived", ""); err != nil {
		t.Fatal(err)
	}
	if len(f.createRequests) != 1 {
		t.Fatalf("create requests = %d", len(f.createRequests))
	}
	req := f.createRequests[0]
	if req.Runtime != "" || req.Image != "" || req.Timeout != 60_000 || req.Name != "" ||
		req.Persistent == nil || *req.Persistent ||
		req.Source == nil || req.Source.Type != "snapshot" || req.Source.SnapshotID != "snap_derived" {
		t.Fatalf("create request = %+v", req)
	}
	body, _ := json.Marshal(req)
	if !strings.Contains(string(body), `"persistent":false`) || strings.Contains(string(body), `"name"`) {
		t.Fatalf("wire body %s: want persistent false sent and no name", body)
	}
}

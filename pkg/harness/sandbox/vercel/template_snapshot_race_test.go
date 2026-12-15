package vercel

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"strings"
	"sync"
	"testing"
	"time"
)

// Ports the TS #23529 utils.test.ts cases for concurrent template snapshot
// creation.

func fastSnapshotPolling(t *testing.T) {
	t.Helper()
	oldInterval, oldTimeout := snapshotPollInterval, templateSnapshotWaitTimeout
	snapshotPollInterval, templateSnapshotWaitTimeout = 5*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { snapshotPollInterval, templateSnapshotWaitTimeout = oldInterval, oldTimeout })
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > makes concurrent callers wait for the creator to publish a manual snapshot
func TestEnsureTemplateSnapshotConcurrentCallersWaitForCreator(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	params := CreateParams{Runtime: "node24", TimeoutMs: 60_000}

	gate := make(chan struct{})
	started := make(chan struct{})
	var onCreateCalls int
	var mu sync.Mutex
	onCreate := func(ctx context.Context, _ *Sandbox) error {
		mu.Lock()
		onCreateCalls++
		mu.Unlock()
		close(started)
		testwait.Recv(t, gate)
		return nil
	}

	type result struct {
		id  string
		err error
	}
	creator := make(chan result, 1)
	go func() {
		id, err := ensureTemplateSnapshot(context.Background(), client, params, "prepared-template", nil, onCreate)
		creator <- result{id, err}
	}()
	testwait.Recv(t, started)

	waiter := make(chan result, 1)
	go func() {
		id, err := ensureTemplateSnapshot(context.Background(), client, params, "prepared-template", nil, onCreate)
		waiter <- result{id, err}
	}()
	// The waiter must observe the unfinished builder and poll; it must not
	// return an incomplete snapshot.
	select {
	case r := <-waiter:
		t.Fatalf("waiter returned before the creator published a snapshot: %+v", r)
	case <-time.After(60 * time.Millisecond):
	}
	close(gate)

	c, w := <-creator, <-waiter
	if c.err != nil || w.err != nil || c.id == "" || c.id != w.id {
		t.Fatalf("creator=%+v waiter=%+v", c, w)
	}
	if onCreateCalls != 1 || f.snapshotReqs != 1 {
		t.Fatalf("onCreate=%d snapshots=%d, want 1/1", onCreateCalls, f.snapshotReqs)
	}
}

// TS: packages/sandbox-vercel/src/utils.test.ts :: Vercel template snapshots > waits for the winner when concurrent builders hit a name conflict
func TestEnsureTemplateSnapshotWaitsForWinnerOnNameConflict(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	f.forceCreateError = &APIError{StatusCode: 400, Code: "bad_request", Message: "A sandbox with the name 'prepared-template' already exists for this project."}
	f.onListSnapshots = func(call int) {
		if call == 2 {
			f.mu.Lock()
			f.snapshots = append(f.snapshots, fakeSnapshot{ID: "snap_manual", Name: "prepared-template", Status: "created", CreationMethod: "manual"})
			f.mu.Unlock()
		}
	}
	cache := newSnapshotCache()
	called := false
	id, err := ensureTemplateSnapshot(context.Background(), client, CreateParams{Runtime: "node24"}, "prepared-template", cache, func(context.Context, *Sandbox) error {
		called = true
		return nil
	})
	if err != nil || id != "snap_manual" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if len(f.createRequests) != 1 { // getOrCreate called once
		t.Fatalf("create requests = %d, want 1", len(f.createRequests))
	}
	if called || f.snapshotReqs != 0 || f.listSnapshots != 2 {
		t.Fatalf("onCreate=%v snapshots=%d lists=%d", called, f.snapshotReqs, f.listSnapshots)
	}
	if cached, _ := cache.get("prepared-template"); cached != "snap_manual" {
		t.Fatalf("cache = %q", cached)
	}
}

func TestEnsureTemplateSnapshotIgnoresAutomaticSnapshotsAndTimesOut(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	f.forceCreateError = &APIError{StatusCode: 409, Message: "sandbox name already exists"}
	f.snapshots = []fakeSnapshot{
		{ID: "snap_auto", Name: "t", Status: "created", CreationMethod: "automatic"},
		{ID: "snap_failed", Name: "t", Status: "failed", CreationMethod: "manual"},
	}
	_, err := ensureTemplateSnapshot(context.Background(), client, CreateParams{Runtime: "node24"}, "t", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Timed out waiting for snapshot") {
		t.Fatalf("err = %v, want timeout (automatic / failed snapshots must be ignored)", err)
	}
}

func TestEnsureTemplateSnapshotOnCreateFailureDoesNotPoll(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	boom := errors.New("prepare failed")
	_, err := ensureTemplateSnapshot(context.Background(), client, CreateParams{Runtime: "node24"}, "t", nil, func(context.Context, *Sandbox) error { return boom })
	if !errors.Is(err, boom) || f.listSnapshots != 0 || f.snapshotReqs != 0 {
		t.Fatalf("err=%v lists=%d snapshots=%d", err, f.listSnapshots, f.snapshotReqs)
	}
}

func TestEnsureTemplateSnapshotOtherCreateErrorsPropagate(t *testing.T) {
	fastSnapshotPolling(t)
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	f.forceCreateError = &APIError{StatusCode: 400, Message: "invalid runtime"}
	_, err := ensureTemplateSnapshot(context.Background(), client, CreateParams{Runtime: "node24"}, "t", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || f.listSnapshots != 0 {
		t.Fatalf("err=%v lists=%d", err, f.listSnapshots)
	}
}

// The list endpoint of the real @vercel/sandbox API takes `project` (not
// `projectId`) and an opaque string `cursor`; pagination.next is a string.
func TestListSnapshotsUsesRealQueryAndStringCursor(t *testing.T) {
	f := newFakeServer()
	defer f.Close()
	client := NewAPIClient(f.URL(), testCreds())
	f.snapshotPageSize = 1
	f.snapshots = []fakeSnapshot{
		{ID: "snap_1", Name: "t", Status: "created", CreationMethod: "manual"},
		{ID: "snap_2", Name: "t", Status: "created", CreationMethod: "automatic"},
		{ID: "snap_3", Name: "t", Status: "created", CreationMethod: "manual"},
	}
	got, err := client.ListSnapshots(context.Background(), "t")
	if err != nil || len(got) != 3 || got[0].ID != "snap_3" || got[2].ID != "snap_1" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if len(f.snapshotListQueries) != 3 {
		t.Fatalf("expected 3 page requests, got %d", len(f.snapshotListQueries))
	}
	q := f.snapshotListQueries[0]
	if q.Get("project") != testCreds().ProjectID || q.Get("projectId") != "" || q.Get("sortOrder") != "desc" || q.Get("name") != "t" {
		t.Fatalf("query = %v", q)
	}
	if f.snapshotListQueries[1].Get("cursor") != "cur_1" {
		t.Fatalf("second page query = %v", f.snapshotListQueries[1])
	}
}

package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/workflow/src/stream-outbox.test.ts. TS createStreamOutbox
// is Go's unexported streamOutbox (push, commit, take); its flush is the end
// of a workflowStreamWriter call (held parts, then finish when SendFinish,
// then Close unless PreventClose), so the flush cases drive a writer with
// SendFinish off.

// wf2OutboxWritable is TS recordingWritable.
type wf2OutboxWritable struct {
	mu      sync.Mutex
	written []ModelCallStreamPart
	closed  bool
	fail    error
}

func (w *wf2OutboxWritable) Write(_ context.Context, p ModelCallStreamPart) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail != nil {
		return w.fail
	}
	w.written = append(w.written, p)
	return nil
}

func (w *wf2OutboxWritable) Close() error {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	return nil
}

func (w *wf2OutboxWritable) snapshot() ([]ModelCallStreamPart, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]ModelCallStreamPart(nil), w.written...), w.closed
}

// wf2WithoutDelivery is TS withoutDeliveryFields: the part without its write
// id (and commit id).
func wf2WithoutDelivery(p ModelCallStreamPart) ModelCallStreamPart {
	p.WriteID, p.CommitAttemptID = "", ""
	return p
}

func wf2WithoutDeliveryAll(parts []ModelCallStreamPart) []ModelCallStreamPart {
	var out []ModelCallStreamPart
	for _, p := range parts {
		out = append(out, wf2WithoutDelivery(p))
	}
	return out
}

func wf2Boundary() []ModelCallStreamPart {
	return []ModelCallStreamPart{{Type: provider.ChunkTypeFinishStep}, {Type: provider.ChunkTypeStartStep}}
}

// wf2Flush runs the end of a call over a writer whose outbox holds parts, and
// waits for the last Write or Close.
func wf2Flush(t *testing.T, w *wf2OutboxWritable, held []ModelCallStreamPart, preventClose bool) {
	t.Helper()
	off := false
	sw := newWorkflowStreamWriter(w, &off, preventClose, "")
	sw.mu.Lock()
	sw.outbox.push(held...)
	sw.mu.Unlock()
	sw.start(context.Background())
	sw.end(false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sw.wait(ctx); err != nil {
		t.Fatalf("writer: %v", err)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > holds parts until they are taken
func TestTSPortWf2OutboxHoldsPartsUntilTaken(t *testing.T) {
	var o streamOutbox
	o.push(wf2Boundary()...)
	if len(o.held) != 2 {
		t.Fatalf("held = %d parts, want 2 (hasParts)", len(o.held))
	}
	if got := wf2WithoutDeliveryAll(o.take()); !reflect.DeepEqual(got, wf2Boundary()) {
		t.Fatalf("take = %+v, want the boundary parts", got)
	}
	if len(o.held) != 0 {
		t.Fatalf("held = %d parts after take, want none (hasParts false)", len(o.held))
	}
	if got := o.take(); got != nil {
		t.Fatalf("second take = %+v, want nil", got)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > writes the held parts in order when flushed
//
// `writable.locked` is a WritableStream property with no Go form; the
// flush leaves the Writable open (PreventClose).
func TestTSPortWf2OutboxWritesHeldPartsInOrder(t *testing.T) {
	w := &wf2OutboxWritable{}
	wf2Flush(t, w, wf2Boundary(), true)
	written, closed := w.snapshot()
	if !reflect.DeepEqual(wf2WithoutDeliveryAll(written), wf2Boundary()) || closed {
		t.Fatalf("written = %+v, closed = %v; want the boundary parts, left open", written, closed)
	}
	for _, p := range written {
		if p.WriteID == "" {
			t.Fatalf("part %+v has no write id", p)
		}
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > writes nothing when nothing is held
func TestTSPortWf2OutboxWritesNothingWhenEmpty(t *testing.T) {
	w := &wf2OutboxWritable{}
	wf2Flush(t, w, nil, true)
	if written, _ := w.snapshot(); len(written) != 0 {
		t.Fatalf("written = %+v, want nothing", written)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > closes the stream after the held parts when asked to
func TestTSPortWf2OutboxClosesAfterHeldParts(t *testing.T) {
	w := &wf2OutboxWritable{}
	wf2Flush(t, w, []ModelCallStreamPart{{Type: provider.ChunkTypeFinish}}, false)
	written, closed := w.snapshot()
	if !reflect.DeepEqual(wf2WithoutDeliveryAll(written), []ModelCallStreamPart{{Type: provider.ChunkTypeFinish}}) || !closed {
		t.Fatalf("written = %+v, closed = %v; want [finish] and closed", written, closed)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > closes the stream when nothing is held
func TestTSPortWf2OutboxClosesWhenEmpty(t *testing.T) {
	w := &wf2OutboxWritable{}
	wf2Flush(t, w, nil, false)
	written, closed := w.snapshot()
	if len(written) != 0 || !closed {
		t.Fatalf("written = %+v, closed = %v; want nothing written and closed", written, closed)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > names the committed execution on the first part it writes
func TestTSPortWf2OutboxNamesCommitOnFirstPart(t *testing.T) {
	var o streamOutbox
	o.commit("attempt-1")
	o.push(wf2Boundary()...)
	got := o.take()
	if len(got) != 2 || got[0].Type != provider.ChunkTypeFinishStep || got[0].CommitAttemptID != "attempt-1" || got[1].CommitAttemptID != "" {
		t.Fatalf("take = %+v, want finish-step with commitAttemptId attempt-1, then a part without one", got)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > writes a commit of its own when no part is held
func TestTSPortWf2OutboxWritesOwnCommitWhenEmpty(t *testing.T) {
	var o streamOutbox
	o.commit("attempt-1")
	if len(o.held) != 0 {
		t.Fatalf("held = %d parts, want none (hasParts false)", len(o.held))
	}
	got := o.take()
	if len(got) != 1 || got[0].Type != ChunkTypeCommitStep || got[0].CommitAttemptID != "attempt-1" {
		t.Fatalf("take = %+v, want one commit-step part naming attempt-1", got)
	}
	if !reflect.DeepEqual(wf2WithoutDeliveryAll(got), []ModelCallStreamPart{{Type: ChunkTypeCommitStep}}) {
		t.Fatalf("take without delivery fields = %+v, want [commit-step]", wf2WithoutDeliveryAll(got))
	}
	if again := o.take(); again != nil {
		t.Fatalf("second take = %+v, want nil", again)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > ignores a commit without an execution
//
// TS passes undefined; the Go form is the empty attempt id.
func TestTSPortWf2OutboxIgnoresCommitWithoutExecution(t *testing.T) {
	var o streamOutbox
	o.commit("")
	if got := o.take(); got != nil {
		t.Fatalf("take = %+v, want nil", got)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > gives every part a write id that no other part has
func TestTSPortWf2OutboxWriteIDsAreUnique(t *testing.T) {
	var first, second streamOutbox
	first.push(wf2Boundary()...)
	firstBatch := first.take()
	first.push(wf2Boundary()...)
	second.push(wf2Boundary()...)
	all := append(append(append([]ModelCallStreamPart(nil), firstBatch...), first.take()...), second.take()...)
	seen := map[string]bool{}
	for _, p := range all {
		if p.WriteID == "" || seen[p.WriteID] {
			t.Fatalf("write ids of %+v: %q is empty or repeated", all, p.WriteID)
		}
		seen[p.WriteID] = true
	}
	if len(all) != 6 {
		t.Fatalf("parts = %d, want 6", len(all))
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: createStreamOutbox > holds and writes nothing without a writable
//
// Go creates the outbox and writer only for a call with a Writable; without
// one, a call whose local tool results and step boundaries would be held
// completes, and there is no writer to wait for.
func TestTSPortWf2OutboxWithoutWritableHoldsNothing(t *testing.T) {
	m := &wf2Model{steps: [][]provider.StreamChunk{wf2ToolStep(wf2Call("call-1", "testTool", map[string]interface{}{}))}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: wf2Tools("testTool")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if err := st.WaitWritable(ctx); err != nil {
		t.Fatalf("WaitWritable without a Writable = %v, want nil", err)
	}
}

// TS: packages/workflow/src/stream-outbox.test.ts :: writeStreamParts > releases the writable when a write fails
//
// TS's `locked` is the writer lock; the Go writer's equivalent release is
// that the failed Write stops the writing, the Writable is closed, and
// WaitWritable returns the Write's error.
func TestTSPortWf2WriterReleasesWritableWhenWriteFails(t *testing.T) {
	w := &wf2OutboxWritable{fail: errors.New("stream failed")}
	off := false
	sw := newWorkflowStreamWriter(w, &off, false, "")
	sw.mu.Lock()
	sw.outbox.push(wf2Boundary()...)
	sw.mu.Unlock()
	sw.start(context.Background())
	sw.end(false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := sw.wait(ctx)
	if err == nil || !strings.Contains(err.Error(), "stream failed") {
		t.Fatalf("wait error = %v, want one that carries %q", err, "stream failed")
	}
	if _, closed := w.snapshot(); !closed {
		t.Fatal("the Writable was not closed after the failed write")
	}
}

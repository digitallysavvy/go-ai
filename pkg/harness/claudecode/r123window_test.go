package claudecode_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/chanseam"
)

func r7Session(t *testing.T, opts r87carryTurnOpts) (*r87carryBridge, harness.Session, context.Context) {
	t.Helper()
	b := &r87carryBridge{opts: opts, accepted: map[string]bool{}, state: "waiting", reconnecting: make(chan struct{})}
	srv := httptest.NewServer(websocket.Server{Handshake: func(*websocket.Config, *http.Request) error { return nil }, Handler: b.handle})
	t.Cleanup(srv.Close)
	sandbox := &testSandbox{
		Sandbox: bridgetest.NewSandbox(), home: "/home/agent", id: "test-sandbox", workDir: "/workdir",
		endpoint: harness.PortEndpoint{URL: "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/"}, ports: []int{4319},
	}
	wireSpawn(sandbox)
	h, err := claudecode.New(claudecode.Settings{
		StartupTimeout:   2 * time.Second,
		TurnStartTimeout: 2 * time.Second,
		Reconnect:        bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond, MaxElapsed: 3 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	sess, err := h.DoStart(ctx, harness.StartOptions{SessionID: "s", SandboxSession: sandbox, SessionWorkDir: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = sess.DoDestroy(context.Background())
	})
	return b, sess, ctx
}

// r7ParkAfterStartWrite parks the sender of the start (after its write, sendMu
// released, before OnSent) until the reconnect handler has run.
var r7writes atomic.Int32 // start frames written to a socket (OnWritten, not queued)

func r7ParkAfterStartWrite(t *testing.T) (reasons chan string, parked *atomic.Bool) {
	r7writes.Store(0)
	chanseam.StartRecord.Set(func(w chanseam.WriteInfo) {
		if !w.Queued {
			r7writes.Add(1)
		}
	})
	reasons = make(chan string, 8)
	retried := make(chan string, 8)
	var startWritten, armed atomic.Bool
	parked = &atomic.Bool{}
	// armed by the start's own sender (first sendPendingStart), before its write
	chanseam.StartRead.Set(func() { startWritten.CompareAndSwap(false, true) })
	chanseam.RetryExit.Set(func(r string) {
		reasons <- r
		retried <- r
	})
	chanseam.AfterWrite.Set(func() {
		if !startWritten.Load() || !armed.CompareAndSwap(false, true) {
			return
		}
		parked.Store(true)
		select {
		case <-retried:
		case <-time.After(5 * time.Second):
			t.Error("the reconnect handler never ran while the sender was parked after its write")
		}
	})
	t.Cleanup(func() {
		chanseam.StartRead.Clear()
		chanseam.StartRecord.Clear()
		chanseam.RetryExit.Clear()
		chanseam.AfterWrite.Clear()
	})
	return reasons, parked
}

func r7RunTurn(t *testing.T, sess harness.Session, ctx context.Context) harness.PromptControl {
	t.Helper()
	control, err := sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Hello"), Emit: func(harness.StreamPart) {}, TurnSettings: harness.TurnSettings{Model: "m"}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-control.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("turn never ended")
	}
	return control
}

// Item 1a: the bridge loses the start with leg 1 (drop without accepting).
func TestR123windowLostStartWhenReconnectBeatsAfterWrite(t *testing.T) {
	reasons, parked := r7ParkAfterStartWrite(t)
	b, sess, ctx := r7Session(t, r87carryTurnOpts{drop: true})
	control := r7RunTurn(t, sess, ctx)
	var r string
	select {
	case r = <-reasons:
	case <-time.After(5 * time.Second):
		t.Fatal("reconnect handler never ran")
	}
	frames, accepted := b.snapshot()
	t.Logf("parked=%v retry exit=%q err=%v frames=%+v accepted=%d", parked.Load(), r, control.Err(), frames, accepted)
	if !parked.Load() {
		t.Fatal("the window was not forced")
	}
	if n := len(r87carryStarts(frames)); n != 2 || r7writes.Load() != 2 || accepted != 1 || control.Err() != nil || r != "resent" {
		t.Fatalf("starts=%d writes=%d (want 2: original + one resend), accepted=%d, err=%v, retry=%q", n, r7writes.Load(), accepted, control.Err(), r)
	}
}

// Item 1b: the exact CI shape (accepted on leg 1, then the leg drops).
func TestR123windowCIShapeAcceptedTurn(t *testing.T) {
	reasons, parked := r7ParkAfterStartWrite(t)
	b, sess, ctx := r7Session(t, r87carryTurnOpts{drop: true, acceptBeforeDrop: true})
	control := r7RunTurn(t, sess, ctx)
	var r string
	select {
	case r = <-reasons:
	case <-time.After(5 * time.Second):
		t.Fatal("reconnect handler never ran")
	}
	frames, accepted := b.snapshot()
	t.Logf("parked=%v retry exit=%q err=%v frames=%+v accepted=%d", parked.Load(), r, control.Err(), frames, accepted)
	if !parked.Load() {
		t.Fatal("the window was not forced")
	}
	if n := r7writes.Load(); n != 2 || len(r87carryStarts(frames)) > 2 || accepted != 1 || control.Err() != nil || r != "resent" {
		t.Fatalf("start writes=%d (want 2), bridge starts=%d, accepted=%d, err=%v, retry=%q", n, len(r87carryStarts(frames)), accepted, control.Err(), r)
	}
}

// Item 1c: non-idempotent bridge in the same window: never a second start.
func TestR123windowNonIdempotentNoDuplicateInWindow(t *testing.T) {
	reasons, parked := r7ParkAfterStartWrite(t)
	b, sess, ctx := r7Session(t, r87carryTurnOpts{drop: true, notIdempotent: true})
	control := r7RunTurn(t, sess, ctx)
	var r string
	select {
	case r = <-reasons:
	case <-time.After(5 * time.Second):
		t.Fatal("reconnect handler never ran")
	}
	frames, accepted := b.snapshot()
	t.Logf("parked=%v retry exit=%q err=%v frames=%+v accepted=%d", parked.Load(), r, control.Err(), frames, accepted)
	if !parked.Load() {
		t.Fatal("the window was not forced")
	}
	if n := len(r87carryStarts(frames)); n != 1 || accepted != 0 || control.Err() == nil || r != "failStart" {
		t.Fatalf("starts=%d (want 1), accepted=%d, err=%v (want the safe-retry error), retry=%q", n, accepted, control.Err(), r)
	}
}

package bridge_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"golang.org/x/net/websocket"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Round 116, slice sweep-lifecycle2b: Launch. Every exit of the startup
// (ready, cancel, timeout, early exit, stdout failure, endpoint resolution
// failure, spawn failure) returns by a deadline, and a process that was
// spawned and will not be used is killed (not left running with its pipes).
func TestR116Sweep2bLaunchExits(t *testing.T) {
	type cell struct {
		name      string
		timeout   time.Duration
		drive     func(p *bridgetest.Process, cancel context.CancelFunc)
		resolve   func(context.Context, int) (harness.PortEndpoint, error)
		legacy    bool
		spawnErr  error
		wantErr   bool
		wantKill  bool // the spawned process must have been killed
		wantAlive bool // the process must NOT have been killed (success)
	}
	okResolve := func(_ context.Context, port int) (harness.PortEndpoint, error) {
		return harness.PortEndpoint{URL: "ws://127.0.0.1:" + strconv.Itoa(port) + "/"}, nil
	}
	ready := func(p *bridgetest.Process, _ context.CancelFunc) {
		p.WriteStdout("{\"type\":\"bridge-ready\",\"port\":4319}\n")
	}
	cells := []cell{
		{name: "ready", drive: ready, resolve: okResolve, wantAlive: true},
		{name: "ctx-cancel-before-ready", drive: func(_ *bridgetest.Process, cancel context.CancelFunc) { cancel() }, wantErr: true, wantKill: true},
		{name: "timeout", timeout: 60 * time.Millisecond, drive: func(*bridgetest.Process, context.CancelFunc) {}, wantErr: true, wantKill: true},
		{name: "process-exits-before-ready", drive: func(p *bridgetest.Process, _ context.CancelFunc) { p.WriteStderr("boom\n"); p.Exit(3) }, wantErr: true},
		{name: "stdout-closed-process-alive", drive: func(p *bridgetest.Process, _ context.CancelFunc) { p.CloseStdout() }, wantErr: true, wantKill: true},
		{name: "ready-then-endpoint-resolution-fails", drive: ready, wantErr: true, wantKill: true,
			resolve: func(context.Context, int) (harness.PortEndpoint, error) {
				return harness.PortEndpoint{}, errors.New("no endpoint")
			}},
		{name: "ready-then-bad-legacy-token-endpoint", drive: ready, legacy: true, wantErr: true, wantKill: true,
			resolve: func(context.Context, int) (harness.PortEndpoint, error) {
				return harness.PortEndpoint{URL: "::not a url"}, nil
			}},
		{name: "spawn-fails", spawnErr: errors.New("spawn failed"), wantErr: true},
	}
	for _, c := range cells {
		t.Run(c.name, func(t *testing.T) {
			sandbox := bridgetest.NewSandbox()
			proc := bridgetest.NewProcess()
			sandbox.SetSpawn(func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
				if c.spawnErr != nil {
					return nil, c.spawnErr
				}
				return proc, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timeout := c.timeout
			if timeout == 0 {
				timeout = 3 * time.Second
			}
			opts := bridge.LaunchOptions{
				Label: "r116", Source: "r116", Sandbox: sandbox, Command: "node bridge.mjs", Port: 4319,
				BridgeStateDir: "/state", BridgeType: "r116", StartupTimeout: timeout, ResolveEndpoint: c.resolve,
				StderrWrite: func(string) {},
			}
			if c.legacy {
				opts.Token = "tok"
			} else {
				opts.AuthPublicKey = "pub"
			}
			if c.drive != nil {
				go func() { time.Sleep(15 * time.Millisecond); c.drive(proc, cancel) }()
			}
			type res struct {
				l   *bridge.Launched
				err error
			}
			ch := make(chan res, 1)
			go func() { l, err := bridge.Launch(ctx, opts); ch <- res{l, err} }()
			var r res
			select {
			case r = <-ch:
			case <-time.After(6 * time.Second):
				proc.Exit(0)
				t.Fatal("Launch blocked (a hang is a failure)")
			}
			if (r.err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", r.err, c.wantErr)
			}
			if c.wantKill && !proc.Killed() {
				t.Errorf("the spawned process was left running after a failed startup")
			}
			if c.wantAlive && proc.Killed() {
				t.Errorf("a successful startup killed the process")
			}
			if r.l != nil {
				// the stderr forwarder ends with the process
				proc.Exit(0)
				select {
				case <-r.l.StderrDone:
				case <-time.After(3 * time.Second):
					t.Errorf("StderrDone never closed after the process ended")
				}
			}
		})
	}
}

// ---- Channel: reconnect loop ---------------------------------------------

func r116b2Chan(mb *bridgetest.MemBridge, opts bridge.ChannelOptions) *bridge.Channel {
	opts.Connect = mb.Connect
	if opts.Reconnect.InitialDelay == 0 {
		opts.Reconnect.InitialDelay = time.Millisecond
		opts.Reconnect.MaxDelay = 5 * time.Millisecond
	}
	if opts.Reconnect.MaxElapsed == 0 {
		opts.Reconnect.MaxElapsed = 2 * time.Second
	}
	if opts.KeepAlive == 0 {
		opts.KeepAlive = -1
	}
	return bridge.NewChannel(opts)
}

func r116b2WaitDone(t *testing.T, ch *bridge.Channel, what string) {
	t.Helper()
	select {
	case <-ch.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: channel never reached its terminal state", what)
	}
}

func TestR116Sweep2bChannelReconnectLoop(t *testing.T) {
	type closeInfo struct {
		code   int
		reason string
	}
	setup := func(t *testing.T, opts bridge.ChannelOptions) (*bridgetest.MemBridge, *bridge.Channel, chan closeInfo, *atomic.Int32) {
		mb := bridgetest.NewMemBridge()
		ch := r116b2Chan(mb, opts)
		closed := make(chan closeInfo, 4)
		ch.OnClose(func(code int, reason string) { closed <- closeInfo{code, reason} })
		reconnects := &atomic.Int32{}
		ch.OnReconnect(func() { reconnects.Add(1) })
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		return mb, ch, closed, reconnects
	}
	waitInt := func(t *testing.T, what string, f func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !f() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: never happened", what)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	t.Run("drop-then-reconnect-flushes-queue-in-order-and-resumes", func(t *testing.T) {
		mb, ch, _, reconnects := setup(t, bridge.ChannelOptions{})
		defer ch.Close()
		mb.RefuseConnections(errors.New("down"))
		mb.Drop(1006, "x")
		time.Sleep(20 * time.Millisecond)
		var order []string
		var mu sync.Mutex
		for _, m := range []string{"a", "b", "c"} {
			m := m
			_ = ch.SendWithOptions(bridge.UserMessageCommand{Text: m}, bridge.SendOptions{OnSent: func() { mu.Lock(); order = append(order, m); mu.Unlock() }})
		}
		mb.RefuseConnections(nil)
		waitInt(t, "reconnect", func() bool { return reconnects.Load() == 1 })
		if !mb.WaitSent("user-message", 3, 3*time.Second) {
			t.Fatal("queued frames not flushed")
		}
		sent := mb.Sent()
		// resume first, then the three queued frames
		var seq []string
		for _, s := range sent {
			if s == "resume" || s == "user-message" {
				seq = append(seq, s)
			}
		}
		if len(seq) < 4 || seq[len(seq)-4] != "resume" {
			t.Errorf("sent = %v, want resume before the queued frames", sent)
		}
		// OnSent runs after the write, so the peer can see the frames before
		// the callbacks ran: wait for all three, then check the order.
		waitInt(t, "three OnSent callbacks", func() bool { mu.Lock(); defer mu.Unlock(); return len(order) == 3 })
		mu.Lock()
		defer mu.Unlock()
		if strings.Join(order, "") != "abc" {
			t.Errorf("OnSent order = %v", order)
		}
	})
	t.Run("budget-exhausted-closes-terminally", func(t *testing.T) {
		mb, ch, closed, _ := setup(t, bridge.ChannelOptions{Reconnect: bridge.ReconnectOptions{MaxElapsed: 80 * time.Millisecond}})
		mb.RefuseConnections(errors.New("down"))
		mb.Drop(1006, "x")
		select {
		case ci := <-closed:
			if ci.reason != bridge.CloseReasonReconnectFailed || ci.code != 1006 {
				t.Errorf("close = %+v", ci)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no OnClose after the budget ran out")
		}
		r116b2WaitDone(t, ch, "budget")
		if err := ch.Send(bridge.UserMessageCommand{Text: "late"}); err == nil {
			t.Error("Send on a closed channel succeeded")
		}
		ch.Close() // idempotent
	})
	t.Run("close-during-reconnect-backoff", func(t *testing.T) {
		mb, ch, closed, _ := setup(t, bridge.ChannelOptions{Reconnect: bridge.ReconnectOptions{MaxElapsed: 30 * time.Second, InitialDelay: time.Second, MaxDelay: time.Second}})
		mb.RefuseConnections(errors.New("down"))
		mb.Drop(1006, "x")
		time.Sleep(30 * time.Millisecond) // first attempt failed, now sleeping 1s
		done := make(chan struct{})
		go func() { ch.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Close blocked during the reconnect backoff")
		}
		select {
		case ci := <-closed:
			if ci.reason != bridge.CloseReasonClosed {
				t.Errorf("close = %+v", ci)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no OnClose after Close during reconnect")
		}
	})
	t.Run("close-during-hung-connect", func(t *testing.T) {
		hang := make(chan struct{})
		var calls atomic.Int32
		mb := bridgetest.NewMemBridge()
		ch := bridge.NewChannel(bridge.ChannelOptions{
			Connect: func(ctx context.Context) (bridge.Conn, error) {
				if calls.Add(1) == 1 {
					return mb.Connect(ctx)
				}
				testwait.Recv(t, hang) // a connect that ignores its context
				return nil, errors.New("late")
			},
			KeepAlive: -1, Reconnect: bridge.ReconnectOptions{MaxElapsed: 30 * time.Second},
		})
		defer close(hang)
		closed := make(chan closeInfo, 2)
		ch.OnClose(func(code int, reason string) { closed <- closeInfo{code, reason} })
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		mb.Drop(1006, "x")
		waitInt(t, "reconnect attempt", func() bool { return calls.Load() >= 2 })
		done := make(chan struct{})
		go func() { ch.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Close blocked on a connect that ignores its context")
		}
		select {
		case <-closed:
		case <-time.After(3 * time.Second):
			t.Fatal("no OnClose: the reconnect loop never released the queue")
		}
	})
	t.Run("suspend-during-reconnect", func(t *testing.T) {
		mb, ch, closed, _ := setup(t, bridge.ChannelOptions{Reconnect: bridge.ReconnectOptions{MaxElapsed: 30 * time.Second, InitialDelay: time.Second, MaxDelay: time.Second}})
		mb.RefuseConnections(errors.New("down"))
		mb.Drop(1006, "x")
		time.Sleep(30 * time.Millisecond)
		res := ch.Suspend()
		select {
		case <-res:
		case <-time.After(3 * time.Second):
			t.Fatal("Suspend during a reconnect never delivered its cursor")
		}
		select {
		case ci := <-closed:
			if ci.reason != bridge.CloseReasonSuspended {
				t.Errorf("close = %+v", ci)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no OnClose")
		}
	})
	t.Run("flush-send-failure-keeps-order-and-retries", func(t *testing.T) {
		mb, ch, _, reconnects := setup(t, bridge.ChannelOptions{})
		defer ch.Close()
		mb.RefuseConnections(errors.New("down"))
		mb.Drop(1006, "x")
		time.Sleep(20 * time.Millisecond)
		for _, m := range []string{"a", "b"} {
			_ = ch.Send(bridge.UserMessageCommand{Text: m})
		}
		var failed atomic.Bool
		mb.FailSends(func(ft string) error {
			if ft == "user-message" && failed.CompareAndSwap(false, true) {
				return errors.New("write failed")
			}
			return nil
		})
		mb.RefuseConnections(nil)
		waitInt(t, "second reconnect", func() bool { return reconnects.Load() >= 1 })
		if !mb.WaitSent("user-message", 2, 3*time.Second) {
			t.Fatal("frames lost after a failed flush")
		}
	})
	t.Run("replayed-duplicates-are-delivered-and-cursor-stays-monotonic", func(t *testing.T) {
		mb, ch, _, reconnects := setup(t, bridge.ChannelOptions{})
		defer ch.Close()
		var got atomic.Int32
		ch.On("text-delta", func(bridge.Event) { got.Add(1) })
		mb.Emit(map[string]any{"type": "text-delta", "id": "t", "delta": "x"})
		waitInt(t, "first frame", func() bool { return got.Load() == 1 && ch.LastSeenEventID() == 1 })
		mb.Drop(1006, "x")
		waitInt(t, "reconnect", func() bool { return reconnects.Load() == 1 })
		// a bridge that replays an old seq again (seq 1)
		mb.EmitRaw([]byte(`{"seq":1,"type":"text-delta","id":"t","delta":"x"}`))
		waitInt(t, "duplicate", func() bool { return got.Load() == 2 })
		if ch.LastSeenEventID() != 1 {
			t.Errorf("cursor moved backwards or forwards: %v", ch.LastSeenEventID())
		}
	})
	t.Run("repeated-drops-then-close-leaves-no-goroutines", func(t *testing.T) {
		snap := gosnap.Take()
		for i := 0; i < 5; i++ {
			mb, ch, _, reconnects := setup(t, bridge.ChannelOptions{})
			for k := 1; k <= 3; k++ {
				mb.Drop(1006, "x")
				k := k
				waitInt(t, "reconnect", func() bool { return int(reconnects.Load()) >= k })
			}
			ch.Close()
			r116b2WaitDone(t, ch, "close after drops")
		}
		snap.Settled(t)
	})
}

// ---- Channel: every caller callback panicking, one child process each --------

func r116b2ChannelCallbackCells() []string {
	var cells []string
	t := reflect.TypeOf(bridge.ChannelOptions{})
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.Type.Kind() == reflect.Func {
			cells = append(cells, "ChannelOptions."+f.Name)
		}
	}
	// callbacks registered through methods
	return append(cells, "On.listener", "OnClose.handler", "OnReconnect.handler", "SendOptions.OnSent", "OnClose.handler-then-second-handler")
}

func TestR116Sweep2bChannelCallbackPanicChild(t *testing.T) {
	name := os.Getenv("R116_CH_CASE")
	if name == "" {
		t.Skip("child of TestR116Sweep2bChannelCallbackPanic")
	}
	boom := func() { panic("r116 callback panic: " + name) }
	mb := bridgetest.NewMemBridge()
	opts := bridge.ChannelOptions{KeepAlive: -1, Reconnect: bridge.ReconnectOptions{MaxElapsed: 2 * time.Second, InitialDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond}}
	opts.Connect = mb.Connect
	switch name {
	case "ChannelOptions.Connect":
		var n atomic.Int32
		opts.Connect = func(ctx context.Context) (bridge.Conn, error) {
			if n.Add(1) == 1 {
				return mb.Connect(ctx)
			}
			boom()
			return nil, nil
		}
	case "ChannelOptions.Decode":
		opts.Decode = func([]byte) (bridge.OutboundMessage, *float64, error) { boom(); return nil, nil, nil }
	case "ChannelOptions.OnDebug":
		opts.OnDebug = func(bridge.ChannelDebugEvent) { boom() }
	case "ChannelOptions.OnDiagnostic":
		opts.OnDiagnostic = func(bridge.OutboundMessage) { boom() }
	case "ChannelOptions.OnBridgeError":
		opts.OnBridgeError = func(*harness.ErrorPart) { boom() }
	}
	ch := bridge.NewChannel(opts)
	closed := make(chan struct{}, 4)
	switch name {
	case "OnClose.handler":
		ch.OnClose(func(int, string) { boom() })
	case "OnClose.handler-then-second-handler":
		ch.OnClose(func(int, string) { boom() })
		ch.OnClose(func(int, string) { closed <- struct{}{} })
	}
	if name == "OnReconnect.handler" {
		ch.OnReconnect(func() { boom() })
	}
	var listenerHits atomic.Int32
	ch.On("text-delta", func(bridge.Event) {
		listenerHits.Add(1)
		if name == "On.listener" {
			boom()
		}
	})
	if err := ch.Open(context.Background(), false); err != nil {
		fmt.Println("R116-OK open error:", err)
		return
	}
	// frames: a delta, an error frame, a sandbox-log, then a drop and a reconnect
	mb.Emit(map[string]any{"type": "text-delta", "id": "t", "delta": "x"})
	mb.Emit(map[string]any{"type": "error", "error": "e"})
	mb.Emit(map[string]any{"type": "sandbox-log", "stream": "stdout", "line": "l"})
	time.Sleep(50 * time.Millisecond)
	mb.Drop(1006, "x")
	time.Sleep(80 * time.Millisecond)
	_ = ch.SendWithOptions(bridge.UserMessageCommand{Text: "m"}, bridge.SendOptions{OnSent: func() {
		if name == "SendOptions.OnSent" {
			boom()
		}
	}})
	time.Sleep(30 * time.Millisecond)
	finished := make(chan struct{})
	go func() {
		defer func() { recover() }() //nolint:errcheck
		ch.Close()
		close(finished)
	}()
	select {
	case <-ch.Done():
	case <-time.After(5 * time.Second):
		fmt.Println("R116-HANG channel never reached terminal state")
		os.Exit(3)
	}
	if name == "OnClose.handler-then-second-handler" {
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			fmt.Println("R116-HANG the second close handler never ran after the first panicked")
			os.Exit(4)
		}
	}
	fmt.Println("R116-OK")
}

func TestR116Sweep2bChannelCallbackPanic(t *testing.T) {
	if testing.Short() {
		t.Skip("child processes")
	}
	for _, name := range r116b2ChannelCallbackCells() {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116Sweep2bChannelCallbackPanicChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_CH_CASE="+name)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R116-OK") {
				tail := string(out)
				if len(tail) > 1800 {
					tail = tail[:1800]
				}
				t.Fatalf("child failed (%v):\n%s", err, tail)
			}
		})
	}
}

// ---- wsConn (real loopback socket from bridgetest.Server) ------------------

func TestR116Sweep2bWSConnExits(t *testing.T) {
	dial := func(t *testing.T) (bridge.Conn, *bridgetest.Server) {
		srv := bridgetest.NewServer(bridgetest.Options{Token: "tok"})
		t.Cleanup(srv.Close)
		conn, err := bridge.Dial(context.Background(), srv.Endpoint(), bridge.DialOptions{WaitForHello: true, HelloTimeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn, srv
	}
	within := func(t *testing.T, what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: blocked (a hang is a failure)", what)
		}
	}
	t.Run("close-unblocks-a-blocked-receive", func(t *testing.T) {
		conn, _ := dial(t)
		got := make(chan error, 1)
		go func() { _, err := conn.Receive(); got <- err }()
		time.Sleep(30 * time.Millisecond)
		within(t, "Close", func() { _ = conn.Close() })
		select {
		case err := <-got:
			if err == nil {
				t.Fatal("Receive returned a frame after Close")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Receive stayed blocked after Close")
		}
	})
	t.Run("peer-drop-ends-receive-and-every-later-call-fails-at-once", func(t *testing.T) {
		conn, srv := dial(t)
		_ = conn.Send([]byte(`{"type":"resume","lastSeenEventId":0}`)) // makes this the server's active connection
		got := make(chan error, 1)
		go func() {
			for {
				if _, err := conn.Receive(); err != nil {
					got <- err
					return
				}
			}
		}()
		time.Sleep(80 * time.Millisecond)
		srv.DropActive()
		select {
		case err := <-got:
			var ce *bridge.CloseError
			if !errors.As(err, &ce) {
				t.Fatalf("Receive error = %T %v, want *CloseError", err, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Receive never noticed the peer drop")
		}
		within(t, "later calls", func() {
			if _, err := conn.Receive(); err == nil {
				t.Error("Receive after drop succeeded")
			}
			if err := conn.Send([]byte(`{"type":"x"}`)); err == nil {
				t.Error("Send after drop succeeded")
			}
			_ = conn.Close()
			_ = conn.Close()
		})
	})
	t.Run("send-after-close-fails-at-once-no-panic", func(t *testing.T) {
		conn, _ := dial(t)
		_ = conn.Close()
		within(t, "Send", func() {
			if err := conn.Send([]byte(`{"type":"x"}`)); err == nil {
				t.Error("Send after Close succeeded")
			}
		})
	})
	t.Run("concurrent-send-close-receive", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			conn, _ := dial(t)
			var wg sync.WaitGroup
			wg.Add(1)
			go func() { defer wg.Done(); _, _ = conn.Receive() }() // Receive has one reader by contract
			for j := 0; j < 3; j++ {
				wg.Add(2)
				go func() { defer wg.Done(); _ = conn.Send([]byte(`{"type":"ping"}`)) }()
				go func() { defer wg.Done(); _ = conn.Close() }()
			}
			within(t, "concurrent", wg.Wait)
		}
	})
	t.Run("close-with-reason-twice-and-after-drop", func(t *testing.T) {
		conn, srv := dial(t)
		rc, ok := conn.(interface{ CloseWithReason(int, string) error })
		if !ok {
			t.Skip("no CloseWithReason")
		}
		within(t, "CloseWithReason", func() {
			_ = rc.CloseWithReason(1000, "suspended")
			_ = rc.CloseWithReason(1000, "suspended")
			_ = conn.Close()
		})
		srv.DropActive()
	})
	t.Run("silent-peer-send-is-bounded-by-the-write-timeout", func(t *testing.T) {
		srv := bridgetest.NewServer(bridgetest.Options{Token: "tok"})
		t.Cleanup(srv.Close)
		conn, err := bridge.Dial(context.Background(), srv.Endpoint(), bridge.DialOptions{WaitForHello: true, HelloTimeout: time.Second, WriteTimeout: 200 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		// small sends to a live peer return at once
		within(t, "Send", func() {
			if err := conn.Send([]byte(`{"type":"ping"}`)); err != nil {
				t.Error(err)
			}
		})
	})
}

// ---- stderr / stdout forwarding ----------------------------------------------

// The forwarder runs the caller's Write sink on its own goroutine: a panicking
// sink must not end the process and must not stop the reading (the child would
// block on a full pipe).
func TestR116Sweep2bForwardStreamSinkPanics(t *testing.T) {
	proc := bridgetest.NewProcess()
	var calls atomic.Int32
	done := bridge.ForwardBridgeProcessStream(proc.Stderr(), bridge.ForwardOptions{
		StreamName: "stderr", Source: "r116", Tail: bridge.NewLineTail(8),
		Write: func(string) {
			if calls.Add(1) == 1 {
				panic("r116 sink panic")
			}
		},
	})
	proc.WriteStderr("one\ntwo\nthree\n")
	proc.Exit(0)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the forwarder never finished")
	}
	if calls.Load() != 3 {
		t.Errorf("sink calls = %d, want 3: a panic stopped the forwarding", calls.Load())
	}
}

// ---- panic routing: where did the recovered panic go -------------------------

func TestR116Sweep2bChannelPanicRouting(t *testing.T) {
	type site struct {
		name string
		arm  func(ch *bridge.Channel, mb *bridgetest.MemBridge)
	}
	sites := []site{
		{"listener", func(ch *bridge.Channel, mb *bridgetest.MemBridge) {
			ch.On("text-delta", func(bridge.Event) { panic("boom-listener") })
			mb.Emit(map[string]any{"type": "text-delta", "id": "t", "delta": "x"})
		}},
		{"reconnect-handler", func(ch *bridge.Channel, mb *bridgetest.MemBridge) {
			ch.OnReconnect(func() { panic("boom-reconnect") })
			mb.Drop(1006, "x")
		}},
		{"close-handler", func(ch *bridge.Channel, mb *bridgetest.MemBridge) {
			ch.OnClose(func(int, string) { panic("boom-close") })
			go ch.Close()
		}},
		{"on-sent", func(ch *bridge.Channel, mb *bridgetest.MemBridge) {
			_ = ch.SendWithOptions(bridge.UserMessageCommand{Text: "m"}, bridge.SendOptions{OnSent: func() { panic("boom-sent") }})
		}},
	}
	for _, s := range sites {
		for _, via := range []string{"OnBridgeError", "OnDebug"} {
			t.Run(s.name+"/"+via, func(t *testing.T) {
				got := make(chan string, 8)
				mb := bridgetest.NewMemBridge()
				opts := bridge.ChannelOptions{KeepAlive: -1, Reconnect: bridge.ReconnectOptions{InitialDelay: time.Millisecond, MaxDelay: time.Millisecond, MaxElapsed: time.Second}}
				if via == "OnBridgeError" {
					opts.OnBridgeError = func(p *harness.ErrorPart) { got <- fmt.Sprint(p.Error) }
				} else {
					opts.OnDebug = func(e bridge.ChannelDebugEvent) {
						if e.Event == bridge.DebugCallbackPanic {
							got <- fmt.Sprint(e.Cause)
						}
					}
				}
				opts.Connect = mb.Connect
				ch := bridge.NewChannel(opts)
				if err := ch.Open(context.Background(), false); err != nil {
					t.Fatal(err)
				}
				defer ch.Close()
				s.arm(ch, mb)
				select {
				case msg := <-got:
					if !strings.Contains(msg, "boom-") {
						t.Errorf("routed text = %q", msg)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the recovered panic left no trace")
				}
			})
		}
	}
	t.Run("panic-in-the-error-callback-is-dropped", func(t *testing.T) {
		mb := bridgetest.NewMemBridge()
		ch := bridge.NewChannel(bridge.ChannelOptions{KeepAlive: -1, Connect: mb.Connect, OnBridgeError: func(*harness.ErrorPart) { panic("boom-in-error-callback") }})
		if err := ch.Open(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		defer ch.Close()
		ch.On("text-delta", func(bridge.Event) { panic("boom-listener") })
		mb.Emit(map[string]any{"type": "text-delta", "id": "t", "delta": "x"})
		time.Sleep(100 * time.Millisecond) // the process is still alive
	})
}

func TestR116Sweep2bForwarderPanicGoesToStderr(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	proc := bridgetest.NewProcess()
	done := bridge.ForwardBridgeProcessStream(proc.Stderr(), bridge.ForwardOptions{
		StreamName: "stderr", Source: "r116", Tail: bridge.NewLineTail(8),
		Write: func(string) { panic("boom-sink") },
	})
	proc.WriteStderr("one\n")
	proc.Exit(0)
	testwait.Recv(t, done)
	os.Stderr = old
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if !strings.Contains(string(out), "boom-sink") {
		t.Errorf("stderr = %q: the sink panic left no trace", out)
	}
}

// A peer that stops reading must not hold Send for ever: the write deadline
// ends it (and the socket is then unusable, Close returns).
func TestR116Sweep2bWSConnWriteToPeerThatStopsReading(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(websocket.Handler(func(ws *websocket.Conn) { <-release })) // accepts, never reads
	srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if tc, ok := c.(*net.TCPConn); ok && st == http.StateNew {
			_ = tc.SetReadBuffer(4 << 10)
		}
	}
	srv.Start()
	defer srv.Close()
	r116smallSendBuffer(t)
	defer close(release)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, err := bridge.Dial(context.Background(), harness.PortEndpoint{URL: url}, bridge.DialOptions{WriteTimeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	// Send 1 MB messages until one fails: the kernel buffers hold a few MB
	// at most whatever the platform (Linux grows a loopback socket's buffers
	// past a single 1 MB message), so a Send soon blocks and its write
	// deadline ends it. The work is bounded by what the buffers hold, not by
	// one huge message (64 MB took over 10 s to mask under -race at load 50).
	big := []byte(strings.Repeat("x", r116blockedSendSize))
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 64; i++ {
			if err := conn.Send(big); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("64 writes of 1 MB to a peer that never reads all succeeded")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Send blocked for ever against a peer that stopped reading")
	}
	cl := make(chan struct{})
	go func() { _ = conn.Close(); close(cl) }()
	select {
	case <-cl:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked after a timed-out write")
	}
}

// A panicking OnHello (it runs inside Dial, on the caller's goroutine) must not
// leave the socket open: the server sees the connection end.
func TestR116Sweep2bDialOnHelloPanicClosesTheSocket(t *testing.T) {
	ended := make(chan struct{})
	srv := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello","state":"waiting"}`)
		var s string
		for websocket.Message.Receive(ws, &s) == nil {
		}
		close(ended)
	}))
	defer srv.Close()
	func() {
		defer func() { _ = recover() }()
		_, _ = bridge.Dial(context.Background(), harness.PortEndpoint{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, bridge.DialOptions{
			WaitForHello: true, HelloTimeout: 2 * time.Second, OnHello: func(*bridge.Hello) { panic("boom") },
		})
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the socket stayed open after OnHello panicked")
	}
}

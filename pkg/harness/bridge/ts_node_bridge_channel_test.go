package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridges"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/runbridgetest"
)

// The Go host Channel against the runBridge of the embedded ACP bridge bundle
// over loopback (the TS SandboxChannel <-> runBridge cases of
// harness/src/bridge/index.test.ts and reconnect.integration.test.ts). The
// bridge runs under node via testdata/runbridge/serve.mjs, with the `ws`
// package replaced by the shim; nothing is signalled: stdin EOF ends the
// node process.

type anyFrame struct {
	typ   string
	delta string
}

func (f anyFrame) FrameType() string { return f.typ }

func decodeAny(data []byte) (OutboundMessage, *float64, error) {
	var p struct {
		Type  string   `json:"type"`
		Delta string   `json:"delta"`
		Seq   *float64 `json:"seq"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, nil, err
	}
	return anyFrame{typ: p.Type, delta: p.Delta}, p.Seq, nil
}

func requireNodeForBridge(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is required to run the embedded bridge JS: %v", err)
	}
	return node
}

type nodeBridge struct {
	endpoint harness.PortEndpoint
	key      BridgeAuthKeyPair
	stdin    io.WriteCloser
	mu       sync.Mutex
	aborts   int
	// aborted and quiet are closed by the first {"aborted":true} and
	// {"quiet":true} line of serve.mjs.
	aborted, quiet chan struct{}
}

// waitLine waits for one of serve.mjs's lines (bounded like the other waits
// on the node process: a failure net, not a timing assumption).
func (b *nodeBridge) waitLine(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(20 * time.Second):
		t.Fatalf("serve.mjs never reported %s", what)
	}
}

func (b *nodeBridge) abortCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.aborts
}

func (b *nodeBridge) release() { _, _ = io.WriteString(b.stdin, "release\n") }

func startNodeBridge(t *testing.T, scenario string, hostDisconnectTimeoutMs int) *nodeBridge {
	t.Helper()
	node := requireNodeForBridge(t)
	data, ok, err := bridges.BridgeEntry(bridges.ACP)
	if err != nil || !ok {
		t.Fatalf("BridgeEntry: ok=%v err=%v", ok, err)
	}
	dir := runbridgetest.Dir(t, string(data))
	b := &nodeBridge{key: CreateBridgeAuthKeyPair(), aborted: make(chan struct{}), quiet: make(chan struct{})}
	args := []string{filepath.Join(dir, "serve.mjs"), scenario, b.key.PublicKey}
	if hostDisconnectTimeoutMs > 0 {
		args = append(args, strconv.Itoa(hostDisconnectTimeoutMs))
	}
	cmd := exec.Command(node, args...)
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if b.stdin, err = cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = b.stdin.Close() // serve.mjs exits on stdin EOF
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
			t.Error("node bridge did not exit after stdin EOF (its own watchdog ends it)")
		}
	})
	ports := make(chan int, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			var line struct {
				Port    int  `json:"port"`
				Aborted bool `json:"aborted"`
				Quiet   bool `json:"quiet"`
			}
			if json.Unmarshal(sc.Bytes(), &line) != nil {
				continue
			}
			if line.Port != 0 {
				ports <- line.Port
			}
			if line.Aborted {
				b.mu.Lock()
				b.aborts++
				if b.aborts == 1 {
					close(b.aborted)
				}
				b.mu.Unlock()
			}
			if line.Quiet {
				select {
				case <-b.quiet:
				default:
					close(b.quiet)
				}
			}
		}
	}()
	select {
	case port := <-ports:
		b.endpoint = harness.PortEndpoint{URL: "ws://127.0.0.1:" + strconv.Itoa(port) + "/"}
	case <-time.After(20 * time.Second):
		t.Fatal("bridge did not report its port")
	}
	return b
}

// conns records every connection the channel opened.
type recordedConns struct {
	mu    sync.Mutex
	conns []Conn
}

func (r *recordedConns) wrap(f ConnectFunc) ConnectFunc {
	return func(ctx context.Context) (Conn, error) {
		c, err := f(ctx)
		if err == nil {
			r.mu.Lock()
			r.conns = append(r.conns, c)
			r.mu.Unlock()
		}
		return c, err
	}
}

func (r *recordedConns) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.conns)
}

func (b *nodeBridge) channel(rec *recordedConns, initialSeen float64) *Channel {
	connect := NewBridgeConnectFunc(b.endpoint, BridgeConnectOptions{AuthPrivateKey: b.key.PrivateKey, OpenRetryTimeout: 10 * time.Second})
	if rec != nil {
		connect = rec.wrap(connect)
	}
	return NewChannel(ChannelOptions{
		Connect:                connect,
		Decode:                 decodeAny,
		Reconnect:              ReconnectOptions{InitialDelay: 5 * time.Millisecond, MaxDelay: 20 * time.Millisecond, MaxElapsed: 2 * time.Second},
		InitialLastSeenEventID: initialSeen,
	})
}

// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > handles a SandboxChannel %s with a host disconnect timeout
func TestTSNodeBridgeHandlesASandboxChannelSuspendOrCloseWithAHostDisconnectTimeout(t *testing.T) {
	for _, c := range []struct {
		action  string
		aborted int
	}{{"suspend", 0}, {"close", 1}} {
		t.Run(c.action, func(t *testing.T) {
			b := startNodeBridge(t, "hold-until-abort", 50)
			ch := b.channel(nil, 0)
			t.Cleanup(ch.Close)
			var started atomic.Bool
			ch.On("turn-running", func(Event) { started.Store(true) })
			if err := ch.Open(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			if err := ch.Send(StartBase{}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, started.Load)
			if c.action == "suspend" {
				<-ch.Suspend()
			} else {
				ch.Close()
			}
			// A close is awaited as the abort itself. A suspend is checked once
			// serve.mjs reported quiet: it prints that after the bridge's own
			// close handler ran plus the timeout and 100 ms, after any abort
			// the bridge's 50 ms timer could cause (the scanner reads the
			// lines in order). A 200 ms sleep raced the node process's
			// scheduling instead.
			if c.aborted > 0 {
				b.waitLine(t, b.aborted, "the abort")
			}
			b.waitLine(t, b.quiet, "quiet after the close")
			if got := b.abortCount(); got != c.aborted {
				t.Fatalf("aborts = %d, want %d", got, c.aborted)
			}
			b.release()
		})
	}
}

// TS: packages/harness/src/bridge/reconnect.integration.test.ts :: SandboxChannel ↔ runBridge reconnect > transparently reconnects mid-turn and delivers every event in order, once
func TestTSNodeBridgeTransparentlyReconnectsMidTurnAndDeliversEveryEventInOrderOnce(t *testing.T) {
	b := startNodeBridge(t, "events-then-finish", 0)
	rec := &recordedConns{}
	ch := b.channel(rec, 0)
	t.Cleanup(ch.Close)
	var mu sync.Mutex
	var deltas []string
	var finishes int
	var closed atomic.Bool
	var reconnected atomic.Bool
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(deltas) }
	ch.On("text-delta", func(e Event) { mu.Lock(); deltas = append(deltas, e.Message.(anyFrame).delta); mu.Unlock() })
	ch.On("finish", func(Event) { mu.Lock(); finishes++; mu.Unlock() })
	ch.OnClose(func(int, string) { closed.Store(true) })
	ch.OnReconnect(func() { reconnected.Store(true) })
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := ch.Send(StartBase{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return count() == 2 })
	// abrupt drop of the live socket, then wait for the replacement before
	// the bridge emits anything more
	rec.mu.Lock()
	first := rec.conns[0]
	rec.mu.Unlock()
	_ = first.Close()
	waitFor(t, 5*time.Second, reconnected.Load)
	b.release()
	waitFor(t, 5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return finishes == 1 })
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(deltas, ",") != "one,two,three" {
		t.Fatalf("deltas = %v, want one,two,three once each in order", deltas)
	}
	if rec.count() != 2 || closed.Load() {
		t.Fatalf("connections = %d (want exactly one reconnect), closed = %v (a transient drop must not surface)", rec.count(), closed.Load())
	}
}

// TS: packages/harness/src/bridge/reconnect.integration.test.ts :: SandboxChannel ↔ runBridge reconnect > suspends mid-turn, then a fresh-process channel attaches and continues exactly once
func TestTSNodeBridgeSuspendsMidTurnThenAFreshChannelAttachesAndContinuesExactlyOnce(t *testing.T) {
	b := startNodeBridge(t, "events-four", 0)
	a := b.channel(nil, 0)
	var mu sync.Mutex
	var deltasA []string
	a.On("text-delta", func(e Event) { mu.Lock(); deltasA = append(deltasA, e.Message.(anyFrame).delta); mu.Unlock() })
	var reason atomic.Value
	a.OnClose(func(_ int, r string) { reason.Store(r) })
	if err := a.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := a.Send(StartBase{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(deltasA) == 2 })
	cursor := <-a.Suspend()
	mu.Lock()
	gotA := strings.Join(deltasA, ",")
	mu.Unlock()
	if gotA != "one,two" || cursor != 2 {
		t.Fatalf("slice 1: deltas %q cursor %v, want one,two and 2", gotA, cursor)
	}
	if r, _ := reason.Load().(string); r != "suspended" {
		t.Fatalf("close reason = %q, want suspended", r)
	}
	b.release() // the turn keeps running in the bridge after the host went away

	bch := b.channel(nil, cursor)
	t.Cleanup(bch.Close)
	var deltasB []string
	var finished atomic.Bool
	bch.On("text-delta", func(e Event) { mu.Lock(); deltasB = append(deltasB, e.Message.(anyFrame).delta); mu.Unlock() })
	bch.On("finish", func(Event) { finished.Store(true) })
	if err := bch.Open(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, finished.Load)
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(deltasB, ","); got != "three,four" {
		t.Fatalf("slice 2 deltas = %q, want three,four (no gap, no duplicate)", got)
	}
}

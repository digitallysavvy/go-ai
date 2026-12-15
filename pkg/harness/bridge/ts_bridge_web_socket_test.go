package bridge_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// Ports of the createBridgeWebSocketConnect cases of TS bridge-web-socket.test.ts
// that had no Go test. Fixtures: x/net/websocket servers on a local listener
// (as r91_base_test.go), r91Challenge and the bridge auth key pair. The TS
// FakeWebSocket scripts become server handlers; one TS "socket" is one
// connection the handler sees.

type tsBWSServer struct {
	URL      string
	Conns    atomic.Int32
	Headers  []http.Header
	mu       sync.Mutex
	Endpoint harness.PortEndpoint
}

// tsBWSStart runs script for every connection. gate, when set, decides per
// connection number whether to refuse the upgrade with that HTTP status
// (a TS socket `error` event such as a 502).
func tsBWSStart(t *testing.T, gate func(n int) int, script func(ws *websocket.Conn, n int)) *tsBWSServer {
	t.Helper()
	s := &tsBWSServer{}
	h := websocket.Handler(func(ws *websocket.Conn) {
		s.mu.Lock()
		n := int(s.Conns.Load())
		s.Headers = append(s.Headers, ws.Request().Header.Clone())
		s.mu.Unlock()
		script(ws, n)
	})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(s.Conns.Add(1))
		if gate != nil {
			if status := gate(n); status != 0 {
				http.Error(w, "refused", status)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	s.URL = "ws" + strings.TrimPrefix(ts.URL, "http") + "/"
	s.Endpoint = harness.PortEndpoint{URL: s.URL, Headers: map[string]string{"x-access-token": "traffic-token"}}
	return s
}

// tsBWSAnswerChallenge sends the challenge and reads the host's proof frame.
func tsBWSAnswerChallenge(ws *websocket.Conn) {
	_ = websocket.Message.Send(ws, bridge.SerializeBridgeAuthChallengeFrame(r91Challenge))
	var proof string
	_ = websocket.Message.Receive(ws, &proof)
}

func tsBWSKey() string { return bridge.CreateBridgeAuthKeyPair().PrivateKey }

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > resolves once the socket is open and bridge-hello arrived
func TestTSBridgeWebSocketResolvesOnceSocketIsOpenAndBridgeHelloArrived(t *testing.T) {
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws)
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello","capabilities":{"experimental_userMessageResponses":true}}`)
		time.Sleep(300 * time.Millisecond)
	})
	var hellos []*bridge.Hello
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), OnHello: func(h *bridge.Hello) { hellos = append(hellos, h) }})
	conn, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonOpen))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if srv.Conns.Load() != 1 || srv.URL != srv.Endpoint.URL {
		t.Fatalf("connections = %d", srv.Conns.Load())
	}
	if got := srv.Headers[0].Get("x-access-token"); got != "traffic-token" {
		t.Fatalf("x-access-token header = %q, want traffic-token", got)
	}
	if len(hellos) != 1 || hellos[0].FrameType() != "bridge-hello" || !hellos[0].SupportsUserMessageResponses() {
		t.Fatalf("onHello calls = %+v", hellos)
	}
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > ignores messages that are not bridge-hello
func TestTSBridgeWebSocketIgnoresMessagesThatAreNotBridgeHello(t *testing.T) {
	sendHello := make(chan struct{})
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws)
		_ = websocket.Message.Send(ws, "not json")
		_ = websocket.Message.Send(ws, `{"type":"text-delta"}`)
		<-sendHello
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello"}`)
		time.Sleep(300 * time.Millisecond)
	})
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey()})
	type result struct {
		conn bridge.Conn
		err  error
	}
	done := make(chan result, 1)
	go func() {
		c, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonReconnect))
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		if r.conn != nil {
			_ = r.conn.Close()
		}
		t.Fatalf("connect resolved before bridge-hello: %v", r.err)
	case <-time.After(200 * time.Millisecond):
	}
	close(sendHello)
	r, _ := testwait.Recv(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	_ = r.conn.Close()
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > rejects with the abort reason
func TestTSBridgeWebSocketRejectsWithTheAbortReason(t *testing.T) {
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws)
		time.Sleep(2 * time.Second) // no hello
	})
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey()})
	ctx, cancel := context.WithCancelCause(context.Background())
	stopped := errors.New("stopped")
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel(stopped)
	}()
	_, err := connect(bridge.WithConnectReason(ctx, bridge.ConnectReasonReconnect))
	if !errors.Is(err, stopped) || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("err = %v, want the abort reason", err)
	}
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > applies the start abort signal to the initial open only
func TestTSBridgeWebSocketAppliesStartAbortSignalToInitialOpenOnly(t *testing.T) {
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws)
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello"}`)
		time.Sleep(300 * time.Millisecond)
	})
	startCtx, cancel := context.WithCancelCause(context.Background())
	reason := errors.New("start aborted")
	cancel(reason)
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), StartContext: startCtx})
	if _, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonOpen)); !errors.Is(err, reason) {
		t.Fatalf("initial open err = %v, want the start abort reason", err)
	}
	conn, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonReconnect))
	if err != nil {
		t.Fatalf("reconnect err = %v, want it to resolve", err)
	}
	_ = conn.Close()
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > retries the initial open until it succeeds
func TestTSBridgeWebSocketRetriesInitialOpenUntilItSucceeds(t *testing.T) {
	srv := tsBWSStart(t, func(n int) int {
		if n == 1 {
			return http.StatusBadGateway
		}
		return 0
	}, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws)
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello","capabilities":{"experimental_userMessageResponses":true}}`)
		time.Sleep(300 * time.Millisecond)
	})
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), OpenRetryTimeout: 20 * time.Second})
	conn, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonOpen))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if srv.Conns.Load() != 2 {
		t.Fatalf("connection attempts = %d, want 2", srv.Conns.Load())
	}
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > caps the hello timeout by the remaining retry budget
func TestTSBridgeWebSocketCapsHelloTimeoutByRemainingRetryBudget(t *testing.T) {
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, _ int) {
		tsBWSAnswerChallenge(ws) // open, no bridge-hello
		time.Sleep(2 * time.Second)
	})
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), OpenRetryTimeout: 300 * time.Millisecond})
	start := time.Now()
	_, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonOpen))
	// Go idiom: 300 ms of real time instead of TS's fake-timer 3000 ms; the
	// elapsed time the handshake used is not exactly the budget, so the
	// budget in the message is the configured one and the hello wait is
	// whatever remained.
	if err == nil || err.Error() != "The harness bridge did not complete the WebSocket handshake within 300ms after 1 attempt(s)." {
		t.Fatalf("err = %v", err)
	}
	var herr *harness.HarnessError
	if !errors.As(err, &herr) || herr.Cause == nil || !regexp.MustCompile(`^The harness bridge did not send bridge-hello within \d+ms\.$`).MatchString(herr.Cause.Error()) {
		t.Fatalf("cause = %v, want the hello timeout capped by the budget", herr)
	}
	if srv.Conns.Load() != 1 {
		t.Fatalf("connections = %d, want 1", srv.Conns.Load())
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("took %v: the hello timeout was not capped by the retry budget", time.Since(start))
	}
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > makes a single attempt when reconnecting
func TestTSBridgeWebSocketMakesSingleAttemptWhenReconnecting(t *testing.T) {
	srv := tsBWSStart(t, func(int) int { return http.StatusBadGateway }, func(*websocket.Conn, int) {})
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), OpenRetryTimeout: 20 * time.Second})
	_, err := connect(bridge.WithConnectReason(context.Background(), bridge.ConnectReasonReconnect))
	if err == nil || strings.Contains(err.Error(), "did not complete the WebSocket handshake") {
		t.Fatalf("err = %v, want the single attempt's own error", err)
	}
	// Go idiom: x/net/websocket reports a refused upgrade as "bad status"
	// without the HTTP code, where ws reports "Unexpected server response: 502".
	if srv.Conns.Load() != 1 {
		t.Fatalf("connections = %d, want 1", srv.Conns.Load())
	}
}

// TS: packages/harness/src/utils/bridge-web-socket.test.ts :: createBridgeWebSocketConnect > calls onHello on every successful connect
func TestTSBridgeWebSocketCallsOnHelloOnEverySuccessfulConnect(t *testing.T) {
	srv := tsBWSStart(t, nil, func(ws *websocket.Conn, n int) {
		tsBWSAnswerChallenge(ws)
		if n == 1 {
			_ = websocket.Message.Send(ws, `{"type":"bridge-hello","capabilities":{"experimental_userMessageResponses":true}}`)
		} else {
			_ = websocket.Message.Send(ws, `{"type":"bridge-hello"}`)
		}
		time.Sleep(300 * time.Millisecond)
	})
	var hellos []*bridge.Hello
	connect := bridge.NewBridgeConnectFunc(srv.Endpoint, bridge.BridgeConnectOptions{AuthPrivateKey: tsBWSKey(), OnHello: func(h *bridge.Hello) { hellos = append(hellos, h) }})
	for _, reason := range []bridge.ConnectReason{bridge.ConnectReasonOpen, bridge.ConnectReasonReconnect} {
		conn, err := connect(bridge.WithConnectReason(context.Background(), reason))
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	if len(hellos) != 2 || !hellos[0].SupportsUserMessageResponses() || hellos[1].Capabilities != nil {
		t.Fatalf("onHello calls = %+v", hellos)
	}
}

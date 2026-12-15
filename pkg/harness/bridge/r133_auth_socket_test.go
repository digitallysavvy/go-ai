package bridge_test

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"golang.org/x/net/websocket"
)

// Socket-level port of bridge-auth.test.ts `authenticateBridgeConnection`.
// TS drives a fake socket against authenticateBridgeConnection; Go's bridge
// side of that handshake is bridgetest.Server.authenticate (the in-process
// bridge used across the package), driven here over a real local socket.
// Mapping: socket.closeCode -> the close frame the client reads (1008);
// onAuthenticated -> the server goes on to accept the connection (one
// handshake recorded, bridge-hello sent); socket.terminate() -> a close with
// no close frame (reported as 1006, like the `ws` close event).
type authClient struct {
	ws   *websocket.Conn
	info *wsutil.CloseInfo
}

func dialAuthClient(t *testing.T, srv *bridgetest.Server) *authClient {
	t.Helper()
	info := &wsutil.CloseInfo{}
	ws, err := wsutil.Dial(context.Background(), srv.URL(), wsutil.DialOptions{WrapConn: func(c net.Conn) net.Conn { return info.Wrap(c) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return &authClient{ws: ws, info: info}
}

func (c *authClient) receive(t *testing.T) (string, error) {
	t.Helper()
	_ = c.ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var s string
	err := websocket.Message.Receive(c.ws, &s)
	return s, err
}

func (c *authClient) challenge(t *testing.T) string {
	t.Helper()
	frame, err := c.receive(t)
	if err != nil {
		t.Fatalf("challenge: %v", err)
	}
	return frame
}

// authenticated: the server accepted the proof and sent bridge-hello.
func (c *authClient) wantAccepted(t *testing.T, srv *bridgetest.Server) {
	t.Helper()
	frame, err := c.receive(t)
	if err != nil || !strings.Contains(frame, `"type":"bridge-hello"`) {
		t.Fatalf("after a valid proof: frame %q err %v, want bridge-hello", frame, err)
	}
	if n := len(srv.HandshakeHeaders()); n != 1 {
		t.Fatalf("accepted connections = %d, want exactly 1 (onAuthenticated once)", n)
	}
	if c.info.Code() != 1006 || c.info.Reason() != "" { // no close frame seen
		t.Fatalf("a close frame was received: %d %q", c.info.Code(), c.info.Reason())
	}
}

// wantRejected: the socket is closed with 1008 and the connection is never
// accepted (onAuthenticated not called).
func (c *authClient) wantRejected(t *testing.T, srv *bridgetest.Server) {
	t.Helper()
	frame, err := c.receive(t)
	if err == nil {
		t.Fatalf("got frame %q, want the socket closed", frame)
	}
	if err != io.EOF {
		t.Fatalf("receive error %v, want a close", err)
	}
	if c.info.Code() != 1008 {
		t.Fatalf("close code = %d, want 1008", c.info.Code())
	}
	if n := len(srv.HandshakeHeaders()); n != 0 {
		t.Fatalf("accepted connections = %d, want 0 (onAuthenticated not called)", n)
	}
}

func TestR133AuthenticateBridgeConnectionSocket(t *testing.T) {
	kp := bridge.CreateBridgeAuthKeyPair()
	newSrv := func(t *testing.T, timeout time.Duration) *bridgetest.Server {
		srv := bridgetest.NewServer(bridgetest.Options{PublicKey: kp.PublicKey, AuthTimeout: timeout})
		t.Cleanup(srv.Close)
		return srv
	}
	proof := func(t *testing.T, k bridge.BridgeAuthKeyPair, challengeFrame string) string {
		return r91proof(t, k, challengeFrame)
	}

	// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > accepts a valid proof for the current challenge
	t.Run("accepts a valid proof for the current challenge", func(t *testing.T) {
		srv := newSrv(t, 0)
		c := dialAuthClient(t, srv)
		ch := c.challenge(t)
		if err := websocket.Message.Send(c.ws, proof(t, kp, ch)); err != nil {
			t.Fatal(err)
		}
		c.wantAccepted(t, srv)
	})

	// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > sends a fresh challenge for every connection
	t.Run("sends a fresh challenge for every connection", func(t *testing.T) {
		srv := newSrv(t, 0)
		first, second := dialAuthClient(t, srv).challenge(t), dialAuthClient(t, srv).challenge(t)
		if !strings.Contains(first, `"type":"bridge-auth-challenge"`) || first == second {
			t.Fatalf("challenges %q %q", first, second)
		}
	})

	// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > rejects a proof replayed from another challenge
	t.Run("rejects a proof replayed from another challenge", func(t *testing.T) {
		srv := newSrv(t, 0)
		first, second := dialAuthClient(t, srv), dialAuthClient(t, srv)
		ch1 := first.challenge(t)
		_ = second.challenge(t)
		if err := websocket.Message.Send(second.ws, proof(t, kp, ch1)); err != nil {
			t.Fatal(err)
		}
		second.wantRejected(t, srv)
	})

	// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > rejects a proof signed by another key
	t.Run("rejects a proof signed by another key", func(t *testing.T) {
		srv := newSrv(t, 0)
		c := dialAuthClient(t, srv)
		ch := c.challenge(t)
		if err := websocket.Message.Send(c.ws, proof(t, bridge.CreateBridgeAuthKeyPair(), ch)); err != nil {
			t.Fatal(err)
		}
		c.wantRejected(t, srv)
	})

	for _, tc := range []struct {
		name string
		send func(c *authClient, valid string) error
	}{
		// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > rejects $name
		{"binary frames", func(c *authClient, valid string) error {
			return websocket.Message.Send(c.ws, []byte(valid))
		}},
		// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > rejects $name
		{"oversized frames", func(c *authClient, _ string) error {
			return websocket.Message.Send(c.ws, strings.Repeat("a", 1025))
		}},
		// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > rejects $name
		{"commands", func(c *authClient, _ string) error {
			return websocket.Message.Send(c.ws, `{"type":"start"}`)
		}},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			srv := newSrv(t, 0)
			c := dialAuthClient(t, srv)
			ch := c.challenge(t)
			if err := tc.send(c, proof(t, kp, ch)); err != nil {
				t.Fatal(err)
			}
			c.wantRejected(t, srv)
		})
	}

	// TS: packages/harness/src/bridge/bridge-auth.test.ts :: authenticateBridgeConnection > terminates connections that do not authenticate in time
	t.Run("terminates connections that do not authenticate in time", func(t *testing.T) {
		srv := newSrv(t, 100*time.Millisecond)
		c := dialAuthClient(t, srv)
		_ = c.challenge(t)
		start := time.Now()
		_, err := c.receive(t) // no proof is sent
		if err == nil {
			t.Fatal("connection stayed open")
		}
		if el := time.Since(start); el < 80*time.Millisecond || el > 3*time.Second {
			t.Fatalf("terminated after %v, want about the 100ms timeout", el)
		}
		if c.info.Code() != 1006 {
			t.Fatalf("close code = %d, want 1006 (terminated, no close frame)", c.info.Code())
		}
		if n := len(srv.HandshakeHeaders()); n != 0 {
			t.Fatalf("accepted connections = %d, want 0", n)
		}
	})
}

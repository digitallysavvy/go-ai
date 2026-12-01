package websocket_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

type r112coreCountConn struct {
	net.Conn
	n *atomic.Int64
}

func (c *r112coreCountConn) Write(b []byte) (int, error) { c.n.Add(1); return c.Conn.Write(b) }

// TestR112coreDialConnHook: the internal dial hook wraps the dialed
// connection (with and without DialOptions.WrapConn) and is gone after restore.
func TestR112coreDialConnHook(t *testing.T) {
	srv := wstest.Silent(t)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	var writes atomic.Int64
	restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return &r112coreCountConn{Conn: c, n: &writes} })
	for name, opts := range map[string]wsutil.DialOptions{
		"no-wrap": {},
		"wrap":    {WrapConn: func(c net.Conn) net.Conn { return c }},
	} {
		before := writes.Load()
		conn, err := wsutil.Dial(context.Background(), url, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.Close()
		if writes.Load() == before {
			t.Fatalf("%s: the hook did not see the handshake write", name)
		}
	}
	restore()
	before := writes.Load()
	conn, err := wsutil.Dial(context.Background(), url, wsutil.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if writes.Load() != before {
		t.Fatal("the hook is still installed after restore")
	}
}

// TestR112coreSessionSetErrAfterClose: the cancel the consumer's own Close
// causes is not a stream error; a caller's cancel before Close, and any other
// error after Close, are.
func TestR112coreSessionSetErrAfterClose(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		closeFirst bool
		err        error
		want       error
	}{
		"close then cancel":   {true, context.Canceled, nil},
		"cancel before close": {false, context.Canceled, context.Canceled},
		"close then other":    {true, boom, boom},
	} {
		s := wsutil.NewSession[int](context.Background())
		if tc.closeFirst {
			_ = s.Close()
		}
		s.SetErr(tc.err)
		if got := s.Err(); !errors.Is(got, tc.want) && got != tc.want {
			t.Errorf("%s: Err = %v, want %v", name, got, tc.want)
		}
	}
}

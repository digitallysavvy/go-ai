package http

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// The shared transports (DefaultHTTPClient and the one NewClient builds for
// Config.Timeout) bound the connect and the TLS handshake like
// http.DefaultTransport (30 s dial, 10 s handshake; Node's fetch has a 10 s
// connect timeout). Without them a status request on a context with no
// deadline could hang forever on a server that accepts TCP and never
// finishes the handshake. There is deliberately no body timeout: a long,
// quiet stream must keep working (TestDoStreamIgnoresDefaultClientTimeout).
// Setting DialContext turns off net/http's automatic HTTP/2, so the
// transports force it back on, as http.DefaultTransport does.
func TestSharedTransportsBoundDialAndTLSHandshake(t *testing.T) {
	timeoutClient := NewClient(Config{Timeout: time.Minute})
	cases := []struct {
		name       string
		client     *http.Client
		wantHeader time.Duration
	}{
		{"DefaultHTTPClient", DefaultHTTPClient, 5 * time.Minute},
		{"Config.Timeout client", timeoutClient.client, 0},
	}
	if sharedDialer.Timeout != 30*time.Second || sharedDialer.KeepAlive != 30*time.Second {
		t.Fatalf("sharedDialer = %+v, want Timeout 30s and KeepAlive 30s", sharedDialer)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idle, _ := tc.client.Transport.(*fileutil.IdleBodyTransport)
			var tr *http.Transport
			ok := idle != nil
			if ok {
				tr, ok = idle.Base.(*http.Transport)
			}
			if !ok {
				t.Fatalf("transport = %T, want *http.Transport", tc.client.Transport)
			}
			if tr.TLSHandshakeTimeout != 10*time.Second {
				t.Errorf("TLSHandshakeTimeout = %v, want 10s", tr.TLSHandshakeTimeout)
			}
			if tr.DialContext == nil {
				t.Fatal("DialContext is nil: the OS connect timeout applies")
			}
			if !tr.ForceAttemptHTTP2 {
				t.Error("ForceAttemptHTTP2 = false: a custom DialContext would drop HTTP/2")
			}
			if tr.ResponseHeaderTimeout != tc.wantHeader {
				t.Errorf("ResponseHeaderTimeout = %v, want %v", tr.ResponseHeaderTimeout, tc.wantHeader)
			}
			if tr.MaxIdleConns != 100 || tr.MaxIdleConnsPerHost != 10 || tr.IdleConnTimeout != 90*time.Second {
				t.Errorf("idle limits = %d/%d/%v, want 100/10/90s", tr.MaxIdleConns, tr.MaxIdleConnsPerHost, tr.IdleConnTimeout)
			}

			// The DialContext in use dials: a loopback dial through it
			// succeeds.
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			defer ln.Close() //nolint:errcheck
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn, err := tr.DialContext(ctx, "tcp", ln.Addr().String())
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			_ = conn.Close()
		})
	}
	if timeoutClient.client.Timeout != time.Minute {
		t.Fatalf("Config.Timeout client Timeout = %v, want 1m", timeoutClient.client.Timeout)
	}
}

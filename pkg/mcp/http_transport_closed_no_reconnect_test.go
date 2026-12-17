package mcp

import (
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// CI run 49966701027 (-race) saw an inbound-SSE reconnect of HTTPTransport
// send a request while a later test was running. These tests pin, on a
// virtual clock, that the reconnect machinery never contacts the server once
// Close has returned or once it has given up: no goroutine or timer of the
// transport is left that can still send a request. (The CI request came from
// a test that never closed its transport; see
// TestHTTPTransportInitialOAuthFetchCompletesBeforeConnectReturns.)

// p13ReconnectClient fails or holds every inbound GET; it records how many it
// received.
type p13ReconnectClient struct {
	sse  *scriptedSSEClient
	hold bool // reconnect attempts block until their request context ends
}

func newP13ReconnectClient(hold bool) *p13ReconnectClient {
	c := &p13ReconnectClient{sse: &scriptedSSEClient{}, hold: hold}
	c.sse.respond = func(callNumber int, req *http.Request) (*http.Response, error) {
		if c.hold && callNumber > 0 {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return nil, errors.New("connection refused")
	}
	return c
}

func p13ConnectLegacy(t *testing.T, sse *scriptedSSEClient) *HTTPTransport {
	t.Helper()
	transport := NewHTTPTransport(HTTPTransportConfig{
		InitialProtocolVersion: LatestLegacyProtocolVersion,
		URL:                    "http://mcp.invalid/mcp",
		SSEClient:              sse,
	})
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatalf("Connect error: %v", err)
	}
	return transport
}

func p13AssertNoRequestAfter(t *testing.T, sse *scriptedSSEClient, want int) {
	t.Helper()
	// Far past every backoff (1 s, 1.5 s, capped at 30 s) and the retry limit.
	time.Sleep(10 * time.Minute)
	synctest.Wait()
	if got := sse.callCount(); got != want {
		t.Fatalf("inbound GET requests = %d, want %d: the transport contacted the server after it closed or gave up", got, want)
	}
}

func TestHTTPTransportClosedDuringReconnectBackoffSendsNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newP13ReconnectClient(false)
		transport := p13ConnectLegacy(t, c.sse)
		synctest.Wait() // the first GET failed; a reconnect timer is pending
		if got := c.sse.callCount(); got != 1 {
			t.Fatalf("GET requests before Close = %d, want 1", got)
		}
		if err := transport.Close(); err != nil {
			t.Fatalf("Close error: %v", err)
		}
		p13AssertNoRequestAfter(t, c.sse, 1)
	})
}

func TestHTTPTransportClosedDuringReconnectRequestSendsNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newP13ReconnectClient(true)
		transport := p13ConnectLegacy(t, c.sse)
		synctest.Wait()
		time.Sleep(inboundSSEInitialReconnectionDelay)
		synctest.Wait() // the reconnect GET is in flight, blocked in Do
		if got := c.sse.callCount(); got != 2 {
			t.Fatalf("GET requests before Close = %d, want 2", got)
		}
		start := time.Now()
		if err := transport.Close(); err != nil {
			t.Fatalf("Close error: %v", err)
		}
		if d := time.Since(start); d != 0 {
			t.Fatalf("Close waited %v of virtual time for the in-flight GET; it must cancel it", d)
		}
		p13AssertNoRequestAfter(t, c.sse, 2)
	})
}

func TestHTTPTransportGivenUpReconnectSendsNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newP13ReconnectClient(false)
		transport := p13ConnectLegacy(t, c.sse)
		defer transport.Close() //nolint:errcheck
		// The first GET and inboundSSEMaxRetries reconnects, then nothing,
		// even though the transport was never closed.
		p13AssertNoRequestAfter(t, c.sse, 1+inboundSSEMaxRetries)
	})
}

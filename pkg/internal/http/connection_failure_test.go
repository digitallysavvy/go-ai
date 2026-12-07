package http

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	nethttp "net/http"
	"net/url"
	"syscall"
	"testing"
	"time"
)

// realDialTimeout is the error a net.Dialer returns when its deadline passes
// during the connect phase: a *net.OpError (op dial) whose cause matches
// context.DeadlineExceeded.
func realDialTimeout(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := (&net.Dialer{}).DialContext(ctx, "tcp", "192.0.2.1:80")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dial error = %v, want one that matches context.DeadlineExceeded", err)
	}
	return err
}

func TestIsConnectionFailure(t *testing.T) {
	wrap := func(err error) error { return &url.Error{Op: "Get", URL: "https://example.test/", Err: err} }
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"DNS failure", wrap(&net.DNSError{Err: "no such host", IsNotFound: true}), true},
		{"connection refused", wrap(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}), true},
		{"connection reset", wrap(&net.OpError{Op: "read", Err: syscall.ECONNRESET}), true},
		{"bare ECONNRESET", wrap(syscall.ECONNRESET), true},
		{"unreachable network", wrap(syscall.ENETUNREACH), true},
		{"dial timeout", wrap(&net.OpError{Op: "dial", Err: timeoutError{}}), true},
		{"unknown authority", wrap(x509.UnknownAuthorityError{}), true},
		{"hostname mismatch", wrap(x509.HostnameError{}), true},
		{"record header", wrap(tls.RecordHeaderError{}), true},
		{"closed before a response", wrap(io.EOF), true},
		{"cut short", wrap(io.ErrUnexpectedEOF), true},
		{"plain HTTP answer to HTTPS", wrap(errors.New("http: server gave HTTP response to HTTPS client")), true},
		{"TLS handshake timeout", wrap(tlsHandshakeTimeout{}), true},
		{"connect-phase deadline (TS: undici connect timeout, a TypeError)", wrap(realDialTimeout(t)), true},
		{"read timeout after the connection exists", wrap(&net.OpError{Op: "read", Err: realDialTimeout(t).(*net.OpError).Err}), false},

		{"nil", nil, false},
		{"arbitrary error", wrap(errors.New("caller transport failed")), false},
		{"canceled", wrap(context.Canceled), false},
		{"deadline", wrap(context.DeadlineExceeded), false},
		{"client timeout", wrap(clientTimeout{}), false},
		{"fetch rejection", RejectFetch(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsConnectionFailure(tc.err); got != tc.want {
				t.Fatalf("IsConnectionFailure(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// The real client's failures agree with the table: a refused connection is a
// connection failure, a Client.Timeout is not.
func TestIsConnectionFailureRealClient(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	_, err = (&nethttp.Client{}).Get("http://" + addr)
	if !IsConnectionFailure(err) {
		t.Fatalf("refused connection: IsConnectionFailure(%v) = false", err)
	}
	slow := &nethttp.Client{Timeout: time.Nanosecond}
	_, err = slow.Get("http://" + addr)
	if IsConnectionFailure(err) {
		t.Fatalf("Client.Timeout: IsConnectionFailure(%v) = true", err)
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

type tlsHandshakeTimeout struct{}

func (tlsHandshakeTimeout) Error() string   { return "net/http: TLS handshake timeout" }
func (tlsHandshakeTimeout) Timeout() bool   { return true }
func (tlsHandshakeTimeout) Temporary() bool { return true }

type clientTimeout struct{}

func (clientTimeout) Error() string {
	return "context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
}
func (clientTimeout) Timeout() bool   { return true }
func (clientTimeout) Temporary() bool { return true }

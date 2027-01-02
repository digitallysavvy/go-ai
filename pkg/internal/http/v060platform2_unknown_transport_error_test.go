package http

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

// Ruling 39: TS handleFetchError (packages/provider-utils/src/
// handle-fetch-error.ts) returns an error as is unless it is an abort, a
// fetch-failed TypeError with a cause, or a chain holding a known network
// error code; only those become the retryable "Cannot connect to API" error.
// An error a caller's RoundTripper or http.Client returns for its own reason
// is returned unchanged and is not retried.

type v060p2Retryable interface{ IsRetryable() bool }

func v060p2IsRetryable(err error) bool {
	r, ok := err.(v060p2Retryable)
	return ok && r.IsRetryable()
}

func TestV060platform2UnknownTransportErrorsReturnedAsIs(t *testing.T) {
	unknown := errors.New("Something unexpected")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"plain error", unknown},
		{"wrapped plain error", fmt.Errorf("round tripper: %w", unknown)},
		{"caller RoundTripper error in an http.Client url.Error", &neturl.Error{Op: "Post", URL: "https://api.example.test/v1/chat", Err: unknown}},
		{"error whose text names a network code", errors.New("ECONNREFUSED")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := TransportError(tc.err)
			if got != tc.err {
				t.Fatalf("got %T %v, want the error unchanged", got, got)
			}
			if v060p2IsRetryable(got) {
				t.Fatal("an unknown error is retryable")
			}
		})
	}
}

func TestV060platform2NetworkTransportErrorsStayRetryable(t *testing.T) {
	inURL := func(err error) error {
		return &neturl.Error{Op: "Post", URL: "https://api.example.test/v1/chat", Err: err}
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"dial refused", inURL(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})},
		{"read reset", inURL(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET})},
		{"bare errno", syscall.EPIPE},
		{"dns", inURL(&net.DNSError{Err: "no such host", Name: "api.example.test"})},
		{"server closed the connection", inURL(io.EOF)},
		{"unexpected eof", inURL(io.ErrUnexpectedEOF)},
		{"tls record header", inURL(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"})},
		{"x509 unknown authority", inURL(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}})},
		{"x509 hostname", inURL(x509.HostnameError{Host: "api.example.test", Certificate: &x509.Certificate{}})},
		{"net/http transport failure", inURL(errors.New("net/http: HTTP/1.x transport connection broken: malformed HTTP response"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := TransportError(tc.err)
			if !v060p2IsRetryable(got) {
				t.Fatalf("got %T %v, want a retryable connection error", got, got)
			}
			if !strings.HasPrefix(got.Error(), "Cannot connect to API: ") {
				t.Fatalf("text = %q", got.Error())
			}
			if !errors.Is(got, tc.err) {
				t.Fatal("the cause is lost")
			}
		})
	}
}

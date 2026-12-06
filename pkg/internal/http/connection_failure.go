package http

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
)

// IsConnectionFailure reports whether err, the error of an http.Client Do, is a
// genuine connection-level failure: the request could not reach the server or
// the connection broke (a DNS failure, a refused, reset or aborted connection,
// an unreachable host or network, a connect or TLS handshake timeout, a TLS
// certificate or handshake failure, a connection closed before a response).
// This is what a JavaScript fetch reports as a TypeError, the one failure TS
// fallback logic (fetchWithCorsRetry) retries.
//
// It is false for the caller's own abort (cancellation, a done context, an
// http.Client Timeout: see isCallerAbort), for a FetchRejection, and for any
// other error, such as one a caller's http.Client or RoundTripper made up: that
// is not a failure of the network and must reach the caller.
func IsConnectionFailure(err error) bool {
	if err == nil {
		return false
	}
	var rejection *FetchRejection
	if errors.As(err, &rejection) || isCallerAbort(err, nil) {
		return false
	}
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	var authorityErr x509.UnknownAuthorityError
	var recordErr tls.RecordHeaderError
	var verifyErr *tls.CertificateVerificationError
	var alertErr tls.AlertError
	switch {
	case errors.As(err, &dnsErr), errors.As(err, &opErr),
		errors.As(err, &hostErr), errors.As(err, &invalidErr), errors.As(err, &authorityErr),
		errors.As(err, &recordErr), errors.As(err, &verifyErr), errors.As(err, &alertErr):
		return true
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true
	}
	for _, errno := range []syscall.Errno{syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE,
		syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ETIMEDOUT} {
		if errors.Is(err, errno) {
			return true
		}
	}
	// net/http's own handshake and protocol-mismatch failures have no type.
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() && strings.Contains(err.Error(), "TLS handshake timeout") {
		return true
	}
	return strings.Contains(err.Error(), "server gave HTTP response to HTTPS client")
}

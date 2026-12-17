package http

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"strings"
	"syscall"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// IsConnectionFailure reports whether err, the error of an http.Client Do, is a
// genuine connection-level failure: the request could not reach the server or
// the connection broke (a DNS failure, a refused, reset or aborted connection,
// an unreachable host or network, a connect or TLS handshake timeout, a TLS
// certificate or handshake failure, a connection closed before a response).
// This is what a JavaScript fetch reports as a TypeError, the one failure TS
// fallback logic (fetchWithCorsRetry) retries.
//
// It is false for the caller's own abort (cancellation, a request or context
// deadline after the connection exists, an http.Client Timeout: see
// isCallerAbort); a connect-phase (dial) timeout is a connection failure, for a FetchRejection, and for any
// other error, such as one a caller's http.Client or RoundTripper made up: that
// is not a failure of the network and must reach the caller.
func IsConnectionFailure(err error) bool {
	if err == nil {
		return false
	}
	var rejection *FetchRejection
	if errwalk.AsTarget(err, &rejection) || errwalk.Is(err, context.Canceled) || isClientTimeout(err) {
		return false
	}
	// A deadline that passes during the connect phase is a connection failure
	// (TS: undici's connect timeout is a TypeError, which falls back), though
	// the dialer's error matches context.DeadlineExceeded; a deadline after
	// the connection exists is the caller's (below).
	var dialErr *net.OpError
	if errwalk.AsTarget(err, &dialErr) && dialErr.Op == "dial" {
		return true
	}
	if isCallerAbort(err, nil) {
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
	case errwalk.AsTarget(err, &dnsErr), errwalk.AsTarget(err, &opErr),
		errwalk.AsTarget(err, &hostErr), errwalk.AsTarget(err, &invalidErr), errwalk.AsTarget(err, &authorityErr),
		errwalk.AsTarget(err, &recordErr), errwalk.AsTarget(err, &verifyErr), errwalk.AsTarget(err, &alertErr):
		return true
	case errwalk.Is(err, io.EOF), errwalk.Is(err, io.ErrUnexpectedEOF):
		return true
	}
	// The idle body bound of the shared transports (undici
	// UND_ERR_BODY_TIMEOUT, a retryable network code in TS handleFetchError).
	var idleErr *fileutil.BodyIdleTimeoutError
	if errwalk.AsTarget(err, &idleErr) {
		return true
	}
	for _, errno := range []syscall.Errno{syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE,
		syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ETIMEDOUT} {
		if errwalk.Is(err, errno) {
			return true
		}
	}
	// net/http's own handshake and protocol-mismatch failures have no type.
	var netErr net.Error
	if errwalk.AsTarget(err, &netErr) && netErr.Timeout() && strings.Contains(err.Error(), "TLS handshake timeout") {
		return true
	}
	return strings.Contains(err.Error(), "server gave HTTP response to HTTPS client")
}

package http

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type wrappedConn struct{ net.Conn }

func (w wrappedConn) NetConn() net.Conn { return w.Conn }

type noRawConn struct{ net.Conn }

func (noRawConn) SyscallConn() (syscall.RawConn, error) { return nil, errors.New("no raw conn") }

// connClosedProbe sees a closed TCP connection directly, under TLS and
// under a wrapper with NetConn; a connection without either has no probe.
func TestConnClosedProbeShapes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
		}
	}()
	dial := func() net.Conn {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for name, mk := range map[string]func(net.Conn) net.Conn{
		"tcp":     func(c net.Conn) net.Conn { return c },
		"tls":     func(c net.Conn) net.Conn { return tls.Client(c, &tls.Config{ServerName: "x"}) },
		"netconn": func(c net.Conn) net.Conn { return wrappedConn{c} },
	} {
		raw := dial()
		closed := connClosedProbe(mk(raw))
		if closed == nil {
			t.Fatalf("%s: no probe", name)
		}
		if closed() {
			t.Fatalf("%s: open connection reported closed", name)
		}
		_ = raw.Close()
		if !closed() {
			t.Fatalf("%s: closed connection not reported", name)
		}
	}
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	if connClosedProbe(a) != nil {
		t.Fatal("net.Pipe has a probe, want none")
	}
	if connClosedProbe(noRawConn{a}) != nil {
		t.Fatal("a failing SyscallConn has a probe, want none")
	}
	deep := net.Conn(wrappedConn{wrappedConn{wrappedConn{wrappedConn{wrappedConn{a}}}}})
	if connClosedProbe(deep) != nil {
		t.Fatal("a wrapper chain deeper than the bound has a probe, want none")
	}
}

// retryableOnNetworkCause keeps an already retryable error and one whose
// request was aborted as they are.
func TestRetryableOnNetworkCauseKeepsRetryableAndAborts(t *testing.T) {
	yes := true
	reset := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	already := &providererrors.ProviderError{Message: providererrors.FailedToProcessSuccessfulResponseMessage, Cause: reset, Retryable: &yes}
	if got := retryableOnNetworkCause(context.Background(), already); got != already {
		t.Fatalf("got %v, want the same error", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pe := &providererrors.ProviderError{Message: providererrors.FailedToProcessSuccessfulResponseMessage, Cause: reset}
	if got := retryableOnNetworkCause(ctx, pe); got != pe || pe.Retryable != nil {
		t.Fatalf("got %v, want the same error unchanged after an abort", got)
	}
	plain := &providererrors.ProviderError{Message: providererrors.FailedToProcessSuccessfulResponseMessage, Cause: errors.New("bad frame")}
	if got := retryableOnNetworkCause(context.Background(), plain); got != plain {
		t.Fatalf("got %v, want the same error without a network cause", got)
	}
}

// The watch ends at stop, at the body's Close and when the connection is
// found closed (then the body is closed and its source released); a fault of
// the watch closes the body; a connection without a probe starts no watch.
func TestMultipartConnWatchExits(t *testing.T) {
	newBody := func(t *testing.T) (*multipartBody, *closeTrackingReader) {
		t.Helper()
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		src := &closeTrackingReader{PipeReader: pr, closed: make(chan struct{})}
		rc, _, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "file", Content: src}})
		if err != nil {
			t.Fatal(err)
		}
		return rc.(*multipartBody), src
	}
	run := func(b *multipartBody, closed func() bool, stop chan struct{}) chan struct{} {
		ended := make(chan struct{})
		go func() { b.watchConn(closed, stop); close(ended) }()
		return ended
	}
	never := func() bool { return false }

	b, _ := newBody(t)
	stop := make(chan struct{})
	ended := run(b, never, stop)
	close(stop)
	ut1WaitClosed(t, ended)
	_ = b.Close()

	b, src := newBody(t)
	ended = run(b, never, make(chan struct{}))
	_ = b.Close()
	ut1WaitClosed(t, ended)
	ut1WaitClosed(t, src.closed)

	b, src = newBody(t)
	ended = run(b, func() bool { return true }, make(chan struct{}))
	ut1WaitClosed(t, ended)
	ut1WaitClosed(t, src.closed)

	b, src = newBody(t)
	b.watchEnded(nil)
	select {
	case <-src.closed:
		t.Fatal("a watch that ended without a fault closed the body")
	default:
	}
	b.watchEnded(&guard.Fault{})
	ut1WaitClosed(t, src.closed)

	p1, p2 := net.Pipe()
	defer func() { _ = p1.Close(); _ = p2.Close() }()
	if b.startWatch(p1, make(chan struct{})) {
		t.Fatal("a watch started for a connection without a probe")
	}
}

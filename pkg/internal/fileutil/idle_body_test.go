package fileutil

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIdleClock is a virtual clock: time moves only in Advance, which runs
// the due timer callbacks synchronously.
type fakeIdleClock struct {
	mu     sync.Mutex
	t      int64
	timers []*fakeIdleTimer
}

type fakeIdleTimer struct {
	c      *fakeIdleClock
	at     int64
	f      func()
	active bool
}

func newFakeIdleClock() *fakeIdleClock { return &fakeIdleClock{t: 1} }

func (c *fakeIdleClock) now() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeIdleClock) afterFunc(d time.Duration, f func()) idleTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &fakeIdleTimer{c: c, at: c.t + int64(d), f: f, active: true}
	c.timers = append(c.timers, tm)
	return tm
}

func (tm *fakeIdleTimer) Reset(d time.Duration) bool {
	tm.c.mu.Lock()
	defer tm.c.mu.Unlock()
	was := tm.active
	tm.at, tm.active = tm.c.t+int64(d), true
	return was
}

func (tm *fakeIdleTimer) Stop() bool {
	tm.c.mu.Lock()
	defer tm.c.mu.Unlock()
	was := tm.active
	tm.active = false
	return was
}

// Advance moves the clock by d and runs every callback that became due.
func (c *fakeIdleClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t += int64(d)
	var due []func()
	for _, tm := range c.timers {
		if tm.active && tm.at <= c.t {
			tm.active = false
			due = append(due, tm.f)
		}
	}
	c.mu.Unlock()
	for _, f := range due {
		f()
	}
}

func (c *fakeIdleClock) activeTimers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tm := range c.timers {
		if tm.active {
			n++
		}
	}
	return n
}

// waitFor spins (yielding, no sleep) until cond holds; the watchdog fails the
// test after 10 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("watchdog: %s", what)
		}
		runtime.Gosched()
	}
}

type readResult struct {
	n   int
	err error
}

// idleServer streams what the test sends on chunks, flushing each, and ends
// the body when chunks is closed or the test ends.
func idleServer(t *testing.T, http2 bool) (*httptest.Server, chan string) {
	t.Helper()
	chunks := make(chan string)
	stop := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for {
			select {
			case s, ok := <-chunks:
				if !ok {
					return
				}
				_, _ = io.WriteString(w, s)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			case <-stop:
				return
			}
		}
	})
	var srv *httptest.Server
	if http2 {
		srv = httptest.NewUnstartedServer(h)
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv = httptest.NewServer(h)
	}
	t.Cleanup(func() { close(stop); srv.Close() })
	return srv, chunks
}

func idleClient(srv *httptest.Server, clock idleClock) *http.Client {
	base := srv.Client().Transport
	return &http.Client{Transport: &IdleBodyTransport{Base: base, Idle: DefaultBodyIdleTimeout, clock: clock}}
}

func startRead(body io.Reader, buf []byte) chan readResult {
	out := make(chan readResult, 1)
	go func() {
		n, err := body.Read(buf)
		out <- readResult{n, err}
	}()
	return out
}

func awaitRead(t *testing.T, ch chan readResult) readResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("watchdog: the body read did not return")
		return readResult{}
	}
}

// A Read that receives no byte for 300 s fails with BodyIdleTimeoutError,
// over HTTP/1.1 and HTTP/2; 1 s earlier it is still waiting.
func TestIdleBodyFailsAfterThreeHundredSecondsWithoutBytes(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		name := "http1"
		if h2 {
			name = "http2"
		}
		t.Run(name, func(t *testing.T) {
			srv, chunks := idleServer(t, h2)
			clock := newFakeIdleClock()
			resp, err := idleClient(srv, clock).Get(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close() //nolint:errcheck
			if h2 != (resp.ProtoMajor == 2) {
				t.Fatalf("proto = %s", resp.Proto)
			}
			body := resp.Body.(*idleBody)
			buf := make([]byte, 64)

			first := startRead(body, buf)
			chunks <- "data: a\n\n"
			if r := awaitRead(t, first); r.err != nil || string(buf[:r.n]) != "data: a\n\n" {
				t.Fatalf("first read = %d, %v", r.n, r.err)
			}

			blocked := startRead(body, buf)
			waitFor(t, "the second Read to start waiting", func() bool { return body.waiting.Load() != 0 })
			clock.Advance(DefaultBodyIdleTimeout - time.Second)
			select {
			case r := <-blocked:
				t.Fatalf("read returned before 300 s: %d, %v", r.n, r.err)
			default:
			}
			clock.Advance(time.Second)
			r := awaitRead(t, blocked)
			var idleErr *BodyIdleTimeoutError
			if !errors.As(r.err, &idleErr) || idleErr.Idle != DefaultBodyIdleTimeout {
				t.Fatalf("err = %v, want BodyIdleTimeoutError", r.err)
			}
			if errors.Is(r.err, context.Canceled) || errors.Is(r.err, context.DeadlineExceeded) {
				t.Fatalf("err %v reads as a cancel or deadline", r.err)
			}
			var netErr net.Error
			if !errors.As(r.err, &netErr) || !netErr.Timeout() {
				t.Fatalf("err %v is not a net.Error timeout", r.err)
			}
			if want := "Body Timeout Error: no response body data received for 5m0s"; r.err.Error() != want {
				t.Fatalf("message = %q, want %q", r.err.Error(), want)
			}
			if _, err := body.Read(buf); !errors.As(err, &idleErr) {
				t.Fatalf("later read err = %v, want the same timeout", err)
			}
			if n := clock.activeTimers(); n != 0 {
				t.Fatalf("%d timers still active", n)
			}
		})
	}
}

// Every byte restarts the bound: a stream that sends something within each
// 300 s window keeps working, however long it runs in total.
func TestIdleBodyRestartsOnEveryByte(t *testing.T) {
	srv, chunks := idleServer(t, false)
	clock := newFakeIdleClock()
	resp, err := idleClient(srv, clock).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	body := resp.Body.(*idleBody)
	buf := make([]byte, 64)
	for i := 0; i < 5; i++ {
		rd := startRead(body, buf)
		waitFor(t, "the Read to start waiting", func() bool { return body.waiting.Load() != 0 })
		clock.Advance(200 * time.Second)
		chunks <- "x"
		if r := awaitRead(t, rd); r.err != nil || r.n != 1 {
			t.Fatalf("read %d after 200 s = %d, %v", i, r.n, r.err)
		}
	}
	// 1000 s in total; the last byte was 0 s ago. 299 s more is still fine.
	rd := startRead(body, buf)
	waitFor(t, "the Read to start waiting", func() bool { return body.waiting.Load() != 0 })
	clock.Advance(299 * time.Second)
	chunks <- "y"
	if r := awaitRead(t, rd); r.err != nil || r.n != 1 {
		t.Fatalf("read after 299 s = %d, %v", r.n, r.err)
	}
	close(chunks)
	if _, err := io.ReadAll(body); err != nil {
		t.Fatalf("read to EOF: %v", err)
	}
	if n := clock.activeTimers(); n != 0 {
		t.Fatalf("%d timers still active after EOF", n)
	}
}

// Like undici, which does not time out a paused body, the bound runs only
// while a Read waits: a caller that stops reading for longer than 300 s
// still gets the data that arrived.
func TestIdleBodyDoesNotTimeOutACallerThatIsNotReading(t *testing.T) {
	srv, chunks := idleServer(t, false)
	clock := newFakeIdleClock()
	resp, err := idleClient(srv, clock).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	body := resp.Body.(*idleBody)
	buf := make([]byte, 64)
	rd := startRead(body, buf)
	chunks <- "a"
	if r := awaitRead(t, rd); r.err != nil {
		t.Fatal(r.err)
	}
	chunks <- "b"                             // arrives while nobody reads
	clock.Advance(3 * DefaultBodyIdleTimeout) // the callback finds no Read and disarms
	if body.armed.Load() {
		t.Fatal("timer still armed with no Read in progress")
	}
	if r := awaitRead(t, startRead(body, buf)); r.err != nil || string(buf[:r.n]) != "b" {
		t.Fatalf("read after the pause = %q, %v", buf[:r.n], r.err)
	}
	// The next Read is bounded again.
	blocked := startRead(body, buf)
	waitFor(t, "the Read to start waiting", func() bool { return body.waiting.Load() != 0 })
	clock.Advance(DefaultBodyIdleTimeout)
	var idleErr *BodyIdleTimeoutError
	if r := awaitRead(t, blocked); !errors.As(r.err, &idleErr) {
		t.Fatalf("err = %v, want BodyIdleTimeoutError", r.err)
	}
}

// The caller's cancel ends the Read with the caller's error, never the
// timeout, and Close stops the timer.
func TestIdleBodyCallerCancelIsNotTheTimeout(t *testing.T) {
	srv, chunks := idleServer(t, false)
	clock := newFakeIdleClock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := idleClient(srv, clock).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := resp.Body.(*idleBody)
	buf := make([]byte, 64)
	rd := startRead(body, buf)
	chunks <- "a"
	if r := awaitRead(t, rd); r.err != nil {
		t.Fatal(r.err)
	}
	blocked := startRead(body, buf)
	waitFor(t, "the Read to start waiting", func() bool { return body.waiting.Load() != 0 })
	clock.Advance(DefaultBodyIdleTimeout / 2)
	cancel()
	r := awaitRead(t, blocked)
	var idleErr *BodyIdleTimeoutError
	if r.err == nil || errors.As(r.err, &idleErr) || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's context.Canceled", r.err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	clock.Advance(DefaultBodyIdleTimeout)
	if n := clock.activeTimers(); n != 0 {
		t.Fatalf("%d timers still active after Close", n)
	}
}

// Close before EOF stops the timer and closes the body once.
func TestIdleBodyCloseStopsTheTimer(t *testing.T) {
	clock := newFakeIdleClock()
	rc := &countingCloser{Reader: strings.NewReader("abc")}
	b := &idleBody{rc: rc, idle: DefaultBodyIdleTimeout, clock: clock}
	if _, err := b.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if clock.activeTimers() != 1 {
		t.Fatal("no timer armed by the first Read")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if rc.closes != 1 {
		t.Fatalf("underlying Close called %d times", rc.closes)
	}
	if clock.activeTimers() != 0 {
		t.Fatal("timer still active after Close")
	}
}

type countingCloser struct {
	io.Reader
	closes int
}

func (c *countingCloser) Close() error { c.closes++; return nil }

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An upgraded connection (101), a response with no body and a disabled
// bound keep their body as is.
func TestIdleBodyTransportLeavesNonBodiesAlone(t *testing.T) {
	upgraded := &countingCloser{Reader: strings.NewReader("")}
	cases := []struct {
		name string
		idle time.Duration
		resp *http.Response
	}{
		{"101", DefaultBodyIdleTimeout, &http.Response{StatusCode: http.StatusSwitchingProtocols, Body: upgraded}},
		{"NoBody", DefaultBodyIdleTimeout, &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}},
		{"disabled", 0, &http.Response{StatusCode: http.StatusOK, Body: upgraded}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.resp.Body
			tr := NewIdleBodyTransport(stubRoundTripper(func(*http.Request) (*http.Response, error) { return tc.resp, nil }), tc.idle)
			req, _ := http.NewRequest(http.MethodGet, "http://example.test/", nil)
			resp, err := tr.RoundTrip(req)
			if err != nil || resp.Body != want {
				t.Fatalf("body = %T, %v; want it unchanged", resp.Body, err)
			}
		})
	}
}

// SafeTransport, the shared pinned download transport, bounds idle bodies.
func TestSafeTransportBoundsIdleBodies(t *testing.T) {
	tr, ok := SafeTransport().(*IdleBodyTransport)
	if !ok {
		t.Fatalf("SafeTransport() = %T, want *IdleBodyTransport", SafeTransport())
	}
	if tr.Idle != DefaultBodyIdleTimeout {
		t.Fatalf("Idle = %v, want %v", tr.Idle, DefaultBodyIdleTimeout)
	}
	if _, ok := tr.Base.(*http.Transport); !ok {
		t.Fatalf("Base = %T, want the pinned *http.Transport", tr.Base)
	}
}

// endlessReader yields zero bytes forever; Close is a no-op.
type endlessReader struct{}

func (endlessReader) Read(p []byte) (int, error) { return len(p), nil }
func (endlessReader) Close() error               { return nil }

// BenchmarkIdleBodyRead compares a raw body with the bounded one (real
// clock) at a typical stream read size.
func BenchmarkIdleBodyRead(b *testing.B) {
	for _, size := range []int{512, 4096, 32 << 10} {
		buf := make([]byte, size)
		b.Run("raw/"+strconv.Itoa(size), func(b *testing.B) {
			var rc io.ReadCloser = endlessReader{}
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_, _ = rc.Read(buf)
			}
		})
		b.Run("idle/"+strconv.Itoa(size), func(b *testing.B) {
			var rc io.ReadCloser = &idleBody{rc: endlessReader{}, idle: DefaultBodyIdleTimeout, clock: realIdleClock{}}
			defer rc.Close() //nolint:errcheck
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_, _ = rc.Read(buf)
			}
		})
	}
}

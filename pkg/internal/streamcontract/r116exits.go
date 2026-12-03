package streamcontract

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Round 116 sweep-lifecycle3: the exit-event table of a pull-style stream whose
// source the test controls through an in-memory pipe. One generated cell per
// (exit event x moment); each asserts the same things:
//
//   - the terminal state is reached within a bound (no hang);
//   - every later Next fails at once with a non-nil error, and never serves an
//     element after the error (stale data);
//   - Close returns and is idempotent;
//   - no goroutine of the stream is left (settle loop, never a fixed sleep).

// ExitsSubject is one stream built on a source the test controls.
type ExitsSubject struct {
	Subject
	// Cancel cancels the context the stream was built with. Nil when the type
	// has no context: the ctx cells are then not generated.
	Cancel func()
	// Prime pulls until the stream is past its synthetic start (for types that
	// emit a stream-start chunk before reading the source). Optional.
	Prime func() error
}

// ExitsConfig describes the wire format of the type under test.
type ExitsConfig struct {
	// Header is written once before any frame (optional).
	Header string
	// Frame is one valid frame, complete with its terminator.
	Frame string
	// Cut is the head of a frame without its terminator (EOF mid-frame).
	Cut string
	// Malformed is a complete frame the parser must reject or skip. Empty: the
	// malformed cells are not generated.
	Malformed string
	// FrameCount is N, the number of valid frames for the "after N frames"
	// cells (default 2).
	FrameCount int
	// SourceErrorMayEOF allows a source read error to surface as io.EOF (a
	// stream that documents swallowing it). Default: the error must not be a
	// bare io.EOF, because the consumer would mistake a broken transfer for a
	// complete one.
	SourceErrorMayEOF bool
	// ErrorMayTurnIntoEOF allows the Next calls after a terminal error to
	// return io.EOF instead of the error. Default: the error is sticky.
	ErrorMayTurnIntoEOF bool
}

var errSource = errors.New("r116 source read error")

// ErrSource is the error the source-error cells inject.
func ErrSource() error { return errSource }

// RunExits generates the exit-event cells for the type named name as subtests
// of t. mk builds the stream on src; it is called once per cell.
func RunExits(t *testing.T, name string, cfg ExitsConfig, mk func(t *testing.T, src io.ReadCloser) ExitsSubject) {
	t.Helper()
	if cfg.FrameCount <= 0 {
		cfg.FrameCount = 2
	}
	type cell struct {
		name string
		fn   func(*exitRun)
	}
	cells := []cell{
		{"EOFNoData", func(r *exitRun) { r.feedThen(0, func(pw *io.PipeWriter) { _ = pw.Close() }); r.drainToTerminal(false) }},
		{"EOFAfterNFrames", func(r *exitRun) {
			r.feedThen(cfg.FrameCount, func(pw *io.PipeWriter) { _ = pw.Close() })
			r.drainToTerminal(false)
		}},
		{"EOFMidFrame", func(r *exitRun) {
			r.feedThen(cfg.FrameCount, func(pw *io.PipeWriter) { _, _ = pw.Write([]byte(cfg.Cut)); _ = pw.Close() })
			r.drainToTerminal(false)
		}},
		{"SourceErrorNoData", func(r *exitRun) {
			r.feedThen(0, func(pw *io.PipeWriter) { _ = pw.CloseWithError(errSource) })
			r.drainToTerminal(true)
		}},
		{"SourceErrorAfterNFrames", func(r *exitRun) {
			r.feedThen(cfg.FrameCount, func(pw *io.PipeWriter) { _ = pw.CloseWithError(errSource) })
			r.drainToTerminal(true)
		}},
		{"SourceErrorMidFrame", func(r *exitRun) {
			r.feedThen(1, func(pw *io.PipeWriter) { _, _ = pw.Write([]byte(cfg.Cut)); _ = pw.CloseWithError(errSource) })
			r.drainToTerminal(true)
		}},
		{"CloseBeforeFirstNext", func(r *exitRun) { r.closeThen(0, false) }},
		{"CloseAfterNFrames", func(r *exitRun) { r.closeThen(cfg.FrameCount, true) }},
		{"CloseWhileNextBlocked", func(r *exitRun) { r.closeWhileBlocked() }},
		{"CloseWhileNextBlockedAfterFrame", func(r *exitRun) { r.closeWhileBlockedAfter(1) }},
	}
	if cfg.Malformed != "" {
		cells = append(cells,
			cell{"MalformedFrameThenEOF", func(r *exitRun) {
				r.feedThen(1, func(pw *io.PipeWriter) { _, _ = pw.Write([]byte(cfg.Malformed)); _ = pw.Close() })
				r.drainToTerminal(false)
			}},
			cell{"MalformedFrameThenFrames", func(r *exitRun) {
				r.feedThen(1, func(pw *io.PipeWriter) {
					_, _ = pw.Write([]byte(cfg.Malformed))
					_, _ = pw.Write([]byte(cfg.Frame))
					_ = pw.Close()
				})
				r.drainToTerminal(false)
			}})
	}
	t.Run(name+"/Exits", func(t *testing.T) {
		for _, c := range cells {
			t.Run(c.name, func(t *testing.T) {
				r := newExitRun(t, name, cfg, mk)
				defer r.finish()
				c.fn(r)
			})
		}
		t.Run("CtxCancelWhileNextBlocked", func(t *testing.T) {
			r := newExitRun(t, name, cfg, mk)
			defer r.finish()
			if r.s.Cancel == nil {
				t.Skip("the type has no context")
			}
			r.ctxCancel(0)
		})
		t.Run("CtxCancelAfterFrame", func(t *testing.T) {
			r := newExitRun(t, name, cfg, mk)
			defer r.finish()
			if r.s.Cancel == nil {
				t.Skip("the type has no context")
			}
			r.ctxCancel(1)
		})
	})
}

type exitRun struct {
	t        *testing.T
	name     string
	cfg      ExitsConfig
	s        ExitsSubject
	pw       *io.PipeWriter
	baseline int
	feeder   sync.WaitGroup
}

func newExitRun(t *testing.T, name string, cfg ExitsConfig, mk func(*testing.T, io.ReadCloser) ExitsSubject) *exitRun {
	t.Helper()
	r := &exitRun{t: t, name: name, cfg: cfg, baseline: runtime.NumGoroutine()}
	pr, pw := io.Pipe()
	r.pw = pw
	r.s = mk(t, pr)
	if r.s.Next == nil || r.s.Close == nil {
		t.Fatalf("%s: the maker must set Next and Close", name)
	}
	return r
}

// feedThen writes the header and n frames from a goroutine (the pipe is
// synchronous: the writes complete as the stream reads them), then runs end.
func (r *exitRun) feedThen(n int, end func(*io.PipeWriter)) {
	r.feeder.Add(1)
	go func() {
		defer r.feeder.Done()
		if r.cfg.Header != "" {
			if _, err := r.pw.Write([]byte(r.cfg.Header)); err != nil {
				return
			}
		}
		for i := 0; i < n; i++ {
			if _, err := r.pw.Write([]byte(r.cfg.Frame)); err != nil {
				return
			}
		}
		end(r.pw)
	}()
}

func (r *exitRun) prime() {
	r.t.Helper()
	if r.s.Prime == nil {
		return
	}
	within(r.t, r.name, "Prime", func() {
		if err := r.s.Prime(); err != nil {
			r.t.Errorf("%s: Prime: %v", r.name, err)
		}
	})
}

// drainToTerminal pulls until the stream fails, then checks the terminal state.
func (r *exitRun) drainToTerminal(sourceErr bool) {
	t := r.t
	t.Helper()
	r.prime()
	var terminal error
	within(t, r.name, "pulling to the terminal state", func() {
		for i := 0; i < 100000; i++ {
			if err := r.s.Next(); err != nil {
				terminal = err
				return
			}
		}
		t.Errorf("%s: 100000 elements without a terminal state", r.name)
	})
	if terminal == nil {
		return
	}
	if sourceErr && !r.cfg.SourceErrorMayEOF && terminal == io.EOF {
		t.Errorf("%s: the source failed with %v but the stream ended with a bare io.EOF: a broken transfer looks complete", r.name, errSource)
	}
	r.afterTerminal(terminal)
}

// afterTerminal asserts that every later Next fails at once, that no element
// is served after the error, and that Err (when there is one) agrees.
func (r *exitRun) afterTerminal(first error) {
	t := r.t
	t.Helper()
	within(t, r.name, "Next after the terminal error", func() {
		for i := 0; i < 3; i++ {
			err := r.s.Next()
			if err == nil {
				t.Errorf("%s: Next #%d after the terminal error %v returned an element (stale data)", r.name, i+1, first)
				return
			}
			if err == io.EOF && first != io.EOF && !r.cfg.ErrorMayTurnIntoEOF {
				t.Errorf("%s: Next #%d after the terminal error %v returned a bare io.EOF: a consumer that pulls once more sees a clean end after a failure", r.name, i+1, first)
				return
			}
		}
	})
	r.closeTwiceReturns()
}

func (r *exitRun) closeTwiceReturns() {
	r.t.Helper()
	within(r.t, r.name, "Close x3", func() {
		for i := 0; i < 3; i++ {
			_ = r.s.Close()
		}
	})
	within(r.t, r.name, "Next after Close", func() {
		if err := r.s.Next(); err == nil {
			r.t.Errorf("%s: Next after Close returned an element", r.name)
		}
	})
}

// pullElements pulls until it got n elements; false when the stream ended first.
func (r *exitRun) pullElements(n int) bool {
	ok := true
	within(r.t, r.name, fmt.Sprintf("pulling %d elements", n), func() {
		for i := 0; i < n; i++ {
			if err := r.s.Next(); err != nil {
				ok = false
				return
			}
		}
	})
	return ok
}

func (r *exitRun) closeThen(frames int, pull bool) {
	t := r.t
	t.Helper()
	r.prime()
	if frames > 0 {
		// the pipe is held open: the source is alive when Close comes
		r.feedThen(frames, func(*io.PipeWriter) {})
	}
	if pull {
		r.pullElements(1)
	}
	within(t, r.name, "Close", func() { _ = r.s.Close() })
	r.closeTwiceReturns()
	// elements may have been buffered by the type before Close; none may come after it
	within(t, r.name, "Next after Close", func() {
		for i := 0; i < 3; i++ {
			if err := r.s.Next(); err == nil {
				t.Errorf("%s: Next after Close served an element", r.name)
				return
			}
		}
	})
}

func (r *exitRun) closeWhileBlocked() { r.closeWhileBlockedAfter(0) }

func (r *exitRun) closeWhileBlockedAfter(frames int) {
	t := r.t
	t.Helper()
	r.prime()
	if frames > 0 {
		r.feedThen(frames, func(*io.PipeWriter) {})
		r.pullElements(1)
	}
	started := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		close(started)
		for {
			if err := r.s.Next(); err != nil {
				ended <- err
				return
			}
		}
	}()
	<-started
	select {
	case err := <-ended:
		// the stream failed by itself before Close (e.g. the one frame was the whole message)
		_ = err
	case <-time.After(settle):
	}
	within(t, r.name, "Close", func() { _ = r.s.Close() })
	select {
	case <-ended:
	case <-time.After(safetyNet):
		hung.Store(r.name, true)
		t.Fatalf("%s: Close did not release a blocked Next within %v", r.name, safetyNet)
	}
	r.closeTwiceReturns()
}

func (r *exitRun) ctxCancel(frames int) {
	t := r.t
	t.Helper()
	r.prime()
	if frames > 0 {
		r.feedThen(frames, func(*io.PipeWriter) {})
		r.pullElements(1)
	}
	ended := make(chan error, 1)
	go func() {
		for {
			if err := r.s.Next(); err != nil {
				ended <- err
				return
			}
		}
	}()
	time.Sleep(0) // yield only; the cancel below is correct whether or not Next is already blocked
	r.s.Cancel()
	select {
	case err := <-ended:
		r.afterTerminal(err)
	case <-time.After(safetyNet):
		hung.Store(r.name, true)
		t.Fatalf("%s: ctx cancel did not release Next within %v", r.name, safetyNet)
	}
}

// finish releases the source and checks that no goroutine of the stream is left.
func (r *exitRun) finish() {
	r.t.Helper()
	_ = r.pw.CloseWithError(io.ErrClosedPipe)
	if r.s.Cancel != nil {
		r.s.Cancel()
	}
	release(r.s.Subject)
	feederDone := make(chan struct{})
	go func() { r.feeder.Wait(); close(feederDone) }()
	select {
	case <-feederDone:
	case <-time.After(safetyNet):
		r.t.Errorf("%s: the test's feeder goroutine did not end", r.name)
	}
	_ = r.s.Close()
	settleGoroutines(r.t, r.baseline, safetyNet)
}

// settleGoroutines waits (poll with a deadline, never a fixed sleep as
// synchronisation) until the goroutine count is at most baseline. With a nil t
// it only waits.
func settleGoroutines(t *testing.T, baseline int, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			if t != nil {
				buf := make([]byte, 1<<20)
				buf = buf[:runtime.Stack(buf, true)]
				t.Errorf("goroutines left: %d, baseline %d:\n%s", runtime.NumGoroutine(), baseline, stackDigest(string(buf)))
			}
			return
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

// stackDigest keeps the goroutines that are not test infrastructure.
func stackDigest(all string) string {
	var keep []string
	for _, g := range strings.Split(all, "\n\n") {
		if strings.Contains(g, "testing.tRunner") || strings.Contains(g, "testing.(*T).Run") || strings.Contains(g, "runtime.goexit") && !strings.Contains(g, "go-ai") {
			continue
		}
		if strings.Contains(g, "go-ai") {
			keep = append(keep, g)
		}
	}
	return strings.Join(keep, "\n\n")
}

// ServeLines serves src to HTTP clients one line per request: every request
// reads one "\n"-terminated line from src (blocking until the test writes it)
// and answers with it as a 200 JSON body. A source that ends answers with what
// it had (an empty or cut body); a source read error aborts the connection
// (the client sees a transport error). It turns a paged HTTP endpoint into a
// source the test controls through the pipe. closeFn stops the server and the
// client's idle connections; call it after the pipe has been closed.
func ServeLines(src io.Reader) (baseURL string, closeFn func()) {
	br := bufio.NewReader(src)
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		line, err := br.ReadString('\n')
		mu.Unlock()
		if err != nil && err != io.EOF {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(line))
	}))
	return srv.URL, func() {
		srv.CloseClientConnections()
		srv.Close()
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}

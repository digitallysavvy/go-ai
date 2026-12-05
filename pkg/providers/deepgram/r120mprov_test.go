package deepgram

import (
	"context"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// goexitCancelText is a text source whose Cancel ends its goroutine.
type goexitCancelText struct{ *r110s3Text }

func (g goexitCancelText) Cancel(reason error) {
	g.r110s3Text.Cancel(reason)
	runtime.Goexit()
}

// Round 120: the run goroutine of the speech stream is guard.Go with the
// stream's end published in done. The caller's text source Cancel runs there,
// isolated: a runtime.Goexit in it (t.FailNow) neither keeps Close from
// returning nor hides the fault of the run, in every order of the two.
func TestR120mprovSpeechRunDoneSurvivesAGoexitInTextCancel(t *testing.T) {
	for _, withFault := range []bool{false, true} {
		for i := 0; i < 20; i++ {
			prev := deepgramSpeechStreamTestHook
			if withFault {
				deepgramSpeechStreamTestHook = func(name string) {
					if name == "keepalive:armed" {
						panic("run fault")
					}
				}
			}
			srv := r110s3NewServer(t)
			m := r110s3Model(srv, "flux", Config{})
			text := goexitCancelText{r110s3NewText()}
			res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley"})
			deepgramSpeechStreamTestHook = prev
			if err != nil {
				t.Fatal(err)
			}
			_ = srv.accept(t)
			if withFault {
				var last error
				for {
					if _, e := res.Stream.Next(); e != nil {
						last = e
						break
					}
				}
				if last == nil || errors.Is(last, io.EOF) || errors.Is(last, context.Canceled) || !strings.Contains(last.Error(), "panicked") {
					t.Fatalf("#%d: Next = %v, want the fault of run", i, last)
				}
			}
			if err := res.Stream.Close(); err != nil { // returns: done released it
				t.Fatalf("Close = %v", err)
			}
		}
	}
}

// faultingWriteConn is a net.Conn whose Write faults once armed (a caller's
// DialOptions.WrapConn conn stands behind every write of the stream).
type faultingWriteConn struct {
	net.Conn
	armed *atomic.Pointer[func()]
}

func (c faultingWriteConn) Write(b []byte) (int, error) {
	if f := c.armed.Load(); f != nil {
		(*f)()
	}
	return c.Conn.Write(b)
}

// Round 120: the keep-alive timer callback starts guard.Go, so a fault of the
// (wrapped) connection's Write on the timer's write is the stream's error, in
// every fault kind, and not the end of the process (a timer goroutine had no
// guard). The fault is reported once and Close returns.
func TestR120mprovSpeechKeepAliveFaultFailsTheStream(t *testing.T) {
	for _, tc := range []struct {
		name string
		fire func()
		want string
	}{
		{"panic", func() { panic("keepalive write fault") }, "keep-alive panicked: keepalive write fault"},
		{"goexit", func() { runtime.Goexit() }, "keep-alive ended its goroutine (runtime.Goexit) without returning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var armed atomic.Pointer[func()]
			restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return faultingWriteConn{Conn: c, armed: &armed} })
			defer restore()
			ev, clock := r110s3Hooks(t)
			srv := r110s3NewServer(t)
			res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hello "), "haley"))
			c.expect(t, `{"type":"Speak","text":"Hello "}`, `{"type":"Flush"}`)
			ev.wait(t, "keepalive:armed")
			ev.wait(t, "keepalive:armed")
			ev.wait(t, "keepalive:armed")
			f := tc.fire
			armed.Store(&f)
			clock.fire(t)
			var last error
			for {
				if _, err := res.Stream.Next(); err != nil {
					last = err
					break
				}
			}
			if last == nil || last == io.EOF || !strings.Contains(last.Error(), tc.want) {
				t.Fatalf("Next = %v, want %q", last, tc.want)
			}
			armed.Store(nil)
			if err := res.Stream.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Round 120 second pass: whoever sees the stream's context end (the run's own
// cancel, in done) already finds the fault of the run recorded: done records the
// fault before it cancels. A watcher blocked on ctx.Done reads Err the instant
// the cancel is visible.
func TestR120mprovSpeechCancelNeverPrecedesTheFault(t *testing.T) {
	for i := 0; i < 150; i++ {
		prev := deepgramSpeechStreamTestHook
		deepgramSpeechStreamTestHook = func(name string) {
			if name == "keepalive:armed" {
				panic("run fault")
			}
		}
		srv := r110s3NewServer(t)
		m := r110s3Model(srv, "flux", Config{})
		res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: r110s3NewText(), Voice: "haley"})
		deepgramSpeechStreamTestHook = prev
		if err != nil {
			t.Fatal(err)
		}
		_ = srv.accept(t)
		st := res.Stream.(*deepgramSpeechStream)
		<-st.ctx.Done()
		if e := st.Err(); e == nil || !strings.Contains(e.Error(), "panicked") {
			t.Fatalf("#%d: the stream context ended with Err = %v, want the fault of run", i, e)
		}
		_ = res.Stream.Close()
	}
}

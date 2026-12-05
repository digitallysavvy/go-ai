package deepgram

import (
	"context"
	"io"
	"net"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 120 (RED-1): the stream's context ends (the caller cancels it) and the
// socket is closed from the context's AfterFunc: conn.Close writes the close
// frame through the caller's DialOptions.WrapConn connection. A fault of that
// Write (every panic value, runtime.Goexit) must not end the process, must not
// leave the stream without an end, must be reported once, and must leave no
// goroutine behind once Close returned. Each cell runs in a child process.
func TestR120redSpeechCloseWriteFaultNeverKillsTheProcess(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, k := range kinds {
		k := k
		cells = append(cells, faultcell.Cell{Name: k.Name, Run: func(t *testing.T) {
			var armed atomic.Pointer[func()]
			var fired atomic.Int32
			f := func() { fired.Add(1); k.Fire() }
			restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return faultingWriteConn{Conn: c, armed: &armed} })
			defer restore()
			ev, _ := r110s3Hooks(t)
			srv := r110s3NewServer(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := r110s3Model(srv, "flux", Config{})
			res, err := m.DoStreamSpeech(ctx, &provider.SpeechStreamOptions{Text: r110s3NewText(), Voice: "haley"})
			if err != nil {
				t.Fatal(err)
			}
			_ = srv.accept(t)
			ev.wait(t, "keepalive:armed") // the socket is set: the AfterFunc is the one closer
			armed.Store(&f)
			cancel()
			var last error
			for {
				if _, e := res.Stream.Next(); e != nil {
					last = e
					break
				}
			}
			if last == nil || last == io.EOF {
				t.Fatalf("Next = %v, want the stream's error", last)
			}
			if err := res.Stream.Close(); err != nil {
				t.Fatal(err)
			}
			// Close does not wait for the socket close (caller code): wait for it
			for fired.Load() == 0 {
				runtime.Gosched()
			}
			armed.Store(nil)
			if n := fired.Load(); n != 1 {
				t.Fatalf("the faulting Write ran %d times, want once (the close frame)", n)
			}
		}})
	}
	faultcell.RunAll(t, cells)
}

package ai

// Round 116 lifecycle sweep 3 (helper P1), part d: uiSSETeeBuffer (the
// ConsumeSSEStream branch of the SSE tee).

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

type r116sl3FailWriter struct {
	mu     sync.Mutex
	okLeft int // writes that succeed before failing; <0 never fails
}

func (w *r116sl3FailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.okLeft == 0 {
		return 0, errors.New("client gone")
	}
	if w.okLeft > 0 {
		w.okLeft--
	}
	return len(p), nil
}

func TestR116SweepLifecycle3UISSETee(t *testing.T) {
	srcErr := errors.New("source failed")
	for _, writer := range []string{"ok", "fails-at-first", "fails-after-one"} {
		for _, source := range []string{"closed", "failed"} {
			for _, consumer := range []string{"reads-all", "returns-at-once", "reads-one-returns", "slow-reads-all", "nil"} {
				for _, n := range []int{0, 3} {
					writer, source, consumer, n := writer, source, consumer, n
					t.Run(fmt.Sprintf("%s/%s/%s/n%d", writer, source, consumer, n), func(t *testing.T) {
						base := gosnap.Take()
						chunks := make(chan UIMessageChunk, 8)
						var w io.Writer = &r116sl3FailWriter{okLeft: -1}
						switch writer {
						case "fails-at-first":
							w = &r116sl3FailWriter{}
						case "fails-after-one":
							w = &r116sl3FailWriter{okLeft: 1}
						}
						consumed := make(chan struct {
							data string
							err  error
						}, 1)
						gate := make(chan struct{}) // slow consumer starts reading after the call returned
						init := &UIMessageStreamResponseInit{}
						if consumer != "nil" {
							init.ConsumeSSEStream = func(r io.Reader) error {
								var sb strings.Builder
								var err error
								switch consumer {
								case "returns-at-once":
								case "reads-one-returns":
									buf := make([]byte, 1)
									_, err = r.Read(buf)
								case "slow-reads-all":
									<-gate
									var b []byte
									b, err = io.ReadAll(r)
									sb.Write(b)
								default:
									var b []byte
									b, err = io.ReadAll(r)
									sb.Write(b)
								}
								consumed <- struct {
									data string
									err  error
								}{sb.String(), err}
								return nil
							}
						}
						for i := 0; i < n; i++ {
							chunks <- UIMessageChunk{"type": "text-delta", "id": "1", "delta": "x"}
						}
						close(chunks)
						failure := func() error {
							if source == "failed" {
								return srcErr
							}
							return nil
						}
						released := make(chan struct{})
						var out error
						r116s2Within(t, "writeUIMessageChunksSSE", func() {
							out = writeUIMessageChunksSSE(chunks, w, init, func() { close(released) }, failure)
						})
						close(gate)
						// the write error (if any) is what the call returns
						// first; a failed source beats a clean end
						if writer == "ok" && source == "failed" && !errors.Is(out, srcErr) {
							t.Errorf("returned %v, want the source error", out)
						}
						if writer == "ok" && source == "closed" && out != nil {
							t.Errorf("returned %v", out)
						}
						if writer != "ok" && n > 0 && out == nil {
							t.Errorf("a failing writer returned no error")
						}
						select {
						case <-released:
						case <-time.After(10 * time.Second):
							t.Fatal("release never ran: the chunks are still being read")
						}
						if consumer != "nil" {
							select {
							case res := <-consumed:
								switch consumer {
								case "reads-all", "slow-reads-all":
									if source == "failed" {
										if !errors.Is(res.err, srcErr) {
											t.Errorf("consumer error = %v, want the source error", res.err)
										}
										if strings.Contains(res.data, "[DONE]") {
											t.Errorf("a failed source wrote [DONE] to the copy")
										}
									} else {
										if res.err != nil {
											t.Errorf("consumer error = %v", res.err)
										}
										if !strings.HasSuffix(res.data, "data: [DONE]\n\n") {
											t.Errorf("a clean end must end the copy with [DONE]: %q", res.data)
										}
										if got := strings.Count(res.data, "text-delta"); got != n {
											t.Errorf("the copy has %d events, want %d (a failing response writer must not cut the copy)", got, n)
										}
									}
								}
							case <-time.After(10 * time.Second):
								t.Fatal("the consumer never returned")
							}
						}
						base.Settled(t)
					})
				}
			}
		}
	}
}

func TestR116SweepLifecycle3UISSETeeBuffer(t *testing.T) {
	t.Run("close-releases-a-blocked-read-and-queued-bytes-come-first", func(t *testing.T) {
		base := gosnap.Take()
		b := newUISSETeeBuffer()
		type res struct {
			n   int
			err error
		}
		out := make(chan res, 1)
		go func() { n, err := b.Read(make([]byte, 8)); out <- res{n, err} }()
		_, _ = b.Write([]byte("ab"))
		r := <-out
		if r.n != 2 || r.err != nil {
			t.Fatalf("first read = %+v", r)
		}
		go func() { n, err := b.Read(make([]byte, 8)); out <- res{n, err} }()
		_, _ = b.Write([]byte("c"))
		<-out
		go func() { n, err := b.Read(make([]byte, 8)); out <- res{n, err} }()
		b.Close()
		select {
		case r = <-out:
			if r.n != 0 || !errors.Is(r.err, io.EOF) {
				t.Fatalf("read cut by Close = %+v", r)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Close left a Read blocked")
		}
		b.Close()
		b.closeWithError(errors.New("late")) // the first end wins
		if _, err := b.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("read after end = %v", err)
		}
		if n, err := b.Write([]byte("zz")); n != 2 || err != nil {
			t.Fatalf("write after close = %d, %v", n, err)
		}
		base.Settled(t)
	})
	t.Run("stop-drops-queue-and-later-writes", func(t *testing.T) {
		b := newUISSETeeBuffer()
		_, _ = b.Write([]byte("queued"))
		b.stop()
		b.stop()
		_, _ = b.Write([]byte("later"))
		if !b.stopped() {
			t.Fatal("not stopped")
		}
		select {
		case <-b.done:
		default:
			t.Fatal("done not closed")
		}
		b.closeWithError(nil)
		if n, err := b.Read(make([]byte, 8)); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("read after stop = %d, %v", n, err)
		}
	})
	t.Run("close-with-error-after-queued-bytes", func(t *testing.T) {
		b := newUISSETeeBuffer()
		boom := errors.New("boom")
		_, _ = b.Write([]byte("q"))
		b.closeWithError(boom)
		buf := make([]byte, 8)
		if n, err := b.Read(buf); n != 1 || err != nil {
			t.Fatalf("queued = %d, %v", n, err)
		}
		for i := 0; i < 2; i++ {
			if _, err := b.Read(buf); !errors.Is(err, boom) {
				t.Fatalf("end = %v", err)
			}
		}
	})
}

// A ConsumeSSEStream callback that panics or exits its goroutine ends the
// copy; it must not crash the process, leave the copy queueing, or hold up
// the response.
func TestR116SweepLifecycle3UISSEConsumerExits(t *testing.T) {
	for _, mode := range []string{"panic", "goexit"} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			base := gosnap.Take()
			chunks := make(chan UIMessageChunk, 4)
			chunks <- UIMessageChunk{"type": "text-delta", "id": "1", "delta": "x"}
			close(chunks)
			started := make(chan struct{})
			init := &UIMessageStreamResponseInit{ConsumeSSEStream: func(io.Reader) error {
				close(started)
				if mode == "panic" {
					panic("consumer broke")
				}
				runtime.Goexit()
				return nil
			}}
			released := make(chan struct{})
			var out error
			r116s2Within(t, "write", func() {
				out = writeUIMessageChunksSSE(chunks, &r116sl3FailWriter{okLeft: -1}, init, func() { close(released) }, nil)
			})
			if out != nil {
				t.Errorf("the response failed because the copy's consumer did: %v", out)
			}
			<-started
			select {
			case <-released:
			case <-time.After(10 * time.Second):
				t.Fatal("release never ran")
			}
			base.Settled(t)
		})
	}
}

package anthropic

import (
	"io"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type r120body struct {
	read   func() (int, error)
	closed atomic.Int32
	gate   chan struct{} // Close waits for it when non-nil
}

func (b *r120body) Read([]byte) (int, error) { return b.read() }
func (b *r120body) Close() error {
	b.closed.Add(1)
	if b.gate != nil {
		<-b.gate
	}
	return nil
}

// Round 120: the Bedrock event-stream body is read under guard.Go; its done
// ends the pipe (after a fault is recorded) and closes the body last.
func TestR120mprovEventStreamBodyFaults(t *testing.T) {
	for name, tc := range map[string]struct {
		read func() (int, error)
		want string
	}{
		"panic":  {func() (int, error) { panic("boom") }, "response body panicked: boom"},
		"goexit": {func() (int, error) { runtime.Goexit(); return 0, nil }, "response body ended its goroutine (runtime.Goexit) without returning"},
		"eof":    {func() (int, error) { return 0, io.EOF }, ""},
	} {
		for i := 0; i < 50; i++ {
			b := &r120body{read: tc.read}
			pr := transformEventStreamToSSE(b, nil)
			_, err := io.ReadAll(pr)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("%s: err = %v, want a clean end", name, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s #%d: err = %v, want %q", name, i, err, tc.want)
			}
			// the body is closed once, by the done (which runs after the reader
			// was released: wait for it through the pipe's own end)
			for b.closed.Load() == 0 {
				runtime.Gosched()
			}
			if n := b.closed.Load(); n != 1 {
				t.Fatalf("%s: body closed %d times", name, n)
			}
		}
	}
}

// The reader gets its end of stream before the caller's body Close returns (the
// order of the code before round 120: a Close that blocks never holds the
// reader).
func TestR120mprovReaderIsNotHeldByBodyClose(t *testing.T) {
	b := &r120body{read: func() (int, error) { return 0, io.EOF }, gate: make(chan struct{})}
	pr := transformEventStreamToSSE(b, nil)
	if _, err := io.ReadAll(pr); err != nil {
		t.Fatal(err)
	}
	close(b.gate)
}

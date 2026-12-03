package tui

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

// Round 116 sweep-lifecycle3: TerminalFrameBuffer (externalWrite / previous).
// The buffer diffs against what it believes is on screen: a frame whose write
// failed or panicked is NOT on screen, so the next frame must be a full repaint.

type r116sl3Writer struct {
	mu    sync.Mutex
	buf   strings.Builder
	fail  error
	panic any
}

func (w *r116sl3Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.panic != nil {
		panic(w.panic)
	}
	if w.fail != nil {
		return 0, w.fail
	}
	return w.buf.Write(p)
}

func (w *r116sl3Writer) take() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.buf.String()
	w.buf.Reset()
	return s
}

func r116sl3Present(b *TerminalFrameBuffer, frame string) (rec any) {
	defer func() { rec = recover() }()
	b.Present(frame)
	return nil
}

func TestR116SweepLifecycle3TerminalFrameBuffer(t *testing.T) {
	noSync := false
	opts := TerminalFrameBufferOptions{UseSynchronizedUpdates: &noSync}
	full := func(out string) bool { return strings.HasPrefix(out, cursorHome+clearScreen) }

	t.Run("first-present-is-full-then-diff-then-external-write-is-full-once", func(t *testing.T) {
		w := &r116sl3Writer{}
		b := NewTerminalFrameBuffer(w, opts)
		b.Present("a\nb")
		if !full(w.take()) {
			t.Fatal("first frame not full")
		}
		b.Present("a\nc")
		if out := w.take(); full(out) || out == "" {
			t.Fatalf("second frame = %q, want a diff", out)
		}
		b.MarkExternalWrite()
		b.MarkExternalWrite()
		b.Present("a\nc")
		if !full(w.take()) {
			t.Fatal("frame after an external write is not a full repaint")
		}
		b.Present("a\nd")
		if out := w.take(); full(out) {
			t.Fatalf("the external-write flag stayed set: %q", out)
		}
	})
	t.Run("write-error-forces-full-repaint-next", func(t *testing.T) {
		w := &r116sl3Writer{}
		b := NewTerminalFrameBuffer(w, opts)
		b.Present("a\nb")
		w.take()
		w.fail = errors.New("EIO")
		b.Present("a\nc") // not drawn
		w.fail = nil
		b.Present("a\nd")
		if out := w.take(); !full(out) {
			t.Fatalf("after a failed write the next frame is %q: a diff against a frame that never reached the screen", out)
		}
	})
	t.Run("write-panic-releases-the-lock-and-forces-full-repaint-next", func(t *testing.T) {
		w := &r116sl3Writer{}
		b := NewTerminalFrameBuffer(w, opts)
		b.Present("a\nb")
		w.take()
		b.MarkExternalWrite()
		w.panic = "writer exploded"
		if r116sl3Present(b, "a\nc") == nil {
			t.Fatal("the writer's panic was swallowed")
		}
		w.panic = nil
		b.Present("a\nd") // would deadlock if the lock stayed held
		if out := w.take(); !full(out) {
			t.Fatalf("after a panicking write the next frame is %q", out)
		}
		if got := b.LastFrame(); got != "a\nd" {
			t.Fatalf("LastFrame = %q", got)
		}
	})
	t.Run("reset-nil-receiver-concurrent", func(t *testing.T) {
		var nilBuf *TerminalFrameBuffer
		nilBuf.Present("x")
		nilBuf.Reset()
		nilBuf.MarkExternalWrite()
		_ = nilBuf.LastFrame()
		w := &r116sl3Writer{}
		b := NewTerminalFrameBuffer(w, opts)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				for j := 0; j < 200; j++ {
					switch (i + j) % 4 {
					case 0:
						b.Present(strings.Repeat("x\n", j%5))
					case 1:
						b.MarkExternalWrite()
					case 2:
						b.Reset()
					default:
						_ = b.LastFrame()
					}
				}
			}(i)
		}
		wg.Wait()
		b.Reset()
		b.Present("z")
		if !strings.Contains(w.take(), "z") {
			t.Fatal("frame after Reset not drawn")
		}
	})
}

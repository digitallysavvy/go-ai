package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, slice sweep-lifecycle2b: StreamRenderSource (one pump goroutine owns
// the stream) and the renderer's stream-key listener (runs the caller's
// TerminalKeyReader on its own goroutine).

type r116tuiStream struct {
	nextFn   func() (*provider.StreamChunk, error)
	closed   atomic.Int32
	closeFn  func()
	closeErr error
}

func (s *r116tuiStream) Next() (*provider.StreamChunk, error) { return s.nextFn() }
func (s *r116tuiStream) Err() error                           { return nil }
func (s *r116tuiStream) Close() error {
	s.closed.Add(1)
	if s.closeFn != nil {
		s.closeFn()
	}
	return s.closeErr
}

func r116tuiWithin(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: blocked (a hang is a failure)", what)
	}
}

func TestR116Sweep2bStreamRenderSourceExits(t *testing.T) {
	text := func(s string) *provider.StreamChunk {
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: s}
	}
	waitClosed := func(t *testing.T, s *r116tuiStream, what string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for s.closed.Load() == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the underlying stream was never closed", what)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	t.Run("clean-end-closes-the-stream-once", func(t *testing.T) {
		n := 0
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) {
			n++
			if n == 3 {
				return nil, io.EOF
			}
			return text("x"), nil
		}}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		r116tuiWithin(t, 5*time.Second, "drain", func() {
			for {
				if _, err := src.Next(context.Background()); err != nil {
					if !errors.Is(err, io.EOF) {
						t.Errorf("err = %v", err)
					}
					return
				}
			}
		})
		waitClosed(t, st, "clean end")
		_ = src.Close()
		_ = src.Close()
		if st.closed.Load() != 1 {
			t.Errorf("the stream was closed %d times, want 1", st.closed.Load())
		}
		if _, err := src.Next(context.Background()); !errors.Is(err, io.EOF) {
			t.Errorf("Next after Close = %v", err)
		}
	})
	t.Run("upstream-error-is-delivered-then-the-stream-is-closed", func(t *testing.T) {
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { return nil, errors.New("upstream failed") }}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		r116tuiWithin(t, 5*time.Second, "Next", func() {
			if _, err := src.Next(context.Background()); err == nil || err.Error() != "upstream failed" {
				t.Errorf("err = %v", err)
			}
		})
		waitClosed(t, st, "upstream error")
		r116tuiWithin(t, 5*time.Second, "Close", func() { _ = src.Close() })
	})
	t.Run("ctx-cancel-while-next-is-blocked-releases-the-caller-and-the-pump-ends", func(t *testing.T) {
		release := make(chan struct{})
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { <-release; return nil, io.EOF }}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		ctx, cancel := context.WithCancel(context.Background())
		got := make(chan error, 1)
		go func() { _, err := src.Next(ctx); got <- err }()
		time.Sleep(30 * time.Millisecond)
		cancel()
		select {
		case err := <-got:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Next ignored its ctx")
		}
		close(release) // the provider stream finally returns
		waitClosed(t, st, "after cancel")
	})
	t.Run("close-with-a-stream-that-ignores-close-is-bounded", func(t *testing.T) {
		old := streamCloseTimeout
		streamCloseTimeout = 100 * time.Millisecond
		defer func() { streamCloseTimeout = old }()
		release := make(chan struct{})
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { <-release; return nil, io.EOF }}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		go func() { _, _ = src.Next(context.Background()) }()
		time.Sleep(30 * time.Millisecond)
		r116tuiWithin(t, 5*time.Second, "Close", func() { _ = src.Close(); _ = src.Close() })
		close(release)
		waitClosed(t, st, "late close")
	})
	t.Run("close-before-any-next-closes-the-stream", func(t *testing.T) {
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { return nil, io.EOF }}
		src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
		_ = src.Close()
		if st.closed.Load() != 1 {
			t.Errorf("closed %d times", st.closed.Load())
		}
	})
	t.Run("concurrent-next-and-close", func(t *testing.T) {
		for i := 0; i < 30; i++ {
			st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { time.Sleep(time.Millisecond); return text("x"), nil }}
			src := NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				for {
					if _, err := src.Next(context.Background()); err != nil {
						return
					}
				}
			}()
			go func() { defer wg.Done(); time.Sleep(3 * time.Millisecond); _ = src.Close() }()
			r116tuiWithin(t, 8*time.Second, "next+close", wg.Wait)
			waitClosed(t, st, "race")
		}
	})
}

type r116tuiKeys struct{ mode string }

func (k r116tuiKeys) Read([]byte) (int, error) { return 0, io.EOF }
func (k r116tuiKeys) ReadTerminalKey(ctx context.Context) (TerminalKey, error) {
	switch k.mode {
	case "panic":
		panic("r116 callback panic: ReadTerminalKey")
	case "ignores-ctx":
		select {} // a reader that never returns
	}
	<-ctx.Done()
	return TerminalKey{}, ctx.Err()
}

// A caller's TerminalKeyReader that panics runs on the stream-key listener's own
// goroutine; one that ignores its ctx blocks the renderer after the stream ended.
func TestR116Sweep2bRendererKeyReaderChild(t *testing.T) {
	mode := os.Getenv("R116_TUI_KEYS")
	if mode == "" {
		t.Skip("child of TestR116Sweep2bRendererKeyReader")
	}
	keyListenerWindDownTimeout = 300 * time.Millisecond
	st := &r116tuiStream{}
	n := 0
	st.nextFn = func() (*provider.StreamChunk, error) {
		n++
		if n == 1 {
			time.Sleep(50 * time.Millisecond)
			return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, nil
		}
		return nil, io.EOF
	}
	var out bytes.Buffer
	r := NewTerminalRenderer(TerminalRendererOptions{Input: r116tuiKeys{mode: mode}, Output: &out})
	done := make(chan error, 1)
	go func() {
		_, err := r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})}, TerminalSessionOptions{Title: "t", WaitForExit: false, WaitForExitSet: true})
		done <- err
	}()
	select {
	case err := <-done:
		fmt.Println("R116-OK", err)
	case <-time.After(8 * time.Second):
		fmt.Println("R116-HANG RenderStream never returned")
		os.Exit(3)
	}
}

func TestR116Sweep2bRendererKeyReader(t *testing.T) {
	if testing.Short() {
		t.Skip("child processes")
	}
	for _, mode := range []string{"panic", "ignores-ctx", "ok"} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116Sweep2bRendererKeyReaderChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_TUI_KEYS="+mode)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R116-OK") {
				tail := string(out)
				if len(tail) > 1500 {
					tail = tail[:1500]
				}
				t.Fatalf("child failed (%v):\n%s", err, tail)
			}
		})
	}
}

// The key listener's recovered panic is shown as an error section of the render.
func TestR116Sweep2bRendererKeyReaderPanicIsRouted(t *testing.T) {
	st := &r116tuiStream{}
	n := 0
	st.nextFn = func() (*provider.StreamChunk, error) {
		n++
		if n == 1 {
			time.Sleep(80 * time.Millisecond) // the listener has panicked by now
			return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, nil
		}
		return nil, io.EOF
	}
	var out bytes.Buffer
	useSync := false
	frame := NewTerminalFrameBuffer(&out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
	r := NewTerminalRenderer(TerminalRendererOptions{Input: r116tuiKeys{mode: "panic"}, Output: &out, FrameBuffer: frame, Columns: 80, Rows: 24})
	r116tuiWithin(t, 8*time.Second, "RenderStream", func() {
		_, _ = r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})}, TerminalSessionOptions{Title: "t", WaitForExit: false, WaitForExitSet: true})
	})
	if !strings.Contains(stripANSI(frame.LastFrame()), "key reader panicked") {
		t.Errorf("the panic left no trace in the frame:\n%s", stripANSI(frame.LastFrame()))
	}
}

// ReadPrompt / ReadToolApproval: every exit of the input (ctx cancel, end of
// input, a key reader that panics on the caller's goroutine) returns and leaves
// no blink goroutine behind; a non-terminal output has no resize watcher.
func TestR116Sweep2bRendererPromptAndApprovalExits(t *testing.T) {
	newR := func(in io.Reader) *TerminalRenderer {
		var out bytes.Buffer
		return NewTerminalRenderer(TerminalRendererOptions{Input: in, Output: &out, Columns: 80, Rows: 24})
	}
	ctxCancel := func(t *testing.T, call func(ctx context.Context) error) {
		keys := newTestKeyInput()
		_ = keys
		ctx, cancel := context.WithCancel(context.Background())
		got := make(chan error, 1)
		go func() { got <- call(ctx) }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case err := <-got:
			if err == nil {
				t.Error("no error after ctx cancel")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("blocked after ctx cancel")
		}
	}
	before := runtime.NumGoroutine()
	t.Run("ReadPrompt-ctx-cancel", func(t *testing.T) {
		r := newR(newTestKeyInput())
		ctxCancel(t, func(ctx context.Context) error {
			_, _, err := r.ReadPrompt(ctx, TerminalSessionOptions{Title: "t"})
			return err
		})
	})
	t.Run("ReadToolApproval-ctx-cancel", func(t *testing.T) {
		r := newR(newTestKeyInput())
		ctxCancel(t, func(ctx context.Context) error {
			_, err := r.ReadToolApproval(ctx, AgentTUIToolApprovalRequest{ApprovalID: "a", ToolCallID: "c", ToolName: "t", Title: "t"}, TerminalSessionOptions{Title: "t"})
			return err
		})
	})
	t.Run("ReadToolApproval-end-of-input-denies", func(t *testing.T) {
		r := newR(r116tuiEOF{})
		r116tuiWithin(t, 5*time.Second, "ReadToolApproval", func() {
			resp, err := r.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{ApprovalID: "a", ToolCallID: "c", ToolName: "t", Title: "t"}, TerminalSessionOptions{Title: "t"})
			if err != nil || resp.Approved {
				t.Errorf("resp = %+v err = %v, want a denial", resp, err)
			}
		})
	})
	t.Run("ReadPrompt-key-reader-panics-on-the-callers-goroutine", func(t *testing.T) {
		r := newR(r116tuiKeys{mode: "panic"})
		r116tuiWithin(t, 5*time.Second, "ReadPrompt", func() {
			defer func() { _ = recover() }() // the caller may recover it: the blink goroutine must still end
			_, _, _ = r.ReadPrompt(context.Background(), TerminalSessionOptions{Title: "t"})
		})
	})
	t.Run("no-resize-watcher-for-a-non-terminal-output", func(t *testing.T) {
		if stop := startTerminalResizeWatcher(&bytes.Buffer{}, func() {}); stop != nil {
			stop()
			t.Error("a resize watcher was started for a buffer")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+3 {
		t.Errorf("goroutines %d -> %d: a blink goroutine outlived its prompt", before, n)
	}
}

type r116tuiEOF struct{}

func (r116tuiEOF) Read([]byte) (int, error) { return 0, io.EOF }
func (r116tuiEOF) ReadTerminalKey(context.Context) (TerminalKey, error) {
	return TerminalKey{}, io.EOF
}

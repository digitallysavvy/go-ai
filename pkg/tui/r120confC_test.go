package tui

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// confCArmedWriter panics on the first write after it was armed.
type confCArmedWriter struct {
	armed atomic.Bool
	buf   strings.Builder
}

func (w *confCArmedWriter) Write(p []byte) (int, error) {
	if w.armed.CompareAndSwap(true, false) {
		panic("r120 confC output writer fault")
	}
	return w.buf.Write(p)
}

// a key reader that returns one scroll key after arming the writer, then waits
type confCKeys struct {
	w    *confCArmedWriter
	sent atomic.Bool
	key  TerminalKeyType
}

func (k *confCKeys) Read([]byte) (int, error) { return 0, io.EOF }
func (k *confCKeys) ReadTerminalKey(ctx context.Context) (TerminalKey, error) {
	if k.sent.CompareAndSwap(false, true) {
		k.w.armed.Store(true)
		return TerminalKey{Type: k.key}, nil
	}
	<-ctx.Done()
	return TerminalKey{}, ctx.Err()
}

// Round 120 confC: the key listener of RenderStream paints under r.mu with a
// manual Unlock; a fault of the caller's output writer in that paint ends the
// listener (guard.Go) and its done records the fault as an error section,
// which needs r.mu: a lock the faulting paint still holds would leave the
// render waiting for ever (listenerDone is closed after the record).
func TestR120confCRenderStreamWriterFaultInKeyPaint(t *testing.T) {
	for _, key := range []TerminalKeyType{TerminalKeyCtrlL} {
		w := &confCArmedWriter{}
		keys := &confCKeys{w: w, key: key}
		release := make(chan struct{})
		st := &r116tuiStream{}
		n := 0
		st.nextFn = func() (*provider.StreamChunk, error) {
			n++
			if n == 1 {
				testwait.Recv(t, release)
				return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, nil
			}
			return nil, io.EOF
		}
		r := NewTerminalRenderer(TerminalRendererOptions{Input: keys, Output: w, Columns: 80, Rows: 24})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			_, _ = r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})}, TerminalSessionOptions{Title: "t", WaitForExit: false, WaitForExitSet: true})
		}()
		deadline := time.Now().Add(10 * time.Second) // failure net only
		for !keys.sent.Load() || w.armed.Load() {    // the key was read and the paint took the armed fault
			if time.Now().After(deadline) {
				t.Fatal("the key paint never wrote")
			}
			time.Sleep(time.Millisecond)
		}
		close(release)
		select {
		case <-finished:
		case <-time.After(10 * time.Second): // failure net only
			t.Fatalf("key %v: RenderStream hangs after the output writer faulted in the key paint", key)
		}
	}
}

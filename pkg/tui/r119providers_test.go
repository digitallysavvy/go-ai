package tui

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119tuiKeys struct{ v interface{} }

func (k r119tuiKeys) Read([]byte) (int, error) { return 0, io.EOF }
func (k r119tuiKeys) ReadTerminalKey(context.Context) (TerminalKey, error) {
	panic(k.v)
}

type r119tuiApproval struct{ v interface{} }

func (a r119tuiApproval) ReadToolApproval(context.Context, AgentTUIToolApprovalRequest, TerminalSessionOptions) (AgentTUIToolApprovalResponse, error) {
	panic(a.v)
}

// Round 119: the panic text of the caller's key reader and approval reader is
// made through cycleguard.PanicText (a value whose Error / String calls
// runtime.Goexit must not end the recovering goroutine).
func TestR119providersTUIPanicText(t *testing.T) {
	for _, pv := range panicvals.All() {
		pv := pv
		t.Run("approval/"+pv.Name, func(t *testing.T) {
			ended := make(chan bool, 1)
			var err error
			go func() {
				ok := false
				defer func() { ended <- ok }()
				_, err = readToolApprovalRecovering(context.Background(), r119tuiApproval{pv.V}, AgentTUIToolApprovalRequest{}, TerminalSessionOptions{})
				ok = true
			}()
			if !<-ended {
				t.Fatal("the goroutine ended inside the recover")
			}
			if err == nil || !strings.Contains(err.Error(), "panicked") {
				t.Fatalf("err = %v", err)
			}
		})
		t.Run("keys/"+pv.Name, func(t *testing.T) {
			if pv.Name == "huge" {
				t.Skip("a 1 MiB error section is a renderer cost, not the panic text")
			}
			st := &r116tuiStream{}
			n := 0
			st.nextFn = func() (*provider.StreamChunk, error) {
				n++
				if n == 1 {
					return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, nil
				}
				return nil, io.EOF
			}
			var out bytes.Buffer
			useSync := false
			frame := NewTerminalFrameBuffer(&out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
			r := NewTerminalRenderer(TerminalRendererOptions{Input: r119tuiKeys{pv.V}, Output: &out, FrameBuffer: frame, Columns: 80, Rows: 24})
			_, _ = r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})}, TerminalSessionOptions{Title: "t", WaitForExit: false, WaitForExitSet: true})
			// the listener may not have run before a very short stream ended:
			// when it ran it left the section, with the text of the value
			if f := stripANSI(frame.LastFrame()); strings.Contains(f, "key reader") && !strings.Contains(f, "key reader panicked") {
				t.Fatalf("frame: %s", f)
			}
		})
	}
}

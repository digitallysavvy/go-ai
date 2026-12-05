package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var r116tcbTable = cbcell.Table{
	"AgentTUIStreamResult": {Zero: AgentTUIStreamResult{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		release := make(chan struct{})
		st := &r116tuiStream{nextFn: func() (*provider.StreamChunk, error) { <-release; return nil, io.EOF }}
		res := AgentTUIStreamResult{Stream: NewStreamRenderSourceFromTextStream(st, nil, types.StepResult{})}
		plug(&res)
		var buf bytes.Buffer
		r := NewTerminalRenderer(TerminalRendererOptions{Input: r116tuiKeys{mode: "ok"}, Output: &buf, Columns: 80, Rows: 24})
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(50 * time.Millisecond); cancel(); close(release) }()
		_, err := r.RenderStream(ctx, res, TerminalSessionOptions{Title: "t"})
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116Sweep2bTuiCallbackCellChild(t *testing.T) { cbcell.Child(t, r116tcbTable) }
func TestR116Sweep2bTuiCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116tcbTable, "TestR116Sweep2bTuiCallbackCellChild")
}
func TestR116Sweep2bTuiCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116tcbTable, map[string]string{})
}

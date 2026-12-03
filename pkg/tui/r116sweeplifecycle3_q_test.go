package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of transportTextStream.
// A fake ChatTransport turns the lines of a pipe into UI message chunks: one
// JSON object per line is one chunk; a line that is not JSON (a cut line at
// EOF included) or a read error is sent on the error channel, and both
// channels close when the exchange ends or ctx is cancelled, like a real
// transport.

func r116sl3qTransport(ctx context.Context, src io.Reader) (<-chan ai.UIMessageChunk, <-chan error) {
	chunks := make(chan ai.UIMessageChunk)
	errs := make(chan error, 1)
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() { // reader: blocks on the pipe until it is closed
		br := bufio.NewReader(src)
		defer close(lines)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					readErr <- err
				}
				return
			}
		}
	}()
	go func() { // forwarder: ends with ctx
		defer close(chunks)
		defer close(errs)
		for {
			select {
			case <-ctx.Done():
				return
			case line, ok := <-lines:
				if !ok {
					select {
					case err := <-readErr:
						errs <- err
					default:
					}
					return
				}
				var c ai.UIMessageChunk
				if err := json.Unmarshal(line, &c); err != nil {
					errs <- err
					return
				}
				select {
				case chunks <- c:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return chunks, errs
}

func TestR116SL3QTransportTextStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "transportTextStream", streamcontract.ExitsConfig{
		Frame:     `{"type":"text-delta","id":"a","delta":"x"}` + "\n",
		Cut:       `{"type":"text-del`,
		Malformed: "{not json\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		ctx, cancel := context.WithCancel(context.Background())
		chunks, errs := r116sl3qTransport(ctx, src)
		s := newTransportTextStream(chunks, errs)
		target := NewStreamRenderSourceFromTextStream(s, nil, types.StepResult{})
		s.target = target
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}, Cancel: cancel}
	})
}

package ai

// Round 117 core2: differential of the normal (non-panicking) stream paths
// against the v0.5.3 export. The same file runs in both trees and prints one
// line per scenario (chunks, order, errors); the outputs are compared by the
// verifier. It also prints the allocations per chunk of the hot paths.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117dStream struct {
	chunks []provider.StreamChunk
	i      int
	errAt  int // return this error instead of chunk errAt (-1: none)
}

func (s *r117dStream) Next() (*provider.StreamChunk, error) {
	if s.errAt >= 0 && s.i == s.errAt {
		return nil, errors.New("scripted stream error")
	}
	if s.i >= len(s.chunks) {
		return nil, io.EOF
	}
	c := s.chunks[s.i]
	s.i++
	return &c, nil
}
func (s *r117dStream) Err() error   { return nil }
func (s *r117dStream) Close() error { return nil }

type r117dModel struct {
	steps [][]provider.StreamChunk
	errAt int
	call  int
}

func (m *r117dModel) SpecificationVersion() string   { return "v3" }
func (m *r117dModel) Provider() string               { return "r117d" }
func (m *r117dModel) ModelID() string                { return "r117d" }
func (m *r117dModel) SupportsTools() bool            { return true }
func (m *r117dModel) SupportsStructuredOutput() bool { return false }
func (m *r117dModel) SupportsImageInput() bool       { return false }
func (m *r117dModel) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, errors.New("not used")
}
func (m *r117dModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	i := m.call
	m.call++
	if i >= len(m.steps) {
		i = len(m.steps) - 1
	}
	return &r117dStream{chunks: m.steps[i], errAt: m.errAt}, nil
}

func r117dTextStep(n int) []provider.StreamChunk {
	var cs []provider.StreamChunk
	for i := 0; i < n; i++ {
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeText, Text: fmt.Sprintf("t%d", i)})
	}
	return append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})
}

func r117dCallStep() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "calling"},
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{"a": 1}}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
	}
}

func r117dTool() types.Tool {
	return types.Tool{Name: "t", Description: "d",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}},
		Execute: func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}}
}

func r117dDescribe(c provider.StreamChunk) string {
	s := string(c.Type) + ":" + c.Text
	if c.ToolCall != nil {
		s += ":" + c.ToolCall.ToolName
	}
	return s
}

func TestR117core2Diff(t *testing.T) {
	out := os.Getenv("R117D_OUT")
	if out == "" {
		t.Skip("differential run only")
	}
	var lines []string
	say := func(format string, a ...interface{}) { lines = append(lines, fmt.Sprintf(format, a...)) }
	type scen struct {
		name  string
		steps [][]provider.StreamChunk
		errAt int
	}
	scens := []scen{
		{"text5", [][]provider.StreamChunk{r117dTextStep(5)}, -1},
		{"text0", [][]provider.StreamChunk{r117dTextStep(0)}, -1},
		{"tool-then-text", [][]provider.StreamChunk{r117dCallStep(), r117dTextStep(3)}, -1},
		{"tool-twice", [][]provider.StreamChunk{r117dCallStep(), r117dCallStep(), r117dTextStep(2)}, -1},
		{"err-first", [][]provider.StreamChunk{r117dTextStep(3)}, 0},
		{"err-mid", [][]provider.StreamChunk{r117dTextStep(3)}, 2},
		{"err-at-finish", [][]provider.StreamChunk{r117dTextStep(3)}, 3},
	}
	for _, sc := range scens {
		for _, style := range []string{"bg", "cancel", "chunk-timeout"} {
			ctx, cancel := context.WithCancel(context.Background())
			var base context.Context = ctx
			if style == "bg" {
				base = context.Background()
			}
			var to *TimeoutConfig
			if style == "chunk-timeout" {
				d := time.Hour
				to = &TimeoutConfig{PerChunk: &d}
			}
			res, err := StreamText(base, StreamTextOptions{Model: &r117dModel{steps: sc.steps, errAt: sc.errAt}, Prompt: "p", Tools: []types.Tool{r117dTool()}, Timeout: to})
			if err != nil {
				say("%s/%s: StreamText error %v", sc.name, style, err)
				cancel()
				continue
			}
			var seq []string
			for c := range res.Chunks() {
				seq = append(seq, r117dDescribe(c))
			}
			text, rerr := res.ReadAll()
			say("%s/%s: chunks=%s | text=%q readErr=%v err=%v steps=%d", sc.name, style, strings.Join(seq, ","), text, rerr, res.Err(), len(res.Steps()))
			cancel()
		}
		// ToTextStream and the text-stream response
		ch, errCh := ToTextStream(context.Background(), &r117dStream{chunks: sc.steps[0], errAt: sc.errAt})
		var parts []string
		for s := range ch {
			parts = append(parts, s)
		}
		var errs []string
		for e := range errCh {
			errs = append(errs, e.Error())
		}
		say("%s/ToTextStream: %s | errs=%v", sc.name, strings.Join(parts, ","), errs)
		resp, _ := CreateTextStreamResponseFromStream(context.Background(), &r117dStream{chunks: sc.steps[0], errAt: sc.errAt}, nil)
		b, rerr := io.ReadAll(resp.Body)
		say("%s/TextStreamResponse: %q status=%d err=%v", sc.name, string(b), resp.StatusCode, rerr)
	}
	// allocations per chunk of the hot path (StreamText over 500 text chunks)
	for _, style := range []string{"bg", "cancel"} {
		const n = 500
		allocs := testing.AllocsPerRun(5, func() {
			ctx, cancel := context.WithCancel(context.Background())
			var base context.Context = ctx
			if style == "bg" {
				base = context.Background()
			}
			res, err := StreamText(base, StreamTextOptions{Model: &r117dModel{steps: [][]provider.StreamChunk{r117dTextStep(n)}, errAt: -1}, Prompt: "p"})
			if err == nil {
				_, _ = res.ReadAll()
			}
			cancel()
		})
		say("ALLOCS StreamText/%s: %.2f per chunk (%0.f per run)", style, allocs/n, allocs)
	}
	{
		const n = 500
		allocs := testing.AllocsPerRun(5, func() {
			ch, errCh := ToTextStream(context.Background(), &r117dStream{chunks: r117dTextStep(n), errAt: -1})
			for range ch {
			}
			<-errCh
		})
		say("ALLOCS ToTextStream: %.2f per chunk (%0.f per run)", allocs/n, allocs)
	}
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

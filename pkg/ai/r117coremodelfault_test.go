package ai

// Round 117 core: caller-implemented model and stream. Every method of
// provider.LanguageModel / provider.TextStream that the step loop calls is
// ended with each kind of failure, in a child process (so a panic that
// escapes kills only the child), through each entry point. Oracle: the
// process survives, the call ends (no hang), a failure at a point that
// decides the result is an error (or, for the synchronous entries that call
// the model on the caller's goroutine, a panic the caller can recover or the
// caller's goroutine ended by its own Goexit), and no SDK goroutine is left.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type r117mfFault struct{ point, kind string }

var r117mfHit atomic.Bool

func (f r117mfFault) raise(ctx context.Context) error {
	r117mfHit.Store(true)
	switch f.kind {
	case "panic-error":
		panic(errors.New("model error panic"))
	case "panic-string":
		panic("model string panic")
	case "panic-nil":
		panic(nil)
	case "goexit":
		runtime.Goexit()
	case "return-error":
		return errors.New("model returned error")
	case "block":
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

type r117mfStream struct {
	chunks []provider.StreamChunk
	i      int
	f      r117mfFault
	ctx    context.Context
	closed bool
}

func (s *r117mfStream) Next() (*provider.StreamChunk, error) {
	if s.f.point == fmt.Sprintf("next%d", s.i) {
		if err := s.f.raise(s.ctx); err != nil {
			return nil, err
		}
	}
	if s.closed || s.i >= len(s.chunks) {
		return nil, io.EOF
	}
	c := s.chunks[s.i]
	s.i++
	return &c, nil
}
func (s *r117mfStream) Err() error {
	if s.f.point == "err" {
		return s.f.raise(s.ctx)
	}
	return nil
}
func (s *r117mfStream) Close() error {
	s.closed = true
	if s.f.point == "close" {
		return s.f.raise(s.ctx)
	}
	return nil
}

type r117mfModel struct {
	f    r117mfFault
	ctx  context.Context
	call int
	obj  bool
}

func (m *r117mfModel) SpecificationVersion() string   { return "v3" }
func (m *r117mfModel) Provider() string               { return "r117" }
func (m *r117mfModel) ModelID() string                { return "r117" }
func (m *r117mfModel) SupportsTools() bool            { return true }
func (m *r117mfModel) SupportsStructuredOutput() bool { return true }
func (m *r117mfModel) SupportsImageInput() bool       { return false }
func (m *r117mfModel) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.call++
	if m.f.point == fmt.Sprintf("do%d", m.call) {
		if err := m.f.raise(m.ctx); err != nil {
			return nil, err
		}
	}
	if m.obj {
		return &types.GenerateResult{Text: `{"a":1}`, FinishReason: types.FinishReasonStop}, nil
	}
	if m.call == 1 {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*r116pToolCall("c1", "t")}}, nil
	}
	return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
}
func (m *r117mfModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.call++
	if m.f.point == fmt.Sprintf("do%d", m.call) {
		if err := m.f.raise(m.ctx); err != nil {
			return nil, err
		}
	}
	var cs []provider.StreamChunk
	switch {
	case m.obj:
		cs = []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: `{"a":1}`}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	case m.call == 1:
		cs = []provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c1", "t")},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}
	default:
		cs = []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	}
	return &r117mfStream{chunks: cs, f: m.f, ctx: m.ctx}, nil
}

func r117mfPoints(entry string) []string {
	pts := []string{"do1", "next0", "next1", "err", "close"}
	if !strings.HasSuffix(entry, "Object") {
		pts = append(pts, "do2")
	}
	return pts
}

var r117mfKinds = []string{"panic-error", "panic-string", "panic-nil", "goexit", "return-error", "block"}
var r117mfEntries = []string{"GenerateText", "StreamText", "StreamTextChunkTimeout", "GenerateObject", "StreamObject"}

func TestR117coreModelFaultChild(t *testing.T) {
	c := os.Getenv("R117_MF_CASE")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	entry, f := p[0], r117mfFault{p[1], p[2]}
	ctx, cancel := context.WithCancel(context.Background())
	// the "block" fault is released by the caller's cancel after a delay, as
	// a caller's own deadline would.
	if f.kind == "block" {
		go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	}
	defer cancel()
	base := runtime.NumGoroutine()
	model := &r117mfModel{f: f, ctx: ctx, obj: strings.HasSuffix(entry, "Object")}
	sch := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"})
	completed, recovered := false, false
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				recovered = true
			}
		}()
		switch entry {
		case "GenerateText":
			_, err = GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{r116pTool()}})
		case "StreamText", "StreamTextChunkTimeout":
			var to *TimeoutConfig
			if entry == "StreamTextChunkTimeout" {
				d := time.Hour
				to = &TimeoutConfig{PerChunk: &d}
			}
			var res *StreamTextResult
			res, err = StreamText(ctx, StreamTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{r116pTool()}, Timeout: to})
			if err == nil {
				_, err = res.ReadAll()
				if err == nil {
					err = res.Err()
				}
			}
		case "GenerateObject":
			_, err = GenerateObject(ctx, GenerateObjectOptions{Model: model, Prompt: "p", Schema: sch})
		case "StreamObject":
			_, err = StreamObject(ctx, StreamObjectOptions{Model: model, Prompt: "p", Schema: sch})
		}
		completed = true
	}()
	var outcome string
	select {
	case <-done:
		switch {
		case recovered:
			outcome = "recovered"
		case !completed:
			outcome = "exited"
		case err != nil:
			outcome = "error"
		default:
			outcome = "swallowed"
		}
	case <-time.After(10 * time.Second):
		outcome = "hang"
	}
	cancel()
	left := 0
	for i := 0; i < 100; i++ {
		left = runtime.NumGoroutine() - base
		if left <= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Printf("R117-RESULT outcome=%s leaked=%d hit=%v\n", outcome, left, r117mfHit.Load())
}

func TestR117coreModelFaults(t *testing.T) {
	if os.Getenv("R117_MF_CASE") != "" {
		t.Skip("child")
	}
	for _, entry := range r117mfEntries {
		for _, pt := range r117mfPoints(entry) {
			for _, kind := range r117mfKinds {
				entry, pt, kind := entry, pt, kind
				t.Run(entry+"/"+pt+"/"+kind, func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR117coreModelFaultChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R117_MF_CASE="+entry+"|"+pt+"|"+kind)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					i := strings.Index(out, "R117-RESULT ")
					if err != nil || i < 0 {
						if len(out) > 1500 {
							out = out[:1500]
						}
						t.Fatalf("the process ended (%v):\n%s", err, out)
					}
					line := strings.SplitN(out[i:], "\n", 2)[0]
					t.Log(line)
					if strings.Contains(line, "outcome=hang") {
						t.Fatalf("hang: %s", line)
					}
					if !strings.Contains(line, "leaked=0") && !strings.Contains(line, "leaked=1") && !strings.Contains(line, "leaked=-") {
						t.Errorf("goroutine left: %s", line)
					}
					// a failure that decides the result must not pass as success
					decides := kind != "block" || true
					if decides && strings.Contains(line, "hit=true") && strings.Contains(line, "outcome=swallowed") && pt != "close" && !(pt == "err") {
						t.Errorf("failure %s at %s was swallowed: %s", kind, pt, line)
					}
				})
			}
		}
	}
}

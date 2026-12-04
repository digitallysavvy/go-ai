package ai

// Round 117 core: differential between the non-streaming and streaming step
// loops. Generated step scripts (up to 4 steps; each step a text answer, a
// valid tool call, a tool call with invalid input, a call to an unknown tool,
// or a model error) run through GenerateText and StreamText with the same
// tool: same number of steps, same per-step text / finish reason / tool call
// names / tool result count / error-ness, same final text, same error-ness.

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117sdStep struct{ kind string }

type r117sdModel struct {
	script []r117sdStep
	n      int
}

func (m *r117sdModel) SpecificationVersion() string   { return "v3" }
func (m *r117sdModel) Provider() string               { return "r117" }
func (m *r117sdModel) ModelID() string                { return "r117" }
func (m *r117sdModel) SupportsTools() bool            { return true }
func (m *r117sdModel) SupportsStructuredOutput() bool { return true }
func (m *r117sdModel) SupportsImageInput() bool       { return false }

func (m *r117sdModel) next() r117sdStep {
	i := m.n
	m.n++
	if i >= len(m.script) {
		return r117sdStep{"text"}
	}
	return m.script[i]
}

func r117sdCall(kind string, i int) *types.ToolCall {
	switch kind {
	case "call":
		c := r116pToolCall(fmt.Sprintf("c%d", i), "t")
		c.Arguments = map[string]interface{}{"a": 1.0}
		return c
	case "badcall":
		c := r116pToolCall(fmt.Sprintf("c%d", i), "t")
		c.Arguments = map[string]interface{}{"a": "not a number"}
		return c
	default:
		c := r116pToolCall(fmt.Sprintf("c%d", i), "nope")
		c.Arguments = map[string]interface{}{}
		return c
	}
}

func (m *r117sdModel) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	st := m.next()
	i := m.n
	switch st.kind {
	case "error":
		return nil, errors.New("model failed")
	case "text":
		return &types.GenerateResult{Text: fmt.Sprintf("text%d", i), FinishReason: types.FinishReasonStop}, nil
	}
	return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*r117sdCall(st.kind, i)}}, nil
}

func (m *r117sdModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	st := m.next()
	i := m.n
	switch st.kind {
	case "error":
		return nil, errors.New("model failed")
	case "text":
		return &r117mfStream{ctx: ctx, chunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: fmt.Sprintf("text%d", i)}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}}, nil
	}
	return &r117mfStream{ctx: ctx, chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeToolCall, ToolCall: r117sdCall(st.kind, i)},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}}, nil
}

type r117sdSummary struct {
	steps []string
	text  string
	err   bool
}

func r117sdSteps(steps []types.StepResult) []string {
	var out []string
	for _, s := range steps {
		var names []string
		for _, c := range s.ToolCalls {
			names = append(names, fmt.Sprintf("%s/invalid=%v", c.ToolName, c.Invalid))
		}
		out = append(out, fmt.Sprintf("text=%q fr=%s calls=[%s] results=%d", s.Text, s.FinishReason, strings.Join(names, ","), len(s.ToolResults)))
	}
	return out
}

func TestR117coreStepLoopDifferential(t *testing.T) {
	kinds := []string{"text", "call", "badcall", "unknown", "error"}
	var scripts [][]r117sdStep
	var gen func(prefix []r117sdStep, depth int)
	gen = func(prefix []r117sdStep, depth int) {
		if depth > 0 {
			scripts = append(scripts, append([]r117sdStep(nil), prefix...))
		}
		if depth == 3 {
			return
		}
		for _, k := range kinds {
			// text and error end the loop: nothing after them is reached
			if len(prefix) > 0 {
				last := prefix[len(prefix)-1].kind
				if last == "text" || last == "error" {
					return
				}
			}
			gen(append(prefix, r117sdStep{k}), depth+1)
		}
	}
	gen(nil, 0)
	rng := rand.New(rand.NewSource(117))
	_ = rng
	three := 4
	for _, sc := range scripts {
		desc := fmt.Sprint(sc)
		run := func(stream bool) r117sdSummary {
			m := &r117sdModel{script: sc}
			var s r117sdSummary
			if !stream {
				res, err := GenerateText(context.Background(), GenerateTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{r116pTool()}, StopWhen: []StopCondition{StepCountIs(three)}})
				s.err = err != nil
				if res != nil {
					s.steps, s.text = r117sdSteps(res.Steps), res.Text
				}
				return s
			}
			res, err := StreamText(context.Background(), StreamTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{r116pTool()}, StopWhen: []StopCondition{StepCountIs(three)}})
			if err != nil {
				s.err = true
				return s
			}
			text, e := res.ReadAll()
			s.err = e != nil || res.Err() != nil
			s.text = text
			s.steps = r117sdSteps(res.Steps())
			return s
		}
		g, st := run(false), run(true)
		if g.err && st.err {
			// GenerateText returns no result with its error; the stream result
			// keeps the steps that finished (API difference, not compared).
			continue
		}
		if g.err != st.err || g.text != st.text || strings.Join(g.steps, "\n") != strings.Join(st.steps, "\n") {
			t.Errorf("script %s:\n generate: %+v\n stream:   %+v", desc, g, st)
		}
	}
	t.Logf("%d scripts", len(scripts))
}

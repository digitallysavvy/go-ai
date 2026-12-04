package ai

// Round 117 core2: step-loop differential, extended from core: scripts of up
// to 4 steps over text, a valid call, an invalid-input call, an unknown tool,
// a model error, and provider-executed tools (a call that comes with its own
// result, alone and next to a local call). Run through GenerateText and
// StreamText: same steps, texts, finish reasons, call names, result counts,
// final text, error-ness. With R117D2_OUT set it only writes the per-script
// summaries, so the same file can run in the v0.5.3 export and be diffed.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117c2sdModel struct {
	script []string
	n      int
}

func (m *r117c2sdModel) SpecificationVersion() string   { return "v3" }
func (m *r117c2sdModel) Provider() string               { return "r117" }
func (m *r117c2sdModel) ModelID() string                { return "r117" }
func (m *r117c2sdModel) SupportsTools() bool            { return true }
func (m *r117c2sdModel) SupportsStructuredOutput() bool { return false }
func (m *r117c2sdModel) SupportsImageInput() bool       { return false }

func r117c2sdCall(id, name string, args map[string]interface{}, pe bool) types.ToolCall {
	return types.ToolCall{ID: id, ToolName: name, Arguments: args, ProviderExecuted: pe}
}

// step returns the calls, provider results, text and finish reason of the next step.
func (m *r117c2sdModel) step() (calls []types.ToolCall, results []types.ToolResultContent, text string, fr types.FinishReason, err error) {
	kind := "text"
	if m.n < len(m.script) {
		kind = m.script[m.n]
	}
	m.n++
	id := fmt.Sprintf("c%d", m.n)
	text = fmt.Sprintf("text%d", m.n)
	switch kind {
	case "error":
		return nil, nil, "", "", errors.New("model failed")
	case "call":
		return []types.ToolCall{r117c2sdCall(id, "t", map[string]interface{}{"a": 1.0}, false)}, nil, "", types.FinishReasonToolCalls, nil
	case "badcall":
		return []types.ToolCall{r117c2sdCall(id, "t", map[string]interface{}{"a": "x"}, false)}, nil, "", types.FinishReasonToolCalls, nil
	case "unknown":
		return []types.ToolCall{r117c2sdCall(id, "nope", map[string]interface{}{}, false)}, nil, "", types.FinishReasonToolCalls, nil
	case "pexec":
		return []types.ToolCall{r117c2sdCall(id, "pt", map[string]interface{}{"q": "x"}, true)},
			[]types.ToolResultContent{{ToolCallID: id, ToolName: "pt", Result: "found", ProviderExecuted: true}}, "", types.FinishReasonStop, nil
	case "pexecmix":
		return []types.ToolCall{r117c2sdCall(id, "pt", map[string]interface{}{"q": "x"}, true), r117c2sdCall(id+"b", "t", map[string]interface{}{"a": 1.0}, false)},
			[]types.ToolResultContent{{ToolCallID: id, ToolName: "pt", Result: "found", ProviderExecuted: true}}, "", types.FinishReasonToolCalls, nil
	}
	return nil, nil, text, types.FinishReasonStop, nil
}

func (m *r117c2sdModel) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	calls, results, text, fr, err := m.step()
	if err != nil {
		return nil, err
	}
	r := &types.GenerateResult{Text: text, FinishReason: fr, ToolCalls: calls}
	for _, tr := range results {
		r.Content = append(r.Content, tr)
	}
	return r, nil
}

func (m *r117c2sdModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	calls, results, text, fr, err := m.step()
	if err != nil {
		return nil, err
	}
	var cs []provider.StreamChunk
	if text != "" {
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeText, Text: text})
	}
	for i := range calls {
		c := calls[i]
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &c})
	}
	for i := range results {
		r := results[i]
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: r.ToolCallID, ToolName: r.ToolName, Result: r.Result, ProviderExecuted: true}})
	}
	cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: fr})
	return &r117dStream{chunks: cs, errAt: -1}, nil
}

func r117c2sdTools() []types.Tool {
	return []types.Tool{
		{Name: "t", Description: "d",
			Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}},
			Execute: func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}},
		{Name: "pt", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderExecuted: true},
	}
}

func r117c2sdScripts() [][]string {
	kinds := []string{"text", "call", "badcall", "unknown", "error", "pexec", "pexecmix"}
	var out [][]string
	var gen func(prefix []string)
	gen = func(prefix []string) {
		if len(prefix) > 0 {
			out = append(out, append([]string(nil), prefix...))
		}
		if len(prefix) == 4 {
			return
		}
		if len(prefix) > 0 {
			switch prefix[len(prefix)-1] {
			case "text", "error", "pexec": // these end the loop: nothing after is reached
				return
			}
		}
		for _, k := range kinds {
			gen(append(prefix, k))
		}
	}
	gen(nil)
	return out
}

type r117c2sdSummary struct {
	steps []string
	text  string
	err   bool
}

func (s r117c2sdSummary) String() string {
	return fmt.Sprintf("err=%v text=%q steps=%s", s.err, s.text, strings.Join(s.steps, " ; "))
}

func r117c2sdRun(script []string, stream bool) r117c2sdSummary {
	describe := func(steps []types.StepResult) []string {
		var out []string
		for _, s := range steps {
			var names []string
			for _, c := range s.ToolCalls {
				names = append(names, fmt.Sprintf("%s/inv=%v/pe=%v", c.ToolName, c.Invalid, c.ProviderExecuted))
			}
			sort.Strings(names)
			out = append(out, fmt.Sprintf("text=%q fr=%s calls=[%s] results=%d", s.Text, s.FinishReason, strings.Join(names, ","), len(s.ToolResults)))
		}
		return out
	}
	m := &r117c2sdModel{script: script}
	var s r117c2sdSummary
	if !stream {
		res, err := GenerateText(context.Background(), GenerateTextOptions{Model: m, Prompt: "p", Tools: r117c2sdTools(), StopWhen: []StopCondition{StepCountIs(5)}})
		s.err = err != nil
		if res != nil {
			s.steps, s.text = describe(res.Steps), res.Text
		}
		return s
	}
	res, err := StreamText(context.Background(), StreamTextOptions{Model: m, Prompt: "p", Tools: r117c2sdTools(), StopWhen: []StopCondition{StepCountIs(5)}})
	if err != nil {
		s.err = true
		return s
	}
	text, e := res.ReadAll()
	s.err = e != nil || res.Err() != nil
	s.text = text
	s.steps = describe(res.Steps())
	return s
}

func TestR117core2StepLoopDifferential(t *testing.T) {
	scripts := r117c2sdScripts()
	if out := os.Getenv("R117D2_OUT"); out != "" {
		var lines []string
		for _, sc := range scripts {
			lines = append(lines, fmt.Sprintf("%v GENERATE %s", sc, r117c2sdRun(sc, false)))
			lines = append(lines, fmt.Sprintf("%v STREAM   %s", sc, r117c2sdRun(sc, true)))
		}
		if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, sc := range scripts {
		g, st := r117c2sdRun(sc, false), r117c2sdRun(sc, true)
		if g.err && st.err {
			continue // GenerateText returns no result with its error: the steps are not compared
		}
		if g.err != st.err || g.text != st.text || strings.Join(g.steps, "\n") != strings.Join(st.steps, "\n") {
			t.Errorf("script %v:\n generate: %s\n stream:   %s", sc, g, st)
		}
	}
	t.Logf("%d scripts", len(scripts))
}

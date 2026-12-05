package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r114revwfModel streams the chunks of its current step; after them it
// optionally runs hook (the abort) and waits for the call's cancellation.
type r114revwfModel struct {
	wfMockModel
	mu    sync.Mutex
	turn  int
	steps [][]provider.StreamChunk
	// blockStep (1-based) ends with hook + a wait for ctx instead of a finish.
	blockStep int
	hook      func()
	// failOpen: the blocked step fails to open its stream.
	failOpen bool
}

func (m *r114revwfModel) DoStream(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.turn++
	n := m.turn
	m.mu.Unlock()
	var chunks []provider.StreamChunk
	if n-1 < len(m.steps) {
		chunks = m.steps[n-1]
	} else {
		chunks = []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	}
	if n == m.blockStep && m.failOpen {
		m.hook()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if n == m.blockStep {
		return &r114revwfBlockStream{ctx: ctx, chunks: chunks, hook: m.hook}, nil
	}
	return testutil.NewMockTextStream(chunks), nil
}

type r114revwfBlockStream struct {
	ctx    context.Context
	chunks []provider.StreamChunk
	i      int
	hook   func()
}

func (s *r114revwfBlockStream) Next() (*provider.StreamChunk, error) {
	if s.i < len(s.chunks) {
		c := s.chunks[s.i]
		s.i++
		return &c, nil
	}
	s.hook()
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *r114revwfBlockStream) Err() error   { return nil }
func (s *r114revwfBlockStream) Close() error { return nil }

type r114revwfOut struct {
	lines    []string
	runErr   error
	callErr  error
	onEnd    []map[string]interface{}
	onErrors []string
	uiErr    error
	ran      map[string]int
}

func (o r114revwfOut) wire() string { return strings.Join(o.lines, "\n") }

func r114revwfJSON(c ai.UIMessageChunk) string {
	b, _ := json.Marshal(map[string]interface{}(c))
	return string(b)
}

// r114revwfRun runs a WorkflowAgent to the abort point and returns the UI wire
// (one JSON line per chunk) converted with opts.
func r114revwfRun(t *testing.T, point string, opts ai.UIMessageStreamResultOptions) r114revwfOut {
	t.Helper()
	var out r114revwfOut
	out.ran = map[string]int{}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r114revwf cause")
	one := 1
	m := &r114revwfModel{}
	mk := func(name string) types.Tool {
		return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				out.ran[name]++
				if point == "intool" {
					cancel(cause)
				}
				return name, nil
			}}
	}
	call := func(id, name string) provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: map[string]interface{}{}}}
	}
	toolsStep := []provider.StreamChunk{call("c1", "first"), call("c2", "second"), {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}
	abort := func() { cancel(cause) }
	w := WorkflowAgent{Model: m, Tools: []types.Tool{mk("first"), mk("second")}, ToolCallConcurrency: &one}
	switch point {
	case "midtext":
		m.steps, m.blockStep, m.hook = [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, 1, abort
	case "midreasoning":
		m.steps, m.blockStep, m.hook = [][]provider.StreamChunk{{{Type: provider.ChunkTypeReasoning, Text: "thi"}}}, 1, abort
	case "midtoolinput":
		m.steps, m.blockStep, m.hook = [][]provider.StreamChunk{{
			{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "c1", ToolName: "first"}},
			{Type: provider.ChunkTypeToolInputDelta, ID: "c1", ToolCall: &types.ToolCall{ID: "c1", ToolName: "first"}, Text: `{"a"`}}}, 1, abort
	case "firstchunk":
		m.steps, m.blockStep, m.hook = [][]provider.StreamChunk{{}}, 1, abort
	case "dostream":
		m.steps, m.blockStep, m.hook, m.failOpen = [][]provider.StreamChunk{{}}, 1, abort, true
	case "intool":
		m.steps = [][]provider.StreamChunk{toolsStep}
	case "before":
		cancel(cause)
	case "betweensteps":
		m.steps = [][]provider.StreamChunk{toolsStep}
		w.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { cancel(cause) }
	case "afterlast":
		w.OnEnd = func(context.Context, ai.OnFinishEvent) { cancel(cause) }
	case "approval":
		m.steps = [][]provider.StreamChunk{toolsStep}
		w.Tools[0].ToolApproval = true
		w.OnEnd = func(context.Context, ai.OnFinishEvent) { cancel(cause) }
	}
	a, err := NewWorkflowAgent(w)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		out.callErr = err
		return out
	}
	opts.OnEnd = func(e map[string]interface{}) { out.onEnd = append(out.onEnd, e) }
	userOnError := opts.OnError
	opts.OnError = func(e error) string {
		out.onErrors = append(out.onErrors, e.Error())
		if userOnError != nil {
			return userOnError(e)
		}
		return e.Error()
	}
	ch, errc := ai.ToUIMessageStream(context.Background(), res.Stream(), opts)
	for c := range ch {
		out.lines = append(out.lines, r114revwfJSON(c))
	}
	out.uiErr = <-errc
	out.runErr = res.Err()
	return out
}

// Golden UI wire of an aborted WorkflowAgent run, one JSON line per chunk.
//
// TS (cb13b44329): WorkflowAgent.closeOutput pushes `{type: 'finish'}` (no
// finish reason) when sendFinish is not false and closes the writable; the UI
// form is createModelCallToUIChunkTransform, whose `start`, `start-step` open
// the stream and whose flush always writes `finish-step`, `finish` (also for
// sendFinish false, which only governs the raw writable). Parts still open
// (text, reasoning, tool input) are not closed. A step that ends in tools adds
// `finish-step`, `start-step` after its results, so a run aborted between steps
// ends in an empty step. Go keeps the StreamText part shape (one start-step per
// step), so the same wire is reproduced by closing the step in progress, or an
// empty one, before `finish`.
const (
	r114revwfStart      = `{"type":"start"}`
	r114revwfStartStep  = `{"type":"start-step"}`
	r114revwfFinishStep = `{"type":"finish-step"}`
	r114revwfFinish     = `{"type":"finish"}`
	r114revwfCalls      = `{"input":{},"toolCallId":"c1","toolName":"first","type":"tool-input-available"}
{"input":{},"toolCallId":"c2","toolName":"second","type":"tool-input-available"}`
)

func r114revwfWire(parts ...string) string {
	return strings.Join(parts, "\n")
}

var r114revwfGolden = map[string]string{
	"midtext": r114revwfWire(r114revwfStart, r114revwfStartStep,
		`{"id":"text-1","type":"text-start"}`, `{"delta":"par","id":"text-1","type":"text-delta"}`,
		r114revwfFinishStep, r114revwfFinish),
	"midreasoning": r114revwfWire(r114revwfStart, r114revwfStartStep,
		`{"id":"reasoning-1","type":"reasoning-start"}`, `{"delta":"thi","id":"reasoning-1","type":"reasoning-delta"}`,
		r114revwfFinishStep, r114revwfFinish),
	"midtoolinput": r114revwfWire(r114revwfStart, r114revwfStartStep,
		`{"dynamic":false,"toolCallId":"c1","toolName":"first","type":"tool-input-start"}`,
		`{"inputTextDelta":"{\"a\"","toolCallId":"c1","type":"tool-input-delta"}`,
		r114revwfFinishStep, r114revwfFinish),
	"intool": r114revwfWire(r114revwfStart, r114revwfStartStep, r114revwfCalls, r114revwfFinishStep, r114revwfFinish),
	"betweensteps": r114revwfWire(r114revwfStart, r114revwfStartStep, r114revwfCalls,
		`{"output":"first","toolCallId":"c1","type":"tool-output-available"}`,
		`{"output":"second","toolCallId":"c2","type":"tool-output-available"}`,
		r114revwfFinishStep, r114revwfStartStep, r114revwfFinishStep, r114revwfFinish),
	"firstchunk": r114revwfWire(r114revwfStart, r114revwfStartStep, r114revwfFinishStep, r114revwfFinish),
	"dostream":   r114revwfWire(r114revwfStart, r114revwfStartStep, r114revwfFinishStep, r114revwfFinish),
}

// r114revwfVariant applies the UI options to a default golden wire.
func r114revwfVariant(wire, option string) string {
	var out []string
	for _, l := range strings.Split(wire, "\n") {
		if (option == "noFinish" && l == r114revwfFinish) || (option == "noStart" && l == r114revwfStart) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestR114revwfAbortWireGolden(t *testing.T) {
	f := false
	options := map[string]ai.UIMessageStreamResultOptions{
		"default":  {},
		"noFinish": {SendFinish: &f},
		"noStart":  {SendStart: &f},
	}
	for point, want := range r114revwfGolden {
		for name, opts := range options {
			t.Run(point+"/"+name, func(t *testing.T) {
				r := r114revwfRun(t, point, opts)
				if r.callErr != nil {
					t.Fatalf("call error: %v", r.callErr)
				}
				if got := r.wire(); got != r114revwfVariant(want, name) {
					t.Fatalf("UI wire:\n%s\nwant:\n%s", got, r114revwfVariant(want, name))
				}
				// The abort is the run's error, never a UI error part or a failed
				// UI stream; OnError is not called; OnEnd runs once and sees the
				// `finish` as the end of the message (TS: the transform's finish).
				if !r114revwfIsCause(r.runErr) || r.uiErr != nil || len(r.onErrors) != 0 {
					t.Fatalf("runErr=%v uiErr=%v onErrors=%v", r.runErr, r.uiErr, r.onErrors)
				}
				if len(r.onEnd) != 1 {
					t.Fatalf("OnEnd calls = %d", len(r.onEnd))
				}
				if reason, _ := r.onEnd[0]["finishReason"].(types.FinishReason); reason != "" {
					t.Fatalf("OnEnd finishReason = %q, want none (TS finish has no reason)", reason)
				}
			})
		}
	}
}

func r114revwfIsCause(err error) bool { return err != nil && err.Error() == "r114revwf cause" }

// An abort before the first step returns the cause and writes nothing (TS
// stream() rejects before it writes a part).
func TestR114revwfAbortBeforeFirstStep(t *testing.T) {
	r := r114revwfRun(t, "before", ai.UIMessageStreamResultOptions{})
	if !r114revwfIsCause(r.callErr) || len(r.lines) != 0 {
		t.Fatalf("callErr=%v lines=%v", r.callErr, r.lines)
	}
}

// Runs that end normally (the last step done, or stopped on an approval
// request) keep their own `finish` with the reason, and the abort that comes
// after them changes nothing.
func TestR114revwfNoAbortKeepsFinishReason(t *testing.T) {
	want := map[string]string{
		"afterlast": r114revwfWire(r114revwfStart, r114revwfStartStep,
			`{"id":"text-1","type":"text-start"}`, `{"delta":"done","id":"text-1","type":"text-delta"}`, `{"id":"text-1","type":"text-end"}`,
			r114revwfFinishStep, `{"finishReason":"stop","type":"finish"}`),
		"approval": r114revwfWire(r114revwfStart, r114revwfStartStep, r114revwfCalls,
			`{"output":"second","toolCallId":"c2","type":"tool-output-available"}`,
			`{"approvalId":"approval-c1","toolCallId":"c1","type":"tool-approval-request"}`,
			r114revwfFinishStep, `{"finishReason":"tool-calls","type":"finish"}`),
	}
	for point, wire := range want {
		r := r114revwfRun(t, point, ai.UIMessageStreamResultOptions{})
		if r.wire() != wire || r.runErr != nil || r.uiErr != nil {
			t.Fatalf("%s: wire:\n%s\nwant:\n%s\nrunErr=%v uiErr=%v", point, r.wire(), wire, r.runErr, r.uiErr)
		}
	}
}

// The full stream and the agent callbacks of an aborted run: the full stream
// still ends with the `abort` chunk and Err() is the cause; the second tool
// does not run after an abort inside the first (TS "rejects with the abort
// and finishes the stream"); OnAbort runs once, OnError and OnEnd do not
// (TS: onAbort, notifyEnd returns for an aborted run).
func TestR114revwfFullStreamAndAgentCallbacks(t *testing.T) {
	for _, mode := range []string{"stream", "generate"} {
		for _, point := range []string{"midtext", "intool", "betweensteps"} {
			if mode == "generate" && point != "intool" {
				continue
			}
			t.Run(mode+"/"+point, func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				cause := errors.New("r114revwf cause")
				one := 1
				var aborts, errs, ends int
				ran := map[string]int{}
				mk := func(name string) types.Tool {
					return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"},
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							ran[name]++
							if point == "intool" {
								cancel(cause)
							}
							return name, nil
						}}
				}
				m := &r114revwfModel{}
				call := func(id, name string) provider.StreamChunk {
					return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: map[string]interface{}{}}}
				}
				toolsStep := []provider.StreamChunk{call("c1", "first"), call("c2", "second"), {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}
				w := WorkflowAgent{Model: m, Tools: []types.Tool{mk("first"), mk("second")}, ToolCallConcurrency: &one,
					OnAbort: func(context.Context, []types.StepResult) { aborts++ },
					OnError: func(context.Context, error) { errs++ },
					OnEnd:   func(context.Context, ai.OnFinishEvent) { ends++ }}
				switch point {
				case "midtext":
					m.steps, m.blockStep, m.hook = [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, 1, func() { cancel(cause) }
				case "intool":
					m.steps = [][]provider.StreamChunk{toolsStep}
				case "betweensteps":
					m.steps = [][]provider.StreamChunk{toolsStep}
					w.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { cancel(cause) }
				}
				if mode == "generate" {
					w.Model = &twoToolCallModel{}
				}
				a, err := NewWorkflowAgent(w)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "generate" {
					_, err = a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: "go"})
					if !errors.Is(err, cause) {
						t.Fatalf("generate error = %v, want the cause", err)
					}
				} else {
					res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
					if err != nil {
						t.Fatal(err)
					}
					var last provider.ChunkType
					for c := range res.Chunks() {
						last = c.Type
					}
					if last != provider.ChunkTypeAbort || !r114revwfIsCause(res.Err()) {
						t.Fatalf("full stream ends with %q, Err() = %v", last, res.Err())
					}
				}
				if point == "intool" && ran["second"] != 0 {
					t.Fatalf("the second tool ran after the abort: %v", ran)
				}
				if aborts != 1 || errs != 0 || ends != 0 {
					t.Fatalf("OnAbort=%d OnError=%d OnEnd=%d, want 1 0 0", aborts, errs, ends)
				}
			})
		}
	}
}

// r114revwfAbortedTextRun runs a text step that is aborted mid-text. Every
// conversion entry point below reads the finished run, so each one replays the
// same buffered chunks.
func r114revwfAbortedWorkflowRun(t *testing.T) *WorkflowStreamResult {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, blockStep: 1,
		hook: func() { cancel(errors.New("r114revwf cause")) }}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	for range res.Chunks() {
	}
	if !r114revwfIsCause(res.Err()) {
		t.Fatalf("Err() = %v", res.Err())
	}
	return res
}

type r114revwfEntry struct {
	name string
	run  func(t *testing.T, res *ai.StreamTextResult) []string
}

func r114revwfTypesOfChunks(ch <-chan ai.UIMessageChunk, errc <-chan error) []string {
	var out []string
	for c := range ch {
		out = append(out, fmt.Sprint(c["type"]))
	}
	<-errc
	return out
}

func r114revwfTypesOfSSE(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c map[string]interface{}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("SSE data %q: %v", data, err)
		}
		out = append(out, fmt.Sprint(c["type"]))
	}
	return out
}

// Every public function that turns a StreamTextResult into a UI message stream
// or an SSE response, the deprecated ones included.
func r114revwfEntries() []r114revwfEntry {
	bg := context.Background()
	readResp := func(t *testing.T, r *http.Response, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		return r114revwfTypesOfSSE(t, string(b))
	}
	return []r114revwfEntry{
		{"ai.ToUIMessageStream(Stream())", func(t *testing.T, r *ai.StreamTextResult) []string {
			return r114revwfTypesOfChunks(ai.ToUIMessageStream(bg, r.Stream()))
		}},
		{"ai.ToUIMessageStream(NewStream())", func(t *testing.T, r *ai.StreamTextResult) []string {
			return r114revwfTypesOfChunks(ai.ToUIMessageStream(bg, r.NewStream()))
		}},
		{"ai.ToUIMessageStream(FullStream())", func(t *testing.T, r *ai.StreamTextResult) []string {
			return r114revwfTypesOfChunks(ai.ToUIMessageStream(bg, r.FullStream())) //nolint:staticcheck // deprecated entry point
		}},
		{"result.ToUIMessageStream", func(t *testing.T, r *ai.StreamTextResult) []string {
			return r114revwfTypesOfChunks(r.ToUIMessageStream(bg)) //nolint:staticcheck // deprecated entry point
		}},
		{"ai.CreateUIMessageStream", func(t *testing.T, r *ai.StreamTextResult) []string {
			return r114revwfTypesOfChunks(ai.CreateUIMessageStream(bg, r))
		}},
		{"ai.CreateUIMessageStreamResponse", func(t *testing.T, r *ai.StreamTextResult) []string {
			resp, err := ai.CreateUIMessageStreamResponse(bg, r)
			return readResp(t, resp, err)
		}},
		{"ai.CreateUIMessageStreamResponseWithInit", func(t *testing.T, r *ai.StreamTextResult) []string {
			resp, err := ai.CreateUIMessageStreamResponseWithInit(bg, r, &ai.UIMessageStreamResponseInit{})
			return readResp(t, resp, err)
		}},
		{"result.ToUIMessageStreamResponse", func(t *testing.T, r *ai.StreamTextResult) []string {
			resp, err := r.ToUIMessageStreamResponse(bg, nil) //nolint:staticcheck // deprecated entry point
			return readResp(t, resp, err)
		}},
		{"ai.PipeUIMessageStreamToResponse", func(t *testing.T, r *ai.StreamTextResult) []string {
			var b strings.Builder
			if err := ai.PipeUIMessageStreamToResponse(bg, r, &b); err != nil {
				t.Fatal(err)
			}
			return r114revwfTypesOfSSE(t, b.String())
		}},
		{"ai.PipeUIMessageStreamToResponseWithInit", func(t *testing.T, r *ai.StreamTextResult) []string {
			var b strings.Builder
			if err := ai.PipeUIMessageStreamToResponseWithInit(bg, r, &b, &ai.UIMessageStreamResponseInit{}); err != nil {
				t.Fatal(err)
			}
			return r114revwfTypesOfSSE(t, b.String())
		}},
		{"result.PipeUIMessageStreamToResponse", func(t *testing.T, r *ai.StreamTextResult) []string {
			var b strings.Builder
			if err := r.PipeUIMessageStreamToResponse(bg, &b); err != nil { //nolint:staticcheck // deprecated entry point
				t.Fatal(err)
			}
			return r114revwfTypesOfSSE(t, b.String())
		}},
	}
}

// A WorkflowAgent run ends with `finish` through every public conversion; a
// plain ToolLoopAgent / StreamText run and a sub-agent started inside a
// workflow tool keep TS streamText's `abort` part through the same functions.
func TestR114revwfEveryUIEntryPointOfAWorkflowRunEndsWithFinish(t *testing.T) {
	for _, e := range r114revwfEntries() {
		t.Run(e.name, func(t *testing.T) {
			res := r114revwfAbortedWorkflowRun(t)
			got := e.run(t, res.StreamTextResult)
			if len(got) < 2 || got[len(got)-1] != "finish" || got[len(got)-2] != "finish-step" {
				t.Fatalf("UI types = %v, want a run ending finish-step, finish", got)
			}
			for _, ty := range got {
				if ty == "abort" {
					t.Fatalf("UI types = %v contain abort", got)
				}
			}
		})
	}
}

// r114revwfAbortedToolLoopRun aborts a ToolLoopAgent (plain StreamText) run
// mid-text.
func r114revwfAbortedToolLoopRun(t *testing.T) *ai.StreamTextResult {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, blockStep: 1,
		hook: func() { cancel(errors.New("r114revwf cause")) }}
	res, err := agent.NewToolLoopAgent(agent.AgentConfig{Model: m}).Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	for range res.Chunks() {
	}
	return res
}

func TestR114revwfEveryUIEntryPointOfAToolLoopAgentEndsWithAbort(t *testing.T) {
	for _, e := range r114revwfEntries() {
		t.Run(e.name, func(t *testing.T) {
			got := e.run(t, r114revwfAbortedToolLoopRun(t))
			if len(got) == 0 || got[len(got)-1] != "abort" {
				t.Fatalf("UI types = %v, want a run ending with abort", got)
			}
		})
	}
}

// A ToolLoopAgent started inside a workflow tool is a plain run: its UI stream
// ends with `abort`, while the workflow's own UI stream ends with `finish`.
func TestR114revwfSubAgentInsideAWorkflowKeepsAbort(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r114revwf cause")
	var subTypes []string
	sub := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "sub"}}}, blockStep: 1,
		hook: func() { cancel(cause) }}
	tool := types.Tool{Name: "delegate", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(c context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			res, err := agent.NewToolLoopAgent(agent.AgentConfig{Model: sub}).Stream(c, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go"}})
			if err != nil {
				return nil, err
			}
			subTypes = r114revwfTypesOfChunks(ai.ToUIMessageStream(context.Background(), res.Stream()))
			return "done", nil
		}}
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "delegate", Arguments: map[string]interface{}{}}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tool}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	outer := r114revwfTypesOfChunks(ai.ToUIMessageStream(context.Background(), res.Stream()))
	if len(subTypes) == 0 || subTypes[len(subTypes)-1] != "abort" {
		t.Fatalf("sub-agent UI types = %v, want a run ending with abort", subTypes)
	}
	if outer[len(outer)-1] != "finish" || strings.Contains(strings.Join(outer, " "), "abort") {
		t.Fatalf("workflow UI types = %v, want a run ending with finish", outer)
	}
}

// The caller who converts with the same context that drives the run and
// cancels it is a consumer that stopped reading, not a run that wrote its end
// (as for a plain StreamText run, and as a TS reader cancel): nothing more is
// written, no `abort` part, and the UI error channel carries the cancellation.
func TestR114revwfSameContextCancelIsAConsumerCancel(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r114revwf cause")
	m := &r114revwfModel{steps: [][]provider.StreamChunk{{{Type: provider.ChunkTypeText, Text: "par"}}}, blockStep: 1, hook: func() { cancel(cause) }}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	ch, errc := ai.ToUIMessageStream(ctx, res.Stream())
	var got []string
	for c := range ch {
		got = append(got, fmt.Sprint(c["type"]))
	}
	if uiErr := <-errc; uiErr == nil {
		t.Fatalf("UI error channel = nil after the cancellation (types %v)", got)
	}
	for _, ty := range got {
		if ty == "abort" {
			t.Fatalf("UI types = %v contain abort", got)
		}
	}
}

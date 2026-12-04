package ai

// Round 116 lifecycle sweep: a panicking caller callback must not end the
// process. Every func-typed field of the exported option structs and of
// types.Tool is found by reflection (so a new callback is picked up with no
// edit), installed as a panicking function in a child process (the test
// binary re-executed), and the entry point is run through scenarios until the
// callback is reached. The child must not exit abnormally; the entry point
// must return (an error, or for the synchronous entries a panic the caller
// can recover); the callbacks whose result decides the run must give an error.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116pStep struct {
	field int
	idx   int // slice index, -1 when not a slice step
}

type r116pLeaf struct {
	path  string
	steps []r116pStep
	kind  string // "func" | "funcslice"
}

func r116pWalk(v reflect.Value, path string, steps []r116pStep, out *[]r116pLeaf, depth int) {
	if depth > 6 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			if !v.CanSet() || v.Type().Elem().Kind() != reflect.Struct {
				return
			}
			v.Set(reflect.New(v.Type().Elem()))
		}
		r116pWalk(v.Elem(), path, steps, out, depth+1)
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() || f.Name == "Internal" {
				continue
			}
			fv := v.Field(i)
			ns := append(append([]r116pStep(nil), steps...), r116pStep{i, -1})
			np := path + "." + f.Name
			switch f.Type.Kind() {
			case reflect.Func:
				*out = append(*out, r116pLeaf{np, ns, "func"})
			case reflect.Slice:
				if f.Type.Elem().Kind() == reflect.Func {
					*out = append(*out, r116pLeaf{np, ns, "funcslice"})
				} else if f.Type.Elem().Kind() == reflect.Struct && fv.Len() > 0 {
					r116pWalk(fv.Index(0), np+"[0]", append(ns[:len(ns):len(ns)], r116pStep{-1, 0}), out, depth+1)
				}
			case reflect.Struct, reflect.Pointer:
				r116pWalk(fv, np, ns, out, depth+1)
			}
		}
	}
}

// r116pTool is the one tool every scenario offers; its funcs are nil but
// Execute, so a callback is invoked only when it is the panicking one.
func r116pTool() types.Tool {
	return types.Tool{
		Name:        "t",
		Description: "d",
		Parameters:  map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "number"}}},
		Execute: func(ctx context.Context, input map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		},
	}
}

func r116pTrue() *bool { b := true; return &b }

// r116pProto returns a fresh options value of the entry with the tool in
// place, for walking and for the child.
func r116pProto(entry string) reflect.Value {
	entry = strings.TrimSuffix(entry, "Parallel")
	var p interface{}
	switch entry {
	case "StreamText", "UIResultOptions":
		p = &StreamTextOptions{Tools: []types.Tool{r116pTool()}, Telemetry: &TelemetrySettings{IsEnabled: r116pTrue()}}
	case "GenerateText":
		p = &GenerateTextOptions{Tools: []types.Tool{r116pTool()}, Telemetry: &TelemetrySettings{IsEnabled: r116pTrue()}}
	case "StreamObject":
		p = &StreamObjectOptions{Telemetry: &TelemetrySettings{IsEnabled: r116pTrue()}}
	case "GenerateObject":
		p = &GenerateObjectOptions{Telemetry: &TelemetrySettings{IsEnabled: r116pTrue()}}
	case "CreateUIMessageStreamWithOptions":
		p = &UIMessageStreamOptions{}
	}
	return reflect.ValueOf(p)
}

func r116pEntries() []string {
	return []string{"StreamText", "GenerateText", "StreamTextParallel", "GenerateTextParallel", "StreamObject", "GenerateObject", "UIResultOptions", "CreateUIMessageStreamWithOptions"}
}

// r116pLeaves lists the callbacks of an entry. UIResultOptions walks
// UIMessageStreamResultOptions (the StreamText result's UI projection).
func r116pLeaves(entry string) []r116pLeaf {
	var out []r116pLeaf
	if base := strings.TrimSuffix(entry, "Parallel"); base != entry {
		// Two tool calls in one step run on worker goroutines: the tool
		// functions must be covered there too.
		for _, l := range r116pLeaves(base) {
			if strings.HasPrefix(l.path, base+"Options.Tools[0].") && (strings.HasSuffix(l.path, ".Execute") || strings.HasSuffix(l.path, ".ValidateInput") || strings.HasSuffix(l.path, ".ToModelOutput") || strings.HasSuffix(l.path, ".DescriptionFunc") || strings.HasSuffix(l.path, ".OnInputAvailable")) {
				l.path = entry + "Options" + strings.TrimPrefix(l.path, base+"Options")
				out = append(out, l)
			}
		}
		return out
	}
	if entry == "UIResultOptions" {
		o := &UIMessageStreamResultOptions{Tools: []types.Tool{r116pTool()}}
		r116pWalk(reflect.ValueOf(o), "UIMessageStreamResultOptions", nil, &out, 0)
		return out
	}
	r116pWalk(r116pProto(entry), entry+"Options", nil, &out, 0)
	return out
}

func r116pApply(root reflect.Value, l r116pLeaf, flag *atomic.Bool) error {
	v := root
	for _, s := range l.steps[:len(l.steps)-1] {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		if s.field >= 0 {
			v = v.Field(s.field)
		} else {
			v = v.Index(s.idx)
		}
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	last := l.steps[len(l.steps)-1]
	fv := v.Field(last.field)
	mk := func(t reflect.Type) reflect.Value {
		return reflect.MakeFunc(t, func([]reflect.Value) []reflect.Value {
			flag.Store(true)
			r117coreRaise()
			// the "block" and "reenter" kinds return: zero values of the results
			out := make([]reflect.Value, t.NumOut())
			for i := range out {
				out[i] = reflect.Zero(t.Out(i))
			}
			return out
		})
	}
	if l.kind == "funcslice" {
		s := reflect.MakeSlice(fv.Type(), 1, 1)
		s.Index(0).Set(mk(fv.Type().Elem()))
		fv.Set(s)
		return nil
	}
	fv.Set(mk(fv.Type()))
	return nil
}

// r116pMustError: callbacks whose result decides the run; a panic in one of
// them must end the call with an error, not be swallowed as if it returned.
var r116pMustError = map[string]bool{
	"Execute": true, "ValidateInput": true, "ToModelOutput": true, "DescriptionFunc": true, "OnInputAvailable": true,
	"StopWhen": true, "ExperimentalDownload": true,
	"RepairText": true, "ExperimentalRepairText": true, "PrepareStep": true,
}

// r116pNotReached are the callbacks no scenario reaches, with the reason; a
// listed callback that a scenario reaches fails the test (delete the entry).
var r116pNotReached = map[string]string{
	"StreamText/ExperimentalTelemetry.EnrichSpan":                         "called only by a telemetry integration that records spans; none is registered",
	"StreamText/Telemetry.EnrichSpan":                                     "called only by a telemetry integration that records spans; none is registered",
	"GenerateText/ExperimentalTelemetry.EnrichSpan":                       "called only by a telemetry integration that records spans; none is registered",
	"GenerateText/Telemetry.EnrichSpan":                                   "called only by a telemetry integration that records spans; none is registered",
	"StreamObject/ExperimentalTelemetry.EnrichSpan":                       "called only by a telemetry integration that records spans; none is registered",
	"StreamObject/Telemetry.EnrichSpan":                                   "called only by a telemetry integration that records spans; none is registered",
	"GenerateObject/ExperimentalTelemetry.EnrichSpan":                     "called only by a telemetry integration that records spans; none is registered",
	"GenerateObject/Telemetry.EnrichSpan":                                 "called only by a telemetry integration that records spans; none is registered",
	"StreamText/Tools[0].ExperimentalToolCaller.PrepareProviderOptions":   "used only by provider-type tool callers (Type provider), which need a provider that executes the tool",
	"GenerateText/Tools[0].ExperimentalToolCaller.PrepareProviderOptions": "used only by provider-type tool callers (Type provider), which need a provider that executes the tool",
	"GenerateText/Tools[0].OnInputDelta":                                  "tool input deltas exist only on streams",
}

// r116pUIResultToolsNote: the tools of UIMessageStreamResultOptions are read
// for their names and dynamic flag only; none of their functions is ever
// called by the UI projection (every one of these cells says not-reached).
func init() {
	for _, l := range r116pLeaves("UIResultOptions") {
		if strings.Contains(l.path, ".Tools[0].") {
			r116pNotReached["UIResultOptions/"+strings.TrimPrefix(l.path, "UIResultOptions")] = "the UI projection reads a tool's name and dynamic flag only and never calls its functions"
		}
	}
}

type r116pScenario struct {
	name string
	// stream: provider stream chunks for step n (1-based); gen: the generate result.
	chunks func(step int) []provider.StreamChunk
	gen    func(step int) *types.GenerateResult
	// cancelAt makes the model cancel the call's context while streaming.
	cancel bool
	// streamErr makes the provider stream fail mid-stream (error chunk).
	errChunk bool
	prompt   func() []types.Message
	text     string // object text
	// mutate changes the tool set (tool search, tool callers) before the
	// panicking callback is installed.
	mutate func(tools []types.Tool) ([]types.Tool, map[string][]string)
	// setupErr makes the provider call itself fail (DoStream / DoGenerate).
	setupErr bool
	// warnings adds provider warnings to the call.
	warnings bool
	// streamErr makes the provider stream fail (Next error) after a chunk.
	streamErr bool
	// uiExecFails makes the UI stream's Execute fail with its own panic.
	uiExecFails bool
}

func r116pToolCall(id, name string) *types.ToolCall {
	return &types.ToolCall{ID: id, ToolName: name, Arguments: map[string]interface{}{"a": 1}}
}

func r116pScenarios(entry string) []r116pScenario {
	isObject := entry == "StreamObject" || entry == "GenerateObject"
	if entry == "CreateUIMessageStreamWithOptions" {
		return []r116pScenario{{name: "ok"}, {name: "execute-fails", uiExecFails: true}}
	}
	if strings.HasSuffix(entry, "Parallel") {
		two := func(step int) []provider.StreamChunk {
			if step == 1 {
				return []provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c1", "t")},
					{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c2", "t")},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}
			}
			return []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
		}
		return []r116pScenario{{name: "parallel-tools", chunks: two, gen: func(step int) *types.GenerateResult {
			if step == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*r116pToolCall("c1", "t"), *r116pToolCall("c2", "t")}}
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}
		}}}
	}
	if isObject {
		return []r116pScenario{
			{name: "ok", text: `{"a":1}`},
			{name: "badjson", text: `{"a":`},
			{name: "provider-call-error", setupErr: true},
			{name: "stream-next-error", streamErr: true},
		}
	}
	tool := func(name string) r116pScenario {
		return r116pScenario{
			name: "tool-" + name,
			chunks: func(step int) []provider.StreamChunk {
				if step == 1 {
					return []provider.StreamChunk{
						{Type: provider.ChunkTypeToolInputStart, ToolCall: r116pToolCall("c1", name)},
						{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c1", name)},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
					}
				}
				return []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
			},
			gen: func(step int) *types.GenerateResult {
				if step == 1 {
					return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{*r116pToolCall("c1", name)}}
				}
				return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}
			},
		}
	}
	toolWith := func(name string, args map[string]interface{}, mutate func([]types.Tool) ([]types.Tool, map[string][]string)) r116pScenario {
		sc := tool("t")
		sc.name = name
		sc.mutate = mutate
		base1, base2 := sc.chunks, sc.gen
		withArgs := func(c *types.ToolCall) *types.ToolCall { c.Arguments = args; return c }
		sc.chunks = func(step int) []provider.StreamChunk {
			cs := base1(step)
			for i := range cs {
				if cs[i].ToolCall != nil {
					cs[i].ToolCall = withArgs(cs[i].ToolCall)
				}
			}
			return cs
		}
		sc.gen = func(step int) *types.GenerateResult {
			g := base2(step)
			for i := range g.ToolCalls {
				g.ToolCalls[i].Arguments = args
			}
			return g
		}
		return sc
	}
	benignExec := func(ctx context.Context, input map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}
	return []r116pScenario{
		tool("t"),
		{name: "tool-input-delta", chunks: func(step int) []provider.StreamChunk {
			if step == 1 {
				return []provider.StreamChunk{
					{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t"}},
					{Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t"}, Text: `{"a":`},
					{Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t"}, Text: `1}`},
					{Type: provider.ChunkTypeToolInputEnd, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t"}},
					{Type: provider.ChunkTypeToolCall, ToolCall: r116pToolCall("c1", "t")},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
				}
			}
			return []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
		}, gen: tool("t").gen},
		toolWith("toolsearch", map[string]interface{}{"query": "find"}, func(ts []types.Tool) ([]types.Tool, map[string][]string) {
			ts[0].IsToolSearch = true
			ts[0].ToolSearchMaxResults = 5
			ts[0].Parameters = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}}
			ts = append(ts, types.Tool{Name: "v", Description: "find me", DeferLoading: true, Parameters: map[string]interface{}{"type": "object"}, Execute: benignExec})
			return ts, nil
		}),
		toolWith("toolcaller", map[string]interface{}{"a": 1}, func(ts []types.Tool) ([]types.Tool, map[string][]string) {
			ts[0].ExperimentalToolCaller = &types.ToolCallerDefinition{
				Type:                   types.ToolCallerTypeLocal,
				Bind:                   func([]types.Tool) types.Tool { return r116pTool() },
				PrepareModelMessage:    func([]types.Tool) *string { return nil },
				PrepareProviderOptions: func(m map[string]interface{}) map[string]interface{} { return m },
			}
			ts = append(ts, types.Tool{Name: "u", Description: "callee", Parameters: map[string]interface{}{"type": "object"}, Execute: benignExec})
			return ts, map[string][]string{"u": {"t"}}
		}),
		{name: "warnings", warnings: true, chunks: func(int) []provider.StreamChunk {
			return []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "x"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
		}, gen: func(int) *types.GenerateResult {
			return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}
		}},
		{name: "provider-call-error", setupErr: true},
		{name: "stream-next-error", streamErr: true},
		tool("nope"), // unknown tool: the repair function
		{name: "error-chunk", errChunk: true},
		{name: "abort", cancel: true},
		{name: "download", chunks: func(int) []provider.StreamChunk {
			return []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "x"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
		}, gen: func(int) *types.GenerateResult {
			return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}
		},
			prompt: func() []types.Message {
				return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.ImageContent{URL: "https://example.invalid/a.png", MimeType: "image/png"}}}}
			}},
	}
}

func (sc r116pScenario) model(cancel context.CancelFunc) *testutil.MockLanguageModel {
	step := 0
	return &testutil.MockLanguageModel{
		ToolSupport: true, StructuredSupport: true,
		DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			step++
			if sc.setupErr {
				return nil, errors.New("provider call failed")
			}
			if sc.warnings {
				g := sc.gen(step)
				g.Warnings = []types.Warning{{Type: "other", Message: "w"}}
				return g, nil
			}
			if sc.text != "" {
				return &types.GenerateResult{Text: sc.text, FinishReason: types.FinishReasonStop}, nil
			}
			if sc.errChunk || sc.cancel {
				if sc.cancel {
					cancel()
				}
				return nil, errors.New("provider failed")
			}
			return sc.gen(step), nil
		},
		DoStreamFunc: func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			switch {
			case sc.setupErr:
				return nil, errors.New("provider call failed")
			case sc.streamErr:
				return testutil.NewMockTextStreamWithError(errors.New("stream failed")), nil
			case sc.warnings:
				return testutil.NewMockTextStream(append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{{Type: "other", Message: "w"}}}}, sc.chunks(step)...)), nil
			case sc.text != "":
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: sc.text}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
			case sc.errChunk:
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeError, Err: errors.New("provider error chunk")}}), nil
			case sc.cancel:
				cancel()
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"}}), nil
			}
			return testutil.NewMockTextStream(sc.chunks(step)), nil
		},
	}
}

func r116pWithin(f func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
		return true
	case <-time.After(15 * time.Second):
		return false
	}
}

// r116pRunEntry runs the entry once with the callback installed; it returns
// the outcome ("error", "swallowed", "recovered") or "hang".
func r116pRunEntry(entry string, leaf r116pLeaf, sc r116pScenario, flag *atomic.Bool) string {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r117c2CallCtx.Store(&ctx)
	if os.Getenv("R117_PANIC_KIND") == "block" {
		// a callback that blocks is released by the caller's own cancel
		go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	}
	model := sc.model(cancel)
	var msgs []types.Message
	if sc.prompt != nil {
		msgs = sc.prompt()
	}
	out := "swallowed"
	completed := false
	set := func(o reflect.Value) { _ = r116pApply(o, leaf, flag) }
	sch := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"})
	var err error
	finished := r116pWithin(func() {
		defer func() {
			if rec := recover(); rec != nil {
				out = "recovered"
			}
		}()
		func() {
			switch strings.TrimSuffix(entry, "Parallel") {
			case "StreamText", "UIResultOptions":
				p := r116pProto("StreamText")
				o := p.Interface().(*StreamTextOptions)
				o.Model, o.Prompt = model, "p"
				if msgs != nil {
					o.Prompt, o.Messages = "", msgs
				}
				two := 2
				o.StreamRetries = &two
				if sc.mutate != nil {
					o.Tools, o.ExperimentalToolCallers = sc.mutate(o.Tools)
				}
				if strings.TrimSuffix(entry, "Parallel") == "StreamText" {
					set(p)
				}
				res, e := StreamText(ctx, *o)
				if e != nil {
					err = e
					return
				}
				if entry == "UIResultOptions" {
					uo := &UIMessageStreamResultOptions{Tools: []types.Tool{r116pTool()}}
					set(reflect.ValueOf(uo))
					ch, errCh := res.ToUIMessageStream(ctx, *uo)
					for range ch {
					}
					err = <-errCh
					return
				}
				_, err = res.ReadAll()
				if err == nil {
					err = res.Err()
				}
			case "GenerateText":
				p := r116pProto("GenerateText")
				o := p.Interface().(*GenerateTextOptions)
				o.Model, o.Prompt = model, "p"
				if msgs != nil {
					o.Prompt, o.Messages = "", msgs
				}
				if sc.mutate != nil {
					o.Tools, o.ExperimentalToolCallers = sc.mutate(o.Tools)
				}
				set(p)
				_, err = GenerateText(ctx, *o)
			case "StreamObject":
				p := r116pProto("StreamObject")
				o := p.Interface().(*StreamObjectOptions)
				o.Model, o.Prompt, o.Schema = model, "p", sch
				set(p)
				_, err = StreamObject(ctx, *o)
			case "GenerateObject":
				p := r116pProto("GenerateObject")
				o := p.Interface().(*GenerateObjectOptions)
				o.Model, o.Prompt, o.Schema = model, "p", sch
				set(p)
				_, err = GenerateObject(ctx, *o)
			case "CreateUIMessageStreamWithOptions":
				p := r116pProto(entry)
				o := p.Interface().(*UIMessageStreamOptions)
				o.Execute = func(w UIMessageStreamWriter) {
					w.Write(UIMessageChunk{"type": "start"})
					w.Write(UIMessageChunk{"type": "start-step"})
					w.Write(UIMessageChunk{"type": "finish-step"})
					w.Write(UIMessageChunk{"type": "error", "errorText": "x"})
					w.Write(UIMessageChunk{"type": "finish"})
				}
				if sc.uiExecFails {
					prev := o.Execute
					o.Execute = func(w UIMessageStreamWriter) { prev(w); panic("execute failed") }
				}
				set(p)
				ch, errCh := CreateUIMessageStreamWithOptions(ctx, *o)
				for range ch {
				}
				err = <-errCh
			}
		}()
		completed = true
	})
	if !finished {
		return "hang"
	}
	if out == "recovered" {
		return out
	}
	if !completed {
		// the goroutine running the entry was ended by runtime.Goexit in a
		// callback that runs on the caller's own goroutine
		return "exited"
	}
	if err != nil {
		return "error"
	}
	return "swallowed"
}

func TestR116SweepLifecycle2aPanicChild(t *testing.T) {
	c := os.Getenv("R116_PANIC_CASE")
	if c == "" {
		t.Skip("child of TestR116SweepLifecycle2aCallbackPanic")
	}
	parts := strings.SplitN(c, "|", 2)
	entry, path := parts[0], parts[1]
	var leaf *r116pLeaf
	for _, l := range r116pLeaves(entry) {
		if l.path == path {
			l := l
			leaf = &l
		}
	}
	if leaf == nil {
		fmt.Println("R116-RESULT unknown-callback")
		return
	}
	for _, sc := range r116pScenarios(entry) {
		var flag atomic.Bool
		out := r116pRunEntry(entry, *leaf, sc, &flag)
		if flag.Load() {
			fmt.Printf("R116-RESULT reached scenario=%s outcome=%s\n", sc.name, out)
			return
		}
	}
	fmt.Println("R116-RESULT not-reached")
}

func TestR116SweepLifecycle2aCallbackPanic(t *testing.T) {
	if os.Getenv("R116_PANIC_CASE") != "" {
		t.Skip("child")
	}
	for _, entry := range r116pEntries() {
		leaves := r116pLeaves(entry)
		sort.Slice(leaves, func(i, j int) bool { return leaves[i].path < leaves[j].path })
		for _, l := range leaves {
			l := l
			t.Run(entry+"/"+strings.TrimPrefix(l.path, entry+"Options."), func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestR116SweepLifecycle2aPanicChild$", "-test.v")
				cmd.Env = append(os.Environ(), "R116_PANIC_CASE="+entry+"|"+l.path)
				outb, err := cmd.CombinedOutput()
				out := string(outb)
				i := strings.Index(out, "R116-RESULT ")
				if err != nil || i < 0 {
					tail := out
					if len(tail) > 1200 {
						tail = tail[:1200]
					}
					t.Fatalf("the process ended (%v):\n%s", err, tail)
				}
				line := strings.SplitN(out[i:], "\n", 2)[0]
				name := l.path[strings.LastIndex(l.path, ".")+1:]
				key := entry + "/" + strings.TrimPrefix(l.path, entry+"Options.")
				reason, listed := r116pNotReached[key]
				switch {
				case strings.Contains(line, "not-reached"):
					if !listed {
						t.Fatalf("no scenario reaches this callback (add a scenario or list it in r116pNotReached with the reason): %s", line)
					}
					t.Skipf("not reached: %s", reason)
				case listed:
					t.Fatalf("listed as not reachable (%s) but reached: %s; delete the entry", reason, line)
				case strings.Contains(line, "outcome=hang"):
					t.Fatalf("a panic in the callback hangs the call: %s", line)
				case r116pMustError[name] && entry != "CreateUIMessageStreamWithOptions" && !strings.Contains(line, "outcome=error") && !strings.Contains(line, "outcome=recovered"):
					t.Fatalf("a panic in this callback must fail the call with an error: %s", line)
				}
				t.Log(line)
			})
		}
	}
	_ = io.EOF
}

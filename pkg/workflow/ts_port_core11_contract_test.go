package workflow

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/workflow-agent-contract.test.ts. The TS file
// runs ToolLoopAgent.generate and WorkflowAgent on one scripted model; Go uses
// ai.GenerateText for the core side and a fresh copy of the script per run.

func tsp11ContractUsage() types.Usage {
	return types.Usage{InputTokens: tsp11I64(3), OutputTokens: tsp11I64(2), TotalTokens: tsp11I64(5),
		InputDetails:  &types.InputTokenDetails{NoCacheTokens: tsp11I64(2), CacheReadTokens: tsp11I64(1)},
		OutputDetails: &types.OutputTokenDetails{TextTokens: tsp11I64(2)}}
}

func tsp11ContractText(text string) types.GenerateResult {
	return types.GenerateResult{Content: []types.ContentPart{types.TextContent{Text: text}}, FinishReason: types.FinishReasonStop, Usage: tsp11ContractUsage()}
}

func tsp11ContractTool(id string) types.GenerateResult {
	call := types.ToolCallContent{ToolCallID: id, ToolName: "weather", Input: `{"city":"London"}`}
	return types.GenerateResult{Content: []types.ContentPart{types.TextContent{Text: "Checking the weather."}, call}, FinishReason: types.FinishReasonToolCalls, Usage: tsp11ContractUsage(),
		ToolCalls: []types.ToolCall{{ID: id, ToolName: "weather", RawArguments: `{"city":"London"}`}}}
}

func tsp11WeatherTool(exec types.ToolExecutor) types.Tool {
	if exec == nil {
		exec = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"temperature": 18}, nil
		}
	}
	return types.Tool{Name: "weather", Description: "weather", Parameters: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}})), Execute: exec}
}

// tsp11UsageModel is wfScriptModel with the scripted usage on the stream finish part.
type tsp11UsageModel struct{ wfScriptModel }

func (m *tsp11UsageModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	i := m.calls
	st, err := m.wfScriptModel.DoStream(ctx, o)
	if err != nil || i >= len(m.responses) {
		return st, err
	}
	usage := m.responses[i].Usage
	return tsp11WithUsage{TextStream: st, usage: usage}, nil
}

type tsp11WithUsage struct {
	provider.TextStream
	usage types.Usage
}

func (s tsp11WithUsage) Next() (*provider.StreamChunk, error) {
	c, err := s.TextStream.Next()
	if c != nil && c.Type == provider.ChunkTypeFinish {
		u := s.usage
		c.Usage = &u
	}
	return c, err
}

func tsp11ContractModel(responses ...types.GenerateResult) *tsp11UsageModel {
	return &tsp11UsageModel{wfScriptModel{responses: responses}}
}

func tsp11ContractStream(t *testing.T, a WorkflowAgent, opts WorkflowStreamOptions) *WorkflowStreamResult {
	t.Helper()
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Prompt = "What is the weather in London?"
	}
	ag, err := NewWorkflowAgent(a)
	if err != nil {
		t.Fatal(err)
	}
	return tsp9bStreamRun(t, context.Background(), ag, opts)
}

func tsp11ContractGenerate(t *testing.T, a WorkflowAgent, opts WorkflowGenerateOptions) *WorkflowResult {
	t.Helper()
	opts.Prompt = "What is the weather in London?"
	ag, err := NewWorkflowAgent(a)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ag.GenerateWithOptions(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func tsp11ContractCore(t *testing.T, m provider.LanguageModel, tools []types.Tool, opts ai.GenerateTextOptions) *ai.GenerateTextResult {
	t.Helper()
	opts.Model, opts.Tools, opts.Prompt = m, tools, "What is the weather in London?"
	// ToolLoopAgent stops after 20 steps; generateText alone after one.
	opts.StopWhen = []ai.StopCondition{ai.StepCountIs(20)}
	r, err := ai.GenerateText(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func tsp11StepTexts(steps []types.StepResult) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Text)
	}
	return out
}

func TestTSPortCore11_WorkflowAgentContract(t *testing.T) {
	script := func() []types.GenerateResult {
		return []types.GenerateResult{tsp11ContractTool("weather-call"), tsp11ContractText("It is 18°C.")}
	}

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > uses equivalent model responses while distinguishing final-step and all-step tools
	t.Run("uses equivalent model responses while distinguishing final-step and all-step tools", func(t *testing.T) {
		gm, sm := tsp11ContractModel(script()...), tsp11ContractModel(script()...)
		generated := tsp11ContractCore(t, gm, []types.Tool{tsp11WeatherTool(nil)}, ai.GenerateTextOptions{})
		streamed := tsp11ContractStream(t, WorkflowAgent{Model: sm, Tools: []types.Tool{tsp11WeatherTool(nil)}}, WorkflowStreamOptions{})
		if len(gm.opts) != 2 || len(sm.opts) != 2 {
			t.Fatalf("model calls: generate %d, stream %d", len(gm.opts), len(sm.opts))
		}
		if !reflect.DeepEqual(tsp11StepTexts(streamed.Steps()), []string{"Checking the weather.", "It is 18°C."}) ||
			!reflect.DeepEqual(tsp11StepTexts(streamed.Steps()), tsp11StepTexts(generated.Steps)) || streamed.Steps()[1].Text != generated.Text ||
			streamed.FinishReason() != generated.FinishReason {
			t.Fatalf("steps %v, core %v", tsp11StepTexts(streamed.Steps()), tsp11StepTexts(generated.Steps))
		}
		if !reflect.DeepEqual(streamed.Steps()[0].ToolCalls, generated.ToolCalls) || len(generated.ToolCalls) != 1 || len(generated.ToolResults) != 1 {
			t.Fatalf("tool calls %+v / %+v", streamed.Steps()[0].ToolCalls, generated.ToolCalls)
		}
		for _, results := range [][]types.ToolResult{streamed.Steps()[0].ToolResults, generated.ToolResults} {
			if len(results) != 1 || results[0].ToolCallID != "weather-call" || results[0].ToolName != "weather" ||
				!reflect.DeepEqual(results[0].Input, map[string]interface{}{"city": "London"}) || !reflect.DeepEqual(results[0].Result, map[string]interface{}{"temperature": 18}) {
				t.Fatalf("tool results = %+v", results)
			}
		}
		// ruling 1: the workflow result holds the final step's calls only
		if len(streamed.ToolCalls()) != 0 || len(streamed.ToolResults()) != 0 {
			t.Fatalf("workflow tool calls %+v, results %+v; want none (final step)", streamed.ToolCalls(), streamed.ToolResults())
		}
		if !reflect.DeepEqual(streamed.TotalUsage(), generated.TotalUsage) {
			t.Fatalf("usage %+v / %+v", streamed.TotalUsage(), generated.TotalUsage)
		}
		msgs := streamed.Messages()
		if len(msgs) == 0 || msgs[0].Role != types.RoleUser || !reflect.DeepEqual(tsp11Roles(generated.ResponseMessages), []types.MessageRole{types.RoleAssistant, types.RoleTool, types.RoleAssistant}) ||
			!reflect.DeepEqual(msgs[1:], generated.ResponseMessages) {
			t.Fatalf("messages %+v, core response messages %+v", msgs, generated.ResponseMessages)
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > keeps unknown stream usage counts undefined like core
	t.Run("keeps unknown stream usage counts undefined like core", func(t *testing.T) {
		r := tsp11ContractText("Done.")
		r.Usage = types.Usage{}
		core := tsp11ContractCore(t, tsp11ContractModel(r), nil, ai.GenerateTextOptions{})
		streamed := tsp11ContractStream(t, WorkflowAgent{Model: tsp11ContractModel(r)}, WorkflowStreamOptions{})
		u := streamed.TotalUsage()
		if !reflect.DeepEqual(u, core.TotalUsage) || u.InputTokens != nil || u.OutputTokens != nil || u.TotalTokens != nil {
			t.Fatalf("usage %+v, core %+v", u, core.TotalUsage)
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > returns unresolved client tool calls in both contracts
	t.Run("returns unresolved client tool calls in both contracts", func(t *testing.T) {
		tools := []types.Tool{{Name: "weather", Parameters: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}))}}
		generated := tsp11ContractCore(t, tsp11ContractModel(tsp11ContractTool("weather-call")), tools, ai.GenerateTextOptions{})
		streamed := tsp11ContractStream(t, WorkflowAgent{Model: tsp11ContractModel(tsp11ContractTool("weather-call")), Tools: tools}, WorkflowStreamOptions{})
		if len(streamed.Steps()) != 1 || len(generated.Steps) != 1 {
			t.Fatalf("steps %d / %d", len(streamed.Steps()), len(generated.Steps))
		}
		calls := streamed.ToolCalls()
		if len(calls) != 1 || calls[0].ID != "weather-call" || calls[0].ToolName != "weather" || !reflect.DeepEqual(calls[0].Arguments, map[string]interface{}{"city": "London"}) {
			t.Fatalf("stream tool calls = %+v", calls)
		}
		if len(generated.ToolCalls) != 1 || generated.ToolCalls[0].ID != calls[0].ID || len(streamed.ToolResults()) != 0 || len(generated.ToolResults) != 0 {
			t.Fatalf("core tool calls %+v, results %+v / %+v", generated.ToolCalls, streamed.ToolResults(), generated.ToolResults)
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > passes the same conversation scope to tool execution as core
	t.Run("passes the same conversation scope to tool execution as core", func(t *testing.T) {
		responses := func() []types.GenerateResult {
			return []types.GenerateResult{tsp11ContractTool("weather-call"), tsp11ContractTool("weather-call-2"), tsp11ContractText("It is 18°C.")}
		}
		var mu sync.Mutex
		seen, byCallback := map[string][][]types.MessageRole{}, map[string][][]types.MessageRole{}
		tool := func(label string) types.Tool {
			return tsp11WeatherTool(func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				mu.Lock()
				defer mu.Unlock()
				seen[label] = append(seen[label], tsp11Roles(o.Messages))
				return map[string]interface{}{"temperature": 18}, nil
			})
		}
		start := func(label string, e ai.OnToolCallStartEvent) {
			mu.Lock()
			defer mu.Unlock()
			byCallback[label] = append(byCallback[label], tsp11Roles(e.Messages))
		}
		const system = "You are a weather assistant."
		if _, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: tsp11ContractModel(responses()...), Tools: []types.Tool{tool("core")}, Prompt: "What is the weather in London?", System: system, StopWhen: []ai.StopCondition{ai.StepCountIs(20)},
			OnToolCallStart: func(_ context.Context, e ai.OnToolCallStartEvent) { start("core", e) }}); err != nil {
			t.Fatal(err)
		}
		tsp11ContractGenerate(t, WorkflowAgent{Model: tsp11ContractModel(responses()...), Instructions: system, Tools: []types.Tool{tool("generate")},
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { start("generate", e) }}, WorkflowGenerateOptions{})
		tsp11ContractStream(t, WorkflowAgent{Model: tsp11ContractModel(responses()...), Instructions: system, Tools: []types.Tool{tool("stream")},
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { start("stream", e) }}, WorkflowStreamOptions{})
		want := [][]types.MessageRole{{types.RoleUser}, {types.RoleUser, types.RoleAssistant, types.RoleTool}}
		for _, label := range []string{"core", "generate", "stream"} {
			if !reflect.DeepEqual(seen[label], want) || !reflect.DeepEqual(byCallback[label], want) {
				t.Errorf("%s: execute saw %v, callback saw %v, want %v", label, seen[label], byCallback[label], want)
			}
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > distinguishes the core 20-step default from the unbounded Workflow stream default
	t.Run("distinguishes the core 20-step default from the unbounded Workflow stream default", func(t *testing.T) {
		responses := func() []types.GenerateResult {
			var r []types.GenerateResult
			for i := 0; i < 21; i++ {
				r = append(r, tsp11ContractTool("weather-"+string(rune('a'+i))))
			}
			return append(r, tsp11ContractText("Done."))
		}
		generated := tsp11ContractCore(t, tsp11ContractModel(responses()...), []types.Tool{tsp11WeatherTool(nil)}, ai.GenerateTextOptions{})
		streamed := tsp11ContractStream(t, WorkflowAgent{Model: tsp11ContractModel(responses()...), Tools: []types.Tool{tsp11WeatherTool(nil)}}, WorkflowStreamOptions{})
		if len(generated.Steps) != 20 || generated.FinishReason != types.FinishReasonToolCalls || len(streamed.Steps()) != 22 || streamed.Steps()[21].Text != "Done." {
			t.Fatalf("core steps %d (%v), workflow steps %d", len(generated.Steps), generated.FinishReason, len(streamed.Steps()))
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > applies prepareStep setting overrides to one step only, like core
	t.Run("applies prepareStep setting overrides to one step only, like core", func(t *testing.T) {
		type call struct {
			temperature float64
			choice      types.ToolChoiceType
			tools       []string
			options     map[string]interface{}
		}
		summarize := func(opts []*provider.GenerateOptions) []call {
			var out []call
			for _, o := range opts {
				c := call{choice: o.ToolChoice.Type}
				if len(o.ProviderOptions) > 0 {
					c.options = o.ProviderOptions
				}
				if o.Temperature != nil {
					c.temperature = *o.Temperature
				}
				for _, tl := range o.Tools {
					c.tools = append(c.tools, tl.Name)
				}
				out = append(out, c)
			}
			return out
		}
		tools := func() []types.Tool {
			other := tsp10TestTool("other", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "unused", nil
			})
			return []types.Tool{tsp11WeatherTool(nil), other}
		}
		temp := 0.1
		first := map[string]interface{}{"mock": map[string]interface{}{"firstStep": true}}
		want := []call{
			{temperature: 0.9, choice: types.ToolChoiceRequired, tools: []string{"weather"}, options: first},
			{temperature: 0.1, choice: types.ToolChoiceAuto, tools: []string{"weather", "other"}},
		}
		coreModel := tsp11ContractModel(script()...)
		hot := 0.9
		tsp11ContractCore(t, coreModel, tools(), ai.GenerateTextOptions{Temperature: &temp, PrepareStep: func(_ context.Context, o ai.PrepareStepOptions) ai.PrepareStepOptions {
			if o.StepNumber == 0 {
				o.Temperature, o.ToolChoice, o.ActiveTools, o.ProviderOptions = &hot, types.ToolChoice{Type: types.ToolChoiceRequired}, []string{"weather"}, first
			}
			return o
		}})
		prepare := func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			if o.StepNumber == 0 {
				o.Temperature, o.ToolChoice, o.ActiveTools, o.ProviderOptions = &hot, types.ToolChoice{Type: types.ToolChoiceRequired}, []string{"weather"}, first
			}
			return o, nil
		}
		genModel, streamModel := tsp11ContractModel(script()...), tsp11ContractModel(script()...)
		tsp11ContractGenerate(t, WorkflowAgent{Model: genModel, Tools: tools(), Temperature: &temp, PrepareStep: prepare}, WorkflowGenerateOptions{})
		tsp11ContractStream(t, WorkflowAgent{Model: streamModel, Tools: tools(), Temperature: &temp, PrepareStep: prepare}, WorkflowStreamOptions{})
		for name, m := range map[string]*tsp11UsageModel{"core": coreModel, "generate": genModel, "stream": streamModel} {
			if got := summarize(m.opts); !reflect.DeepEqual(got, want) {
				t.Errorf("%s calls = %+v, want %+v", name, got, want)
			}
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > uses a prepareStep model override for one step only, like core
	t.Run("uses a prepareStep model override for one step only, like core", func(t *testing.T) {
		runners := map[string]func(m, first *tsp11UsageModel){
			"core": func(m, first *tsp11UsageModel) {
				tsp11ContractCore(t, m, []types.Tool{tsp11WeatherTool(nil)}, ai.GenerateTextOptions{PrepareStep: func(_ context.Context, o ai.PrepareStepOptions) ai.PrepareStepOptions {
					if o.StepNumber == 0 {
						o.Model = first
					}
					return o
				}})
			},
			"generate": func(m, first *tsp11UsageModel) {
				tsp11ContractGenerate(t, WorkflowAgent{Model: m, Tools: []types.Tool{tsp11WeatherTool(nil)}, PrepareStep: tsp11FirstStepModel(first)}, WorkflowGenerateOptions{})
			},
			"stream": func(m, first *tsp11UsageModel) {
				tsp11ContractStream(t, WorkflowAgent{Model: m, Tools: []types.Tool{tsp11WeatherTool(nil)}, PrepareStep: tsp11FirstStepModel(first)}, WorkflowStreamOptions{})
			},
		}
		for name, run := range runners {
			t.Run(name, func(t *testing.T) {
				m, first := tsp11ContractModel(tsp11ContractText("It is 18°C.")), tsp11ContractModel(tsp11ContractTool("weather-call"))
				run(m, first)
				if len(first.opts) != 1 || len(m.opts) != 1 {
					t.Fatalf("first-step model calls %d, model calls %d; want 1 and 1", len(first.opts), len(m.opts))
				}
			})
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > applies stream settings after prepareCall and constructor defaults
	t.Run("applies stream settings after prepareCall and constructor defaults", func(t *testing.T) {
		m := tsp11ContractModel(tsp11ContractText("Done."))
		t1, t2, t3, p9 := 0.1, 0.2, 0.3, 0.9
		ten, twenty := 10, 20
		var prepared []*float64
		tsp11ContractStream(t, WorkflowAgent{Model: m, Temperature: &t1, MaxTokens: &ten, TopP: &p9,
			PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				prepared = append(prepared, o.Temperature)
				o.Temperature, o.MaxTokens = &t2, &twenty
				return o, nil
			}}, WorkflowStreamOptions{Temperature: &t3})
		o := m.opts[0]
		if len(prepared) != 1 || prepared[0] == nil || *prepared[0] != 0.1 {
			t.Fatalf("prepareCall saw temperatures %v", prepared)
		}
		if o.Temperature == nil || *o.Temperature != 0.3 || o.MaxTokens == nil || *o.MaxTokens != 20 || o.TopP == nil || *o.TopP != 0.9 {
			t.Fatalf("model call temperature %v, maxTokens %v, topP %v", o.Temperature, o.MaxTokens, o.TopP)
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > composes constructor and call callbacks around model and tool execution
	t.Run("composes constructor and call callbacks around model and tool execution", func(t *testing.T) {
		var events []string
		add := func(s string) { events = append(events, s) }
		a := WorkflowAgent{Model: tsp11ContractModel(tsp11ContractTool("weather-call"), tsp11ContractText("Done.")),
			Tools: []types.Tool{tsp11WeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				add("execute")
				return map[string]interface{}{"temperature": 18}, nil
			})},
			OnStart:              func(context.Context, ai.OnStartEvent) { add("constructor:start") },
			OnStepStart:          func(context.Context, ai.OnStepStartEvent) { add("constructor:step-start") },
			OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) { add("constructor:tool-start") },
			OnToolExecutionEnd:   func(context.Context, ai.OnToolCallFinishEvent) { add("constructor:tool-end") },
			OnStepEnd:            func(context.Context, ai.OnStepFinishEvent) { add("constructor:step-end") },
			OnEnd:                func(context.Context, ai.OnFinishEvent) { add("constructor:end") }}
		tsp11ContractStream(t, a, WorkflowStreamOptions{
			OnStart:              func(context.Context, ai.OnStartEvent) { add("call:start") },
			OnStepStart:          func(context.Context, ai.OnStepStartEvent) { add("call:step-start") },
			OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) { add("call:tool-start") },
			OnToolExecutionEnd:   func(context.Context, ai.OnToolCallFinishEvent) { add("call:tool-end") },
			OnStepEnd:            func(context.Context, ai.OnStepFinishEvent) { add("call:step-end") },
			OnEnd:                func(context.Context, ai.OnFinishEvent) { add("call:end") }})
		want := []string{"constructor:start", "call:start", "constructor:step-start", "call:step-start", "constructor:tool-start", "call:tool-start", "execute",
			"constructor:tool-end", "call:tool-end", "constructor:step-end", "call:step-end", "constructor:step-start", "call:step-start",
			"constructor:step-end", "call:step-end", "constructor:end", "call:end"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("events = %v\nwant     %v", events, want)
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent error and abort callbacks > keeps the model error when onError throws, like ToolLoopAgent
	t.Run("keeps the model error when onError throws, like ToolLoopAgent", func(t *testing.T) {
		boom := errors.New("model exploded")
		onError := func(context.Context, error) { panic("onError exploded") }
		ag, err := NewWorkflowAgent(WorkflowAgent{Model: &tsp11ErrModel{err: boom}, OnError: onError, MaxRetries: new(int)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ag.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "p", OnError: onError}); !errors.Is(err, boom) {
			t.Fatalf("generate error = %v", err)
		}
		r, err := ag.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "p", OnError: onError, Writable: &tsp9bWritable{}})
		if err == nil {
			err = r.ConsumeStream()
		}
		if !errors.Is(err, boom) {
			t.Fatalf("stream error = %v", err)
		}
	})
}

func tsp11FirstStepModel(first provider.LanguageModel) PrepareStepHook {
	return func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		if o.StepNumber == 0 {
			o.Model = first
		}
		return o, nil
	}
}

// tsp11RawModel streams one text step and a raw chunk when raw chunks are asked for.
type tsp11RawModel struct {
	wfMockModel
	mu      sync.Mutex
	include []bool
}

func (m *tsp11RawModel) DoStream(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.include = append(m.include, o.IncludeRawChunks)
	m.mu.Unlock()
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}
	if o.IncludeRawChunks {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: map[string]interface{}{"provider": "fixture", "delta": "Done."}})
	}
	chunks = append(chunks, tsp11Done()...)
	return testutil.NewMockTextStream(chunks), nil
}

// closeWritable counts closes of the writable.
type tsp11CloseWritable struct {
	tsp9bWritable
	closed int
}

func (w *tsp11CloseWritable) Close() error {
	w.mu.Lock()
	w.closed++
	w.mu.Unlock()
	return nil
}

func TestTSPortCore11_WorkflowAgentStreamCompletion(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream completion contract > forwards raw chunks when requested: %s
	t.Run("forwards raw chunks when requested", func(t *testing.T) {
		for _, include := range []bool{false, true} {
			m := &tsp11RawModel{}
			w := &tsp9bWritable{}
			tsp11ContractStream(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{Include: &ai.IncludeOptions{RawChunks: &include}, Writable: w})
			if len(m.include) != 1 || m.include[0] != include {
				t.Fatalf("includeRawChunks = %v, want %v", m.include, include)
			}
			var raws int
			var types_ []provider.ChunkType
			for _, p := range w.parts {
				switch p.Type {
				case provider.ChunkTypeRaw:
					raws++
					if p.AttemptID == "" {
						t.Errorf("raw part has no attempt id")
					}
				case provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd, provider.ChunkTypeFinish:
					types_ = append(types_, p.Type)
				}
			}
			if (include && raws != 1) || (!include && raws != 0) || !reflect.DeepEqual(types_, []provider.ChunkType{provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd, provider.ChunkTypeFinish}) {
				t.Fatalf("include=%v: raw parts %d, part types %v", include, raws, types_)
			}
		}
	})

	// TS: packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream completion contract > paused=${paused}, sendFinish=${sendFinish}, preventClose=${preventClose}
	t.Run("pause, sendFinish and preventClose", func(t *testing.T) {
		for _, paused := range []bool{false, true} {
			for _, sendFinish := range []bool{false, true} {
				for _, preventClose := range []bool{false, true} {
					w := &tsp11CloseWritable{}
					response := tsp11ContractText("Done.")
					if paused {
						response = tsp11ContractTool("weather-call")
					}
					tsp11ContractStream(t, WorkflowAgent{Model: tsp11ContractModel(response), Tools: []types.Tool{{Name: "weather", Parameters: schema.NewSimpleJSONSchema(tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}))}}},
						WorkflowStreamOptions{Writable: w, SendFinish: &sendFinish, PreventClose: preventClose})
					finishes := 0
					for _, p := range w.parts {
						if p.Type == provider.ChunkTypeFinish {
							finishes++
						}
					}
					wantFinishes := 0
					if sendFinish {
						wantFinishes = 1
					}
					// the model's own finish part is not forwarded for a text step in TS
					// (it is filtered), so only the completion marker counts
					if finishes != wantFinishes+tsp11ModelFinishes(paused) {
						t.Errorf("paused=%v sendFinish=%v preventClose=%v: finish parts %d", paused, sendFinish, preventClose, finishes)
					}
					if sendFinish && w.parts[len(w.parts)-1].Type != provider.ChunkTypeFinish {
						t.Errorf("paused=%v sendFinish=%v preventClose=%v: last part %s", paused, sendFinish, preventClose, w.parts[len(w.parts)-1].Type)
					}
					if (w.closed == 1) == preventClose || w.closed > 1 {
						t.Errorf("paused=%v sendFinish=%v preventClose=%v: closed %d times", paused, sendFinish, preventClose, w.closed)
					}
				}
			}
		}
	})
}

func tsp11ModelFinishes(bool) int { return 0 }

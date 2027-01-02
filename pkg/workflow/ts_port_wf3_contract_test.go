package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-contract.test.ts. The TS
// file compares WorkflowAgent with ToolLoopAgent on one scripted response
// list; here the WorkflowAgent stream and generate sides are compared with
// each other and with the constants the TS case states for core.

const wf3Prompt = "What is the weather in London?"

func wf3Usage() *types.Usage {
	in, noCache, cacheRead, out, txt := int64(3), int64(2), int64(1), int64(2), int64(2)
	return &types.Usage{InputTokens: &in, InputDetails: &types.InputTokenDetails{NoCacheTokens: &noCache, CacheReadTokens: &cacheRead}, OutputTokens: &out, OutputDetails: &types.OutputTokenDetails{TextTokens: &txt}}
}

func wf3WeatherCall(id string) provider.StreamChunk {
	return wf2Call(id, "weather", map[string]interface{}{"city": "London"})
}

// wf3ToolStream is toolResponse(): text then the weather call.
func wf3ToolStream(id string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "text-0"}, {Type: provider.ChunkTypeText, ID: "text-0", Text: "Checking the weather."}, {Type: provider.ChunkTypeTextEnd, ID: "text-0"},
		wf3WeatherCall(id),
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: wf3Usage()},
	}
}

func wf3TextStream(text string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "text-0"}, {Type: provider.ChunkTypeText, ID: "text-0", Text: text}, {Type: provider.ChunkTypeTextEnd, ID: "text-0"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: wf3Usage()},
	}
}

func wf3WeatherTool(exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: "weather", Description: "w", Execute: exec,
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}}}
}

func wf3WeatherOK() types.Tool {
	return wf3WeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temperature": 18.0}, nil
	})
}

// wf3GenResponses is the generate-side twin of wf3ToolStream/wf3TextStream.
func wf3GenResponses(tool func(id string) *types.GenerateResult, answers ...*types.GenerateResult) func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return func(n int, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		if n > len(answers) {
			return nil, errors.New("too many model calls")
		}
		return answers[n-1], nil
	}
}

func wf3GenTool(id string) *types.GenerateResult {
	call := types.ToolCall{ID: id, ToolName: "weather", Arguments: map[string]interface{}{"city": "London"}, RawArguments: `{"city":"London"}`}
	return &types.GenerateResult{Text: "Checking the weather.", FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{call}, Usage: *wf3Usage(),
		Content: []types.ContentPart{types.TextContent{Text: "Checking the weather."}, types.ToolCallContent{ToolCallID: id, ToolName: "weather", Input: `{"city":"London"}`, Arguments: call.Arguments}}}
}

func wf3GenText(text string) *types.GenerateResult {
	return &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop, Usage: *wf3Usage(), Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > uses equivalent model responses while distinguishing final-step and all-step tools
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractStreamAndGenerateEquivalence(t *testing.T) {
	sm := wf3Model(wf3ToolStream("weather-call"), wf3TextStream("It is 18°C."))
	streamed := wf2MustRun(t, WorkflowAgent{Model: sm, Tools: []types.Tool{wf3WeatherOK()}}, WorkflowStreamOptions{Prompt: wf3Prompt})
	gm := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"), wf3GenText("It is 18°C."))}
	generated, err := wf2Generate(context.Background(), WorkflowAgent{Model: gm, Tools: []types.Tool{wf3WeatherOK()}}, WorkflowGenerateOptions{Prompt: wf3Prompt})
	if err != nil {
		t.Fatal(err)
	}
	if gm.callCount() != 2 || len(sm.callOpts()) != 2 {
		t.Fatalf("generate calls = %d, stream calls = %d, want 2 and 2", gm.callCount(), len(sm.callOpts()))
	}
	// The core leg of the TS case: ToolLoopAgent.generate on the same responses.
	cm := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"), wf3GenText("It is 18°C."))}
	core, err := agent.NewToolLoopAgent(agent.AgentConfig{Model: cm, Tools: []types.Tool{wf3WeatherOK()}}).Generate(context.Background(), agent.AgentGenerateOptions{Prompt: wf3Prompt})
	if err != nil {
		t.Fatalf("core generate: %v", err)
	}
	// doGenerate twice and never doStream on the generate side, doStream twice
	// and never doGenerate on the stream side.
	if cm.callCount() != 2 || len(cm.opts) != 0 || len(gm.opts) != 0 || sm.wfMockModel.calls != 0 {
		t.Fatalf("core doGenerate = %d, core doStream = %d, workflow-generate doStream = %d, stream-model doGenerate = %d; want 2, 0, 0, 0",
			cm.callCount(), len(cm.opts), len(gm.opts), sm.wfMockModel.calls)
	}
	var cTexts []string
	for _, st := range core.Steps {
		cTexts = append(cTexts, st.Text)
	}
	if want := []string{"Checking the weather.", "It is 18°C."}; !reflect.DeepEqual(cTexts, want) || core.Text != "It is 18°C." || core.FinishReason != streamed.FinishReason() {
		t.Fatalf("core step texts = %v, text = %q, finish = %q; want %v, the last text and the stream's finish reason", cTexts, core.Text, core.FinishReason, want)
	}
	// TS: streamed.steps[0].toolCalls toEqual generated.toolCalls; core holds
	// the calls and results of all steps (one each), the stream the last step's
	// (none).
	if !reflect.DeepEqual(streamed.Steps()[0].ToolCalls, core.ToolCalls) || len(core.ToolCalls) != 1 || len(core.ToolResults) != 1 {
		t.Fatalf("core toolCalls = %+v, toolResults = %d; stream step 0 toolCalls = %+v; want equal calls and 1 result", core.ToolCalls, len(core.ToolResults), streamed.Steps()[0].ToolCalls)
	}
	if r := core.ToolResults[0]; r.ToolCallID != "weather-call" || r.ToolName != "weather" || !reflect.DeepEqual(r.Input, map[string]interface{}{"city": "London"}) || !reflect.DeepEqual(r.Result, map[string]interface{}{"temperature": 18.0}) {
		t.Fatalf("core tool result = %+v, want the weather result", r)
	}
	// TS: streamed.totalUsage matches generated.usage (in, out, total).
	if su, cu := streamed.Usage(), core.Usage; su.InputTokens == nil || cu.InputTokens == nil || *su.InputTokens != *cu.InputTokens || su.OutputTokens == nil || cu.OutputTokens == nil || *su.OutputTokens != *cu.OutputTokens ||
		su.TotalTokens == nil || cu.TotalTokens == nil || *su.TotalTokens != *cu.TotalTokens {
		t.Fatalf("stream total usage = %+v, core usage = %+v; want equal", su, cu)
	}
	// TS: streamed.messages.slice(1) toEqual core responseMessages.
	if !reflect.DeepEqual(streamed.Messages()[1:], core.ResponseMessages) {
		t.Fatalf("stream messages after the prompt = %+v, core responseMessages = %+v", streamed.Messages()[1:], core.ResponseMessages)
	}
	var sTexts, gTexts []string
	for _, s := range streamed.Steps() {
		sTexts = append(sTexts, s.Text)
	}
	for _, s := range generated.Steps {
		gTexts = append(gTexts, s.Text)
	}
	want := []string{"Checking the weather.", "It is 18°C."}
	if !reflect.DeepEqual(sTexts, want) || !reflect.DeepEqual(gTexts, want) {
		t.Fatalf("step texts: stream %v, generate %v, want %v", sTexts, gTexts, want)
	}
	if streamed.FinishReason() != generated.FinishReason || generated.Text != "It is 18°C." {
		t.Fatalf("finish reasons: stream %q, generate %q; text %q", streamed.FinishReason(), generated.FinishReason, generated.Text)
	}
	for name, res := range map[string][]types.ToolResult{"stream step 0": streamed.Steps()[0].ToolResults, "generate step 0": generated.Steps[0].ToolResults} {
		if len(res) != 1 || res[0].ToolCallID != "weather-call" || res[0].ToolName != "weather" || !reflect.DeepEqual(res[0].Input, map[string]interface{}{"city": "London"}) || !reflect.DeepEqual(res[0].Result, map[string]interface{}{"temperature": 18.0}) {
			t.Fatalf("%s tool results = %+v, want the weather result", name, res)
		}
	}
	// Ruling 1: the workflow stream result reports the last step only; the
	// all-step list stays on Steps().
	if len(streamed.ToolCalls()) != 0 || len(streamed.ToolResults()) != 0 {
		t.Fatalf("stream toolCalls = %d, toolResults = %d, want 0 and 0 (last step)", len(streamed.ToolCalls()), len(streamed.ToolResults()))
	}
	tu := streamed.Usage()
	if tu.InputTokens == nil || *tu.InputTokens != 6 || tu.OutputTokens == nil || *tu.OutputTokens != 4 {
		t.Fatalf("total usage = %+v, want 6 in, 4 out", tu)
	}
	gu := generated.Usage
	if gu.InputTokens == nil || *gu.InputTokens != *tu.InputTokens || gu.OutputTokens == nil || *gu.OutputTokens != *tu.OutputTokens ||
		gu.TotalTokens == nil || tu.TotalTokens == nil || *gu.TotalTokens != *tu.TotalTokens {
		t.Fatalf("generate usage = %+v, want the stream's total usage %+v", gu, tu)
	}
	// Core generate reports all steps' calls and results (one each here); the
	// stream's first step holds the same call.
	if len(generated.ToolResults) != 1 || len(generated.Steps[0].ToolCalls) != 1 ||
		!reflect.DeepEqual(streamed.Steps()[0].ToolCalls, generated.Steps[0].ToolCalls) {
		t.Fatalf("generate tool results = %d, step 0 tool calls: stream %+v, generate %+v; want 1 result and equal calls", len(generated.ToolResults), streamed.Steps()[0].ToolCalls, generated.Steps[0].ToolCalls)
	}
	if m := streamed.Messages(); len(m) == 0 || m[0].Role != types.RoleUser {
		t.Fatalf("stream messages = %+v, want the input conversation first", m)
	}
	var roles []types.MessageRole
	for _, m := range generated.ResponseMessages {
		roles = append(roles, m.Role)
	}
	if !reflect.DeepEqual(roles, []types.MessageRole{types.RoleAssistant, types.RoleTool, types.RoleAssistant}) {
		t.Fatalf("generate response message roles = %v, want assistant, tool, assistant", roles)
	}
	if gt := generated.Steps[1].Usage; gt.InputTokens == nil || *gt.InputTokens != 3 || gu.InputTokens == nil || *gu.InputTokens != 6 {
		t.Fatalf("generate last step usage = %+v, total = %+v; want 3 in the last step and 6 in total", gt, gu)
	}
	if !reflect.DeepEqual(streamed.Messages()[1:], generated.ResponseMessages) {
		t.Fatalf("stream messages after the prompt = %+v, want generate's response messages %+v", streamed.Messages()[1:], generated.ResponseMessages)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > keeps unknown stream usage counts undefined like core
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractUnknownUsageStaysUndefined(t *testing.T) {
	chunks := wf3TextStream("Done.")
	chunks[len(chunks)-1].Usage = &types.Usage{}
	st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(chunks)}, WorkflowStreamOptions{Prompt: wf3Prompt})
	u := st.Usage()
	if u.InputTokens != nil || u.OutputTokens != nil || u.TotalTokens != nil {
		t.Fatalf("total usage = %+v, want every count unset", u)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > returns unresolved client tool calls in both contracts
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractUnresolvedClientToolCalls(t *testing.T) {
	tools := []types.Tool{{Name: "weather", Description: "w", Parameters: wf3WeatherOK().Parameters}}
	streamed := wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3ToolStream("weather-call")), Tools: tools}, WorkflowStreamOptions{Prompt: wf3Prompt})
	gm := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"))}
	generated, err := wf2Generate(context.Background(), WorkflowAgent{Model: gm, Tools: tools}, WorkflowGenerateOptions{Prompt: wf3Prompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(streamed.Steps()) != 1 || len(generated.Steps) != 1 {
		t.Fatalf("steps: stream %d, generate %d, want 1 and 1", len(streamed.Steps()), len(generated.Steps))
	}
	calls := streamed.ToolCalls()
	if len(calls) != 1 || calls[0].ID != "weather-call" || calls[0].ToolName != "weather" || !reflect.DeepEqual(calls[0].Arguments, map[string]interface{}{"city": "London"}) {
		t.Fatalf("stream toolCalls = %+v, want the weather call", calls)
	}
	gc := generated.Steps[0].ToolCalls
	if len(gc) != 1 || gc[0].ID != "weather-call" || gc[0].ToolName != "weather" {
		t.Fatalf("generate toolCalls = %+v, want the weather call", gc)
	}
	if len(streamed.ToolResults()) != 0 || len(generated.Steps[0].ToolResults) != 0 {
		t.Fatalf("toolResults: stream %d, generate %d, want 0 and 0", len(streamed.ToolResults()), len(generated.Steps[0].ToolResults))
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > passes the same conversation scope to tool execution as core
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractToolScopeMatchesCore(t *testing.T) {
	wantRoles := [][]types.MessageRole{{types.RoleUser}, {types.RoleUser, types.RoleAssistant, types.RoleTool}}
	roles := func(m []types.Message) []types.MessageRole {
		var out []types.MessageRole
		for _, x := range m {
			out = append(out, x.Role)
		}
		return out
	}
	var mu sync.Mutex
	var seen, seenCb [][]types.MessageRole
	mk := func() WorkflowAgent {
		tl := wf3WeatherTool(func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			seen = append(seen, roles(o.Messages))
			mu.Unlock()
			return map[string]interface{}{"temperature": 18.0}, nil
		})
		return WorkflowAgent{Instructions: "You are a weather assistant.", Tools: []types.Tool{tl},
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) {
				mu.Lock()
				seenCb = append(seenCb, roles(e.Messages))
				mu.Unlock()
			}}
	}
	gen := mk()
	gen.Model = &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"), wf3GenTool("weather-call-2"), wf3GenText("It is 18°C."))}
	if _, err := wf2Generate(context.Background(), gen, WorkflowGenerateOptions{Prompt: wf3Prompt}); err != nil {
		t.Fatal(err)
	}
	check := func(label string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(seen, wantRoles) || !reflect.DeepEqual(seenCb, wantRoles) {
			t.Fatalf("%s: execute saw %v, onToolExecutionStart saw %v, want %v", label, seen, seenCb, wantRoles)
		}
		seen, seenCb = nil, nil
	}
	check("generate")
	str := mk()
	str.Model = wf3Model(wf3ToolStream("weather-call"), wf3ToolStream("weather-call-2"), wf3TextStream("It is 18°C."))
	wf2MustRun(t, str, WorkflowStreamOptions{Prompt: wf3Prompt})
	check("stream")
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > distinguishes the core 20-step default from the unbounded Workflow stream default
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractStepDefaultsGenerate20StreamUnbounded(t *testing.T) {
	steps := make([][]provider.StreamChunk, 0, 22)
	gen := make([]*types.GenerateResult, 0, 22)
	for i := 0; i < 21; i++ {
		id := "weather-" + string(rune('a'+i))
		steps = append(steps, wf3ToolStream(id))
		gen = append(gen, wf3GenTool(id))
	}
	steps, gen = append(steps, wf3TextStream("Done.")), append(gen, wf3GenText("Done."))
	gm := &wf2GenModel{fn: wf3GenResponses(nil, gen...)}
	generated, err := wf2Generate(context.Background(), WorkflowAgent{Model: gm, Tools: []types.Tool{wf3WeatherOK()}}, WorkflowGenerateOptions{Prompt: wf3Prompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(generated.Steps) != 20 || generated.FinishReason != types.FinishReasonToolCalls {
		t.Fatalf("generate steps = %d, finish = %q, want 20 and tool-calls", len(generated.Steps), generated.FinishReason)
	}
	streamed := wf2MustRun(t, WorkflowAgent{Model: wf3Model(steps...), Tools: []types.Tool{wf3WeatherOK()}}, WorkflowStreamOptions{Prompt: wf3Prompt})
	if len(streamed.Steps()) != 22 || streamed.Steps()[21].Text != "Done." {
		t.Fatalf("stream steps = %d, want 22 ending with Done.", len(streamed.Steps()))
	}
}

// wf3FirstStepOverrides is the prepareStep result of the TS case for step 0.
func wf3FirstStep(o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
	if o.StepNumber == 0 {
		temp := 0.9
		o.Temperature = &temp
		o.ToolChoice = types.ToolChoice{Type: "required"}
		o.ActiveTools = []string{"weather"}
		o.ProviderOptions = map[string]interface{}{"mock": map[string]interface{}{"firstStep": true}}
	}
	return o, nil
}

type wf3CallSummary struct {
	Temperature float64
	ToolChoice  string
	Tools       []string
	Provider    map[string]interface{}
}

func wf3Summarize(o *provider.GenerateOptions) wf3CallSummary {
	var s wf3CallSummary
	if o.Temperature != nil {
		s.Temperature = *o.Temperature
	}
	s.ToolChoice = string(o.ToolChoice.Type)
	for _, tl := range o.Tools {
		s.Tools = append(s.Tools, tl.Name)
	}
	s.Provider = o.ProviderOptions
	return s
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > applies prepareStep setting overrides to one step only, like core
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractPrepareStepOverridesOneStep(t *testing.T) {
	temp := 0.1
	tools := []types.Tool{wf3WeatherOK(), wf2OKTool("other")}
	want := []wf3CallSummary{
		{Temperature: 0.9, ToolChoice: "required", Tools: []string{"weather"}, Provider: map[string]interface{}{"mock": map[string]interface{}{"firstStep": true}}},
		{Temperature: 0.1, ToolChoice: "auto", Tools: []string{"weather", "other"}},
	}
	prep := func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		return wf3FirstStep(o)
	}
	gm := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"), wf3GenText("It is 18°C."))}
	if _, err := wf2Generate(context.Background(), WorkflowAgent{Model: gm, Tools: tools, Temperature: &temp, PrepareStep: prep}, WorkflowGenerateOptions{Prompt: wf3Prompt}); err != nil {
		t.Fatal(err)
	}
	var got []wf3CallSummary
	for _, o := range gm.calls {
		got = append(got, wf3Summarize(o))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("generate calls = %+v, want %+v", got, want)
	}
	sm := wf3Model(wf3ToolStream("weather-call"), wf3TextStream("It is 18°C."))
	wf2MustRun(t, WorkflowAgent{Model: sm, Tools: tools, Temperature: &temp, PrepareStep: prep}, WorkflowStreamOptions{Prompt: wf3Prompt})
	got = nil
	for _, o := range sm.callOpts() {
		got = append(got, wf3Summarize(o))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stream calls = %+v, want %+v", got, want)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > uses a prepareStep model override for one step only, like core
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractPrepareStepModelOverrideOneStep(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var model, first interface{ callCount() int }
			var cfg WorkflowAgent
			cfg.Tools = []types.Tool{wf3WeatherOK()}
			var firstModel provider.LanguageModel
			if mode == "generate" {
				m := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenText("It is 18°C."))}
				f := &wf2GenModel{fn: wf3GenResponses(nil, wf3GenTool("weather-call"))}
				cfg.Model, firstModel, model, first = m, f, m, f
			} else {
				m := wf3Model(wf3TextStream("It is 18°C."))
				f := wf3Model(wf3ToolStream("weather-call"))
				cfg.Model, firstModel, model, first = m, f, wf3Counter{m}, wf3Counter{f}
			}
			cfg.PrepareStep = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				if o.StepNumber == 0 {
					o.Model = firstModel
				}
				return o, nil
			}
			if mode == "generate" {
				if _, err := wf2Generate(context.Background(), cfg, WorkflowGenerateOptions{Prompt: wf3Prompt}); err != nil {
					t.Fatal(err)
				}
			} else {
				wf2MustRun(t, cfg, WorkflowStreamOptions{Prompt: wf3Prompt})
			}
			if first.callCount() != 1 || model.callCount() != 1 {
				t.Fatalf("first-step model calls = %d, default model calls = %d, want 1 and 1", first.callCount(), model.callCount())
			}
		})
	}
}

type wf3Counter struct{ m *wf2Model }

func (c wf3Counter) callCount() int { return len(c.m.callOpts()) }

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > applies stream settings after prepareCall and constructor defaults
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractStreamSettingsAfterPrepareCall(t *testing.T) {
	m := wf3Model(wf3TextStream("Done."))
	var prepared []*float64
	temp, maxTok, topP, callTemp := 0.1, 10, 0.9, 0.3
	wf2MustRun(t, WorkflowAgent{Model: m, Temperature: &temp, MaxTokens: &maxTok, TopP: &topP,
		PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			prepared = append(prepared, o.Temperature)
			t2, m2 := 0.2, 20
			o.Temperature, o.MaxTokens = &t2, &m2
			return o, nil
		}}, WorkflowStreamOptions{Prompt: wf3Prompt, Temperature: &callTemp})
	if len(prepared) != 1 || prepared[0] == nil || *prepared[0] != 0.1 {
		t.Fatalf("prepareCall saw temperatures %v, want [0.1]", prepared)
	}
	o := m.callOpts()[0]
	if o.Temperature == nil || *o.Temperature != 0.3 || o.MaxTokens == nil || *o.MaxTokens != 20 || o.TopP == nil || *o.TopP != 0.9 {
		t.Fatalf("model call temperature = %v, maxTokens = %v, topP = %v; want 0.3, 20, 0.9", o.Temperature, o.MaxTokens, o.TopP)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream and core generate contracts > composes constructor and call callbacks around model and tool execution
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractCallbacksComposeAroundModelAndTool(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	tl := wf3WeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		add("execute")
		return map[string]interface{}{"temperature": 18.0}, nil
	})
	cfg := WorkflowAgent{Model: wf3Model(wf3ToolStream("weather-call"), wf3TextStream("Done.")), Tools: []types.Tool{tl},
		OnStart:              func(context.Context, ai.OnStartEvent) { add("constructor:start") },
		OnStepStart:          func(context.Context, ai.OnStepStartEvent) { add("constructor:step-start") },
		OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) { add("constructor:tool-start") },
		OnToolExecutionEnd:   func(context.Context, ai.OnToolCallFinishEvent) { add("constructor:tool-end") },
		OnStepEnd:            func(context.Context, ai.OnStepFinishEvent) { add("constructor:step-end") },
		OnEnd:                func(context.Context, ai.OnFinishEvent) { add("constructor:end") }}
	wf2MustRun(t, cfg, WorkflowStreamOptions{Prompt: wf3Prompt,
		OnStart:              func(context.Context, ai.OnStartEvent) { add("call:start") },
		OnStepStart:          func(context.Context, ai.OnStepStartEvent) { add("call:step-start") },
		OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) { add("call:tool-start") },
		OnToolExecutionEnd:   func(context.Context, ai.OnToolCallFinishEvent) { add("call:tool-end") },
		OnStepEnd:            func(context.Context, ai.OnStepFinishEvent) { add("call:step-end") },
		OnEnd:                func(context.Context, ai.OnFinishEvent) { add("call:end") }})
	want := []string{"constructor:start", "call:start", "constructor:step-start", "call:step-start", "constructor:tool-start", "call:tool-start", "execute",
		"constructor:tool-end", "call:tool-end", "constructor:step-end", "call:step-end", "constructor:step-start", "call:step-start", "constructor:step-end", "call:step-end", "constructor:end", "call:end"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent error and abort callbacks > keeps the model error when onError throws, like ToolLoopAgent
// (its directive is on TestTSPortCore11_WorkflowAgentContract, ts_port_core11_contract_test.go).
//
// A JS throw is a Go panic: the callback panics and the model error must still
// be the result, for generate and for stream.
func TestTSPortWf3ContractModelErrorSurvivesPanickingOnError(t *testing.T) {
	onError := func(context.Context, error) { panic("onError exploded") }
	zero := 0
	mk := func() *wf2FailingModel { return &wf2FailingModel{err: errors.New("model exploded")} }
	ga, err := NewWorkflowAgent(WorkflowAgent{Model: &wf2GenModel{fn: func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return nil, errors.New("model exploded")
	}}, MaxRetries: &zero, OnError: onError})
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: mk(), MaxRetries: &zero, OnError: onError})
	if err != nil {
		t.Fatal(err)
	}
	// TS passes the throwing onError on the constructor and on the call, for
	// generate and for stream.
	_, gerr := ga.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3Prompt, OnError: onError})
	if gerr == nil || !strings.Contains(gerr.Error(), "model exploded") {
		t.Fatalf("generate error = %v, want the model error", gerr)
	}
	st, serr := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: wf3Prompt, OnError: onError})
	if serr == nil && st != nil {
		serr = st.ConsumeStream()
	}
	if serr == nil || !strings.Contains(serr.Error(), "model exploded") {
		t.Fatalf("stream error = %v, want the model error", serr)
	}
}

// wf3Writable records parts and whether it was closed.
type wf3Writable struct {
	mu     sync.Mutex
	parts  []provider.StreamChunk
	closed bool
}

func (w *wf3Writable) Write(_ context.Context, p ModelCallStreamPart) error {
	w.mu.Lock()
	w.parts = append(w.parts, p)
	w.mu.Unlock()
	return nil
}
func (w *wf3Writable) Close() error { w.mu.Lock(); w.closed = true; w.mu.Unlock(); return nil }

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream completion contract > forwards raw chunks when requested: %s
// (its directive is on TestTSPortCore11_WorkflowAgentStreamCompletion, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractForwardsRawChunksWhenRequested(t *testing.T) {
	for _, include := range []bool{false, true} {
		t.Run(map[bool]string{false: "false", true: "true"}[include], func(t *testing.T) {
			raw := map[string]interface{}{"provider": "fixture", "delta": "Done."}
			chunks := wf3TextStream("Done.")
			if include {
				chunks = append([]provider.StreamChunk{{Type: provider.ChunkTypeRaw, Raw: raw}}, chunks...)
			}
			m := wf3Model(chunks)
			w := &wf3Writable{}
			wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{Prompt: wf3Prompt, Writable: w, Include: &ai.IncludeOptions{RawChunks: &include}})
			if got := m.callOpts()[0].IncludeRawChunks; got != include {
				t.Fatalf("includeRawChunks = %v, want %v", got, include)
			}
			var rawParts []provider.StreamChunk
			var types2 []provider.ChunkType
			w.mu.Lock()
			defer w.mu.Unlock()
			for _, p := range w.parts {
				switch p.Type {
				case provider.ChunkTypeRaw:
					rawParts = append(rawParts, p)
				case provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd, provider.ChunkTypeFinish:
					types2 = append(types2, p.Type)
				}
			}
			if include {
				if len(rawParts) != 1 || !reflect.DeepEqual(rawParts[0].Raw, raw) || rawParts[0].AttemptID == "" {
					t.Fatalf("raw parts = %+v, want one with the raw value and a non-empty attempt id", rawParts)
				}
			} else if len(rawParts) != 0 {
				t.Fatalf("raw parts = %+v, want none", rawParts)
			}
			if want := []provider.ChunkType{provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd, provider.ChunkTypeFinish}; !reflect.DeepEqual(types2, want) {
				t.Fatalf("part types = %v, want %v", types2, want)
			}
		})
	}
}

// Second port of the TS case packages/workflow/src/workflow-agent-contract.test.ts :: WorkflowAgent stream completion contract > paused=${paused}, sendFinish=${sendFinish}, preventClose=${preventClose}
// (its directive is on TestTSPortCore11_WorkflowAgentStreamCompletion, ts_port_core11_contract_test.go).
func TestTSPortWf3ContractCompletionMarkerAndClose(t *testing.T) {
	for _, paused := range []bool{false, true} {
		for _, sendFinish := range []bool{false, true} {
			for _, preventClose := range []bool{false, true} {
				name := strings.Join([]string{map[bool]string{false: "running", true: "paused"}[paused], map[bool]string{false: "noFinish", true: "finish"}[sendFinish], map[bool]string{false: "close", true: "keepOpen"}[preventClose]}, "-")
				t.Run(name, func(t *testing.T) {
					w := &wf3Writable{}
					chunks := wf3TextStream("Done.")
					if paused {
						chunks = wf3ToolStream("weather-call")
					}
					tl := types.Tool{Name: "weather", Description: "w", Parameters: wf3WeatherOK().Parameters}
					wf2MustRun(t, WorkflowAgent{Model: wf3Model(chunks), Tools: []types.Tool{tl}}, WorkflowStreamOptions{Prompt: wf3Prompt, Writable: w, SendFinish: &sendFinish, PreventClose: preventClose})
					w.mu.Lock()
					defer w.mu.Unlock()
					// The model's own finish parts are not the completion marker.
					var finishes int
					for _, p := range w.parts {
						if p.Type == provider.ChunkTypeFinish && p.Text == "" && p.FinishReason == "" && p.Usage == nil {
							finishes++
						}
					}
					if sendFinish {
						last := w.parts[len(w.parts)-1]
						if finishes != 1 || last.Type != provider.ChunkTypeFinish || last.FinishReason != "" || last.Usage != nil {
							t.Fatalf("finish markers = %d, last part = %+v, want exactly one, last, bare finish", finishes, last)
						}
					} else if finishes != 0 {
						t.Fatalf("finish markers = %d, want 0", finishes)
					}
					if w.closed != !preventClose {
						t.Fatalf("closed = %v, want %v", w.closed, !preventClose)
					}
				})
			}
		}
	}
}

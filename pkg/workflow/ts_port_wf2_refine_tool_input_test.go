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
)

// Ports of packages/workflow/src/workflow-agent-refine-tool-input.test.ts.
// TS compares WorkflowAgent with ToolLoopAgent; the ToolLoopAgent side of
// each comparison is the literal value TS asserts for it ({city: 'Paris'}
// and so on), so every port checks the Go WorkflowAgent against that value.

type wf2CallView struct {
	ID, Name string
	Input    map[string]interface{}
}

func wf2StepCalls(s types.StepResult) []wf2CallView {
	var out []wf2CallView
	for _, c := range s.ToolCalls {
		out = append(out, wf2CallView{c.ID, c.ToolName, c.Arguments})
	}
	return out
}

type wf2ResultView struct {
	ID, Name      string
	Input, Output interface{}
}

func wf2StepResults(s types.StepResult) []wf2ResultView {
	var out []wf2ResultView
	for _, r := range s.ToolResults {
		out = append(out, wf2ResultView{r.ToolCallID, r.ToolName, r.Input, r.Result})
	}
	return out
}

// wf2PromptCalls is TS assistantToolCallParts: the tool-call parts of the
// assistant messages of a model request.
func wf2PromptCalls(req *provider.GenerateOptions) []wf2CallView {
	var out []wf2CallView
	for _, m := range req.Prompt.Messages {
		if m.Role != types.RoleAssistant {
			continue
		}
		for _, p := range m.Content {
			if c, ok := p.(types.ToolCallContent); ok {
				out = append(out, wf2CallView{c.ToolCallID, c.ToolName, c.Arguments})
			}
		}
	}
	return out
}

// wf2RefineRun runs the weather agent once in the mode and returns the steps
// and the model's request for the second call.
func wf2RefineRun(t *testing.T, mode string, cfg WorkflowAgent, opts WorkflowStreamOptions) ([]types.StepResult, []*provider.GenerateOptions) {
	t.Helper()
	model := portcarrywfWeatherSteps()
	cfg.Model = model
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "generate" {
		res, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "What is the weather in London?", ExperimentalRefineToolInput: opts.ExperimentalRefineToolInput})
		if err != nil {
			t.Fatal(err)
		}
		return res.Steps, model.GenerateCalls
	}
	opts.Prompt = "What is the weather in London?"
	res, err := a.StreamWithOptions(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.ReadAll(); err != nil {
		t.Fatal(err)
	}
	return res.Steps(), model.StreamCalls
}

// wf2RefineWeatherTool records the city of every execution.
func wf2RefineWeatherTool(mu *sync.Mutex, executed *[]map[string]interface{}) types.Tool {
	tool := portcarrywfWeatherTool(nil)
	tool.Execute = func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		mu.Lock()
		*executed = append(*executed, map[string]interface{}{"city": in["city"]})
		mu.Unlock()
		return map[string]interface{}{"temperature": 18}, nil
	}
	return tool
}

var wf2ParisCall = []wf2CallView{{"weather-call", "weather", map[string]interface{}{"city": "Paris"}}}

// wf2CheckRefined asserts everything TS asserts for the refined weather call:
// the executed input, the start event input, the step's calls and results and
// the tool call of the model's next request.
func wf2CheckRefined(t *testing.T, mode string, steps []types.StepResult, calls []*provider.GenerateOptions, executed, started []map[string]interface{}) {
	t.Helper()
	paris := []map[string]interface{}{{"city": "Paris"}}
	if !reflect.DeepEqual(executed, paris) || !reflect.DeepEqual(started, paris) {
		t.Fatalf("%s: executed %v, started %v; want %v", mode, executed, started, paris)
	}
	if got := wf2StepCalls(steps[0]); !reflect.DeepEqual(got, wf2ParisCall) {
		t.Fatalf("%s: step tool calls = %+v, want %+v", mode, got, wf2ParisCall)
	}
	want := []wf2ResultView{{"weather-call", "weather", map[string]interface{}{"city": "Paris"}, map[string]interface{}{"temperature": 18}}}
	if got := wf2StepResults(steps[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: step tool results = %+v, want %+v", mode, got, want)
	}
	if len(calls) < 2 {
		t.Fatalf("%s: model calls = %d, want 2", mode, len(calls))
	}
	if got := wf2PromptCalls(calls[1]); !reflect.DeepEqual(got, wf2ParisCall) {
		t.Fatalf("%s: next request tool calls = %+v, want %+v", mode, got, wf2ParisCall)
	}
}

func wf2RefineMode(t *testing.T, mode string) {
	t.Helper()
	var mu sync.Mutex
	var executed, started []map[string]interface{}
	steps, calls := wf2RefineRun(t, mode, WorkflowAgent{
		Tools:                       []types.Tool{wf2RefineWeatherTool(&mu, &executed)},
		ExperimentalRefineToolInput: portcarrywfRefineTo("Paris"),
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) {
			mu.Lock()
			started = append(started, e.ToolCall.Arguments)
			mu.Unlock()
		},
	}, WorkflowStreamOptions{})
	mu.Lock()
	defer mu.Unlock()
	wf2CheckRefined(t, mode, steps, calls, executed, started)
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > refines the tool input in generate() like ToolLoopAgent
func TestTSPortWf2RefineToolInputGenerate(t *testing.T) { wf2RefineMode(t, "generate") }

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > refines the tool input in stream() like ToolLoopAgent
func TestTSPortWf2RefineToolInputStream(t *testing.T) { wf2RefineMode(t, "stream") }

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > keeps tools without a refinement entry unchanged
func TestTSPortWf2RefineToolInputKeepsOtherToolsUnchanged(t *testing.T) {
	var mu sync.Mutex
	var executed []string
	clock := types.Tool{Name: "clock", Description: "c", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"timezone": map[string]interface{}{"type": "string"}}, "required": []interface{}{"timezone"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			executed = append(executed, in["timezone"].(string))
			mu.Unlock()
			return map[string]interface{}{"time": "12:00"}, nil
		}}
	a, err := NewWorkflowAgent(WorkflowAgent{
		Model:                       portcarrywfModel(portcarrywfToolStep(portcarrywfCall("clock-call", "clock", map[string]interface{}{"timezone": "UTC"})), portcarrywfTextStep("It is 12:00.")),
		Tools:                       []types.Tool{portcarrywfWeatherTool(nil), clock},
		ExperimentalRefineToolInput: portcarrywfRefineTo("Paris"),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "What is the weather in London?"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(executed, []string{"UTC"}) {
		t.Fatalf("executed timezones = %v, want [UTC]", executed)
	}
	want := []wf2CallView{{"clock-call", "clock", map[string]interface{}{"timezone": "UTC"}}}
	if got := wf2StepCalls(res.Steps[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("step tool calls = %+v, want %+v", got, want)
	}
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > lets a per-call refinement override the constructor refinement
func TestTSPortWf2RefineToolInputPerCallOverridesConstructor(t *testing.T) {
	var mu sync.Mutex
	var executed []map[string]interface{}
	steps, calls := wf2RefineRun(t, "generate", WorkflowAgent{
		Tools:                       []types.Tool{wf2RefineWeatherTool(&mu, &executed)},
		ExperimentalRefineToolInput: portcarrywfRefineTo("Berlin"),
	}, WorkflowStreamOptions{ExperimentalRefineToolInput: portcarrywfRefineTo("Paris")})
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(executed, []map[string]interface{}{{"city": "Paris"}}) {
		t.Fatalf("executed = %v, want [{city: Paris}]", executed)
	}
	if got := wf2StepCalls(steps[0]); !reflect.DeepEqual(got, wf2ParisCall) {
		t.Fatalf("step tool calls = %+v, want %+v", got, wf2ParisCall)
	}
	if got := wf2PromptCalls(calls[1]); !reflect.DeepEqual(got, wf2ParisCall) {
		t.Fatalf("next request tool calls = %+v, want %+v", got, wf2ParisCall)
	}
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > refines the input of a tool without a runtime validator in %s() like ToolLoopAgent
//
// Go tools have no runtime validator unless ValidateInput is set; the weather
// tool is the schema-only tool.
func TestTSPortWf2RefineToolInputWithoutRuntimeValidator(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var executed []map[string]interface{}
			tool := wf2RefineWeatherTool(&mu, &executed)
			tool.ValidateInput = nil
			steps, _ := wf2RefineRun(t, mode, WorkflowAgent{Tools: []types.Tool{tool}, ExperimentalRefineToolInput: portcarrywfRefineTo("Paris")}, WorkflowStreamOptions{})
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(executed, []map[string]interface{}{{"city": "Paris"}}) {
				t.Fatalf("executed = %v, want [{city: Paris}]", executed)
			}
			if got := wf2StepCalls(steps[0]); !reflect.DeepEqual(got, wf2ParisCall) {
				t.Fatalf("step tool calls = %+v, want %+v", got, wf2ParisCall)
			}
			want := []wf2ResultView{{"weather-call", "weather", map[string]interface{}{"city": "Paris"}, map[string]interface{}{"temperature": 18}}}
			if got := wf2StepResults(steps[0]); !reflect.DeepEqual(got, want) {
				t.Fatalf("step tool results = %+v, want %+v", got, want)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > does not run a tool without a runtime validator when its refinement throws
func TestTSPortWf2RefineToolInputThrowDoesNotRunTool(t *testing.T) {
	var mu sync.Mutex
	var executed []map[string]interface{}
	fail := map[string]ai.ToolInputRefiner{"weather": func(context.Context, ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
		return nil, errors.New("refinement failed")
	}}
	steps, calls := wf2RefineRun(t, "generate", WorkflowAgent{Tools: []types.Tool{wf2RefineWeatherTool(&mu, &executed)}, ExperimentalRefineToolInput: fail}, WorkflowStreamOptions{})
	mu.Lock()
	defer mu.Unlock()
	if len(executed) != 0 {
		t.Fatalf("executed = %v, want the tool not to run", executed)
	}
	if len(steps[0].ToolCalls) != 1 || !steps[0].ToolCalls[0].Invalid {
		t.Fatalf("step tool calls = %+v, want one invalid call", steps[0].ToolCalls)
	}
	// ToolLoopAgent sends the invalid call's error back: two model calls.
	if len(calls) != 2 {
		t.Fatalf("model calls = %d, want 2 (as ToolLoopAgent)", len(calls))
	}
}

// wf2ApprovalResume runs the approval flow of TS 'runs an approved tool call
// ...': the first run issues the approval, the second carries the approval
// response, and the tool's executed inputs are returned.
func wf2ApprovalResume(t *testing.T, mode string, tool types.Tool, refine map[string]ai.ToolInputRefiner, executed func() []map[string]interface{}) []map[string]interface{} {
	t.Helper()
	tool.ToolApproval = true
	a, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfWeatherSteps(), Tools: []types.Tool{tool}, ExperimentalRefineToolInput: refine})
	if err != nil {
		t.Fatal(err)
	}
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather in London?"}}}
	run := func(messages []types.Message) []types.Message {
		if mode == "generate" {
			res, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: messages})
			if err != nil {
				t.Fatal(err)
			}
			return res.ResponseMessages
		}
		res, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: messages})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := res.ReadAll(); err != nil {
			t.Fatal(err)
		}
		var out []types.Message
		for _, s := range res.Steps() {
			out = append(out, s.Response.Messages...)
		}
		return out
	}
	issued := run([]types.Message{user})
	if got := executed(); len(got) != 0 {
		t.Fatalf("%s: the tool ran before approval: %v", mode, got)
	}
	resume := append([]types.Message{user}, issued...)
	resume = append(resume, types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "approval-weather-call", Approved: true}}})
	run(resume)
	return executed()
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > runs an approved tool call with the refined input when %s() resumes
func TestTSPortWf2RefineToolInputApprovedCallRunsRefined(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var executed []map[string]interface{}
			tool := wf2RefineWeatherTool(&mu, &executed)
			got := wf2ApprovalResume(t, mode, tool, portcarrywfRefineTo("Paris"), func() []map[string]interface{} { mu.Lock(); defer mu.Unlock(); return executed })
			if !reflect.DeepEqual(got, []map[string]interface{}{{"city": "Paris"}}) {
				t.Fatalf("executed = %v, want [{city: Paris}]", got)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > runs an approved call of a tool without a runtime validator when %s() resumes and the refinement is not idempotent
func TestTSPortWf2RefineToolInputApprovedCallNonIdempotent(t *testing.T) {
	exclaim := map[string]ai.ToolInputRefiner{"weather": func(_ context.Context, o ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
		return map[string]interface{}{"city": portcarrywfCity(o.ToolCall.Arguments) + "!"}, nil
	}}
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var executed []map[string]interface{}
			tool := wf2RefineWeatherTool(&mu, &executed)
			tool.ValidateInput = nil
			got := wf2ApprovalResume(t, mode, tool, exclaim, func() []map[string]interface{} { mu.Lock(); defer mu.Unlock(); return executed })
			if !reflect.DeepEqual(got, []map[string]interface{}{{"city": "London!"}}) {
				t.Fatalf("executed = %v, want [{city: London!}] (refined once, not twice)", got)
			}
		})
	}
}

// TS: packages/workflow/src/workflow-agent-refine-tool-input.test.ts :: experimental_refineToolInput > supports async refinement functions
//
// A Go refiner is a plain function that may block; the JS Promise is not
// asserted. generate() and stream() must agree on inputs, calls and prompts.
func TestTSPortWf2RefineToolInputBlockingRefinerGenerateAndStream(t *testing.T) {
	var mu sync.Mutex
	var genInputs, streamInputs []map[string]interface{}
	refine := map[string]ai.ToolInputRefiner{"weather": func(ctx context.Context, o ai.ToolInputRefinementOptions) (map[string]interface{}, error) {
		done := make(chan struct{})
		go func() { close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return map[string]interface{}{"city": "Paris"}, nil
	}}
	genSteps, genCalls := wf2RefineRun(t, "generate", WorkflowAgent{Tools: []types.Tool{wf2RefineWeatherTool(&mu, &genInputs)}, ExperimentalRefineToolInput: refine}, WorkflowStreamOptions{})
	streamSteps, streamCalls := wf2RefineRun(t, "stream", WorkflowAgent{Tools: []types.Tool{wf2RefineWeatherTool(&mu, &streamInputs)}, ExperimentalRefineToolInput: refine}, WorkflowStreamOptions{})
	paris := []map[string]interface{}{{"city": "Paris"}}
	if !reflect.DeepEqual(genInputs, paris) || !reflect.DeepEqual(streamInputs, paris) {
		t.Fatalf("executed inputs: generate %v, stream %v; want %v", genInputs, streamInputs, paris)
	}
	if got := wf2StepCalls(genSteps[0]); !reflect.DeepEqual(got, wf2ParisCall) {
		t.Fatalf("generate step tool calls = %+v, want %+v", got, wf2ParisCall)
	}
	if got := wf2StepCalls(streamSteps[0]); !reflect.DeepEqual(got, wf2StepCalls(genSteps[0])) {
		t.Fatalf("stream step tool calls = %+v, want those of generate", got)
	}
	if !reflect.DeepEqual(wf2PromptCalls(genCalls[1]), wf2PromptCalls(streamCalls[1])) {
		t.Fatalf("next request tool calls differ: generate %+v, stream %+v", wf2PromptCalls(genCalls[1]), wf2PromptCalls(streamCalls[1]))
	}
}

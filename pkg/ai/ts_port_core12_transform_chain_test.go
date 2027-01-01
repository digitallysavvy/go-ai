package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 24a (security): with ExperimentalTransform, only the tool calls that
// leave the transform chain are validated, approved, recorded and executed, in
// the form in which they leave it. The raw model call never runs as a
// fallback.

// core12chainRun records what one StreamText run did.
type core12chainRun struct {
	mu        sync.Mutex
	executed  []string // tool:id:value
	approvals []string // value seen by the approval function
	requests  []string // approval request parts: tool:id:value
	errParts  []string // error parts seen by OnChunk
	prompts   [][]types.Message
}

func (c *core12chainRun) add(dst *[]string, s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	*dst = append(*dst, s)
}

func core12callString(call types.ToolCall) string {
	v, _ := call.Arguments["value"].(string)
	if v == "" && call.RawArguments != "" {
		var m map[string]interface{}
		if json.Unmarshal([]byte(call.RawArguments), &m) == nil {
			v, _ = m["value"].(string)
		}
	}
	return call.ToolName + ":" + call.ID + ":" + v
}

// core12messageSummary lists the tool calls and tool results in messages.
func core12messageSummary(msgs []types.Message) []string {
	var out []string
	for _, m := range msgs {
		for _, part := range m.Content {
			switch p := part.(type) {
			case types.ToolCallContent:
				out = append(out, "call "+core12contentCall(p))
			case *types.ToolCallContent:
				out = append(out, "call "+core12contentCall(*p))
			case types.ToolResultContent:
				out = append(out, "result "+p.ToolName+":"+p.ToolCallID)
			case *types.ToolResultContent:
				out = append(out, "result "+p.ToolName+":"+p.ToolCallID)
			}
		}
	}
	return out
}

func core12contentCall(p types.ToolCallContent) string {
	return core12callString(types.ToolCall{ID: p.ToolCallID, ToolName: p.ToolName, Arguments: p.Arguments, RawArguments: p.Input})
}

func core12call(id, tool, value string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: tool, RawArguments: fmt.Sprintf(`{"value":%q}`, value)}}
}

func core12finish(reason types.FinishReason) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason, Usage: &types.Usage{}}
}

// core12mapCalls applies f to every tool-call part and passes other parts.
func core12mapCalls(f func(types.ToolCall) []types.ToolCall) StreamTransformFunc {
	return func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type != provider.ChunkTypeToolCall || c.ToolCall == nil {
			return []provider.StreamChunk{c}
		}
		var out []provider.StreamChunk
		for _, call := range f(*c.ToolCall) {
			call := call
			out = append(out, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &call})
		}
		return out
	}
}

func core12withValue(call types.ToolCall, v string) types.ToolCall {
	call.Arguments = map[string]interface{}{"value": v}
	call.RawArguments = ""
	return call
}

// core12holdCallsUntil buffers tool-call parts and releases them before the
// first part of type release.
func core12holdCallsUntil(release provider.ChunkType) StreamTransformFunc {
	var held []provider.StreamChunk
	return func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeToolCall {
			held = append(held, c)
			return nil
		}
		if c.Type == release && len(held) > 0 {
			out := append(held, c)
			held = nil
			return out
		}
		return []provider.StreamChunk{c}
	}
}

type core12chainCase struct {
	name       string
	step1      []provider.StreamChunk
	transforms []StreamTransformFunc
	approve    bool // tool "a" needs approval
	toolChoice *types.ToolChoice

	wantExecuted []string
	wantApproval []string // values the approval function saw
	wantRequests []string
	wantStep     []string // recorded step 1 tool calls
	wantNext     []string // tool calls/results sent to the second model call; nil: no second call
	wantErr      string   // substring of Err() or of an error part
}

func core12chainCases() []core12chainCase {
	twoCalls := []provider.StreamChunk{core12call("1", "a", "x"), core12call("2", "a", "y"), core12finish(types.FinishReasonToolCalls)}
	oneCall := []provider.StreamChunk{core12call("1", "a", "x"), core12finish(types.FinishReasonToolCalls)}
	identity := func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{c} }
	return []core12chainCase{
		{
			name: "unchanged", step1: oneCall,
			transforms:   []StreamTransformFunc{core12mapCalls(identity)},
			wantExecuted: []string{"a:1:x"}, wantApproval: []string{"x"},
			wantStep: []string{"a:1:x"}, wantNext: []string{"call a:1:x", "result a:1"},
		},
		{
			name: "input changed", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				return []types.ToolCall{core12withValue(c, "X")}
			})},
			wantExecuted: []string{"a:1:X"}, wantApproval: []string{"X"},
			wantStep: []string{"a:1:X"}, wantNext: []string{"call a:1:X", "result a:1"},
		},
		{
			name: "dropped", step1: twoCalls,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				if c.ID == "1" {
					return nil
				}
				return []types.ToolCall{c}
			})},
			wantExecuted: []string{"a:2:y"}, wantApproval: []string{"y"},
			wantStep: []string{"a:2:y"}, wantNext: []string{"call a:2:y", "result a:2"},
		},
		{
			name: "all dropped", step1: twoCalls,
			transforms: []StreamTransformFunc{core12mapCalls(func(types.ToolCall) []types.ToolCall { return nil })},
		},
		{
			name: "tool renamed", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c.ToolName = "b"
				return []types.ToolCall{c}
			})},
			wantExecuted: []string{"b:1:x"},
			wantStep:     []string{"b:1:x"}, wantNext: []string{"call b:1:x", "result b:1"},
		},
		{
			name: "renamed to an unknown tool", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c.ToolName = "nope"
				return []types.ToolCall{c}
			})},
			wantStep: []string{"nope:1:x"}, wantNext: []string{"call nope:1:x", "result nope:1"},
		},
		{
			name: "input changed to an invalid one", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c.Arguments = map[string]interface{}{"other": 1}
				c.RawArguments = ""
				return []types.ToolCall{c}
			})},
			wantStep: []string{"a:1:"}, wantNext: []string{"call a:1:", "result a:1"},
		},
		{
			name: "id changed", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c.ID = "z"
				return []types.ToolCall{c}
			})},
			wantExecuted: []string{"a:z:x"}, wantApproval: []string{"x"},
			wantStep: []string{"a:z:x"}, wantNext: []string{"call a:z:x", "result a:z"},
		},
		{
			name: "call added", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				added := core12withValue(types.ToolCall{ID: "add", ToolName: "b"}, "w")
				return []types.ToolCall{c, added}
			})},
			wantExecuted: []string{"a:1:x", "b:add:w"}, wantApproval: []string{"x"},
			wantStep: []string{"a:1:x", "b:add:w"}, wantNext: []string{"call a:1:x", "call b:add:w", "result a:1", "result b:add"},
		},
		{
			name: "duplicated", step1: oneCall,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				return []types.ToolCall{c, c}
			})},
			wantApproval: []string{"x"},
			wantErr:      "duplicate tool call id",
		},
		{
			name: "buffered to the end of the step", step1: oneCall,
			transforms: []StreamTransformFunc{core12holdCallsUntil(provider.ChunkTypeFinishStep)},
			wantErr:    "after its step ended",
		},
		{
			name: "emitted at flush", step1: oneCall,
			transforms: []StreamTransformFunc{core12holdCallsUntil(provider.ChunkTypeFinish)},
			wantErr:    "after its step ended",
		},
		{
			name: "buffered until a later part of the step", step1: []provider.StreamChunk{
				core12call("1", "a", "x"),
				{Type: provider.ChunkTypeTextStart, ID: "t"}, {Type: provider.ChunkTypeText, ID: "t", Text: "hi"}, {Type: provider.ChunkTypeTextEnd, ID: "t"},
				core12finish(types.FinishReasonToolCalls),
			},
			transforms:   []StreamTransformFunc{core12holdCallsUntil(provider.ChunkTypeTextEnd)},
			wantExecuted: []string{"a:1:x"}, wantApproval: []string{"x"},
			wantStep: []string{"a:1:x"}, wantNext: []string{"call a:1:x", "result a:1"},
		},
		{
			name: "two chained transforms", step1: oneCall,
			transforms: []StreamTransformFunc{
				core12mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{core12withValue(c, "X")} }),
				core12mapCalls(func(c types.ToolCall) []types.ToolCall {
					c.ID = "z"
					return []types.ToolCall{c}
				}),
			},
			wantExecuted: []string{"a:z:X"}, wantApproval: []string{"X"},
			wantStep: []string{"a:z:X"}, wantNext: []string{"call a:z:X", "result a:z"},
		},
		{
			name: "transform stops the stream at the call", step1: oneCall,
			transforms: []StreamTransformFunc{func(ctx context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeToolCall {
					stop, _ := StreamTransformStopFromContext(ctx)
					stop()
					return nil
				}
				return []provider.StreamChunk{c}
			}},
		},
		{
			name: "transform turns the call into an error part", step1: oneCall,
			transforms: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeToolCall {
					err := errors.New("transform refused")
					return []provider.StreamChunk{{Type: provider.ChunkTypeError, Err: err, Text: err.Error()}}
				}
				return []provider.StreamChunk{c}
			}},
			wantErr: "transform refused",
		},
		{
			name: "provider-executed call", step1: []provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "p", ToolName: "a", RawArguments: `{"value":"x"}`, ProviderExecuted: true}},
				core12call("1", "a", "y"),
				core12finish(types.FinishReasonToolCalls),
			},
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				if c.ProviderExecuted {
					return nil
				}
				return []types.ToolCall{c}
			})},
			wantExecuted: []string{"a:1:y"}, wantApproval: []string{"y"},
			wantStep: []string{"a:1:y"}, wantNext: []string{"call a:1:y", "result a:1"},
		},
		{
			name: "client tool without execute", step1: []provider.StreamChunk{core12call("1", "client", "x"), core12finish(types.FinishReasonToolCalls)},
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{core12withValue(c, "X")} })},
			wantStep:   []string{"client:1:X"},
		},
		{
			name: "invalid raw call made valid by the transform", step1: []provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "1", ToolName: "a", RawArguments: `{not json`}},
				core12finish(types.FinishReasonToolCalls),
			},
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c = core12withValue(c, "fixed")
				c.Invalid, c.Error, c.Dynamic = false, nil, false
				return []types.ToolCall{c}
			})},
			wantExecuted: []string{"a:1:fixed"}, wantApproval: []string{"fixed"},
			wantStep: []string{"a:1:fixed"}, wantNext: []string{"call a:1:fixed", "result a:1"},
		},
		{
			name: "invalid call dropped", step1: []provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "1", ToolName: "a", RawArguments: `{not json`}},
				core12finish(types.FinishReasonToolCalls),
			},
			transforms: []StreamTransformFunc{core12mapCalls(func(types.ToolCall) []types.ToolCall { return nil })},
		},
		{
			name: "tool choice none", step1: oneCall, toolChoice: &types.ToolChoice{Type: types.ToolChoiceNone},
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{core12withValue(c, "X")} })},
			wantErr:    "tool",
		},
		{
			name: "with approval, input changed", step1: oneCall, approve: true,
			transforms:   []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{core12withValue(c, "X")} })},
			wantApproval: []string{"X"}, wantRequests: []string{"a:1:X"},
			wantStep: []string{"a:1:X"},
		},
		{
			name: "with approval, dropped", step1: twoCalls, approve: true,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				if c.ID == "1" {
					return nil
				}
				return []types.ToolCall{c}
			})},
			wantApproval: []string{"y"}, wantRequests: []string{"a:2:y"},
			wantStep: []string{"a:2:y"},
		},
		{
			name: "with approval, id changed", step1: oneCall, approve: true,
			transforms: []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall {
				c.ID = "z"
				return []types.ToolCall{c}
			})},
			wantApproval: []string{"x"}, wantRequests: []string{"a:z:x"},
			wantStep: []string{"a:z:x"},
		},
		{
			name: "streaming tool-input deltas", step1: []provider.StreamChunk{
				{Type: provider.ChunkTypeToolInputStart, ID: "1", ToolCall: &types.ToolCall{ID: "1", ToolName: "a"}},
				{Type: provider.ChunkTypeToolInputDelta, ID: "1", Text: `{"value":"x"}`},
				{Type: provider.ChunkTypeToolInputEnd, ID: "1"},
				core12call("1", "a", "x"),
				core12finish(types.FinishReasonToolCalls),
			},
			transforms:   []StreamTransformFunc{core12mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{core12withValue(c, "X")} })},
			wantExecuted: []string{"a:1:X"}, wantApproval: []string{"X"},
			wantStep: []string{"a:1:X"}, wantNext: []string{"call a:1:X", "result a:1"},
		},
	}
}

func core12chainTools(run *core12chainRun, approve bool) []types.Tool {
	exec := func(name string) func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			v, _ := in["value"].(string)
			run.add(&run.executed, name+":"+o.ToolCallID+":"+v)
			return "ok", nil
		}
	}
	return []types.Tool{
		{
			Name: "a", Parameters: r82streamValueSchema, Execute: exec("a"),
			ToolApproval: types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
				v, _ := in["value"].(string)
				run.add(&run.approvals, v)
				return approve
			}),
		},
		{Name: "b", Parameters: r82streamValueSchema, Execute: exec("b")},
		{Name: "client", Parameters: r82streamValueSchema},
	}
}

func core12chainModel(run *core12chainRun, step1 []provider.StreamChunk) *testutil.MockLanguageModel {
	step2 := []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "d"}, {Type: provider.ChunkTypeText, ID: "d", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "d"},
		core12finish(types.FinishReasonStop),
	}
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		run.mu.Lock()
		run.prompts = append(run.prompts, o.Prompt.Messages)
		n := len(run.prompts)
		run.mu.Unlock()
		chunks := step1
		if n > 1 {
			chunks = step2
		}
		return testutil.NewMockTextStream(append([]provider.StreamChunk(nil), chunks...)), nil
	}}
}

func core12chainOnChunk(run *core12chainRun) func(provider.StreamChunk) {
	return func(c provider.StreamChunk) {
		switch c.Type {
		case provider.ChunkTypeToolApprovalRequest:
			if c.ToolApprovalRequest != nil && !c.ToolApprovalRequest.IsAutomatic {
				run.add(&run.requests, core12callString(c.ToolApprovalRequest.ToolCall))
			}
		case provider.ChunkTypeError:
			if c.Err != nil {
				run.add(&run.errParts, c.Err.Error())
			}
		}
	}
}

func core12checkChainRun(t *testing.T, tc core12chainCase, run *core12chainRun, steps []types.StepResult, runErr error) {
	t.Helper()
	run.mu.Lock()
	defer run.mu.Unlock()
	eq := func(what string, got, want []string) {
		if len(got) == 0 && len(want) == 0 {
			return
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	executed := append([]string(nil), run.executed...)
	slices.Sort(executed)
	eq("executed", executed, tc.wantExecuted)
	eq("approval function saw", run.approvals, tc.wantApproval)
	eq("approval requests", run.requests, tc.wantRequests)
	if tc.wantErr == "" {
		var stepCalls []string
		if len(steps) > 0 {
			for _, call := range steps[0].ToolCalls {
				stepCalls = append(stepCalls, core12callString(call))
			}
		}
		eq("recorded step tool calls", stepCalls, tc.wantStep)
		if runErr != nil && len(tc.wantStep) > 0 && tc.toolChoice == nil {
			t.Errorf("Err() = %v", runErr)
		}
	} else {
		all := append([]string(nil), run.errParts...)
		if runErr != nil {
			all = append(all, runErr.Error())
		}
		if !slices.ContainsFunc(all, func(s string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(tc.wantErr)) }) {
			t.Errorf("errors %q, want one containing %q", all, tc.wantErr)
		}
	}
	if tc.wantNext == nil {
		if len(run.prompts) > 1 {
			t.Errorf("model called %d times, want 1; second prompt %q", len(run.prompts), core12messageSummary(run.prompts[1]))
		}
		return
	}
	if len(run.prompts) < 2 {
		t.Fatalf("model called %d times, want 2", len(run.prompts))
	}
	eq("next model call", core12messageSummary(run.prompts[1]), tc.wantNext)
}

func TestCore12TransformChainOnlyLeavingCallsRun(t *testing.T) {
	for _, tc := range core12chainCases() {
		t.Run(tc.name, func(t *testing.T) {
			run := &core12chainRun{}
			opts := StreamTextOptions{
				Model:                 core12chainModel(run, tc.step1),
				Prompt:                "p",
				Tools:                 core12chainTools(run, tc.approve),
				StopWhen:              []StopCondition{StepCountIs(3)},
				ExperimentalTransform: tc.transforms,
				OnChunk:               core12chainOnChunk(run),
			}
			if tc.toolChoice != nil {
				opts.ToolChoice = *tc.toolChoice
			}
			r, err := StreamText(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			_ = r.ConsumeStream()
			core12checkChainRun(t, tc, run, r.Steps(), r.Err())
		})
	}
}

// A transform that panics, or a cancel while a transform holds the stream,
// leaves no tool running and the run ends with an error.
func TestCore12TransformChainPanicAndCancel(t *testing.T) {
	t.Run("panic", func(t *testing.T) {
		run := &core12chainRun{}
		r, err := StreamText(context.Background(), StreamTextOptions{
			Model:  core12chainModel(run, []provider.StreamChunk{core12call("1", "a", "x"), core12finish(types.FinishReasonToolCalls)}),
			Prompt: "p",
			Tools:  core12chainTools(run, false),
			ExperimentalTransform: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeToolCall {
					panic("transform boom")
				}
				return []provider.StreamChunk{c}
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = r.ConsumeStream()
		if r.Err() == nil {
			t.Error("Err() = nil after a transform panic")
		}
		run.mu.Lock()
		defer run.mu.Unlock()
		if len(run.executed) != 0 || len(run.approvals) != 0 {
			t.Errorf("executed %q, approvals %q after a transform panic", run.executed, run.approvals)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		run := &core12chainRun{}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r, err := StreamText(ctx, StreamTextOptions{
			Model:  core12chainModel(run, []provider.StreamChunk{core12call("1", "a", "x"), core12finish(types.FinishReasonToolCalls)}),
			Prompt: "p",
			Tools:  core12chainTools(run, false),
			ExperimentalTransform: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeToolCall {
					cancel()
				}
				return []provider.StreamChunk{c}
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			_ = r.ConsumeStream()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("watchdog: stream did not end after cancel")
		}
		if r.Err() == nil {
			t.Error("Err() = nil after cancel")
		}
		run.mu.Lock()
		defer run.mu.Unlock()
		if len(run.executed) != 0 || len(run.prompts) != 1 {
			t.Errorf("executed %q, model calls %d after cancel", run.executed, len(run.prompts))
		}
	})
}

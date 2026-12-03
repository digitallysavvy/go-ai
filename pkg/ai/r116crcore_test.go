package ai

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r116crcoreSandbox struct{ id string }

// PrepareStep returns an unset (typed nil) sandbox / runtime context: TS
// `prepareStepResult.experimental_sandbox ?? sandbox` keeps the step's own.
func TestR116crcorePrepareStepTypedNilKeepsStepValues(t *testing.T) {
	var nilSandbox *r116crcoreSandbox
	var nilCtx map[string]any
	var nilModel *testutil.MockLanguageModel
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var seenSandbox, seenCtx []any
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
					mu.Lock()
					seenSandbox = append(seenSandbox, o.ExperimentalSandbox)
					seenCtx = append(seenCtx, o.RuntimeContext)
					mu.Unlock()
					return "ok", nil
				}}
			call := types.ToolCall{ID: "1", ToolName: "t", Arguments: map[string]interface{}{}, RawArguments: `{}`}
			step := 0
			prepare := func(_ context.Context, _ PrepareStepOptions) PrepareStepOptions {
				return PrepareStepOptions{ExperimentalSandbox: nilSandbox, RuntimeContext: nilCtx, Model: nilModel}
			}
			sb := &r116crcoreSandbox{"caller"}
			rc := map[string]any{"role": "admin"}
			model := &testutil.MockLanguageModel{
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					mu.Lock()
					step++
					s := step
					mu.Unlock()
					if s <= 2 {
						return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
					}
					return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					mu.Lock()
					step++
					s := step
					mu.Unlock()
					if s <= 2 {
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeToolCall, ToolCall: &call},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}), nil
					}
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "done"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
				},
			}
			if mode == "generate" {
				_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool},
					StopWhen: []StopCondition{StepCountIs(4)}, ExperimentalSandbox: sb, RuntimeContext: rc, PrepareStep: prepare})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool},
					StopWhen: []StopCondition{StepCountIs(4)}, ExperimentalSandbox: sb, RuntimeContext: rc, PrepareStep: prepare})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := res.ReadAll(); err != nil {
					t.Fatal(err)
				}
			}
			if len(seenSandbox) != 2 {
				t.Fatalf("tool ran %d times", len(seenSandbox))
			}
			for i := range seenSandbox {
				if seenSandbox[i] != any(sb) {
					t.Errorf("step %d: the caller's sandbox was replaced by %#v", i+1, seenSandbox[i])
				}
				if m, _ := seenCtx[i].(map[string]any); m["role"] != "admin" {
					t.Errorf("step %d: the caller's runtime context was replaced by %#v", i+1, seenCtx[i])
				}
			}
		})
	}
}

// A clone aliases internally exactly where the original did, once the value is
// big enough for the memo (it starts after 2^16 visits, so ordinary values pay
// nothing for it); the padding makes the shared containers come after that.
func TestR116crcoreCloneKeepsSharing(t *testing.T) {
	shared := map[string]interface{}{"x": []interface{}{"y"}}
	holder := map[string]interface{}{"a": shared, "b": shared}
	list := make([]interface{}, 0, 70001)
	for i := 0; i < 70000; i++ {
		list = append(list, map[string]interface{}{"i": i})
	}
	list = append(list, holder)
	in := map[string]interface{}{"x": list}
	same := func(label string, a, b interface{}) {
		if reflect.ValueOf(a).Pointer() != reflect.ValueOf(b).Pointer() {
			t.Errorf("%s: the shared map was copied twice", label)
		}
		if reflect.ValueOf(a).Pointer() == reflect.ValueOf(shared).Pointer() {
			t.Errorf("%s: the copy is the original", label)
		}
	}
	last := func(v interface{}) map[string]interface{} {
		l := v.([]interface{})
		switch h := l[len(l)-1].(type) {
		case UIMessageChunk:
			return h
		default:
			return h.(map[string]interface{})
		}
	}
	ui := cloneUIValue(in).(UIMessageChunk)
	h := last(ui["x"])
	same("ui", h["a"], h["b"])
	ap := cloneApprovalJSON(in).(map[string]interface{})
	h = last(ap["x"])
	same("approval", h["a"], h["b"])
	sc := cloneSchemaMap(in)
	h = last(sc["x"])
	same("schema", h["a"], h["b"])
	if len(ui["x"].([]interface{})) != 70001 {
		t.Error("the clone lost an element")
	}
}

// A value whose JSON form expands shared values past the limit is not read as
// an object and is not marshalled by the messages converter.
func TestR116crcoreUIMessagesTooLarge(t *testing.T) {
	v := vboracle.Ladder("ptrN2", 40, 2)
	if _, ok := uiJSONObject(v); ok {
		t.Error("a ladder was read as an object")
	}
	if _, err := uiMessagesToJSONValue(v); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("uiMessagesToJSONValue err = %v", err)
	}
}

// A provider-routed tool whose provider options are a ladder fails the call
// with an error (before any request), not with no options.
func TestR116crcoreToolProviderOptionsLadderIsAnError(t *testing.T) {
	caller := types.Tool{Name: "caller", ExperimentalToolCaller: &types.ToolCallerDefinition{Type: types.ToolCallerTypeProvider}}
	callee := types.Tool{Name: "callee", ProviderOptions: vboracle.Ladder("ptrN2", 40, 2)}
	_, err := ResolveToolCallerConfiguration([]types.Tool{caller, callee}, ExperimentalToolCallers{"callee": {"caller"}})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
}

func r116crcoreUIMessagesCall(v any) adversarial.CallOutcome {
	out, err := uiMessagesToJSONValue(v)
	return adversarial.CallOutcome{Out: out, Err: err, Rejected: err != nil && strings.Contains(err.Error(), "too large once their shared values")}
}

// The budget model for the messages converter: the size check runs before the
// marshal.
func TestR116crcoreBudgetModelUIMessages(t *testing.T) {
	a := adversarial.BudgetAdapter{
		Name:      "ai.uiMessagesToJSONValue",
		Covers:    []string{"pkg/ai.uiMessagesToJSONValue"},
		Class:     adversarial.ClassMarshal,
		Weights:   adversarial.DefaultWeights,
		Positions: []adversarial.Position{{Name: "messages", Call: r116crcoreUIMessagesCall}},
		// an unencodable or non-finite member is an error of its own, not a rejection
		UnitsAtMost: true,
	}
	cfg := adversarial.StandardConfig(adversarial.ClassMarshal, adversarial.CostLight)
	adversarial.RunModel(t, a, r116budgetmodelEnv(), cfg).Report(t, a.Name)
}

// A PrepareStep result that brings over-limit options for a provider-routed
// tool fails the step with zero requests (generate and stream).
func TestR116crcorePrepareStepRoutedToolOptionsLadder(t *testing.T) {
	caller := types.Tool{Name: "caller", ExperimentalToolCaller: &types.ToolCallerDefinition{Type: types.ToolCallerTypeProvider}}
	bad := types.Tool{Name: "callee", ProviderOptions: vboracle.Ladder("ptrN2", 40, 2)}
	for _, mode := range []string{"generate", "stream"} {
		calls := 0
		model := &testutil.MockLanguageModel{
			DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				calls++
				return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}, nil
			},
			DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				calls++
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
			},
		}
		prepare := func(_ context.Context, _ PrepareStepOptions) PrepareStepOptions {
			return PrepareStepOptions{Tools: []types.Tool{caller, bad}}
		}
		callers := ExperimentalToolCallers{"callee": {"caller"}}
		var err error
		if mode == "generate" {
			_, err = GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{caller, {Name: "callee"}}, ExperimentalToolCallers: callers, PrepareStep: prepare})
		} else {
			var res *StreamTextResult
			res, err = StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{caller, {Name: "callee"}}, ExperimentalToolCallers: callers, PrepareStep: prepare})
			if err == nil {
				_, err = res.ReadAll()
			}
		}
		if err == nil || !strings.Contains(err.Error(), "too large") || calls != 0 {
			t.Errorf("%s: err=%v requests=%d", mode, err, calls)
		}
	}
}

package ai

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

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

// A clone aliases internally exactly where the original did, and a merge of
// the same pair twice is one merge.
func TestR116crcoreCloneKeepsSharing(t *testing.T) {
	shared := map[string]interface{}{"x": []interface{}{"y"}}
	in := map[string]interface{}{"a": shared, "b": shared, "c": map[string]interface{}{"x": 1}}
	out := cloneUIValue(in).(UIMessageChunk)
	a, b := out["a"].(UIMessageChunk), out["b"].(UIMessageChunk)
	if reflect.ValueOf(a).Pointer() != reflect.ValueOf(b).Pointer() {
		t.Error("the shared map was copied twice")
	}
	if reflect.ValueOf(a).Pointer() == reflect.ValueOf(shared).Pointer() {
		t.Error("the copy is the original")
	}
	approved := cloneApprovalJSON(in).(map[string]interface{})
	if reflect.ValueOf(approved["a"]).Pointer() != reflect.ValueOf(approved["b"]).Pointer() {
		t.Error("approval clone: the shared map was copied twice")
	}
	schemaIn := map[string]interface{}{"a": shared, "b": shared}
	schemaOut := cloneSchemaMap(schemaIn)
	if reflect.ValueOf(schemaOut["a"]).Pointer() != reflect.ValueOf(schemaOut["b"]).Pointer() {
		t.Error("schema clone: the shared map was copied twice")
	}
	merged := mergeUIMaps(map[string]interface{}{"p": shared, "q": shared}, map[string]interface{}{"p": map[string]interface{}{"z": 1}, "q": map[string]interface{}{"z": 1}})
	if merged["p"] == nil || merged["q"] == nil {
		t.Error("merge lost a key")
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

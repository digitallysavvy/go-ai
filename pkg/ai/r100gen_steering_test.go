package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Unit twins of ai/src/generate-text/steering.test.ts describe('watchInterrupt')
// (lines 380-463), over (*steeringRun).watchInterrupt.

func r100genStartRun(t *testing.T) (*Steering, *steeringRun) {
	t.Helper()
	steering := NewSteering()
	run, err := startSteeringRun(steering)
	if err != nil || run == nil {
		t.Fatalf("startSteeringRun: %v", err)
	}
	return steering, run
}

func TestR100genWatchInterruptCallsWatcherWhenInterruptingMessageArrives(t *testing.T) { // steering.test.ts:380
	steering, run := r100genStartRun(t)
	calls := 0
	run.watchInterrupt(func() { calls++ })
	steering.Steer("stop", WithSteerInterrupt())
	if calls != 1 {
		t.Fatalf("watcher calls = %d, want 1", calls)
	}
	if !run.hasPendingMessages() {
		t.Fatal("the interrupting message must stay pending")
	}
}

func TestR100genWatchInterruptIgnoresPlainSteerAndQueue(t *testing.T) { // steering.test.ts:392
	steering, run := r100genStartRun(t)
	calls := 0
	run.watchInterrupt(func() { calls++ })
	steering.Steer("later")
	steering.Queue("after the task", WithSteerID("queued"))
	if calls != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls)
	}
}

func TestR100genWatchInterruptNewWatcherCalledForEarlierInterrupt(t *testing.T) { // steering.test.ts:404
	steering, run := r100genStartRun(t)
	calls := 0
	steering.Steer("stop", WithSteerInterrupt())
	run.watchInterrupt(func() { calls++ })
	if calls != 1 {
		t.Fatalf("watcher calls = %d, want 1 (right away)", calls)
	}
}

func TestR100genWatchInterruptForgetsInterruptOnceMessagesTaken(t *testing.T) { // steering.test.ts:415
	steering, run := r100genStartRun(t)
	calls := 0
	steering.Steer("stop", WithSteerInterrupt())
	run.takeMessages()
	run.watchInterrupt(func() { calls++ })
	if calls != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls)
	}
}

func TestR100genWatchInterruptStoppedWatcherNotCalled(t *testing.T) { // steering.test.ts:427
	steering, run := r100genStartRun(t)
	calls := 0
	stop := run.watchInterrupt(func() { calls++ })
	stop()
	steering.Steer("stop", WithSteerInterrupt())
	if calls != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls)
	}
}

func TestR100genWatchInterruptEachWatcherAtMostOnce(t *testing.T) { // steering.test.ts:439
	steering, run := r100genStartRun(t)
	calls := 0
	run.watchInterrupt(func() { calls++ })
	steering.Steer("stop", WithSteerInterrupt())
	steering.Steer("stop again", WithSteerInterrupt())
	if calls != 1 {
		t.Fatalf("watcher calls = %d, want 1", calls)
	}
}

func TestR100genWatchInterruptSameIDDoesNotInterrupt(t *testing.T) { // steering.test.ts:451
	steering, run := r100genStartRun(t)
	steering.Steer("stop", WithSteerID("steer-1"))
	calls := 0
	run.watchInterrupt(func() { calls++ })
	steering.Steer("stop", WithSteerID("steer-1"), WithSteerInterrupt())
	if calls != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls)
	}
}

func TestR100genWatchInterruptNotAfterRunEnded(t *testing.T) { // steering.test.ts:463
	steering, run := r100genStartRun(t)
	calls := 0
	run.watchInterrupt(func() { calls++ })
	run.end(SteeringFinished)
	outcome := waitOutcome(t, steering.Steer("stop", WithSteerInterrupt()))
	if calls != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls)
	}
	if outcome.Delivered || outcome.Reason != SteeringFinished {
		t.Fatalf("outcome = %+v, want not delivered, finished", outcome)
	}
}

// Twin of ai/src/prompt/convert-to-language-model-prompt.test.ts:1709 'should
// collect the conversion warnings instead of logging them when warnings are
// passed'. The Go converter-level function is DeprecatedContentWarnings; core
// collects its warnings into the step warnings and routes them to OnWarning,
// never to the global logger.
func TestR100genConversionWarningsAreCollectedNotLogged(t *testing.T) {
	var imageData types.ToolResultOutput
	if err := json.Unmarshal([]byte(`{"type":"content","value":[{"type":"image-data","data":"dGVzdA==","mediaType":"image/png"}]}`), &imageData); err != nil {
		t.Fatal(err)
	}
	messages := []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.ImageContent{Image: []byte{0, 1, 2, 3}, MimeType: "image/png"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "toolCallId", ToolName: "toolName", Input: "{}"}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "toolCallId", ToolName: "toolName", Output: &imageData}}},
	}

	// Converter level.
	var converted []string
	for _, m := range messages {
		for _, w := range promptutils.DeprecatedContentWarnings(m) {
			if w.Type == "deprecated" {
				converted = append(converted, w.Setting)
			}
		}
	}
	want := []string{`"image" content part`, `"tool-result" content of type "image-data"`}
	if !reflect.DeepEqual(converted, want) {
		t.Fatalf("converter warnings = %q, want %q", converted, want)
	}

	// Core level: collected into the step, handed to OnWarning, not logged.
	var global int
	SetLogWarnings(func(LogWarningsOptions) { global++ })
	t.Cleanup(func() { SetLogWarnings(nil) })
	var scoped []string
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    portgenWarnModel(nil),
		Messages: messages,
		OnWarning: func(o LogWarningsOptions) {
			for _, w := range o.Warnings {
				scoped = append(scoped, w.Setting)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var collected []string
	for _, w := range result.Steps[0].Warnings {
		collected = append(collected, w.Setting)
	}
	if !reflect.DeepEqual(collected, want) || !reflect.DeepEqual(scoped, want) || global != 0 {
		t.Fatalf("collected = %q, onWarning = %q, global = %d, want %q and 0", collected, scoped, global, want)
	}
}

// TS Array.isArray: any Go slice is a list answer value, whatever its element
// type ([]int64, []float32, []json.Number ...), not only []interface{},
// []string, []float64 and []int.
func TestR100genExtractionListValueAcceptsAnySliceType(t *testing.T) {
	fields := map[string]provider.ExtractionField{"n": {Type: provider.ExtractionFieldList, Items: "number"}}
	state := []provider.DecisionStatePart{provider.DecisionTextPart("a b")}
	for name, value := range map[string]interface{}{
		"int64":   []int64{1, 2},
		"float32": []float32{1.5},
		"uint8s":  []uint16{3},
	} {
		answers := map[string]provider.ExtractionAnswer{"n": {Type: provider.ExtractionFieldList, Value: value}}
		if err := validateExtractionAnswers(fields, nil, state, answers); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A byte slice is a Uint8Array in TS, not an array.
	bad := map[string]provider.ExtractionAnswer{"n": {Type: provider.ExtractionFieldList, Value: []byte{1, 2}}}
	if err := validateExtractionAnswers(fields, nil, state, bad); err == nil {
		t.Error("[]byte must not be a list")
	}
	// An empty typed list normalizes to null like an empty []interface{}.
	empty := normalizeExtractionAnswers(map[string]provider.ExtractionAnswer{"n": {Type: provider.ExtractionFieldList, Value: []int64{}}})
	if empty["n"].Value != nil {
		t.Errorf("empty typed list value = %#v, want nil", empty["n"].Value)
	}
}

// CR r100 stream -> gen: a system message that an earlier PrepareStep returned
// stays in the messages of later steps and must not fail them (TS checks
// system messages only in the call's own prompt).
func TestR100genPreparedSystemMessageSurvivesIntoLaterSteps(t *testing.T) {
	calls := 0
	model := &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}, RawArguments: "{}"}}}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(3)},
		PrepareStep: func(ctx context.Context, o PrepareStepOptions) PrepareStepOptions {
			if o.StepNumber == 0 {
				return integPort2SystemPrepareStep(ctx, o)
			}
			return PrepareStepOptions{}
		},
	})
	if err != nil || calls != 2 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

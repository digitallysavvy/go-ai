package telemetry

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102telStep(n int) types.StepResult {
	return types.StepResult{
		StepNumber:     n,
		RuntimeContext: map[string]interface{}{"apiKey": "secret", "keep": "kept"},
		ToolsContext: map[string]interface{}{
			"t":     map[string]interface{}{"token": "tool-secret", "keep": "kept"},
			"other": map[string]interface{}{"token": "other-secret"},
		},
	}
}

// TS restrictStepResult: the steps a root end or abort event carries hold
// only the included keys of their runtime and tools context, with one tools
// entry per tool; the caller's event and steps are not modified.
func TestR102telFilterEventRestrictsStepContexts(t *testing.T) {
	settings := &Options{
		IncludeRuntimeContext: map[string]bool{"keep": true},
		IncludeToolsContext:   map[string]map[string]bool{"t": {"keep": true}},
	}
	steps := []types.StepResult{r102telStep(0), r102telStep(1)}
	final := steps[1]
	wantRuntime := map[string]interface{}{"keep": "kept"}
	wantTools := map[string]interface{}{"t": map[string]interface{}{"keep": "kept"}, "other": map[string]interface{}{}}
	check := func(name string, got []types.StepResult) {
		t.Helper()
		if len(got) != 2 {
			t.Fatalf("%s: %d steps", name, len(got))
		}
		for _, s := range got {
			if !reflect.DeepEqual(s.RuntimeContext, wantRuntime) || !reflect.DeepEqual(s.ToolsContext, wantTools) {
				t.Errorf("%s: step %d contexts = %#v / %#v", name, s.StepNumber, s.RuntimeContext, s.ToolsContext)
			}
		}
	}
	end := FilterEvent(TelemetryFinishEvent{Steps: steps, FinalStep: &final}, settings)
	check("end", end.Steps)
	check("end final", []types.StepResult{*end.FinalStep, *end.FinalStep})
	abort := FilterEvent(TelemetryAbortEvent{Steps: steps}, settings)
	check("abort", abort.Steps)
	viaPointer := FilterEvent(&TelemetryAbortEvent{Steps: steps}, settings)
	check("abort pointer", viaPointer.Steps)

	// No options: every context is empty (TS includeRuntimeContext undefined).
	bare := FilterEvent(TelemetryAbortEvent{Steps: steps}, nil)
	for _, s := range bare.Steps {
		if len(s.RuntimeContext.(map[string]interface{})) != 0 || len(s.ToolsContext) != 0 {
			t.Errorf("no options: %#v / %#v", s.RuntimeContext, s.ToolsContext)
		}
	}
	// The originals are untouched.
	if steps[0].RuntimeContext.(map[string]interface{})["apiKey"] != "secret" || final.ToolsContext["t"].(map[string]interface{})["token"] != "tool-secret" {
		t.Error("caller's steps were modified")
	}
	// An event with no steps stays without steps.
	if got := FilterEvent(TelemetryAbortEvent{}, settings); got.Steps != nil {
		t.Errorf("steps = %#v", got.Steps)
	}
}

func TestR102telHideStepRuntimeContext(t *testing.T) {
	steps := []types.StepResult{r102telStep(0), r102telStep(1)}
	var e TelemetryFinishEvent
	e.SetEndFromSteps(steps, nil, "model")
	e.HideStepRuntimeContext()
	for _, s := range append([]types.StepResult{*e.FinalStep}, e.Steps...) {
		if len(s.RuntimeContext.(map[string]interface{})) != 0 {
			t.Errorf("runtime context = %#v", s.RuntimeContext)
		}
	}
	if steps[0].RuntimeContext.(map[string]interface{})["apiKey"] != "secret" {
		t.Error("caller's steps were modified")
	}
	// Sensitive runtime context beats an include list.
	got := RestrictStepContexts(steps, &Options{IncludeRuntimeContext: map[string]bool{"apiKey": true}}, true)
	if len(got[0].RuntimeContext.(map[string]interface{})) != 0 {
		t.Errorf("sensitive: %#v", got[0].RuntimeContext)
	}
}

// SetEndFromSteps copies the steps once per call: no sharing with the
// caller's slice, and the cost is linear in the number of steps.
func TestR102telSetEndFromStepsCopiesStepsOnce(t *testing.T) {
	steps := []types.StepResult{r102telStep(0), r102telStep(1)}
	var e TelemetryFinishEvent
	e.SetEndFromSteps(steps, nil, "")
	steps[0].StepNumber = 99
	if e.Steps[0].StepNumber != 0 {
		t.Error("the event shares the caller's steps slice")
	}
}

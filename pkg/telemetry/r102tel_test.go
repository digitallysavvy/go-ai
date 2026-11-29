package telemetry

import (
	"encoding/json"
	"reflect"
	"strings"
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

type r102telTypedBody struct {
	Model           string                 `json:"model"`
	ProviderOptions map[string]interface{} `json:"providerOptions"`
}

// Every shape a raw body can take in the new Request / Response /
// FinalResponse / Steps / FinalStep fields is redacted for gateway BYOK
// values: a map, a typed struct, a pointer to one, JSON text as string,
// []byte and json.RawMessage; and in every one of the five fields.
func TestR102telBodyShapesAreRedactedInEveryNewField(t *testing.T) {
	const secret = "r102tel-byok-secret"
	po := func() map[string]interface{} {
		return map[string]interface{}{"gateway": map[string]interface{}{"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": secret}}}}}
	}
	text := `{"model":"m","providerOptions":{"gateway":{"byok":{"openai":[{"apiKey":"` + secret + `"}]}}}}`
	bodies := map[string]interface{}{
		"map":     map[string]interface{}{"model": "m", "providerOptions": po()},
		"struct":  r102telTypedBody{Model: "m", ProviderOptions: po()},
		"pointer": &r102telTypedBody{Model: "m", ProviderOptions: po()},
		"string":  text,
		"bytes":   []byte(text),
		"raw":     json.RawMessage(text),
	}
	for name, body := range bodies {
		step := types.StepResult{Request: types.StepRequest{Body: body}, Response: types.StepResponse{Body: body}}
		events := map[string]interface{}{
			"step end":   TelemetryStepEndEvent{Request: step.Request, Response: step.Response},
			"root end":   TelemetryFinishEvent{Request: step.Request, FinalResponse: step.Response, Steps: []types.StepResult{step}, FinalStep: &step},
			"abort":      TelemetryAbortEvent{Steps: []types.StepResult{step}},
			"root (ptr)": &TelemetryFinishEvent{Request: step.Request, FinalResponse: step.Response, Steps: []types.StepResult{step}, FinalStep: &step},
		}
		for evName, ev := range events {
			var out interface{}
			switch e := ev.(type) {
			case TelemetryStepEndEvent:
				out = FilterEvent(e, nil)
			case TelemetryFinishEvent:
				out = FilterEvent(e, nil)
			case TelemetryAbortEvent:
				out = FilterEvent(e, nil)
			case *TelemetryFinishEvent:
				out = FilterEvent(e, nil)
			}
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), secret) {
				t.Errorf("%s body in %s leaked: %s", name, evName, b)
			}
		}
	}
}

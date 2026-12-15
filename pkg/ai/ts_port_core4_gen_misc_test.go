package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of generate-text.test.ts cases that had no Go test yet. Fixtures come
// from the r87cgen and r87cstreamb helpers.

func tsp4HelloGenModel() *testutil.MockLanguageModel { return r87cgenHello("Hello!") }

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > telemetry integrations > should call globally registered integration listeners
func TestTSPortCore4_GenTelemetryGlobalIntegrations(t *testing.T) {
	var events r87cstreambEvents
	r87cstreambGlobalIntegrations(t, &r87cstreambIntegration{rec: events.add, names: r87cstreambNames("onStart", "global-onStart", "onStepEnd", "global-onStepEnd", "onEnd", "global-onEnd")})
	if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: tsp4HelloGenModel(), Prompt: "test-input"}); err != nil {
		t.Fatal(err)
	}
	if got, want := events.get(), []string{"global-onStart", "global-onStepEnd", "global-onEnd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > telemetry integrations > should only call per-call integrations when both global and per-call integrations are provided
func TestTSPortCore4_GenTelemetryPerCallReplacesGlobal(t *testing.T) {
	var events r87cstreambEvents
	r87cstreambGlobalIntegrations(t, &r87cstreambIntegration{rec: events.add, names: r87cstreambNames("onStart", "global")})
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp4HelloGenModel(), Prompt: "test-input",
		Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{&r87cstreambIntegration{rec: events.add, names: r87cstreambNames("onStart", "per-call")}}},
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := events.get(), []string{"per-call"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > context > should include configured runtimeContext properties in telemetry
func TestTSPortCore4_GenTelemetryIncludedRuntimeContext(t *testing.T) {
	var got []interface{}
	settings := TelemetrySettings{
		IncludeRuntimeContext: map[string]bool{"requestId": true},
		Integrations:          []telemetry.TelemetryIntegration{r87cgenContextIntegration{got: &got}},
	}
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello, world!"), Prompt: "test-input",
		RuntimeContext: map[string]interface{}{"userId": "user-123", "requestId": "request-123"},
		Telemetry:      &settings,
	}); err != nil {
		t.Fatal(err)
	}
	r87cgenCheck(t, "runtimeContext", r87cgenRaw(t, got), `[{"requestId":"request-123"},{"requestId":"request-123"},{"requestId":"request-123"},{"requestId":"request-123"}]`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: sanitizes provider request URLs in results and step/end events
//
// Go idiom: the provider reports the request URL through GenerateResult.RequestURL
// (TS request.url); the TS check that the caller's request object is not
// mutated is the provider-side string, which Go values cannot alias.
func TestTSPortCore4_GenSanitizesRequestURLInStepAndEndEvents(t *testing.T) {
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		r := r87cgenResult(r87cgenText("hello"))
		r.RequestURL = r87genSecretURL
		return r, nil
	}}
	var stepReq, endReq GenerateStepRequest
	var callbackJSON []byte
	result, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model, Prompt: "hello",
		OnStepEndEvent: func(_ context.Context, e OnStepFinishEvent) { stepReq = e.Request },
		OnEndEvent:     func(_ context.Context, e OnFinishEvent) { endReq = e.Request },
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://model.example.test:8443"
	if result.FinalStep.Request.URL != want || result.Steps[0].Request.URL != want {
		t.Fatalf("final step %q, step %q, want %q", result.FinalStep.Request.URL, result.Steps[0].Request.URL, want)
	}
	if stepReq.URL != want || endReq.URL != want {
		t.Fatalf("onStepEnd request %q, onEnd request %q, want %q", stepReq.URL, endReq.URL, want)
	}
	callbackJSON, _ = json.Marshal([]interface{}{stepReq, endReq})
	if r87genSecretPattern.Match(callbackJSON) {
		t.Fatalf("callback requests leak the URL: %s", callbackJSON)
	}
}

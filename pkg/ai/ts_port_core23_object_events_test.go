//go:build tsportred

package ai

import (
	"context"
	"reflect"
	"testing"
)

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStart > should accept deprecated experimental_telemetry as an alias for telemetry
func TestTSPortCore23ObjectStartEventHasNoTelemetrySettings(t *testing.T) {
	enabled := true
	var ev ObjectOnStartEvent
	_, err := core23GenObj(t, core23ObjModel(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
		o.ExperimentalTelemetry = &TelemetrySettings{IsEnabled: &enabled, FunctionID: "deprecated-fn"}
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS: expect(startEvent).not.toHaveProperty('isEnabled') and ('functionId').
	for _, name := range []string{"IsEnabled", "FunctionID"} {
		if _, ok := reflect.TypeOf(ev).FieldByName(name); ok {
			t.Errorf("ObjectOnStartEvent carries telemetry setting %s; TS onStart event has none", name)
		}
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStart > should accept deprecated experimental_telemetry as an alias for telemetry
func TestTSPortCore23StreamObjectStartEventHasNoTelemetrySettings(t *testing.T) {
	enabled := true
	var ev ObjectOnStartEvent
	_, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.ExperimentalTelemetry = &TelemetrySettings{IsEnabled: &enabled, FunctionID: "deprecated-fn"}
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"IsEnabled", "FunctionID"} {
		if _, ok := reflect.TypeOf(ev).FieldByName(name); ok {
			t.Errorf("ObjectOnStartEvent carries telemetry setting %s; TS onStart event has none", name)
		}
	}
}

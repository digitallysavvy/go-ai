package telemetry

import (
	"context"
	"math"
	"reflect"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// enrichOf runs an EnrichSpan function through the production attribute
// sanitiser (TS sanitizeAttributes / selectAttributes) and returns the kept
// attributes by key.
func enrichOf(values map[string]interface{}) map[string]attribute.Value {
	enrich := func(context.Context, EnrichSpanOptions) map[string]interface{} { return values }
	got := map[string]attribute.Value{}
	for _, kv := range customSpanAttributes(context.Background(), enrich, nil, EnrichSpanOptions{}) {
		got[string(kv.Key)] = kv.Value
	}
	return got
}

func sanitized(v interface{}) (attribute.Value, bool) {
	kv, ok := enrichAttribute("k", v)
	return kv.Value, ok
}

type anyMap = map[string]interface{}

func strp(s string) *string { return &s }

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > returns scalar values unchanged
func TestTSPortSanitizeScalarsUnchanged(t *testing.T) {
	if v, ok := sanitized("text"); !ok || v.Type() != attribute.STRING || v.AsString() != "text" {
		t.Errorf("string = %v %v", v, ok)
	}
	if v, ok := sanitized(42.0); !ok || v.Type() != attribute.INT64 || v.AsInt64() != 42 {
		t.Errorf("number = %v %v", v, ok)
	}
	if v, ok := sanitized(true); !ok || v.Type() != attribute.BOOL || !v.AsBool() {
		t.Errorf("bool = %v %v", v, ok)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops non-finite scalar numbers
func TestTSPortSanitizeDropsNonFiniteScalars(t *testing.T) {
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if v, ok := sanitized(f); ok {
			t.Errorf("%v kept as %v", f, v)
		}
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > returns homogeneous primitive arrays unchanged
func TestTSPortSanitizeHomogeneousArrays(t *testing.T) {
	if v, ok := sanitized([]interface{}{"a", "b"}); !ok || !reflect.DeepEqual(v.AsStringSlice(), []string{"a", "b"}) {
		t.Errorf("strings = %v %v", v, ok)
	}
	if v, ok := sanitized([]interface{}{1.0, 2.0}); !ok || !reflect.DeepEqual(v.AsInt64Slice(), []int64{1, 2}) {
		t.Errorf("numbers = %v %v", v, ok)
	}
	if v, ok := sanitized([]interface{}{true, false}); !ok || !reflect.DeepEqual(v.AsBoolSlice(), []bool{true, false}) {
		t.Errorf("bools = %v %v", v, ok)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops numeric arrays containing non-finite values
func TestTSPortSanitizeDropsNonFiniteArrays(t *testing.T) {
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if v, ok := sanitized([]interface{}{1.0, f}); ok {
			t.Errorf("[1,%v] kept as %v", f, v)
		}
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops invalid entries from an otherwise homogeneous array
func TestTSPortSanitizeDropsInvalidEntries(t *testing.T) {
	v, ok := sanitized([]interface{}{"a", nil, anyMap{}, "b"})
	if !ok || !reflect.DeepEqual(v.AsStringSlice(), []string{"a", "b"}) {
		t.Errorf("got %v %v", v, ok)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops arrays with mixed primitive types
func TestTSPortSanitizeDropsMixedArrays(t *testing.T) {
	if v, ok := sanitized([]interface{}{"a", 1.0}); ok {
		t.Errorf("kept %v", v)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops arrays without any primitive entries
func TestTSPortSanitizeDropsArraysWithoutPrimitives(t *testing.T) {
	if v, ok := sanitized([]interface{}{nil, anyMap{}}); ok {
		t.Errorf("kept %v", v)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributeValue > drops empty arrays
func TestTSPortSanitizeDropsEmptyArrays(t *testing.T) {
	if v, ok := sanitized([]interface{}{}); ok {
		t.Errorf("kept %v", v)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributes > returns an empty object when attributes are undefined
func TestTSPortSanitizeAttributesUndefined(t *testing.T) {
	if got := enrichOf(nil); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/sanitize-attribute-value.test.ts :: sanitizeAttributes > keeps valid entries and drops ones that sanitize away
func TestTSPortSanitizeAttributesKeepsValid(t *testing.T) {
	got := enrichOf(anyMap{
		"keep":               []interface{}{"a", nil, "b"},
		"valid":              "text",
		"dropMixed":          []interface{}{"a", 1.0},
		"dropNonFinite":      math.NaN(),
		"dropNonFiniteArray": []interface{}{1.0, math.Inf(1)},
		"dropNull":           nil,
	})
	if len(got) != 2 || !reflect.DeepEqual(got["keep"].AsStringSlice(), []string{"a", "b"}) || got["valid"].AsString() != "text" {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/select-attributes.test.ts :: drops invalid array attribute entries
// The resolver closures of TS (input/output) have no Go form: EnrichSpan
// returns the resolved values, so the entries are sanitised as direct values.
func TestTSPortSelectDropsInvalidArrayEntries(t *testing.T) {
	got := enrichOf(anyMap{
		"keep":      []interface{}{"stop", nil, anyMap{}, "length"},
		"drop":      []interface{}{nil, anyMap{}},
		"dropMixed": []interface{}{"stop", 1.0},
		"input":     []interface{}{nil, anyMap{}, "input"},
		"output":    []interface{}{nil},
	})
	if len(got) != 2 || !reflect.DeepEqual(got["keep"].AsStringSlice(), []string{"stop", "length"}) ||
		!reflect.DeepEqual(got["input"].AsStringSlice(), []string{"input"}) {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/select-attributes.test.ts :: drops non-finite direct and resolver-produced numeric attributes
func TestTSPortSelectDropsNonFinite(t *testing.T) {
	got := enrichOf(anyMap{
		"finite":         1.0,
		"directNaN":      math.NaN(),
		"directInfinity": math.Inf(1),
		"directArray":    []interface{}{1.0, math.Inf(-1)},
		"inputNaN":       math.NaN(),
		"inputArray":     []interface{}{1.0, math.Inf(1)},
		"outputInfinity": math.Inf(-1),
		"outputArray":    []interface{}{1.0, math.NaN()},
	})
	if len(got) != 1 || got["finite"].AsInt64() != 1 {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/select-attributes.test.ts :: drops array attributes that serialize to empty OTLP AnyValues
func TestTSPortSelectDropsEmptyAnyValueArrays(t *testing.T) {
	if got := enrichOf(anyMap{"test.attribute": []interface{}{nil}}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

// legacyRoot runs one ai.generateText call through the legacy integration and
// returns the root span.
func legacyRoot(t *testing.T, settings *Settings, start TelemetryStartEvent, end TelemetryFinishEvent) []sdktrace.ReadOnlySpan {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	i := NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})
	start.OperationType, end.OperationType = "ai.generateText", "ai.generateText"
	start.Settings, end.Settings = settings, settings
	ctx := i.OnStart(context.Background(), start)
	i.OnEnd(ctx, end)
	return rec.Ended()
}

func withEnrich(s *Settings, values anyMap) *Settings {
	s.EnrichSpan = func(context.Context, EnrichSpanOptions) map[string]interface{} { return values }
	return s
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should return an empty object when telemetry is disabled
func TestTSPortSelectTelemetryDisabledRecordsNothing(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(false)}, anyMap{"key": "value"}),
		TelemetryStartEvent{Prompt: "hi"}, TelemetryFinishEvent{Text: "out"})
	if len(spans) != 0 {
		t.Errorf("spans = %d, want none", len(spans))
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should return attributes even when telemetry enablement is undefined
func TestTSPortSelectTelemetryUndefinedEnablement(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{}, anyMap{"key": "value"}), TelemetryStartEvent{}, TelemetryFinishEvent{})
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	if v, ok := attrValue(spans[0], "key"); !ok || v != "value" {
		t.Errorf("key = %v %v", v, ok)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should return attributes with simple values
func TestTSPortSelectTelemetrySimpleValues(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(true)}, anyMap{"string": "value", "number": 42.0, "boolean": true}),
		TelemetryStartEvent{}, TelemetryFinishEvent{})
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	for key, want := range map[string]interface{}{"string": "value", "number": int64(42), "boolean": true} {
		if v, ok := attrValue(spans[0], key); !ok || v != want {
			t.Errorf("%s = %v %v, want %v", key, v, ok, want)
		}
	}
}

func TestTSPortSelectTelemetryInputOutputGating(t *testing.T) {
	cases := []struct {
		name                   string
		inputs, outputs        *bool
		wantPrompt, wantOutput bool
	}{
		{"both default", nil, nil, true, true},
		{"inputs true", Bool(true), nil, true, true},
		{"inputs false", Bool(false), nil, false, true},
		{"outputs true", nil, Bool(true), true, true},
		{"outputs false", nil, Bool(false), true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := withEnrich(&Settings{IsEnabled: Bool(true), RecordInputs: tc.inputs, RecordOutputs: tc.outputs}, anyMap{"other": "other value"})
			spans := legacyRoot(t, settings, TelemetryStartEvent{PromptString: strp("input value")}, TelemetryFinishEvent{Text: "output value"})
			if len(spans) != 1 {
				t.Fatalf("spans = %d", len(spans))
			}
			_, gotPrompt := attrValue(spans[0], "ai.prompt")
			_, gotOutput := attrValue(spans[0], "ai.response.text")
			if gotPrompt != tc.wantPrompt || gotOutput != tc.wantOutput {
				t.Errorf("ai.prompt recorded=%v ai.response.text recorded=%v, want %v %v", gotPrompt, gotOutput, tc.wantPrompt, tc.wantOutput)
			}
			if v, ok := attrValue(spans[0], "other"); !ok || v != "other value" {
				t.Errorf("other = %v %v", v, ok)
			}
		})
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should handle input functions when recordInputs is true
func TestTSPortSelectTelemetryInputsTrue(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(true), RecordInputs: Bool(true)}, anyMap{"other": "other value"}),
		TelemetryStartEvent{PromptString: strp("input value")}, TelemetryFinishEvent{})
	v, ok := attrValue(spans[0], "ai.prompt")
	if !ok || v != `{"messages":[{"role":"user","content":"input value"}]}` {
		t.Errorf("ai.prompt = %v %v", v, ok)
	}
	if v, ok := attrValue(spans[0], "other"); !ok || v != "other value" {
		t.Errorf("other = %v %v", v, ok)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should not include input functions when recordInputs is false
func TestTSPortSelectTelemetryInputsFalse(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(true), RecordInputs: Bool(false)}, anyMap{"other": "other value"}),
		TelemetryStartEvent{PromptString: strp("input value"), System: "sys"}, TelemetryFinishEvent{})
	if _, ok := attrValue(spans[0], "ai.prompt"); ok {
		t.Error("ai.prompt recorded with recordInputs=false")
	}
	for _, kv := range spans[0].Attributes() {
		if s := kv.Value.String(); s == "input value" || s == "sys" {
			t.Errorf("input leaked through %s", kv.Key)
		}
	}
	if v, ok := attrValue(spans[0], "other"); !ok || v != "other value" {
		t.Errorf("other = %v %v", v, ok)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should handle output functions when recordOutputs is true
func TestTSPortSelectTelemetryOutputsTrue(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(true), RecordOutputs: Bool(true)}, anyMap{"other": "other value"}),
		TelemetryStartEvent{}, TelemetryFinishEvent{Text: "output value"})
	if v, ok := attrValue(spans[0], "ai.response.text"); !ok || v != "output value" {
		t.Errorf("ai.response.text = %v %v", v, ok)
	}
	if v, ok := attrValue(spans[0], "other"); !ok || v != "other value" {
		t.Errorf("other = %v %v", v, ok)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should not include output functions when recordOutputs is false
func TestTSPortSelectTelemetryOutputsFalse(t *testing.T) {
	spans := legacyRoot(t, withEnrich(&Settings{IsEnabled: Bool(true), RecordOutputs: Bool(false)}, anyMap{"other": "other value"}),
		TelemetryStartEvent{}, TelemetryFinishEvent{Text: "output value", Reasoning: "secret reasoning"})
	for _, kv := range spans[0].Attributes() {
		if s := kv.Value.String(); s == "output value" || s == "secret reasoning" {
			t.Errorf("output leaked through %s", kv.Key)
		}
	}
	if _, ok := attrValue(spans[0], "ai.response.text"); ok {
		t.Error("ai.response.text recorded with recordOutputs=false")
	}
	if v, ok := attrValue(spans[0], "other"); !ok || v != "other value" {
		t.Errorf("other = %v %v", v, ok)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should ignore undefined values
func TestTSPortSelectTelemetryIgnoresUndefined(t *testing.T) {
	got := enrichOf(anyMap{"defined": "value", "undefined": nil})
	if len(got) != 1 || got["defined"].AsString() != "value" {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should ignore input and output functions that return undefined
// A value an input or output function resolves to nothing is a nil EnrichSpan
// value; the integration's own input/output attributes are absent when the
// event carries no content (no recorded prompt is emitted for an empty one).
func TestTSPortSelectTelemetryUndefinedResolvers(t *testing.T) {
	got := enrichOf(anyMap{"input": nil, "output": nil, "other": "value"})
	if len(got) != 1 || got["other"].AsString() != "value" {
		t.Errorf("got %v", got)
	}
}

// TS: packages/otel/src/select-telemetry-attributes.test.ts :: should handle mixed attribute types correctly
func TestTSPortSelectTelemetryMixed(t *testing.T) {
	settings := withEnrich(&Settings{IsEnabled: Bool(true)}, anyMap{"simple": "value", "undefined": nil, "null": nil})
	spans := legacyRoot(t, settings, TelemetryStartEvent{PromptString: strp("input value")}, TelemetryFinishEvent{Text: "output value"})
	for key, want := range map[string]interface{}{"simple": "value", "ai.response.text": "output value"} {
		if v, ok := attrValue(spans[0], key); !ok || v != want {
			t.Errorf("%s = %v %v", key, v, ok)
		}
	}
	for _, key := range []string{"undefined", "null"} {
		if _, ok := attrValue(spans[0], key); ok {
			t.Errorf("%s recorded", key)
		}
	}
}

// TS: packages/otel/src/server-attributes.test.ts :: getServerAttributes > records only host and port from %s
func TestTSPortServerAttributesHostAndPort(t *testing.T) {
	for url, want := range map[string][]attribute.KeyValue{
		"https://model.example.test:8443/private/v1?key=secret#fragment": {attribute.String("server.address", "model.example.test"), attribute.Int("server.port", 8443)},
		"https://user:password@model.example.test/v1":                    {attribute.String("server.address", "model.example.test"), attribute.Int("server.port", 443)},
		"http://model.example.test/v1":                                   {attribute.String("server.address", "model.example.test"), attribute.Int("server.port", 80)},
		"https://[2001:db8::1]:8443/v1":                                  {attribute.String("server.address", "2001:db8::1"), attribute.Int("server.port", 8443)},
	} {
		if got := serverAttrs(url); !reflect.DeepEqual(got, want) {
			t.Errorf("serverAttrs(%q) = %v, want %v", url, got, want)
		}
	}
}

// TS: packages/otel/src/server-attributes.test.ts :: getServerAttributes > omits unknown or non-HTTP endpoints (%s)
func TestTSPortServerAttributesOmitted(t *testing.T) {
	for _, url := range []string{"", "/relative/path", "not a URL", "file:///etc/passwd", "data:text/plain,secret"} {
		if got := serverAttrs(url); len(got) != 0 {
			t.Errorf("serverAttrs(%q) = %v, want none", url, got)
		}
	}
}

// ---- record-span

type spanProbe struct {
	rec *tracetest.SpanRecorder
	tr  trace.Tracer
}

func newSpanProbe(t *testing.T) spanProbe {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return spanProbe{rec, tp.Tracer("record-span")}
}

// TS: packages/otel/src/record-span.test.ts :: recordSpan > should execute the function and return its result
func TestTSPortRecordSpanReturnsResult(t *testing.T) {
	p := newSpanProbe(t)
	got, err := RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span", Attributes: []attribute.KeyValue{attribute.String("key", "value")}, EndWhenDone: true},
		func(context.Context, trace.Span) (string, error) { return "test-result", nil })
	if err != nil || got != "test-result" {
		t.Fatalf("got %q, %v", got, err)
	}
	spans := p.rec.Ended()
	if len(spans) != 1 || spans[0].Name() != "test-span" || !reflect.DeepEqual(spans[0].Attributes(), []attribute.KeyValue{attribute.String("key", "value")}) {
		t.Errorf("spans = %v", spans)
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordSpan > should end span when endWhenDone is true (default)
// Go's zero value of EndWhenDone is false, so the TS default is spelled out.
func TestTSPortRecordSpanEndsWhenDone(t *testing.T) {
	p := newSpanProbe(t)
	_, _ = RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span", EndWhenDone: true},
		func(context.Context, trace.Span) (string, error) { return "result", nil })
	if len(p.rec.Started()) != 1 || len(p.rec.Ended()) != 1 {
		t.Errorf("started %d ended %d, want 1 and 1", len(p.rec.Started()), len(p.rec.Ended()))
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordSpan > should not end span when endWhenDone is false
func TestTSPortRecordSpanLeavesSpanOpen(t *testing.T) {
	p := newSpanProbe(t)
	_, _ = RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span"},
		func(context.Context, trace.Span) (string, error) { return "result", nil })
	if len(p.rec.Started()) != 1 || len(p.rec.Ended()) != 0 {
		t.Errorf("started %d ended %d, want 1 and 0", len(p.rec.Started()), len(p.rec.Ended()))
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordSpan > should record error and end span on exception
func TestTSPortRecordSpanRecordsErrorAndEnds(t *testing.T) {
	p := newSpanProbe(t)
	boom := errorString("Test error")
	_, err := RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span"},
		func(context.Context, trace.Span) (string, error) { return "", boom })
	if err != boom {
		t.Fatalf("err = %v", err)
	}
	spans := p.rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("ended = %d", len(spans))
	}
	s := spans[0]
	if s.Status().Code != codes.Error || s.Status().Description != "Test error" || len(s.Events()) != 1 || s.Events()[0].Name != "exception" {
		t.Errorf("status %v events %v", s.Status(), s.Events())
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

// TS: packages/otel/src/record-span.test.ts :: recordSpan > should support async attributes
// A Go caller resolves attributes before the call; they are recorded as given.
func TestTSPortRecordSpanAttributes(t *testing.T) {
	p := newSpanProbe(t)
	_, _ = RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span", Attributes: []attribute.KeyValue{attribute.String("async", "attribute")}, EndWhenDone: true},
		func(context.Context, trace.Span) (string, error) { return "result", nil })
	spans := p.rec.Ended()
	if len(spans) != 1 || !reflect.DeepEqual(spans[0].Attributes(), []attribute.KeyValue{attribute.String("async", "attribute")}) {
		t.Errorf("spans = %v", spans)
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordErrorOnSpan > should record exception for Error instances
func TestTSPortRecordErrorOnSpanRecordsException(t *testing.T) {
	p := newSpanProbe(t)
	boom := errorString("Test error")
	_, err := RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span"},
		func(_ context.Context, span trace.Span) (string, error) {
			RecordErrorOnSpan(span, boom)
			return "", boom
		})
	if err != boom {
		t.Fatalf("err = %v", err)
	}
	s := p.rec.Ended()[0]
	if len(s.Events()) != 2 || s.Status().Code != codes.Error || s.Status().Description != "Test error" {
		t.Errorf("events %d status %v", len(s.Events()), s.Status())
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordErrorOnSpan > should set error status for non-Error exceptions
// A Go error is always an error value; the closest case is an error with no
// message, which still ends the span with the error status.
func TestTSPortRecordErrorOnSpanStatusOnly(t *testing.T) {
	p := newSpanProbe(t)
	_, _ = RecordSpan(context.Background(), p.tr, SpanOptions{Name: "test-span"},
		func(_ context.Context, span trace.Span) (string, error) {
			err := errorString("string error")
			RecordErrorOnSpan(span, err)
			return "", err
		})
	if s := p.rec.Ended()[0]; s.Status().Code != codes.Error {
		t.Errorf("status %v", s.Status())
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordErrorOnSpan > should record the HTTP status code from an API call error
func TestTSPortRecordErrorOnSpanAPICallStatus(t *testing.T) {
	p := newSpanProbe(t)
	_, span := p.tr.Start(context.Background(), "test-span")
	RecordErrorOnSpan(span, providererrors.NewProviderError("p", 400, "bad", "Bad request", nil))
	span.End()
	v, ok := attrValue(p.rec.Ended()[0], "http.response.status_code")
	if !ok || v != int64(400) || len(p.rec.Ended()[0].Attributes()) != 1 {
		t.Errorf("attrs = %v", p.rec.Ended()[0].Attributes())
	}
}

// TS: packages/otel/src/record-span.test.ts :: recordErrorOnSpan > should record the HTTP status code from the last retry error
func TestTSPortRecordErrorOnSpanRetryStatus(t *testing.T) {
	p := newSpanProbe(t)
	_, span := p.tr.Start(context.Background(), "test-span")
	last := providererrors.NewProviderError("p", 429, "rate", "Too many requests", nil)
	RecordErrorOnSpan(span, &providererrors.RetryError{Message: "Retries exhausted", LastError: last})
	span.End()
	v, ok := attrValue(p.rec.Ended()[0], "http.response.status_code")
	if !ok || v != int64(429) || len(p.rec.Ended()[0].Attributes()) != 1 {
		t.Errorf("attrs = %v", p.rec.Ended()[0].Attributes())
	}
}

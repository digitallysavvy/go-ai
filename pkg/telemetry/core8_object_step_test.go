package telemetry

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// core8LifecycleRecorder implements every telemetry hook Go has and records
// each call by its TS name.
type core8LifecycleRecorder struct {
	NoopTelemetryIntegration
	mu    sync.Mutex
	calls map[string]int
}

func (r *core8LifecycleRecorder) add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.calls == nil {
		r.calls = map[string]int{}
	}
	r.calls[name]++
}

func (r *core8LifecycleRecorder) OnStart(ctx context.Context, _ TelemetryStartEvent) context.Context {
	r.add("onStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnStepStart(ctx context.Context, _ TelemetryStepStartEvent) context.Context {
	r.add("onStepStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnLanguageModelCallStart(ctx context.Context, _ LanguageModelCallStartEvent) context.Context {
	r.add("onLanguageModelCallStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnLanguageModelCallEnd(context.Context, LanguageModelCallEndEvent) {
	r.add("onLanguageModelCallEnd")
}
func (r *core8LifecycleRecorder) OnToolExecutionStart(ctx context.Context, _ TelemetryToolCallStartEvent) context.Context {
	r.add("onToolExecutionStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnToolExecutionEnd(context.Context, TelemetryToolCallFinishEvent) {
	r.add("onToolExecutionEnd")
}
func (r *core8LifecycleRecorder) OnStepEnd(context.Context, TelemetryStepEndEvent) {
	r.add("onStepEnd")
}
func (r *core8LifecycleRecorder) OnObjectStepStart(ctx context.Context, _ ObjectStepStartEvent) context.Context {
	r.add("onObjectStepStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnObjectStepEnd(context.Context, ObjectStepEndEvent) {
	r.add("onObjectStepEnd")
}
func (r *core8LifecycleRecorder) OnEmbedStart(context.Context, EmbeddingModelCallStartEvent) {
	r.add("onEmbedStart")
}
func (r *core8LifecycleRecorder) OnEmbedEnd(context.Context, EmbeddingModelCallEndEvent) {
	r.add("onEmbedEnd")
}
func (r *core8LifecycleRecorder) OnRerankStart(context.Context, RerankingModelCallStartEvent) {
	r.add("onRerankStart")
}
func (r *core8LifecycleRecorder) OnRerankEnd(context.Context, RerankingModelCallEndEvent) {
	r.add("onRerankEnd")
}
func (r *core8LifecycleRecorder) OnDecideStart(ctx context.Context, _ DecideStartEvent) context.Context {
	r.add("experimental_onDecideStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnDecisionModelCallStart(context.Context, DecisionModelCallStartEvent) {
	r.add("experimental_onDecisionModelCallStart")
}
func (r *core8LifecycleRecorder) OnDecisionModelCallEnd(context.Context, DecisionModelCallEndEvent) {
	r.add("experimental_onDecisionModelCallEnd")
}
func (r *core8LifecycleRecorder) OnDecideEnd(context.Context, DecideEndEvent) {
	r.add("experimental_onDecideEnd")
}
func (r *core8LifecycleRecorder) OnExtractStart(ctx context.Context, _ ExtractStartEvent) context.Context {
	r.add("experimental_onExtractStart")
	return ctx
}
func (r *core8LifecycleRecorder) OnExtractionModelCallStart(context.Context, ExtractionModelCallStartEvent) {
	r.add("experimental_onExtractionModelCallStart")
}
func (r *core8LifecycleRecorder) OnExtractionModelCallEnd(context.Context, ExtractionModelCallEndEvent) {
	r.add("experimental_onExtractionModelCallEnd")
}
func (r *core8LifecycleRecorder) OnExtractEnd(context.Context, ExtractEndEvent) {
	r.add("experimental_onExtractEnd")
}
func (r *core8LifecycleRecorder) OnEnd(context.Context, TelemetryFinishEvent) { r.add("onEnd") }
func (r *core8LifecycleRecorder) OnAbort(context.Context, TelemetryAbortEvent) {
	r.add("onAbort")
}
func (r *core8LifecycleRecorder) OnError(context.Context, TelemetryErrorEvent) { r.add("onError") }

// Partial port of the TS case "createTelemetryDispatcher > works with all
// lifecycle methods" (create-telemetry-dispatcher.test.ts). It is not credited
// in the case map: the TS case also exercises the stream-transcription hooks,
// which Go does not have, so the row stays missing until Go has them.
//
// Every lifecycle method Go dispatches reaches an integration that implements
// it exactly once. Not in Go: experimental_onStreamTranscriptionStart / End
// (Go has no streaming transcription telemetry yet).
func TestCore8DispatcherWorksWithAllLifecycleMethods(t *testing.T) {
	rec := &core8LifecycleRecorder{}
	s := &Options{IsEnabled: Bool(true), Integrations: []TelemetryIntegration{rec}}
	ctx := context.Background()
	FireOnStart(ctx, TelemetryStartEvent{Settings: s})
	FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: s})
	FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: s})
	FireOnLanguageModelCallEnd(ctx, LanguageModelCallEndEvent{Settings: s})
	FireOnToolCallStart(ctx, TelemetryToolCallStartEvent{Settings: s})
	FireOnToolCallFinish(ctx, TelemetryToolCallFinishEvent{Settings: s})
	FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: s})
	FireOnObjectStepStart(ctx, ObjectStepStartEvent{Settings: s})
	FireOnObjectStepEnd(ctx, ObjectStepEndEvent{Settings: s})
	FireOnEmbedStart(ctx, EmbeddingModelCallStartEvent{Settings: s})
	FireOnEmbedEnd(ctx, EmbeddingModelCallEndEvent{Settings: s})
	FireOnRerankStart(ctx, RerankingModelCallStartEvent{Settings: s})
	FireOnRerankEnd(ctx, RerankingModelCallEndEvent{Settings: s})
	FireOnDecideStart(ctx, DecideStartEvent{Settings: s})
	FireOnDecisionModelCallStart(ctx, DecisionModelCallStartEvent{Settings: s})
	FireOnDecisionModelCallEnd(ctx, DecisionModelCallEndEvent{DecisionModelCallStartEvent: DecisionModelCallStartEvent{Settings: s}})
	FireOnDecideEnd(ctx, DecideEndEvent{DecideStartEvent: DecideStartEvent{Settings: s}})
	FireOnExtractStart(ctx, ExtractStartEvent{Settings: s})
	FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: s})
	FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: s}})
	FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: ExtractStartEvent{Settings: s}})
	FireOnEnd(ctx, TelemetryFinishEvent{Settings: s})
	FireOnAbort(ctx, TelemetryAbortEvent{Settings: s})
	FireOnError(ctx, TelemetryErrorEvent{Settings: s})

	want := []string{
		"onStart", "onStepStart", "onLanguageModelCallStart", "onLanguageModelCallEnd",
		"onToolExecutionStart", "onToolExecutionEnd", "onStepEnd", "onObjectStepStart",
		"onObjectStepEnd", "onEmbedStart", "onEmbedEnd", "onRerankStart", "onRerankEnd",
		"experimental_onDecideStart", "experimental_onDecisionModelCallStart",
		"experimental_onDecisionModelCallEnd", "experimental_onDecideEnd",
		"experimental_onExtractStart", "experimental_onExtractionModelCallStart",
		"experimental_onExtractionModelCallEnd", "experimental_onExtractEnd",
		"onEnd", "onAbort", "onError",
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, name := range want {
		if rec.calls[name] != 1 {
			t.Errorf("%s called %d times, want once", name, rec.calls[name])
		}
	}
	if len(rec.calls) != len(want) {
		t.Errorf("calls = %v, want only %v", rec.calls, want)
	}
}

// An integration without the object step hooks keeps compiling and gets no
// object step event; one with them gets the filtered event with AIVersion,
// and the context it returns; a disabled call reaches nobody.
func TestCore8ObjectStepDispatch(t *testing.T) {
	type ctxKey struct{}
	rec := &core8LifecycleRecorder{}
	var plain TelemetryIntegration = NoopTelemetryIntegration{}
	if _, ok := plain.(ObjectStepStartHandler); ok {
		t.Fatal("NoopTelemetryIntegration implements ObjectStepStartHandler")
	}
	var got ObjectStepStartEvent
	marker := &core8ObjectStepCapture{onStart: func(ctx context.Context, e ObjectStepStartEvent) context.Context {
		got = e
		return context.WithValue(ctx, ctxKey{}, "inner")
	}}
	s := &Options{IsEnabled: Bool(true), Integrations: []TelemetryIntegration{plain, rec, marker}}
	ctx := FireOnObjectStepStart(context.Background(), ObjectStepStartEvent{Settings: s, CallID: "c1", AIVersion: "caller"})
	if ctx.Value(ctxKey{}) != "inner" {
		t.Error("FireOnObjectStepStart did not return the integration's context")
	}
	if got.CallID != "c1" || got.AIVersion == "" || got.AIVersion == "caller" {
		t.Errorf("event = %+v, want CallID c1 and the SDK version", got)
	}
	FireOnObjectStepEnd(context.Background(), ObjectStepEndEvent{Settings: s, CallID: "c1"})
	off := &Options{IsEnabled: Bool(false), Integrations: []TelemetryIntegration{rec}}
	FireOnObjectStepStart(context.Background(), ObjectStepStartEvent{Settings: off})
	FireOnObjectStepEnd(context.Background(), ObjectStepEndEvent{Settings: off})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.calls["onObjectStepStart"] != 1 || rec.calls["onObjectStepEnd"] != 1 {
		t.Errorf("calls = %v, want one object step start and end", rec.calls)
	}
}

type core8ObjectStepCapture struct {
	NoopTelemetryIntegration
	onStart func(context.Context, ObjectStepStartEvent) context.Context
	onEnd   func(ObjectStepEndEvent)
}

func (c *core8ObjectStepCapture) OnObjectStepStart(ctx context.Context, e ObjectStepStartEvent) context.Context {
	if c.onStart != nil {
		return c.onStart(ctx, e)
	}
	return ctx
}

func (c *core8ObjectStepCapture) OnObjectStepEnd(_ context.Context, e ObjectStepEndEvent) {
	if c.onEnd != nil {
		c.onEnd(e)
	}
}

// core8ObjectStepFieldClass classifies every field of the object step
// events: what the recording flags and credential redaction do to it. A new
// field fails TestCore8ObjectStepRedactionFailsClosed until it is classified
// here and the filter handles it.
var core8ObjectStepFieldClass = map[string]string{
	"ObjectStepStartEvent.Settings":        "meta",
	"ObjectStepStartEvent.CallID":          "meta",
	"ObjectStepStartEvent.OperationType":   "meta",
	"ObjectStepStartEvent.StepNumber":      "meta",
	"ObjectStepStartEvent.ModelProvider":   "meta",
	"ObjectStepStartEvent.ModelID":         "meta",
	"ObjectStepStartEvent.ProviderOptions": "input",
	"ObjectStepStartEvent.Headers":         "credential",
	"ObjectStepStartEvent.PromptMessages":  "input",
	"ObjectStepStartEvent.System":          "input",
	"ObjectStepStartEvent.AIVersion":       "meta",
	"ObjectStepEndEvent.Settings":          "meta",
	"ObjectStepEndEvent.CallID":            "meta",
	"ObjectStepEndEvent.OperationType":     "meta",
	"ObjectStepEndEvent.StepNumber":        "meta",
	"ObjectStepEndEvent.ModelProvider":     "meta",
	"ObjectStepEndEvent.ModelID":           "meta",
	"ObjectStepEndEvent.FinishReason":      "meta",
	"ObjectStepEndEvent.Usage":             "meta",
	"ObjectStepEndEvent.ObjectText":        "output",
	"ObjectStepEndEvent.Reasoning":         "output",
	"ObjectStepEndEvent.Warnings":          "meta",
	"ObjectStepEndEvent.Request":           "body",
	"ObjectStepEndEvent.Response":          "body",
	"ObjectStepEndEvent.ProviderMetadata":  "either",
	"ObjectStepEndEvent.MsToFirstChunk":    "meta",
	"ObjectStepEndEvent.AIVersion":         "meta",
}

// The object step events are filtered like every other event: inputs and
// outputs are removed when their flag is off, provider metadata and bodies
// when either is, credentials always. Every field is classified (fails
// closed on a new field).
func TestCore8ObjectStepRedactionFailsClosed(t *testing.T) {
	var unclassified []string
	for _, rt := range []reflect.Type{reflect.TypeOf(ObjectStepStartEvent{}), reflect.TypeOf(ObjectStepEndEvent{})} {
		for i := 0; i < rt.NumField(); i++ {
			key := rt.Name() + "." + rt.Field(i).Name
			if _, ok := core8ObjectStepFieldClass[key]; !ok {
				unclassified = append(unclassified, key)
			}
		}
	}
	sort.Strings(unclassified)
	if len(unclassified) > 0 {
		t.Fatalf("unclassified object step event fields (add them to core8ObjectStepFieldClass and to the filter): %s", strings.Join(unclassified, ", "))
	}

	secret := "Bearer FAKE-token-EXAMPLE-0123456789"
	start := func(s *Options) ObjectStepStartEvent {
		return ObjectStepStartEvent{
			Settings: s, CallID: "c", OperationType: "ai.generateObject", ModelProvider: "p", ModelID: "m",
			ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"temperature": 1}},
			Headers:         map[string]string{"Authorization": secret, "X-Trace": "t"},
			PromptMessages:  []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "secret prompt"}}}},
			System:          "secret system",
		}
	}
	end := func(s *Options) ObjectStepEndEvent {
		ms := int64(5)
		return ObjectStepEndEvent{
			Settings: s, CallID: "c", OperationType: "ai.streamObject", ModelProvider: "p", ModelID: "m",
			FinishReason: "stop", ObjectText: `{"secret":1}`, Reasoning: "secret reasoning",
			Request:          types.StepRequest{URL: "https://api.example.com", Body: map[string]interface{}{"secret": "body"}},
			Response:         types.StepResponse{ID: "r", ModelID: "m2", Timestamp: time.Unix(1, 0), Body: map[string]interface{}{"secret": "body"}},
			ProviderMetadata: map[string]interface{}{"p": map[string]interface{}{"k": "v"}},
			MsToFirstChunk:   &ms,
		}
	}
	for _, tc := range []struct {
		name              string
		inputs, outputs   bool
		wantInputs        bool
		wantOutputs       bool
		wantMetaAndBodies bool
	}{
		{"all recorded", true, true, true, true, true},
		{"inputs hidden", false, true, false, true, false},
		{"outputs hidden", true, false, true, false, false},
		{"both hidden", false, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotStart ObjectStepStartEvent
			var gotEnd ObjectStepEndEvent
			c := &core8ObjectStepCapture{
				onStart: func(ctx context.Context, e ObjectStepStartEvent) context.Context { gotStart = e; return ctx },
				onEnd:   func(e ObjectStepEndEvent) { gotEnd = e },
			}
			s := &Options{IsEnabled: Bool(true), RecordInputs: Bool(tc.inputs), RecordOutputs: Bool(tc.outputs), Integrations: []TelemetryIntegration{c}}
			callerStart, callerEnd := start(s), end(s)
			FireOnObjectStepStart(context.Background(), callerStart)
			FireOnObjectStepEnd(context.Background(), callerEnd)

			if gotStart.Headers["Authorization"] == secret || gotStart.Headers["X-Trace"] != "t" {
				t.Errorf("headers = %v, want the credential redacted and the rest kept", gotStart.Headers)
			}
			if callerStart.Headers["Authorization"] != secret {
				t.Error("the caller's event was changed")
			}
			hasInputs := gotStart.System != "" || len(gotStart.PromptMessages) > 0 || len(gotStart.ProviderOptions) > 0
			if tc.wantInputs && (gotStart.System == "" || len(gotStart.PromptMessages) == 0 || len(gotStart.ProviderOptions) == 0) {
				t.Errorf("inputs removed while recorded: %+v", gotStart)
			}
			if !tc.wantInputs && hasInputs {
				t.Errorf("inputs kept while hidden: %+v", gotStart)
			}
			hasOutputs := gotEnd.ObjectText != "" || gotEnd.Reasoning != ""
			if tc.wantOutputs != hasOutputs {
				t.Errorf("outputs kept = %v, want %v: %+v", hasOutputs, tc.wantOutputs, gotEnd)
			}
			hasMeta := gotEnd.ProviderMetadata != nil || gotEnd.Request.Body != nil || gotEnd.Response.Body != nil
			if tc.wantMetaAndBodies != hasMeta {
				t.Errorf("provider metadata / bodies kept = %v, want %v: %+v", hasMeta, tc.wantMetaAndBodies, gotEnd)
			}
			if gotEnd.Response.ID != "r" || gotEnd.Response.ModelID != "m2" || gotEnd.Request.URL != "https://api.example.com" ||
				gotEnd.MsToFirstChunk == nil || gotStart.CallID != "c" || gotEnd.FinishReason != "stop" {
				t.Errorf("metadata changed: start %+v end %+v", gotStart, gotEnd)
			}
			if callerEnd.ObjectText == "" || callerEnd.ProviderMetadata == nil {
				t.Error("the caller's end event was changed")
			}
		})
	}
}

// StepStartEvent / StepEndEvent give the step events object calls fired
// before v0.6.0 (the migration path for an integration that used them).
func TestCore8ObjectStepToStepEvents(t *testing.T) {
	ms := int64(7)
	ts := time.Unix(3, 0)
	s := &Options{}
	st := ObjectStepStartEvent{Settings: s, CallID: "c", OperationType: "ai.generateObject", ModelProvider: "p", ModelID: "m",
		PromptMessages: []types.Message{{Role: types.RoleUser}}, System: "sys", AIVersion: "v"}.StepStartEvent()
	if st.Settings != s || st.CallID != "c" || st.OperationType != "ai.generateObject" || st.ModelProvider != "p" ||
		st.ModelID != "m" || len(st.PromptMessages) != 1 || st.System != "sys" || st.AIVersion != "v" {
		t.Errorf("StepStartEvent = %+v", st)
	}
	en := ObjectStepEndEvent{Settings: s, CallID: "c", OperationType: "ai.streamObject", FinishReason: "stop",
		Usage: TelemetryUsage{}, ObjectText: "{}", Reasoning: "r", ProviderMetadata: map[string]interface{}{"a": 1},
		Response: types.StepResponse{ID: "id", ModelID: "rm", Timestamp: ts}, MsToFirstChunk: &ms, AIVersion: "v"}.StepEndEvent()
	if en.CallID != "c" || en.OperationType != "ai.streamObject" || en.FinishReason != "stop" || en.Text != "{}" ||
		en.Reasoning != "" || en.ResponseID != "id" || en.ResponseModelID != "rm" || !en.ResponseTimestamp.Equal(ts) ||
		en.Performance.TimeToFirstOutputMs != &ms || en.ProviderMetadata == nil || en.AIVersion != "v" {
		t.Errorf("StepEndEvent = %+v", en)
	}
}

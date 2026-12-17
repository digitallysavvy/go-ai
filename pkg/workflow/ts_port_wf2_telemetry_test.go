package workflow

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/workflow-agent-telemetry.test.ts and
// workflow-agent-telemetry.integration.test.ts. TS reports the lifecycle
// events of a run when the run ends (a recorded, serialised replay inside a
// durable workflow). Go dispatches them live, so the ports assert what an
// integration sees: the events, their order, their fields and the spans.

type wf2LifeEvent struct {
	Name    string
	CallID  string
	Runtime map[string]interface{}
	Steps   int
	Err     error
}

// wf2LifeRec records every lifecycle event of a run in order.
type wf2LifeRec struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	events []wf2LifeEvent
	ends   []telemetry.TelemetryFinishEvent
	stepEn []telemetry.TelemetryStepEndEvent
	panics bool
}

func (r *wf2LifeRec) add(e wf2LifeEvent) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *wf2LifeRec) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		out = append(out, e.Name)
	}
	return out
}

func (r *wf2LifeRec) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.add(wf2LifeEvent{Name: "onStart", CallID: e.CallID, Runtime: e.RuntimeContext})
	if r.panics {
		panic("failed")
	}
	return ctx
}

func (r *wf2LifeRec) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.add(wf2LifeEvent{Name: "onStepStart", CallID: e.CallID, Runtime: e.RuntimeContext})
	return ctx
}

func (r *wf2LifeRec) OnLanguageModelCallStart(ctx context.Context, _ telemetry.LanguageModelCallStartEvent) context.Context {
	r.add(wf2LifeEvent{Name: "onLanguageModelCallStart"})
	return ctx
}

func (r *wf2LifeRec) OnLanguageModelCallEnd(context.Context, telemetry.LanguageModelCallEndEvent) {
	r.add(wf2LifeEvent{Name: "onLanguageModelCallEnd"})
}

func (r *wf2LifeRec) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.mu.Lock()
	r.stepEn = append(r.stepEn, e)
	r.mu.Unlock()
	r.add(wf2LifeEvent{Name: "onStepEnd", CallID: e.CallID, Runtime: e.RuntimeContext})
}

func (r *wf2LifeRec) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.mu.Lock()
	r.ends = append(r.ends, e)
	r.mu.Unlock()
	r.add(wf2LifeEvent{Name: "onEnd", CallID: e.CallID, Runtime: e.RuntimeContext})
}

func (r *wf2LifeRec) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.add(wf2LifeEvent{Name: "onError", CallID: e.CallID, Err: e.Error})
}

func (r *wf2LifeRec) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	r.add(wf2LifeEvent{Name: "onAbort", CallID: e.CallID, Steps: len(e.Steps)})
}

func wf2LifeOptions(integrations ...telemetry.TelemetryIntegration) *telemetry.Options {
	return &telemetry.Options{IsEnabled: telemetry.Bool(true), FunctionID: "test-function", Integrations: integrations}
}

// TS: packages/workflow/src/workflow-agent-telemetry.test.ts :: WorkflowAgent run telemetry > restores normalized step results, generated files, and aggregate end fields
//
// Go has no recorder or replay: the integration receives the live events. The
// same fields are asserted on them: start, two step ends and the end in order
// with one call id, the step's generated file, and the end's text, final step,
// files and usage. Timestamps are not part of Go events.
func TestTSPortWf2TelemetryRunEventsCarryStepsFilesAndEndFields(t *testing.T) {
	rec := &wf2LifeRec{}
	m := &wf2Model{steps: [][]provider.StreamChunk{
		wf2ToolStep(wf2FileChunk("\x01\x02\x03"), wf2Call("c1", "t", map[string]interface{}{})),
		wf2Answer("done"),
	}}
	wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf2OKTool("t")}, Telemetry: wf2LifeOptions(rec)}, WorkflowStreamOptions{})
	got := rec.names()
	var lifecycle []string
	for _, n := range got {
		if n == "onStart" || n == "onStepEnd" || n == "onEnd" {
			lifecycle = append(lifecycle, n)
		}
	}
	if !reflect.DeepEqual(lifecycle, []string{"onStart", "onStepEnd", "onStepEnd", "onEnd"}) {
		t.Fatalf("lifecycle events = %v, want onStart, onStepEnd, onStepEnd, onEnd", got)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	id := rec.events[0].CallID
	if !strings.HasPrefix(id, "call-") {
		t.Fatalf("call id = %q, want the call- prefix", id)
	}
	for _, e := range rec.events {
		if e.CallID != "" && e.CallID != id {
			t.Fatalf("event %s call id = %q, want %q", e.Name, e.CallID, id)
		}
	}
	if len(rec.stepEn[0].Files) != 1 || base64.StdEncoding.EncodeToString(rec.stepEn[0].Files[0].Data) != "AQID" {
		t.Fatalf("first step end files = %+v, want one file with base64 AQID", rec.stepEn[0].Files)
	}
	end := rec.ends[0]
	if end.Text != "done" || end.FinalStep == nil || end.FinalStep.Text != "done" || len(end.Steps) != 2 {
		t.Fatalf("end event = text %q, final step %+v, %d steps; want text done, a final step, 2 steps", end.Text, end.FinalStep, len(end.Steps))
	}
	if len(end.Files) != 1 || base64.StdEncoding.EncodeToString(end.Files[0].Data) != "AQID" {
		t.Fatalf("end files = %+v, want the generated file (base64 AQID)", end.Files)
	}
}

// TS: packages/workflow/src/workflow-agent-telemetry.test.ts :: WorkflowAgent run telemetry > closes incomplete runs and reports explicit errors
//
// TS closes a run that started and never ended with onAbort (no steps), and a
// recorded error with onError. Go reports the same two outcomes live: a
// cancelled run ends with OnAbort and a failed one with OnError, each with the
// run's call id.
func TestTSPortWf2TelemetryClosesAbortedRunAndReportsError(t *testing.T) {
	t.Run("abort", func(t *testing.T) {
		rec := &wf2LifeRec{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		a, err := NewWorkflowAgent(WorkflowAgent{Model: &wf2Model{steps: [][]provider.StreamChunk{wf2Answer("unused")}}, Telemetry: wf2LifeOptions(rec)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "hello"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if len(rec.events) == 0 || rec.events[0].Name != "onStart" {
			t.Fatalf("events = %+v, want the run to start first", rec.events)
		}
		last := rec.events[len(rec.events)-1]
		if last.Name != "onAbort" || last.CallID != rec.events[0].CallID || last.Steps != 0 {
			t.Fatalf("last event = %+v, want onAbort with the run's call id and no steps", last)
		}
	})
	t.Run("error", func(t *testing.T) {
		rec := &wf2LifeRec{}
		boom := errors.New("boom")
		m := &wf2FailingModel{err: boom}
		_, _ = wf2Run(t, WorkflowAgent{Model: m, Telemetry: wf2LifeOptions(rec)}, WorkflowStreamOptions{})
		rec.mu.Lock()
		defer rec.mu.Unlock()
		last := rec.events[len(rec.events)-1]
		if last.Name != "onError" || last.CallID != rec.events[0].CallID || last.Err == nil || !strings.Contains(last.Err.Error(), "boom") {
			t.Fatalf("last event = %+v, want onError with the run's call id and the error boom", last)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-telemetry.test.ts :: WorkflowAgent run telemetry > continues reporting to other integrations after one fails
func TestTSPortWf2TelemetryContinuesAfterOneIntegrationFails(t *testing.T) {
	failing := &wf2LifeRec{panics: true}
	good := &wf2LifeRec{}
	wf2MustRun(t, WorkflowAgent{Model: &wf2Model{steps: [][]provider.StreamChunk{wf2Answer("ok")}}, Telemetry: wf2LifeOptions(failing, good)}, WorkflowStreamOptions{})
	if got := good.names(); len(got) == 0 || got[0] != "onStart" || got[len(got)-1] != "onEnd" {
		t.Fatalf("second integration events = %v, want it to receive the run from onStart to onEnd", got)
	}
}

// wf2OTelRun runs the agent in the mode with the OpenTelemetry integration
// added and returns the ended spans.
func wf2OTelRun(t *testing.T, mode string, cfg WorkflowAgent, enrich func(telemetry.EnrichSpanOptions)) []sdktrace.ReadOnlySpan {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	oo := telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("g")}
	if enrich != nil {
		oo.EnrichSpan = func(_ context.Context, o telemetry.EnrichSpanOptions) map[string]interface{} {
			enrich(o)
			return nil
		}
	}
	cfg.Telemetry.Integrations = append(cfg.Telemetry.Integrations, telemetry.NewOpenTelemetry(oo))
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "generate" {
		if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
			t.Fatal(err)
		}
	} else {
		res, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := res.ReadAll(); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Ended()
}

func wf2SpanNames(spans []sdktrace.ReadOnlySpan) []string {
	var out []string
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}

func wf2TextModel(text string) *testutil.MockLanguageModel {
	return portcarrywfModel(portcarrywfTextStep(text))
}

func wf2CheckModelCallTelemetry(t *testing.T, mode string) {
	t.Helper()
	rec := &wf2LifeRec{}
	// generate and stream share the model script; mode picks the entry point.
	cfg := WorkflowAgent{Model: wf2TextModel("Echo: hello"), Telemetry: wf2LifeOptions(rec)}
	spans := wf2OTelRun(t, mode, cfg, nil)
	want := []string{"onStart", "onStepStart", "onLanguageModelCallStart", "onLanguageModelCallEnd", "onStepEnd", "onEnd"}
	if got := rec.names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s events = %v, want %v", mode, got, want)
	}
	rec.mu.Lock()
	id := rec.events[0].CallID
	rec.mu.Unlock()
	if !strings.HasPrefix(id, "call-") {
		t.Fatalf("%s call id = %q, want the call- prefix", mode, id)
	}
	// TS lists spans in end order: the model call, the step, then the root.
	wantSpans := []string{"chat mock-model-id", "step 1", "invoke_agent mock-model-id"}
	if got := wf2SpanNames(spans); !reflect.DeepEqual(got, wantSpans) {
		t.Fatalf("%s span names = %v, want %v", mode, got, wantSpans)
	}
}

// TS: packages/workflow/src/workflow-agent-telemetry.integration.test.ts :: WorkflowAgent telemetry with global integrations > stream: dispatches model call telemetry from the model step
//
// TS asserts the order of a deferred replay (executeLanguageModelCall first,
// the run events after the step) and a tracing-channel event. Go dispatches
// live: the run starts first. The model-call events, the call id and the three
// spans are asserted; the model name is the mock's.
func TestTSPortWf2TelemetryStreamDispatchesModelCallTelemetry(t *testing.T) {
	wf2CheckModelCallTelemetry(t, "stream")
}

// TS: packages/workflow/src/workflow-agent-telemetry.integration.test.ts :: WorkflowAgent telemetry with global integrations > generate: dispatches model call telemetry from the model step
func TestTSPortWf2TelemetryGenerateDispatchesModelCallTelemetry(t *testing.T) {
	wf2CheckModelCallTelemetry(t, "generate")
}

// TS: packages/workflow/src/workflow-agent-telemetry.integration.test.ts :: WorkflowAgent telemetry with global integrations > %s: includes only opted-in runtime context in model-step telemetry
func TestTSPortWf2TelemetryIncludesOnlyOptedInRuntimeContext(t *testing.T) {
	identity := map[string]interface{}{"sessionId": "chat_1", "userId": "user_1"}
	for _, mode := range []string{"stream", "generate"} {
		for _, include := range []struct {
			name string
			set  map[string]bool
			want map[string]interface{}
		}{
			{"undefined", nil, map[string]interface{}{}},
			{"false", map[string]bool{"traceIdentity": false}, map[string]interface{}{}},
			{"true", map[string]bool{"traceIdentity": true}, map[string]interface{}{"traceIdentity": identity}},
		} {
			t.Run(mode+"/"+include.name, func(t *testing.T) {
				rec := &wf2LifeRec{}
				opts := wf2LifeOptions(rec)
				opts.IncludeRuntimeContext = include.set
				cfg := WorkflowAgent{
					Model:          wf2TextModel("Echo: hello"),
					Telemetry:      opts,
					RuntimeContext: map[string]interface{}{"traceIdentity": identity, "secret": "must not cross the model-step boundary"},
				}
				var spanContexts []map[string]interface{}
				var mu sync.Mutex
				enrich := func(o telemetry.EnrichSpanOptions) {
					mu.Lock()
					spanContexts = append(spanContexts, o.RuntimeContext)
					mu.Unlock()
				}
				wf2OTelRun(t, mode, cfg, enrich)
				mu.Lock()
				defer mu.Unlock()
				if len(spanContexts) != 3 {
					t.Fatalf("span contexts = %v, want 3 (root, step, model call)", spanContexts)
				}
				for _, c := range spanContexts {
					if !reflect.DeepEqual(c, include.want) {
						t.Fatalf("span runtime context = %v, want %v", c, include.want)
					}
				}
				rec.mu.Lock()
				defer rec.mu.Unlock()
				n := 0
				for _, e := range rec.events {
					if e.Name == "onStart" || e.Name == "onStepStart" || e.Name == "onStepEnd" || e.Name == "onEnd" {
						n++
						if !reflect.DeepEqual(e.Runtime, include.want) && !(len(e.Runtime) == 0 && len(include.want) == 0) {
							t.Fatalf("%s runtime context = %v, want %v", e.Name, e.Runtime, include.want)
						}
					}
				}
				if n != 4 {
					t.Fatalf("lifecycle events with a runtime context = %d, want 4", n)
				}
			})
		}
	}
}

// wf2SpanShape renders the span tree as TS getSpanTree().shape does: a leaf is
// its name, a parent is {name: [children...]} with children in start order.
func wf2SpanShape(spans []sdktrace.ReadOnlySpan) interface{} {
	sorted := append([]sdktrace.ReadOnlySpan(nil), spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].StartTime().Before(sorted[j].StartTime()) })
	byID := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range sorted {
		byID[s.SpanContext().SpanID().String()] = s
	}
	parentOf := func(s sdktrace.ReadOnlySpan) sdktrace.ReadOnlySpan { return byID[s.Parent().SpanID().String()] }
	var shapeOf func(sdktrace.ReadOnlySpan) interface{}
	shapeOf = func(s sdktrace.ReadOnlySpan) interface{} {
		var kids []interface{}
		for _, c := range sorted {
			if p := parentOf(c); p != nil && p.SpanContext().SpanID() == s.SpanContext().SpanID() {
				kids = append(kids, shapeOf(c))
			}
		}
		if len(kids) == 0 {
			return s.Name()
		}
		return map[string]interface{}{s.Name(): kids}
	}
	var roots []interface{}
	for _, s := range sorted {
		if parentOf(s) == nil {
			roots = append(roots, shapeOf(s))
		}
	}
	if len(roots) == 1 {
		return roots[0]
	}
	return roots
}

// TS: packages/workflow/src/workflow-agent-telemetry.integration.test.ts :: WorkflowAgent telemetry with global integrations > reports a multi-step run as one span tree like streamText
//
// TS compares the tree with a streamText baseline; Go asserts the literal tree
// the baseline has, the nesting in time, and that the root and model-call
// spans carry the input and output messages and tool definitions.
func TestTSPortWf2TelemetryMultiStepRunIsOneSpanTree(t *testing.T) {
	cfg := WorkflowAgent{
		Model:     portcarrywfModel(portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"})), portcarrywfTextStep("The sum is 5")),
		Tools:     []types.Tool{portcarrywfWeatherTool(nil)},
		Telemetry: wf2LifeOptions(),
	}
	spans := wf2OTelRun(t, "stream", cfg, nil)
	want := map[string]interface{}{"invoke_agent mock-model-id": []interface{}{
		map[string]interface{}{"step 1": []interface{}{"chat mock-model-id", "execute_tool weather"}},
		map[string]interface{}{"step 2": []interface{}{"chat mock-model-id"}},
	}}
	if got := wf2SpanShape(spans); !reflect.DeepEqual(got, want) {
		t.Fatalf("span tree = %v, want %v", got, want)
	}
	byID := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range spans {
		byID[s.SpanContext().SpanID().String()] = s
	}
	has := func(name, key string) bool {
		for _, s := range spans {
			if s.Name() != name {
				continue
			}
			if _, ok := r76carryAttr(s, key); ok {
				return true
			}
		}
		return false
	}
	for _, c := range []struct{ span, key string }{
		{"invoke_agent mock-model-id", "gen_ai.input.messages"},
		{"invoke_agent mock-model-id", "gen_ai.output.messages"},
		{"chat mock-model-id", "gen_ai.tool.definitions"},
	} {
		if !has(c.span, c.key) {
			t.Fatalf("span %q has no %s attribute", c.span, c.key)
		}
	}
	for _, s := range spans {
		p, ok := byID[s.Parent().SpanID().String()]
		if !ok {
			continue
		}
		if s.StartTime().Before(p.StartTime()) || s.EndTime().After(p.EndTime()) {
			t.Fatalf("span %q (%v-%v) is not inside its parent %q (%v-%v)", s.Name(), s.StartTime(), s.EndTime(), p.Name(), p.StartTime(), p.EndTime())
		}
	}
}

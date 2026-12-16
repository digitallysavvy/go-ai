package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts.
//
// Go has no dispatcher object: the call sites run Fire* functions, which
// resolve the integrations from the event's Settings (local) or the global
// registry, add aiVersion, filter by the recording flags, and isolate each
// integration. A TS listener that is "undefined" (no integration implements
// the method) has no Go form: every TelemetryIntegration has every method
// (NoopTelemetryIntegration supplies the empty ones), so those cases assert
// the observable part, that firing reaches no integration and does not fail.
// A rejected TS promise and a thrown error are both a Go panic here.

// v060c5Calls records the integration calls of one test, in order.
type v060c5Calls struct {
	mu     sync.Mutex
	names  []string
	starts []TelemetryStartEvent
}

func (c *v060c5Calls) add(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names = append(c.names, name)
}

func (c *v060c5Calls) get() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.names...)
}

// v060c5OnStart implements only OnStart (TS { onStart: vi.fn() }).
type v060c5OnStart struct {
	NoopTelemetryIntegration
	name   string
	calls  *v060c5Calls
	panics bool
}

func (i *v060c5OnStart) OnStart(ctx context.Context, e TelemetryStartEvent) context.Context {
	i.calls.mu.Lock()
	i.calls.starts = append(i.calls.starts, e)
	i.calls.mu.Unlock()
	i.calls.add(i.name + ":start")
	if i.panics {
		panic("boom")
	}
	return ctx
}

// v060c5OnEnd implements only OnEnd (TS { onEnd: vi.fn() }).
type v060c5OnEnd struct {
	NoopTelemetryIntegration
	name  string
	calls *v060c5Calls
}

func (i *v060c5OnEnd) OnEnd(_ context.Context, _ TelemetryFinishEvent) { i.calls.add(i.name + ":end") }

// v060c5Exec implements only ExecuteTool, recording around the next call.
type v060c5Exec struct {
	NoopTelemetryIntegration
	name    string
	calls   *v060c5Calls
	version string
}

func (i *v060c5Exec) ExecuteTool(ctx context.Context, _ string, args map[string]interface{},
	execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	i.version = AIVersionFromContext(ctx)
	i.calls.add(i.name + "-before")
	out, err := execute(ctx, args)
	i.calls.add(i.name + "-after")
	return out, err
}

func v060c5Local(is ...TelemetryIntegration) *Settings {
	return &Settings{Integrations: is}
}

func v060c5ExecTool(t *testing.T, s *Settings, calls *v060c5Calls) interface{} {
	t.Helper()
	out, err := FireExecuteToolWithSettings(context.Background(), s, "tool", map[string]interface{}{}, func(context.Context, map[string]interface{}) (interface{}, error) {
		if calls != nil {
			calls.add("execute")
		}
		return "done", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTSPortV060Core5TelemetryDispatcher(t *testing.T) {
	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > omits listeners when no integrations are configured
	// Go: the "listener is undefined" assertions have no Go form (see the
	// file comment) and Go has no executeLanguageModelCall hook (gap, see the
	// executeLanguageModelCall rows); asserted: every event fires to nothing
	// without failing and executeTool passes the result through.
	t.Run("omits listeners when no integrations are configured", func(t *testing.T) {
		r72agentWithGlobals(t)
		ctx := FireOnStart(context.Background(), TelemetryStartEvent{})
		ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{})
		FireOnStepEnd(ctx, TelemetryStepEndEvent{})
		FireOnEnd(ctx, TelemetryFinishEvent{})
		FireOnError(ctx, TelemetryErrorEvent{})
		if got := v060c5ExecTool(t, &Settings{}, nil); got != "done" {
			t.Fatalf("executeTool = %v, want done", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > accepts a single integration
	t.Run("accepts a single integration", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "a", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		if len(calls.starts) != 1 {
			t.Fatalf("onStart calls = %d, want 1", len(calls.starts))
		}
		// augmentedDummyEvent: aiVersion set; recordInputs, recordOutputs
		// and functionId unset (Go: the Settings flags stay nil / "").
		got := calls.starts[0]
		if got.AIVersion != sdkversion.Version || got.Settings.RecordInputs != nil || got.Settings.RecordOutputs != nil || got.Settings.FunctionID != "" {
			t.Fatalf("event = %+v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > adds the emitting SDK version without modifying the original event
	t.Run("adds the emitting SDK version without modifying the original event", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		event := TelemetryStartEvent{AIVersion: "other-version", Settings: v060c5Local(&v060c5OnStart{name: "a", calls: calls})}
		FireOnStart(context.Background(), event)
		if len(calls.starts) != 1 || calls.starts[0].AIVersion != sdkversion.Version {
			t.Fatalf("delivered = %+v", calls.starts)
		}
		if event.AIVersion != "other-version" {
			t.Fatalf("original aiVersion = %q, want other-version", event.AIVersion)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > accepts an array of integrations
	t.Run("accepts an array of integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "a", calls: calls}, &v060c5OnEnd{name: "b", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		FireOnEnd(context.Background(), TelemetryFinishEvent{Settings: s})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"a:start", "b:end"}) {
			t.Fatalf("calls = %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > omits listeners for methods that no integration implements
	t.Run("omits listeners for methods that no integration implements", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "a", calls: calls})
		FireOnToolCallStart(context.Background(), TelemetryToolCallStartEvent{Settings: s})
		FireOnEmbedEnd(context.Background(), EmbeddingModelCallEndEvent{Settings: s})
		if got := calls.get(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > broadcasts an event to all integrations that implement the method
	t.Run("broadcasts an event to all integrations that implement the method", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "1", calls: calls}, &v060c5OnStart{name: "2", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"1:start", "2:start"}) {
			t.Fatalf("calls = %v", got)
		}
		for _, e := range calls.starts {
			if e.AIVersion != sdkversion.Version {
				t.Fatalf("aiVersion = %q", e.AIVersion)
			}
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > skips integrations that do not implement the method
	t.Run("skips integrations that do not implement the method", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "a", calls: calls}, NoopTelemetryIntegration{})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		if got := calls.get(); len(got) != 1 {
			t.Fatalf("calls = %v, want one onStart", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > swallows async errors from individual integrations without affecting others
	t.Run("swallows async errors from individual integrations without affecting others", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "1", calls: calls, panics: true}, &v060c5OnStart{name: "2", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"1:start", "2:start"}) {
			t.Fatalf("calls = %v", got)
		}
		for _, e := range calls.starts {
			if e.AIVersion != sdkversion.Version {
				t.Fatalf("aiVersion = %q", e.AIVersion)
			}
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > swallows sync errors thrown by integrations
	t.Run("swallows sync errors thrown by integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		s := v060c5Local(&v060c5OnStart{name: "a", calls: calls, panics: true})
		if ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: s}); ctx == nil {
			t.Fatal("FireOnStart returned a nil context")
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > handles an empty array of integrations
	t.Run("handles an empty array of integrations", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t, &v060c5OnStart{name: "global", calls: calls})
		s := v060c5Local()
		s.Integrations = []TelemetryIntegration{}
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		FireOnEnd(context.Background(), TelemetryFinishEvent{Settings: s})
		if got := calls.get(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > isEnabled filter > does not invoke any integration callbacks when isEnabled is false
	t.Run("does not invoke any integration callbacks when isEnabled is false", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		rec := &r72agentRec{}
		off := false
		exec := &v060c5Exec{name: "exec", calls: calls}
		s := &Settings{IsEnabled: &off, Integrations: []TelemetryIntegration{&r72agentIntegration{name: "a", rec: rec}, exec}}
		r72agentFireAll(s)
		FireOnError(context.Background(), TelemetryErrorEvent{Settings: s})
		FireOnAbort(context.Background(), TelemetryAbortEvent{Settings: s})
		if got := v060c5ExecTool(t, s, calls); got != "done" {
			t.Fatalf("executeTool = %v", got)
		}
		if got := rec.get(); len(got) != 0 {
			t.Fatalf("callbacks = %v, want none", got)
		}
		if got := calls.get(); !reflect.DeepEqual(got, []string{"execute"}) {
			t.Fatalf("executeTool wrappers ran: %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > isEnabled filter > ignores globally registered integrations when isEnabled is false
	t.Run("ignores globally registered integrations when isEnabled is false", func(t *testing.T) {
		calls := &v060c5Calls{}
		start := &v060c5OnStart{name: "g", calls: calls}
		exec := &v060c5Exec{name: "gexec", calls: calls}
		r72agentWithGlobals(t, start, exec)
		off := false
		s := &Settings{IsEnabled: &off}
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		v060c5ExecTool(t, s, calls)
		if got := calls.get(); !reflect.DeepEqual(got, []string{"execute"}) {
			t.Fatalf("calls = %v, want only the tool itself", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > isEnabled filter > invokes integrations when isEnabled is true
	t.Run("invokes integrations when isEnabled is true", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		on := true
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: &Settings{IsEnabled: &on, Integrations: []TelemetryIntegration{&v060c5OnStart{name: "a", calls: calls}}}})
		if len(calls.starts) != 1 || calls.starts[0].AIVersion != sdkversion.Version {
			t.Fatalf("starts = %+v", calls.starts)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > isEnabled filter > invokes integrations when isEnabled is undefined (default enabled)
	t.Run("invokes integrations when isEnabled is undefined", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: v060c5Local(&v060c5OnStart{name: "a", calls: calls})})
		if len(calls.starts) != 1 || calls.starts[0].AIVersion != sdkversion.Version {
			t.Fatalf("starts = %+v", calls.starts)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > global vs local integration resolution > uses globally registered integrations when no local integrations are provided
	t.Run("uses globally registered integrations when no local integrations are provided", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5OnStart{name: "global", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{})
		if len(calls.starts) != 1 || calls.starts[0].AIVersion != sdkversion.Version {
			t.Fatalf("starts = %+v", calls.starts)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > global vs local integration resolution > uses only local integrations when provided, ignoring global
	t.Run("uses only local integrations when provided, ignoring global", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5OnStart{name: "global", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: v060c5Local(&v060c5OnStart{name: "local", calls: calls})})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"local:start"}) {
			t.Fatalf("calls = %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > global vs local integration resolution > uses only local integration array when provided, ignoring global
	t.Run("uses only local integration array when provided, ignoring global", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5OnStart{name: "global", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: v060c5Local(&v060c5OnStart{name: "local1", calls: calls}, &v060c5OnStart{name: "local2", calls: calls})})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"local1:start", "local2:start"}) {
			t.Fatalf("calls = %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > global vs local integration resolution > global integrations still work for calls without local integrations
	t.Run("global integrations still work for calls without local integrations", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5OnStart{name: "global", calls: calls})
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: v060c5Local(&v060c5OnStart{name: "local", calls: calls})})
		FireOnStart(context.Background(), TelemetryStartEvent{})
		if got := calls.get(); !reflect.DeepEqual(got, []string{"local:start", "global:start"}) {
			t.Fatalf("calls = %v, want each once", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > global vs local integration resolution > auto-binds class-based global integrations
	// Go: a method with a pointer receiver plays the TS class method; the
	// observable result (the instance's own counter moves) is asserted.
	t.Run("auto-binds class-based global integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		integration := &v060c5Counter{}
		RegisterTelemetryIntegration(integration)
		FireOnStart(context.Background(), TelemetryStartEvent{})
		if integration.calls != 1 {
			t.Fatalf("calls = %d, want 1", integration.calls)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > class-based integrations > preserves this context for local integrations
	t.Run("preserves this context for local integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		instance := &v060c5Counter{}
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: v060c5Local(instance)})
		if instance.value != "called" {
			t.Fatalf("value = %q, want called", instance.value)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > class-based integrations > preserves this context across multiple methods
	t.Run("preserves this context across multiple methods", func(t *testing.T) {
		r72agentWithGlobals(t)
		instance := &v060c5Counter{}
		s := v060c5Local(instance)
		FireOnStart(context.Background(), TelemetryStartEvent{Settings: s})
		FireOnEnd(context.Background(), TelemetryFinishEvent{Settings: s})
		if !reflect.DeepEqual(instance.seen, []string{"start", "end"}) {
			t.Fatalf("calls = %v, want [start end]", instance.seen)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeTool > passes through when no integrations implement executeTool
	t.Run("executeTool passes through when no integrations implement executeTool", func(t *testing.T) {
		r72agentWithGlobals(t)
		calls := &v060c5Calls{}
		if got := v060c5ExecTool(t, v060c5Local(&v060c5OnStart{name: "a", calls: calls}), nil); got != "done" {
			t.Fatalf("result = %v, want done", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeTool > wraps execute with a single integration
	t.Run("executeTool wraps execute with a single integration", func(t *testing.T) {
		r72agentWithGlobals(t)
		w := &v060c5Wrapper{}
		executes := 0
		out, err := FireExecuteToolWithSettings(context.Background(), v060c5Local(w), "tool", nil, func(context.Context, map[string]interface{}) (interface{}, error) {
			executes++
			return "result", nil
		})
		if err != nil || out != "wrapped:result" {
			t.Fatalf("result = %v, %v; want wrapped:result", out, err)
		}
		if w.calls != 1 || w.version != sdkversion.Version || executes != 1 {
			t.Fatalf("wrapper calls %d, version %q, execute calls %d", w.calls, w.version, executes)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeTool > uses only local executeTool when provided, ignoring global
	t.Run("uses only local executeTool when provided, ignoring global", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5Exec{name: "global", calls: calls})
		if got := v060c5ExecTool(t, v060c5Local(&v060c5Exec{name: "local", calls: calls}), calls); got != "done" {
			t.Fatalf("result = %v", got)
		}
		if got := calls.get(); !reflect.DeepEqual(got, []string{"local-before", "execute", "local-after"}) {
			t.Fatalf("order = %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeTool > uses global executeTool when no local integrations are provided
	t.Run("uses global executeTool when no local integrations are provided", func(t *testing.T) {
		calls := &v060c5Calls{}
		r72agentWithGlobals(t)
		RegisterTelemetryIntegration(&v060c5Exec{name: "global", calls: calls})
		if got := v060c5ExecTool(t, nil, calls); got != "done" {
			t.Fatalf("result = %v", got)
		}
		if got := calls.get(); !reflect.DeepEqual(got, []string{"global-before", "execute", "global-after"}) {
			t.Fatalf("order = %v", got)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeTool > auto-binds class-based executeTool integrations
	t.Run("auto-binds class-based executeTool integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		w := &v060c5Wrapper{passThrough: true}
		v060c5ExecTool(t, v060c5Local(w), nil)
		if w.calls != 1 {
			t.Fatalf("calls = %d, want 1", w.calls)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: recordInputs / recordOutputs filtering > strips extraction fields and the reference date when recordInputs is false
	t.Run("strips extraction fields and the reference date when recordInputs is false", func(t *testing.T) {
		r72agentWithGlobals(t)
		rec := &v060c5Extract{}
		off := false
		FireOnExtractStart(context.Background(), ExtractStartEvent{
			Settings: &Settings{RecordInputs: &off, Integrations: []TelemetryIntegration{rec}},
			CallID:   "call-1", OperationID: "ai.extract",
			State:         "secret invoice",
			Fields:        map[string]interface{}{"total": map[string]interface{}{"type": "number", "instructions": "secret field"}},
			ReferenceDate: "2026-11-18", ReferenceDateSet: true,
		})
		if len(rec.starts) != 1 {
			t.Fatalf("starts = %d", len(rec.starts))
		}
		got := rec.starts[0]
		if got.State != "" {
			t.Errorf("state = %#v, want \"\"", got.State)
		}
		if !reflect.DeepEqual(got.Fields, map[string]interface{}{}) {
			t.Errorf("fields = %#v, want {}", got.Fields)
		}
		if got.ReferenceDate != "" || got.ReferenceDateSet {
			t.Errorf("referenceDate = %q (set %v), want unset", got.ReferenceDate, got.ReferenceDateSet)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: recordInputs / recordOutputs filtering > redacts download urls from errors sent to integrations
	// Go: an error has no stack property; the stack assertion is not made.
	t.Run("redacts download urls from errors sent to integrations", func(t *testing.T) {
		r72agentWithGlobals(t)
		rec := &v060c5Errors{}
		const url = "https://files.example.com/invoice.pdf?X-Amz-Signature=secret"
		original := providererrors.NewDownloadError(url, 413, "Payload Too Large", "", nil)
		FireOnError(context.Background(), TelemetryErrorEvent{CallID: "call-1", Error: original, Settings: v060c5Local(rec)})
		if len(rec.errs) != 1 {
			t.Fatalf("errors = %d", len(rec.errs))
		}
		var delivered *providererrors.DownloadError
		if !errors.As(rec.errs[0].Error, &delivered) {
			t.Fatalf("delivered error %T is not a DownloadError", rec.errs[0].Error)
		}
		if delivered.URL != "[redacted]" || delivered.StatusCode != 413 {
			t.Errorf("delivered url %q, status %d", delivered.URL, delivered.StatusCode)
		}
		if b, _ := json.Marshal(delivered); strings.Contains(string(b), "secret") {
			t.Errorf("JSON carries the secret: %s", b)
		}
		if strings.Contains(rec.errs[0].Error.Error(), "secret") {
			t.Errorf("message carries the secret: %q", rec.errs[0].Error.Error())
		}
		if !strings.Contains(original.URL, "secret") {
			t.Errorf("original url changed: %q", original.URL)
		}
	})
}

// v060c5Counter is a "class-based" integration: its methods have a pointer
// receiver and change the instance.
type v060c5Counter struct {
	NoopTelemetryIntegration
	mu    sync.Mutex
	calls int
	value string
	seen  []string
}

func (c *v060c5Counter) OnStart(ctx context.Context, _ TelemetryStartEvent) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.value = "called"
	c.seen = append(c.seen, "start")
	return ctx
}

func (c *v060c5Counter) OnEnd(_ context.Context, _ TelemetryFinishEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, "end")
}

// v060c5Wrapper is TS's executeTool wrapper: it counts, reads the version and
// returns "wrapped:" + the result (or the result as is with passThrough).
type v060c5Wrapper struct {
	NoopTelemetryIntegration
	calls       int
	version     string
	passThrough bool
}

func (w *v060c5Wrapper) ExecuteTool(ctx context.Context, _ string, args map[string]interface{},
	execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	w.calls++
	w.version = AIVersionFromContext(ctx)
	out, err := execute(ctx, args)
	if err != nil || w.passThrough {
		return out, err
	}
	return "wrapped:" + out.(string), nil
}

type v060c5Extract struct {
	NoopTelemetryIntegration
	starts []ExtractStartEvent
}

func (r *v060c5Extract) OnExtractStart(ctx context.Context, e ExtractStartEvent) context.Context {
	r.starts = append(r.starts, e)
	return ctx
}

type v060c5Errors struct {
	NoopTelemetryIntegration
	errs []TelemetryErrorEvent
}

func (r *v060c5Errors) OnError(_ context.Context, e TelemetryErrorEvent) { r.errs = append(r.errs, e) }

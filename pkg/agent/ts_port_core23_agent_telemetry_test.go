package agent

import (
	"context"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core23Integ is a TS-style integration: only the hooks that are set run (the TS integration
// objects in these tests define just onStart / onStepStart / onToolExecution* / onStepEnd / onEnd).
type core23Integ struct {
	telemetry.NoopTelemetryIntegration
	onStart, onStepStart, onToolStart, onToolEnd, onStepEnd, onEnd func(rc map[string]interface{})
}

func (i *core23Integ) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	if i.onStart != nil {
		i.onStart(e.RuntimeContext)
	}
	return ctx
}
func (i *core23Integ) OnStepStart(ctx context.Context, _ telemetry.TelemetryStepStartEvent) context.Context {
	if i.onStepStart != nil {
		i.onStepStart(nil)
	}
	return ctx
}
func (i *core23Integ) OnToolExecutionStart(ctx context.Context, _ telemetry.TelemetryToolCallStartEvent) context.Context {
	if i.onToolStart != nil {
		i.onToolStart(nil)
	}
	return ctx
}
func (i *core23Integ) OnToolExecutionEnd(_ context.Context, _ telemetry.TelemetryToolCallFinishEvent) {
	if i.onToolEnd != nil {
		i.onToolEnd(nil)
	}
}
func (i *core23Integ) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	if i.onStepEnd != nil {
		i.onStepEnd(e.RuntimeContext)
	}
}
func (i *core23Integ) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	if i.onEnd != nil {
		i.onEnd(e.RuntimeContext)
	}
}

type core23Rec struct {
	mu sync.Mutex
	v  []string
	rc []interface{}
}

func (r *core23Rec) add(s string)        { r.mu.Lock(); r.v = append(r.v, s); r.mu.Unlock() }
func (r *core23Rec) addRC(v interface{}) { r.mu.Lock(); r.rc = append(r.rc, v); r.mu.Unlock() }
func (r *core23Rec) events() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.v...)
}

// core23HelloModel answers "Hello!" (stop, usage 3/10) in generate and stream.
func core23HelloModel() *functionalAgentLanguageModel {
	return &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "Hello!", Content: []types.ContentPart{types.TextContent{Text: "Hello!"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23Usage()}, nil
		},
		doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23UsagePtr(), ProviderMetadata: []byte(`{}`)},
			}), nil
		},
	}
}

func core23TelemetryLifecycle(t *testing.T, stream bool) {
	rec := &core23Rec{}
	in := &core23Integ{
		onStart:     func(map[string]interface{}) { rec.add("onStart") },
		onStepStart: func(map[string]interface{}) { rec.add("onStepStart") },
		onToolStart: func(map[string]interface{}) { rec.add("onToolExecutionStart") },
		onToolEnd:   func(map[string]interface{}) { rec.add("onToolExecutionEnd") },
		onStepEnd:   func(map[string]interface{}) { rec.add("onStepEnd") },
		onEnd:       func(map[string]interface{}) { rec.add("onEnd") },
	}
	core23Go(t, stream, AgentConfig{Model: core23ToolCBModel(`{ "value": "test" }`), Tools: []types.Tool{core23TestTool()},
		Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{in}}}, AgentGenerateOptions{Prompt: "test"})
	want := []string{"onStart", "onStepStart", "onToolExecutionStart", "onToolExecutionEnd", "onStepEnd", "onStepStart", "onStepEnd", "onEnd"}
	if got := rec.events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func core23TelemetryGlobal(t *testing.T, stream bool) {
	rec := &core23Rec{}
	telemetry.ClearTelemetryIntegrations()
	t.Cleanup(telemetry.ClearTelemetryIntegrations)
	telemetry.RegisterTelemetryIntegration(&core23Integ{
		onStart:   func(map[string]interface{}) { rec.add("global-onStart") },
		onStepEnd: func(map[string]interface{}) { rec.add("global-onStepEnd") },
		onEnd:     func(map[string]interface{}) { rec.add("global-onEnd") },
	})
	core23Go(t, stream, AgentConfig{Model: core23HelloModel()}, AgentGenerateOptions{Prompt: "test"})
	want := []string{"global-onStart", "global-onStepEnd", "global-onEnd"}
	if got := rec.events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func core23TelemetryRuntimeContext(t *testing.T, stream bool) {
	rec := &core23Rec{}
	cb := &core23Rec{}
	full := map[string]interface{}{"userId": "user-123", "requestId": "request-123"}
	in := &core23Integ{
		onStart:   func(rc map[string]interface{}) { rec.addRC(rc) },
		onStepEnd: func(rc map[string]interface{}) { rec.addRC(rc) },
		onEnd:     func(rc map[string]interface{}) { rec.addRC(rc) },
	}
	core23Go(t, stream, AgentConfig{
		Model:             core23HelloModel(),
		RuntimeContext:    full,
		OnStart:           func(_ context.Context, e ai.OnStartEvent) { cb.addRC(e.RuntimeContext) },
		OnStepFinishEvent: func(_ context.Context, e ai.OnStepFinishEvent) { cb.addRC(e.RuntimeContext) },
		OnFinishEvent:     func(_ context.Context, e ai.OnFinishEvent) { cb.addRC(e.RuntimeContext) },
		Telemetry: &ai.TelemetrySettings{
			IncludeRuntimeContext: map[string]bool{"requestId": true},
			Integrations:          []telemetry.TelemetryIntegration{in},
		},
	}, AgentGenerateOptions{Prompt: "test"})
	cb.mu.Lock()
	defer cb.mu.Unlock()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if want := []interface{}{full, full, full}; !reflect.DeepEqual(cb.rc, want) {
		t.Fatalf("callback runtime contexts = %v, want %v", cb.rc, want)
	}
	filtered := map[string]interface{}{"requestId": "request-123"}
	if want := []interface{}{filtered, filtered, filtered}; !reflect.DeepEqual(rec.rc, want) {
		t.Fatalf("telemetry runtime contexts = %v, want %v", rec.rc, want)
	}
}

func core23TelemetryAlongside(t *testing.T, stream bool) {
	rec := &core23Rec{}
	in := &core23Integ{
		onStart:   func(map[string]interface{}) { rec.add("integration-onStart") },
		onStepEnd: func(map[string]interface{}) { rec.add("integration-onStepEnd") },
		onEnd:     func(map[string]interface{}) { rec.add("integration-onEnd") },
	}
	core23Go(t, stream, AgentConfig{
		Model:             core23HelloModel(),
		OnStart:           func(context.Context, ai.OnStartEvent) { rec.add("agent-onStart") },
		OnStepFinishEvent: func(context.Context, ai.OnStepFinishEvent) { rec.add("agent-onStepFinish") },
		OnFinishEvent:     func(context.Context, ai.OnFinishEvent) { rec.add("agent-onFinish") },
		Telemetry:         &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{in}},
	}, AgentGenerateOptions{Prompt: "test"})
	want := []string{"agent-onStart", "integration-onStart", "agent-onStepFinish", "integration-onStepEnd", "agent-onFinish", "integration-onEnd"}
	if got := rec.events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// core23TelemetryThrows: listeners that panic (TS throw) do not break the run; the text is "Hello!".
func core23TelemetryThrows(t *testing.T, stream bool) {
	boom := func(map[string]interface{}) { panic("integration error") }
	in := &core23Integ{onStart: boom, onStepEnd: boom, onEnd: boom}
	cfg := AgentConfig{Model: core23HelloModel(), Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{in}}}
	if got := core22Call(t, stream, cfg, AgentGenerateOptions{Prompt: "test"}); !stream && got != "Hello!" {
		t.Fatalf("text = %q, want Hello!", got)
	}
	if stream {
		cfg.Model = core23HelloModel()
		res, err := NewToolLoopAgent(cfg).Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "test"}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Close() }()
		text, err := res.ReadAll()
		if err != nil || text != "Hello!" {
			t.Fatalf("text = %q err = %v, want Hello!", text, err)
		}
	}
}

func TestTSPortCore23AgentTelemetryGenerate(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > generate > should call per-call integration listeners for all lifecycle events
		{"lifecycle", func(t *testing.T) { core23TelemetryLifecycle(t, false) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > generate > should call globally registered integration listeners
		{"global", func(t *testing.T) { core23TelemetryGlobal(t, false) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > generate > should include configured runtimeContext properties in telemetry
		{"runtimeContext", func(t *testing.T) { core23TelemetryRuntimeContext(t, false) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > generate > should call integration listeners alongside agent callbacks
		{"alongside", func(t *testing.T) { core23TelemetryAlongside(t, false) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > generate > should not break generation when an integration listener throws
		{"throws", func(t *testing.T) { core23TelemetryThrows(t, false) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func TestTSPortCore23AgentTelemetryStream(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > stream > should call per-call integration listeners for all lifecycle events
		{"lifecycle", func(t *testing.T) { core23TelemetryLifecycle(t, true) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > stream > should call globally registered integration listeners
		{"global", func(t *testing.T) { core23TelemetryGlobal(t, true) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > stream > should include configured runtimeContext properties in telemetry
		{"runtimeContext", func(t *testing.T) { core23TelemetryRuntimeContext(t, true) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > stream > should call integration listeners alongside agent callbacks
		{"alongside", func(t *testing.T) { core23TelemetryAlongside(t, true) }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > telemetry integrations > stream > should not break streaming when an integration listener throws
		{"throws", func(t *testing.T) { core23TelemetryThrows(t, true) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func core23CallOptionsAgent(called *bool) *ToolLoopAgent {
	sch := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"topic": map[string]interface{}{"type": "string", "enum": []interface{}{"legal", "medical"}}},
		"required":   []interface{}{"topic"},
	})
	return NewToolLoopAgent(AgentConfig{CallOptionsSchema: sch, Model: &functionalAgentLanguageModel{doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		*called = true
		return &types.GenerateResult{Text: "reply", Content: []types.ContentPart{types.TextContent{Text: "reply"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"}, nil
	}}})
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > callOptionsSchema > should reject options that fail callOptionsSchema validation before invoking the model
func TestTSPortCore23AgentCallOptionsSchemaRejects(t *testing.T) {
	// The zod enum is a JSON-schema enum here; the case is that invalid options are rejected, not zod itself.
	var called bool
	_, err := core23CallOptionsAgent(&called).Generate(context.Background(), AgentGenerateOptions{Prompt: "hi", CallOptions: map[string]interface{}{"topic": "evil"}})
	if err == nil || !regexpMatch(`Type validation failed for options`, err.Error()) {
		t.Fatalf("err = %v, want /Type validation failed for options/", err)
	}
	if called {
		t.Fatal("model was called")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > callOptionsSchema > should pass through options that satisfy callOptionsSchema
func TestTSPortCore23AgentCallOptionsSchemaPassesThrough(t *testing.T) {
	var called bool
	res, err := core23CallOptionsAgent(&called).Generate(context.Background(), AgentGenerateOptions{Prompt: "hi", CallOptions: map[string]interface{}{"topic": "legal"}})
	if err != nil || res.Text != "reply" {
		t.Fatalf("res = %+v err = %v, want text reply", res, err)
	}
}

func regexpMatch(pattern, s string) bool { return regexp.MustCompile(pattern).MatchString(s) }

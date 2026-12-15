package harness

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// tsTelRecorder mirrors the TS `recordingIntegration()` helper: it records
// every lifecycle event it receives, in order.
type tsTelRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu      sync.Mutex
	methods []string
	callIDs []string
	lists   map[string][]interface{}
}

func (r *tsTelRecorder) note(method, callID string, event interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.methods = append(r.methods, method)
	r.callIDs = append(r.callIDs, callID)
	if r.lists == nil {
		r.lists = map[string][]interface{}{}
	}
	r.lists[method] = append(r.lists[method], event)
}

func (r *tsTelRecorder) last(method string) interface{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.lists[method]
	if len(l) == 0 {
		return nil
	}
	return l[len(l)-1]
}

func (r *tsTelRecorder) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.note("onStart", e.CallID, e)
	return ctx
}
func (r *tsTelRecorder) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.note("onStepStart", e.CallID, e)
	return ctx
}
func (r *tsTelRecorder) OnLanguageModelCallStart(ctx context.Context, e telemetry.LanguageModelCallStartEvent) context.Context {
	r.note("onLanguageModelCallStart", e.CallID, e)
	return ctx
}
func (r *tsTelRecorder) OnLanguageModelCallEnd(_ context.Context, e telemetry.LanguageModelCallEndEvent) {
	r.note("onLanguageModelCallEnd", e.CallID, e)
}
func (r *tsTelRecorder) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	r.note("onToolExecutionStart", e.CallID, e)
	return ctx
}
func (r *tsTelRecorder) OnToolExecutionEnd(_ context.Context, e telemetry.TelemetryToolCallFinishEvent) {
	r.note("onToolExecutionEnd", e.CallID, e)
}
func (r *tsTelRecorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.note("onStepFinish", e.CallID, e)
}
func (r *tsTelRecorder) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.note("onEnd", e.CallID, e)
}

// tsTelUsage is the TS tests' `usage` constant.
func tsTelUsage() Usage {
	five, two := 5, 2
	return Usage{InputTokens: InputTokenUsage{Total: &five, NoCache: &five}, OutputTokens: OutputTokenUsage{Total: &two, Text: &two}}
}

// tsTelCompletedTurn is the TS `completedTurnScript(modelId)`.
func tsTelCompletedTurn(modelID string) func(func(string, interface{})) []StreamPart {
	return func(func(string, interface{})) []StreamPart {
		stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
		return []StreamPart{
			&StreamStartPart{ModelID: modelID},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "done"}, &TextEndPart{ID: "t1"},
			&FinishStepPart{FinishReason: stop, Usage: tsTelUsage()},
			&FinishPart{FinishReason: stop, TotalUsage: tsTelUsage()},
		}
	}
}

func tsTelRun(t *testing.T, a *Agent, prompt string) *ai.GenerateTextResult {
	t.Helper()
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, prompt)
	if err := session.Destroy(context.Background()); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	return res
}

func tsTelSpanAttrs(rec *tracetest.SpanRecorder, name string) (map[string]attribute.Value, bool) {
	for _, s := range rec.Ended() {
		if s.Name() == name {
			out := map[string]attribute.Value{}
			for _, kv := range s.Attributes() {
				out[string(kv.Key)] = kv.Value
			}
			return out, true
		}
	}
	return nil, false
}

func tsTelTracer(t *testing.T) (*tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return rec, tp
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > filters runtime context for direct integrations $name
func TestTSTelemetryIntegrationFiltersRuntimeContextForDirectIntegrations(t *testing.T) {
	cases := []struct {
		name                  string
		includeRuntimeContext map[string]bool
		expectedContext       map[string]interface{}
	}{
		{"when inclusion is omitted", nil, map[string]interface{}{}},
		{"when the property is disabled", map[string]bool{"conversationId": false}, map[string]interface{}{}},
		{"when the property is enabled", map[string]bool{"conversationId": true}, map[string]interface{}{"conversationId": "conversation-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{script: tsTelCompletedTurn("context-model")})
			rec := &tsTelRecorder{}
			a, err := NewAgent(AgentSettings{
				Harness:        mock.harness,
				RuntimeContext: map[string]interface{}{"conversationId": "conversation-1"},
				Telemetry: &telemetry.Options{
					Integrations:          []telemetry.TelemetryIntegration{rec},
					IncludeRuntimeContext: tc.includeRuntimeContext,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			tsTelRun(t, a, "go")

			start := rec.last("onStart").(telemetry.TelemetryStartEvent)
			stepStart := rec.last("onStepStart").(telemetry.TelemetryStepStartEvent)
			stepEnd := rec.last("onStepFinish").(telemetry.TelemetryStepEndEvent)
			end := rec.last("onEnd").(telemetry.TelemetryFinishEvent)
			// Go idiom: the end event has no finalStep/steps objects; its own
			// runtime context is the one carried (TS asserts six equal values).
			got := []map[string]interface{}{start.RuntimeContext, stepStart.RuntimeContext, stepEnd.RuntimeContext, end.RuntimeContext}
			for i, g := range got {
				if !reflect.DeepEqual(g, tc.expectedContext) {
					t.Errorf("event %d runtime context = %#v, want %#v", i, g, tc.expectedContext)
				}
			}
		})
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > filters runtime context from exported spans $name
func TestTSTelemetryIntegrationFiltersRuntimeContextFromExportedSpans(t *testing.T) {
	cases := []struct {
		name                  string
		includeRuntimeContext map[string]bool
		expectedAttribute     string
		present               bool
	}{
		{"when inclusion is omitted", nil, "", false},
		{"when the property is disabled", map[string]bool{"conversationId": false}, "", false},
		{"when the property is enabled", map[string]bool{"conversationId": true}, "conversation-1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, tp := tsTelTracer(t)
			mock := newMockHarness(mockHarnessOptions{script: tsTelCompletedTurn("context-model")})
			a, err := NewAgent(AgentSettings{
				Harness:        mock.harness,
				RuntimeContext: map[string]interface{}{"conversationId": "conversation-1"},
				Telemetry: &telemetry.Options{
					Integrations: []telemetry.TelemetryIntegration{
						telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t"), RuntimeContext: true}),
					},
					IncludeRuntimeContext: tc.includeRuntimeContext,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			tsTelRun(t, a, "go")
			attrs, ok := tsTelSpanAttrs(rec, "ai.harness context-model")
			if !ok {
				t.Fatal("no root span ai.harness context-model")
			}
			v, has := attrs["ai.settings.context.conversationId"]
			if has != tc.present || (has && v.AsString() != tc.expectedAttribute) {
				t.Fatalf("ai.settings.context.conversationId = %v (present=%v), want %q (present=%v)", v.AsInterface(), has, tc.expectedAttribute, tc.present)
			}
		})
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > drives the Telemetry lifecycle from the turn stream
func TestTSTelemetryIntegrationDrivesLifecycleFromTurnStream(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
		return []StreamPart{
			&StreamStartPart{},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "hi"}, &TextEndPart{ID: "t1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "bash", Input: `{"command":"ls"}`, ProviderExecuted: true},
			&ToolResultPart{ToolCallID: "c1", ToolName: "bash", Result: map[string]interface{}{"output": "ok"}},
			&FinishStepPart{FinishReason: stop, Usage: tsTelUsage(), HarnessMetadata: Metadata{"gateway": {"generationId": "generation-id"}}},
			&FinishPart{FinishReason: stop, TotalUsage: tsTelUsage()},
		}
	}})
	rec := &tsTelRecorder{}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.methods) != 0 {
		t.Fatalf("calls before generate = %v, want none", rec.methods)
	}
	if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{HarnessSession: session, Prompt: "go"}); err != nil {
		t.Fatal(err)
	}
	_ = session.Destroy(context.Background())

	want := []string{"onStart", "onStepStart", "onLanguageModelCallStart", "onToolExecutionStart", "onToolExecutionEnd", "onLanguageModelCallEnd", "onStepFinish", "onEnd"}
	if !reflect.DeepEqual(rec.methods, want) {
		t.Fatalf("methods = %v, want %v", rec.methods, want)
	}

	lmEnd := rec.last("onLanguageModelCallEnd").(telemetry.LanguageModelCallEndEvent)
	content, _ := lmEnd.Content.([]types.ContentPart)
	if len(content) != 3 {
		t.Fatalf("lmEnd content = %#v, want text, tool-call, tool-result", lmEnd.Content)
	}
	if txt, ok := content[0].(types.TextContent); !ok || txt.Text != "hi" {
		t.Fatalf("content[0] = %#v", content[0])
	}
	if tc, ok := content[1].(types.ToolCallContent); !ok || tc.ToolCallID != "c1" || tc.ToolName != "bash" || !reflect.DeepEqual(tc.Arguments, map[string]interface{}{"command": "ls"}) {
		t.Fatalf("content[1] = %#v", content[1])
	}
	if tr, ok := content[2].(types.ToolResultContent); !ok || tr.ToolCallID != "c1" || tr.ToolName != "bash" || !reflect.DeepEqual(tr.Result, map[string]interface{}{"output": "ok"}) {
		t.Fatalf("content[2] = %#v", content[2])
	}
	if lmEnd.Performance.ResponseTimeMs < 0 || lmEnd.Performance.TimeToFirstOutputMs != nil || lmEnd.Performance.TimeBetweenOutputChunksMs != nil {
		t.Fatalf("performance = %+v", lmEnd.Performance)
	}
	if lmEnd.FinishReason != "stop" {
		t.Fatalf("finishReason = %q", lmEnd.FinishReason)
	}
	if !reflect.DeepEqual(lmEnd.ProviderMetadata, map[string]interface{}{"gateway": map[string]interface{}{"generationId": "generation-id"}}) {
		t.Fatalf("providerMetadata = %#v", lmEnd.ProviderMetadata)
	}
	i64 := func(v *int64) interface{} {
		if v == nil {
			return nil
		}
		return *v
	}
	if i64(lmEnd.Usage.InputTokens) != int64(5) || i64(lmEnd.Usage.NoCacheInputTokens) != int64(5) || i64(lmEnd.Usage.OutputTokens) != int64(2) ||
		i64(lmEnd.Usage.OutputTextTokens) != int64(2) || i64(lmEnd.Usage.TotalTokens) != int64(7) ||
		lmEnd.Usage.CacheReadInputTokens != nil || lmEnd.Usage.CacheCreationInputTokens != nil || lmEnd.Usage.ReasoningTokens != nil {
		t.Fatalf("usage = %+v", lmEnd.Usage)
	}

	end := rec.last("onEnd").(telemetry.TelemetryFinishEvent)
	if end.Text != "hi" {
		t.Fatalf("end text = %q", end.Text)
	}
	if len(end.ReasoningParts) != 0 {
		t.Fatalf("end reasoning = %v, want none", end.ReasoningParts)
	}
	if !reflect.DeepEqual(end.ProviderMetadata, map[string]interface{}{"gateway": map[string]interface{}{"generationId": "generation-id"}}) {
		t.Fatalf("end providerMetadata = %#v", end.ProviderMetadata)
	}
	if len(end.ToolCalls) != 1 || end.ToolCalls[0].ID != "c1" || end.ToolCalls[0].ToolName != "bash" || !reflect.DeepEqual(end.ToolCalls[0].Arguments, map[string]interface{}{"command": "ls"}) {
		t.Fatalf("end toolCalls = %+v", end.ToolCalls)
	}
	if len(end.Files) != 0 {
		t.Fatalf("end files = %v", end.Files)
	}
	if end.FinishReason != "stop" {
		t.Fatalf("end finishReason = %q", end.FinishReason)
	}
	if !reflect.DeepEqual(end.Usage, lmEnd.Usage) {
		t.Fatalf("end usage = %+v, want %+v", end.Usage, lmEnd.Usage)
	}
	start := rec.last("onStart").(telemetry.TelemetryStartEvent)
	if len(start.Messages) != 1 || start.Messages[0].Role != types.RoleUser || len(start.Messages[0].Content) != 1 ||
		!reflect.DeepEqual(start.Messages[0].Content[0], types.TextContent{Text: "go"}) {
		t.Fatalf("start messages = %+v", start.Messages)
	}
	distinct := map[string]bool{}
	for _, id := range rec.callIDs {
		distinct[id] = true
	}
	if len(distinct) != 1 || distinct[""] {
		t.Fatalf("callIds = %v, want one non-empty correlating id", rec.callIDs)
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > reports fresh turn settings without exposing skills
func TestTSTelemetryIntegrationReportsFreshTurnSettingsWithoutSkills(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
		return []StreamPart{
			&StreamStartPart{},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "done"}, &TextEndPart{ID: "t1"},
			&FinishStepPart{FinishReason: stop, Usage: tsTelUsage()},
			&FinishPart{FinishReason: stop, TotalUsage: tsTelUsage()},
		}
	}})
	echo := types.Tool{Name: "echo", Description: "Echo a value.", Parameters: map[string]interface{}{"type": "object"}}
	reverse := types.Tool{Name: "reverse", Description: "Reverse a value.", Parameters: map[string]interface{}{"type": "object"}}
	rec := &tsTelRecorder{}
	type seen struct {
		ModelID      string
		Instructions string
		ToolNames    []string
		ActiveTools  []string
	}
	var starts, stepStarts []seen
	toolNames := func(tools []types.Tool) []string {
		out := []string{}
		for _, tl := range tools {
			out = append(out, tl.Name)
		}
		return out
	}
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}},
		Callbacks: Callbacks{
			OnStart: func(_ context.Context, e ai.OnStartEvent) {
				starts = append(starts, seen{e.ModelID, e.Instructions, toolNames(e.Tools), e.ActiveTools})
			},
			OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) {
				stepStarts = append(stepStarts, seen{e.ModelID, e.Instructions, toolNames(e.Tools), e.ActiveTools})
			},
		},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			tenant := o.CallOptions.(map[string]interface{})["tenant"].(string)
			tools := map[string]types.Tool{"echo": echo}
			if tenant != "alpha" {
				tools = map[string]types.Tool{"reverse": reverse}
			}
			return PrepareCallResult{
				Prompt: o.Prompt, Model: "model-" + tenant, HasInstructions: true, Instructions: tenant + " instructions",
				Skills: []Skill{{Name: tenant + "-skill", Description: tenant + " skill", Content: tenant + " skill instructions"}},
				Tools:  tools,
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"alpha", "beta"} {
		if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{HarnessSession: session, Prompt: tenant, CallOptions: map[string]interface{}{"tenant": tenant}}); err != nil {
			t.Fatal(err)
		}
	}
	_ = session.Destroy(context.Background())

	want := []seen{
		{"model-alpha", "alpha instructions", []string{"echo"}, []string{"echo"}},
		{"model-beta", "beta instructions", []string{"reverse"}, []string{"reverse"}},
	}
	if !reflect.DeepEqual(starts, want) {
		t.Fatalf("onStart settings = %+v, want %+v", starts, want)
	}
	if !reflect.DeepEqual(stepStarts, want) {
		t.Fatalf("onStepStart settings = %+v, want %+v", stepStarts, want)
	}
	var lmStarts []telemetry.LanguageModelCallStartEvent
	for _, e := range rec.lists["onLanguageModelCallStart"] {
		lmStarts = append(lmStarts, e.(telemetry.LanguageModelCallStartEvent))
	}
	if len(lmStarts) != 2 {
		t.Fatalf("model call starts = %d, want 2", len(lmStarts))
	}
	for i, tenant := range []string{"alpha", "beta"} {
		e := lmStarts[i]
		tools, _ := e.Tools.([]types.Tool)
		wantName := map[string]string{"alpha": "echo", "beta": "reverse"}[tenant]
		wantDesc := map[string]string{"alpha": "Echo a value.", "beta": "Reverse a value."}[tenant]
		if e.ModelID != "model-"+tenant || e.System != tenant+" instructions" || len(tools) != 1 || tools[0].Name != wantName || tools[0].Description != wantDesc {
			t.Fatalf("model call start %d = model %q system %q tools %+v", i, e.ModelID, e.System, e.Tools)
		}
	}
	// No lifecycle event exposes skills.
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for method, events := range rec.lists {
		for _, e := range events {
			if _, has := reflect.TypeOf(e).FieldByName("Skills"); has {
				t.Errorf("%s event type %T exposes Skills", method, e)
			}
		}
	}
	for _, e := range []interface{}{ai.OnStartEvent{}, ai.OnStepStartEvent{}} {
		if _, has := reflect.TypeOf(e).FieldByName("Skills"); has {
			t.Errorf("callback event type %T exposes Skills", e)
		}
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > uses final-step text and reasoning on the telemetry end event
func TestTSTelemetryIntegrationUsesFinalStepTextAndReasoning(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&StreamStartPart{},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "draft"}, &TextEndPart{ID: "t1"},
			&ReasoningStartPart{ID: "r1"}, &ReasoningDeltaPart{ID: "r1", Delta: "first thought"}, &ReasoningEndPart{ID: "r1"},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_calls"}, Usage: tsTelUsage()},
			&TextStartPart{ID: "t2"}, &TextDeltaPart{ID: "t2", Delta: "final"}, &TextEndPart{ID: "t2"},
			&ReasoningStartPart{ID: "r2"}, &ReasoningDeltaPart{ID: "r2", Delta: "final thought"}, &ReasoningEndPart{ID: "r2"},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, Usage: tsTelUsage()},
			&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, TotalUsage: tsTelUsage()},
		}
	}})
	rec := &tsTelRecorder{}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}}})
	if err != nil {
		t.Fatal(err)
	}
	tsTelRun(t, a, "go")
	end := rec.last("onEnd").(telemetry.TelemetryFinishEvent)
	if end.Text != "final" {
		t.Fatalf("end text = %q, want final", end.Text)
	}
	if len(end.ReasoningParts) != 1 || end.ReasoningParts[0].Text != "final thought" {
		t.Fatalf("end reasoning = %+v, want [{final thought}]", end.ReasoningParts)
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > exports normalized OpenTelemetry spans from HarnessAgent turns
func TestTSTelemetryIntegrationExportsNormalizedOpenTelemetrySpans(t *testing.T) {
	rec, tp := tsTelTracer(t)
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&StreamStartPart{ModelID: "otel-model"},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "draft"}, &TextEndPart{ID: "t1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "bash", Input: `{"command":"ls"}`, ProviderExecuted: true},
			&ToolResultPart{ToolCallID: "c1", ToolName: "bash", Result: map[string]interface{}{"output": "ok"}},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_calls"}, Usage: tsTelUsage()},
			&TextStartPart{ID: "t2"}, &TextDeltaPart{ID: "t2", Delta: "final"}, &TextEndPart{ID: "t2"},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, Usage: tsTelUsage()},
			&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, TotalUsage: tsTelUsage()},
		}
	}})
	a, err := NewAgent(AgentSettings{
		Harness: mock.harness, Model: "requested-model", Instructions: "Answer concisely.",
		UserTools: map[string]types.Tool{"echo": {Name: "echo", Description: "Echo a value.", Parameters: map[string]interface{}{"type": "object"}}},
		Telemetry: &telemetry.Options{
			IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(true), RecordOutputs: telemetry.Bool(true),
			Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t")})},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tsTelRun(t, a, "go")

	var chat map[string]attribute.Value
	for _, s := range rec.Ended() {
		if s.Name() != "chat otel-model" {
			continue
		}
		attrs := map[string]attribute.Value{}
		for _, kv := range s.Attributes() {
			attrs[string(kv.Key)] = kv.Value
		}
		if fr, ok := attrs["gen_ai.response.finish_reasons"]; ok && fr.Type() == attribute.STRINGSLICE && len(fr.AsStringSlice()) > 0 && fr.AsStringSlice()[0] == "stop" {
			chat = attrs
		}
	}
	if chat == nil {
		t.Fatal("no chat otel-model span with finish reason stop")
	}
	root, ok := tsTelSpanAttrs(rec, "ai.harness otel-model")
	if !ok {
		t.Fatal("no root span ai.harness otel-model")
	}
	str := func(attrs map[string]attribute.Value, key string) string {
		v, ok := attrs[key]
		if !ok {
			t.Errorf("missing attribute %s", key)
			return ""
		}
		return v.AsString()
	}
	num := func(attrs map[string]attribute.Value, key string) int64 {
		v, ok := attrs[key]
		if !ok {
			t.Errorf("missing attribute %s", key)
			return -1
		}
		return v.AsInt64()
	}
	const sysInstr = `[{"type":"text","content":"Answer concisely."}]`
	for name, attrs := range map[string]map[string]attribute.Value{"chat": chat, "root": root} {
		if got := str(attrs, "gen_ai.request.model"); got != "otel-model" {
			t.Errorf("%s gen_ai.request.model = %q", name, got)
		}
		if got := str(attrs, "gen_ai.system_instructions"); got != sysInstr {
			t.Errorf("%s gen_ai.system_instructions = %q, want %q", name, got, sysInstr)
		}
		if fr := attrs["gen_ai.response.finish_reasons"].AsStringSlice(); !reflect.DeepEqual(fr, []string{"stop"}) {
			t.Errorf("%s finish_reasons = %v", name, fr)
		}
		if got := num(attrs, "gen_ai.usage.input_tokens"); got != 5 {
			t.Errorf("%s input_tokens = %d", name, got)
		}
		if got := num(attrs, "gen_ai.usage.output_tokens"); got != 2 {
			t.Errorf("%s output_tokens = %d", name, got)
		}
	}
	if got := str(chat, "gen_ai.response.model"); got != "otel-model" {
		t.Errorf("chat gen_ai.response.model = %q", got)
	}
	if got, want := str(chat, "gen_ai.input.messages"), `[{"role":"user","parts":[{"type":"text","content":"go"}]}]`; got != want {
		t.Errorf("chat gen_ai.input.messages = %s, want %s", got, want)
	}
	if got := str(chat, "gen_ai.tool.definitions"); !strings.Contains(got, `"name":"echo"`) || !strings.Contains(got, `"description":"Echo a value."`) {
		t.Errorf("chat gen_ai.tool.definitions = %s", got)
	}
	if got, want := str(chat, "gen_ai.output.messages"), `[{"role":"assistant","parts":[{"type":"text","content":"final"}],"finish_reason":"stop"}]`; got != want {
		t.Errorf("chat gen_ai.output.messages = %s, want %s", got, want)
	}
	wantRootOut := `[{"role":"assistant","parts":[{"type":"text","content":"draft"},{"type":"tool_call","id":"c1","name":"bash","arguments":{"command":"ls"}},{"type":"tool_call_response","id":"c1","response":{"output":"ok"}},{"type":"text","content":"final"}],"finish_reason":"stop"}]`
	if got := str(root, "gen_ai.output.messages"); got != wantRootOut {
		t.Errorf("root gen_ai.output.messages = %s, want %s", got, wantRootOut)
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > omits turn input attributes when recordInputs is false
func TestTSTelemetryIntegrationOmitsTurnInputAttributesWhenRecordInputsFalse(t *testing.T) {
	rec, tp := tsTelTracer(t)
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
		return []StreamPart{
			&StreamStartPart{ModelID: "private-model"},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "done"}, &TextEndPart{ID: "t1"},
			&FinishStepPart{FinishReason: stop, Usage: tsTelUsage()},
			&FinishPart{FinishReason: stop, TotalUsage: tsTelUsage()},
		}
	}})
	a, err := NewAgent(AgentSettings{
		Harness: mock.harness, Instructions: "Do not record.",
		UserTools: map[string]types.Tool{"secret": {Name: "secret", Parameters: map[string]interface{}{"type": "object"}}},
		Telemetry: &telemetry.Options{
			IsEnabled: telemetry.Bool(true), RecordInputs: telemetry.Bool(false),
			Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t")})},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tsTelRun(t, a, "private prompt")
	chat, ok := tsTelSpanAttrs(rec, "chat private-model")
	if !ok {
		t.Fatal("no chat private-model span")
	}
	if got := chat["gen_ai.request.model"].AsString(); got != "private-model" {
		t.Fatalf("gen_ai.request.model = %q", got)
	}
	for _, key := range []string{"gen_ai.input.messages", "gen_ai.system_instructions", "gen_ai.tool.definitions"} {
		if _, has := chat[key]; has {
			t.Errorf("attribute %s recorded with recordInputs false", key)
		}
	}
}

// TS: packages/harness/src/agent/telemetry-integration.test.ts :: HarnessAgent telemetry integration > fires no telemetry when settings.telemetry is unset
func TestTSTelemetryIntegrationFiresNoTelemetryWhenSettingsUnset(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
		return []StreamPart{&StreamStartPart{}, &FinishPart{FinishReason: stop, TotalUsage: tsTelUsage()}}
	}})
	// As in TS the integration is built but never registered or configured.
	rec := &tsTelRecorder{}
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	tsTelRun(t, a, "go")
	if len(rec.methods) != 0 {
		t.Fatalf("calls = %v, want none", rec.methods)
	}
}

// tsTelStepNumbersIntegration records the step numbers of step start and end.
type tsTelStepNumbers struct {
	telemetry.NoopTelemetryIntegration
	starts, ends []int
}

func (s *tsTelStepNumbers) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	s.starts = append(s.starts, e.StepNumber)
	return ctx
}
func (s *tsTelStepNumbers) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	s.ends = append(s.ends, e.StepNumber)
}

// TS: packages/harness/src/agent/internal/turn-telemetry.test.ts :: createTurnLifecycle > includes the current stepNumber on onStepEnd events
func TestTSTurnLifecycleIncludesCurrentStepNumberOnStepEnd(t *testing.T) {
	// Go idiom: the lifecycle is the turnDriver; the two steps are driven
	// through a two-step turn of the agent.
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&StreamStartPart{},
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "a"}, &TextEndPart{ID: "t1"},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_calls"}, Usage: stringUsage(1, 1)},
			&TextStartPart{ID: "t2"}, &TextDeltaPart{ID: "t2", Delta: "b"}, &TextEndPart{ID: "t2"},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, Usage: stringUsage(1, 1)},
			&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, TotalUsage: stringUsage(2, 2)},
		}
	}})
	rec := &tsTelStepNumbers{}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}}})
	if err != nil {
		t.Fatal(err)
	}
	tsTelRun(t, a, "go")
	if !reflect.DeepEqual(rec.starts, []int{0, 1}) || !reflect.DeepEqual(rec.ends, []int{0, 1}) {
		t.Fatalf("step starts %v, ends %v, want [0 1] both", rec.starts, rec.ends)
	}
}

// tsTelErrorAbort records onError / onAbort / onEnd events.
type tsTelErrorAbort struct {
	telemetry.NoopTelemetryIntegration
	errors []telemetry.TelemetryErrorEvent
	aborts []telemetry.TelemetryAbortEvent
	ends   int
}

func (s *tsTelErrorAbort) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	s.errors = append(s.errors, e)
}
func (s *tsTelErrorAbort) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	s.aborts = append(s.aborts, e)
}
func (s *tsTelErrorAbort) OnEnd(context.Context, telemetry.TelemetryFinishEvent) { s.ends++ }

func tsTelDriver(rec telemetry.TelemetryIntegration) *turnDriver {
	return &turnDriver{
		ctx: context.Background(),
		in: runPromptInput{
			Harness:   &mockHarnessAdapter{id: "mock"},
			Prompt:    TextPrompt("go"),
			Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}},
		},
		telCallID: "call-1",
		modelID:   "mock-model",
	}
}

// TS: packages/harness/src/agent/internal/turn-telemetry.test.ts :: createTurnLifecycle > includes the callId when dispatching errors
func TestTSTurnLifecycleIncludesCallIDWhenDispatchingErrors(t *testing.T) {
	rec := &tsTelErrorAbort{}
	d := tsTelDriver(rec)
	boom := context.DeadlineExceeded
	d.telError(boom)
	if len(rec.errors) != 1 {
		t.Fatalf("onError called %d times, want exactly once", len(rec.errors))
	}
	e := rec.errors[0]
	if e.AIVersion == "" || e.CallID != "call-1" || e.Error != boom {
		t.Fatalf("onError event = %+v", e)
	}
}

// TS: packages/harness/src/agent/internal/turn-telemetry.test.ts :: createTurnLifecycle > dispatches aborts and settles the lifecycle
func TestTSTurnLifecycleDispatchesAbortsAndSettlesTheLifecycle(t *testing.T) {
	rec := &tsTelErrorAbort{}
	d := tsTelDriver(rec)
	step := types.StepResult{CallID: "call-1", StepNumber: 0, FinishReason: types.FinishReasonStop, Response: types.StepResponse{ID: "response-0", ModelID: "mock-model", Timestamp: time.Unix(0, 0)}}
	reason := context.Canceled

	d.ensureStepOpen()
	d.telStepEnd(0, step)
	d.completedSteps = []types.StepResult{step}
	d.telAbort(reason)
	d.telError(context.DeadlineExceeded)
	d.telEnd([]types.StepResult{step}, types.Usage{})

	if len(rec.aborts) != 1 {
		t.Fatalf("onAbort called %d times, want exactly once", len(rec.aborts))
	}
	e := rec.aborts[0]
	if e.AIVersion == "" || e.CallID != "call-1" || e.Reason != reason || len(e.Steps) != 1 || e.Steps[0].CallID != "call-1" || e.Steps[0].StepNumber != 0 {
		t.Fatalf("onAbort event = %+v", e)
	}
	if len(rec.errors) != 0 {
		t.Fatalf("onError called %d times after abort, want 0", len(rec.errors))
	}
	if rec.ends != 0 {
		t.Fatalf("onEnd called %d times after abort, want 0", rec.ends)
	}
}

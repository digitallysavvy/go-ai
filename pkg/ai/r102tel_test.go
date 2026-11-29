package ai

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r102telRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	steps  []telemetry.TelemetryStepEndEvent
	ends   []telemetry.TelemetryFinishEvent
	aborts []telemetry.TelemetryAbortEvent
}

func (r *r102telRecorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.mu.Lock()
	r.steps = append(r.steps, e)
	r.mu.Unlock()
}

func (r *r102telRecorder) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.mu.Lock()
	r.ends = append(r.ends, e)
	r.mu.Unlock()
}

func (r *r102telRecorder) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	r.mu.Lock()
	r.aborts = append(r.aborts, e)
	r.mu.Unlock()
}

const (
	r102telSecret     = "r102tel-runtime-secret"
	r102telToolSecret = "r102tel-tool-secret"
)

func r102telModel() *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod",
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "done"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

func r102telRun(t *testing.T, stream, sensitive bool, settings *telemetry.Options) *r102telRecorder {
	t.Helper()
	rec := &r102telRecorder{}
	settings.Integrations = []telemetry.TelemetryIntegration{rec}
	rc := map[string]interface{}{"apiKey": r102telSecret, "keep": "kept"}
	tc := map[string]interface{}{"t": map[string]interface{}{"token": r102telToolSecret, "keep": "kept"}}
	if stream {
		r, err := StreamText(context.Background(), StreamTextOptions{Model: r102telModel(), Prompt: "hi", Telemetry: settings,
			RuntimeContext: rc, SensitiveRuntimeContext: sensitive, ToolsContext: tc})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ConsumeStream(); err != nil {
			t.Fatal(err)
		}
	} else if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: r102telModel(), Prompt: "hi", Telemetry: settings,
		RuntimeContext: rc, SensitiveRuntimeContext: sensitive, ToolsContext: tc}); err != nil {
		t.Fatal(err)
	}
	return rec
}

func r102telJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// r102telContexts is the JSON of every runtime / tools context the recorded
// events carry: the step-end events' own, and those of each step in the root
// end event's Steps and FinalStep.
func r102telContexts(t *testing.T, rec *r102telRecorder) string {
	t.Helper()
	var all []interface{}
	for _, s := range rec.steps {
		all = append(all, s.RuntimeContext, s.ToolsContext)
	}
	for _, e := range rec.ends {
		all = append(all, e.RuntimeContext, e.ToolsContext)
		for _, s := range e.Steps {
			all = append(all, s.RuntimeContext, s.ToolsContext)
		}
		if e.FinalStep != nil {
			all = append(all, e.FinalStep.RuntimeContext, e.FinalStep.ToolsContext)
		}
	}
	return r102telJSON(t, all)
}

// TS createRestrictedTelemetryDispatcher.onEnd restricts the runtime and
// tools context of every step in `steps` and of `finalStep` (restrictStepResult)
// before the integration sees them: without includeRuntimeContext /
// includeToolsContext the step contexts are empty, with them only the listed
// keys remain, and SensitiveRuntimeContext (Go) empties the runtime context.
func TestR102telRootEndStepsRestrictRuntimeAndToolsContext(t *testing.T) {
	for _, stream := range []bool{false, true} {
		rec := r102telRun(t, stream, false, &telemetry.Options{})
		if len(rec.ends[0].Steps) != 1 || rec.ends[0].FinalStep == nil {
			t.Fatalf("stream=%v: no steps in the end event", stream)
		}
		if got := r102telContexts(t, rec); strings.Contains(got, r102telSecret) || strings.Contains(got, r102telToolSecret) || strings.Contains(got, "kept") {
			t.Errorf("stream=%v: context leaked with nothing included: %s", stream, got)
		}

		rec = r102telRun(t, stream, false, &telemetry.Options{
			IncludeRuntimeContext: map[string]bool{"keep": true},
			IncludeToolsContext:   map[string]map[string]bool{"t": {"keep": true}},
		})
		got := r102telContexts(t, rec)
		if strings.Contains(got, r102telSecret) || strings.Contains(got, r102telToolSecret) {
			t.Errorf("stream=%v: excluded key leaked: %s", stream, got)
		}
		if strings.Count(got, `"keep":"kept"`) < 2*(len(rec.steps)+len(rec.ends)+1+1) {
			t.Errorf("stream=%v: included keys missing from some context: %s", stream, got)
		}

		rec = r102telRun(t, stream, true, &telemetry.Options{IncludeRuntimeContext: map[string]bool{"keep": true, "apiKey": true}})
		for _, e := range rec.ends {
			for _, s := range append([]types.StepResult{*e.FinalStep}, e.Steps...) {
				if m, ok := s.RuntimeContext.(map[string]interface{}); !ok || len(m) != 0 {
					t.Errorf("stream=%v: sensitive runtime context in end-event step: %#v", stream, s.RuntimeContext)
				}
			}
		}
	}
}

const r102telBodySecret = "r102tel-body-secret"

func r102telSecretBody() map[string]interface{} {
	return map[string]interface{}{
		"model": "m",
		"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{
			"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": r102telBodySecret}}},
		}},
		"tools": []interface{}{map[string]interface{}{"type": "mcp", "server_label": "docs", "authorization": r102telBodySecret,
			"headers": map[string]interface{}{"Authorization": "Bearer " + r102telBodySecret}}},
	}
}

type r102telSecretStream struct{ provider.TextStream }

func (r102telSecretStream) RequestBody() interface{} { return r102telSecretBody() }
func (r102telSecretStream) RequestURL() string {
	return "https://user:" + r102telBodySecret + "@api.example.com/v1/chat?key=" + r102telBodySecret
}

// The request / response metadata of the step-end and root end events (the new
// Request, Response, FinalResponse, Steps and FinalStep fields) never carry a
// credential to an integration, whatever the record flags: gateway BYOK
// values, MCP authorization and header values, and the credentials of the
// request URL.
func TestR102telEndEventsRedactBodiesAndURLCredentials(t *testing.T) {
	no := false
	for _, stream := range []bool{false, true} {
		for name, settings := range map[string]*telemetry.Options{
			"all":     {},
			"inputs":  {RecordInputs: &no},
			"outputs": {RecordOutputs: &no},
			"none":    {RecordInputs: &no, RecordOutputs: &no},
		} {
			rec := &r102telRecorder{}
			settings.Integrations = []telemetry.TelemetryIntegration{rec}
			model := &testutil.MockLanguageModel{
				ProviderName: "prov", ModelName: "mod",
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop,
						RawRequest: r102telSecretBody(), RawResponse: r102telSecretBody(),
						RequestURL: "https://user:" + r102telBodySecret + "@api.example.com/v1/chat?key=" + r102telBodySecret}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return r102telSecretStream{testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "done"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
					})}, nil
				},
			}
			include := &IncludeOptions{RequestBody: true, RequestMessages: true, ResponseBody: true}
			if stream {
				r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Telemetry: settings, Include: include})
				if err != nil {
					t.Fatal(err)
				}
				if err := r.ConsumeStream(); err != nil {
					t.Fatal(err)
				}
			} else if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Telemetry: settings, Include: include}); err != nil {
				t.Fatal(err)
			}
			if len(rec.steps) != 1 || len(rec.ends) != 1 {
				t.Fatalf("stream=%v %s: %d step / %d end events", stream, name, len(rec.steps), len(rec.ends))
			}
			s, e := rec.steps[0], rec.ends[0]
			var metadata []interface{}
			metadata = append(metadata, s.Request, s.Response, e.Request, e.FinalResponse, e.Steps, e.FinalStep)
			got := r102telJSON(t, metadata)
			if strings.Contains(got, r102telBodySecret) {
				t.Errorf("stream=%v %s: credential reached the integration: %s", stream, name, got)
			}
			if name == "all" && !strings.Contains(got, `"url":"https://api.example.com"`) && !strings.Contains(got, `"URL":"https://api.example.com"`) {
				t.Errorf("stream=%v %s: request origin missing: %s", stream, name, got)
			}
			if name == "all" && !strings.Contains(r102telJSON(t, s.Request.Body), "[redacted]") {
				t.Errorf("stream=%v %s: step request body was not kept redacted: %s", stream, name, r102telJSON(t, s.Request.Body))
			}
			if name != "all" && (s.Request.Body != nil || s.Response.Body != nil || e.Request.Body != nil || e.FinalResponse.Body != nil) {
				t.Errorf("stream=%v %s: a body survived a hidden flag", stream, name)
			}
		}
	}
}

// The hand-built single-step read (readAllLegacy, the second StreamText end
// site) puts the step's warnings on the root end event (TS `warnings` is the
// flat list of every step's), as processStream does.
func TestR102telLegacyReadEndEventCarriesWarnings(t *testing.T) {
	rec := &r102telRecorder{}
	r := &StreamTextResult{
		stream: testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{{Type: "unsupported", Setting: "seed"}}},
			{Type: provider.ChunkTypeText, Text: "done"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}),
		telemetrySettings: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{rec}},
		telemetryCtx:      context.Background(),
	}
	if _, err := r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	if len(rec.ends) != 1 || len(rec.ends[0].Warnings) != 1 || rec.ends[0].Warnings[0].Setting != "seed" {
		t.Fatalf("end events = %+v", rec.ends)
	}
}

// Close from inside an AllChunks loop ends the loop without an error:
// Close marks the shared cursor closed before it cancels the generation, so
// the generation's "context canceled" never reaches the iterator. Repeated
// because the failure was a race (about 3 runs in 10 before the fix).
func TestR102telCloseInsideLoopYieldsNoCancelError(t *testing.T) {
	for i := 0; i < 40; i++ {
		release := make(chan struct{})
		res := startIter(t, iterGateModel(release))
		n := 0
		for _, err := range res.AllChunks(context.Background()) {
			if err != nil {
				t.Fatalf("run %d: %v", i, err)
			}
			if n++; n == 2 {
				_ = res.Close()
			}
		}
		close(release)
	}
}
